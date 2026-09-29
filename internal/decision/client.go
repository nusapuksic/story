// Package decision calls Ollaya's bounded decision API. Its output is always
// untrusted: callers must still validate cited source IDs and action thresholds.
package decision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nusapuksic/story/internal/config"
)

// Decider permits compiler tests to replace Ollaya with a deterministic fake.
type Decider interface {
	Decide(context.Context, Request) (Response, error)
	CheckReady(context.Context, string) (string, error)
	Models(context.Context) ([]ModelInfo, error)
}

type Question struct {
	Type         string `json:"type"`
	Instructions any    `json:"instructions,omitempty"`
	Criteria     any    `json:"criteria,omitempty"`
}

type Request struct {
	Model     string              `json:"model"`
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
	KeepAlive any                 `json:"keep_alive,omitempty"`
}

type Answer struct {
	Type          string             `json:"type"`
	Choice        string             `json:"choice,omitempty"`
	Confidence    float64            `json:"confidence,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Score         float64            `json:"score,omitempty"`
	Legend        map[string]string  `json:"legend,omitempty"`
	Noul          float64            `json:"noul,omitempty"`
}

type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type Routing struct {
	Router string `json:"router"`
	Model  string `json:"model"`
	Route  string `json:"route"`
	Reason string `json:"reason"`
}

type Response struct {
	Model          string            `json:"model"`
	Answers        map[string]Answer `json:"answers"`
	Usage          Usage             `json:"usage"`
	Routing        *Routing          `json:"routing"`
	StateTruncated bool              `json:"state_truncated"`
	DoneReason     string            `json:"done_reason"`
	TotalDuration  int64             `json:"total_duration"`
	LoadDuration   int64             `json:"load_duration"`
	EvalDuration   int64             `json:"eval_duration"`
	RequestID      string            `json:"-"`
}

type ModelInfo struct {
	Name  string `json:"name"`
	Model string `json:"model"`
}

// APIError preserves the machine-readable Ollaya code for recovery and audit.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
	Detail     json.RawMessage
}

// ErrStateTruncated means Ollaya omitted some source state from a decision.
// The decoded response is returned for audit but must not be used as evidence.
var ErrStateTruncated = errors.New("Ollaya decision state truncated")

func (e *APIError) Error() string {
	return fmt.Sprintf("Ollaya HTTP %d %s: %s (request %s)", e.StatusCode, e.Code, e.Message, e.RequestID)
}

type Client struct {
	cfg   config.DecisionConfig
	base  string
	key   string
	http  *http.Client
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// New creates a client. It never downloads or loads a model implicitly.
func New(cfg config.DecisionConfig) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	timeout := cfg.RequestTimeoutSeconds
	if timeout == 0 {
		timeout = 60
	}
	return &Client{
		cfg:   cfg,
		base:  strings.TrimRight(cfg.BaseURL, "/"),
		key:   os.Getenv(cfg.APIKeyEnv),
		http:  &http.Client{Timeout: time.Duration(timeout) * time.Second},
		locks: make(map[string]*sync.Mutex),
	}, nil
}

// Models lists locally installed models. This endpoint has no pull side effect.
func (c *Client) Models(ctx context.Context) ([]ModelInfo, error) {
	var out struct {
		Models []ModelInfo `json:"models"`
	}
	if err := c.call(ctx, http.MethodGet, "/api/tags", nil, &out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

// CheckReady confirms the selected checkpoint is installed before compilation.
func (c *Client) CheckReady(ctx context.Context, language string) (string, error) {
	model := c.cfg.SelectedModel(language)
	models, err := c.Models(ctx)
	if err != nil {
		return "", fmt.Errorf("Ollaya decision server at %s is unavailable: %w; start `ollaya serve` and retry", c.base, err)
	}
	for _, item := range models {
		if sameModel(item.Name, model) || sameModel(item.Model, model) {
			var loaded struct {
				DoneReason string `json:"done_reason"`
			}
			if err := c.call(ctx, http.MethodPost, "/api/decide", map[string]string{"model": model}, &loaded); err != nil {
				return "", fmt.Errorf("Ollaya decision model %q could not load: %w; check the server and model installation", model, err)
			}
			if loaded.DoneReason != "load" {
				return "", fmt.Errorf("Ollaya decision model %q returned unexpected load response %q", model, loaded.DoneReason)
			}
			return model, nil
		}
	}
	return "", fmt.Errorf("Ollaya decision model %q is not installed; run `ollaya pull %s` and retry", model, model)
}

func sameModel(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == b {
		return true
	}
	return strings.TrimSuffix(a, ":latest") == strings.TrimSuffix(b, ":latest")
}

// Decide batches all questions for one compact state into one request. Calls
// to the same checkpoint through this client are serialized.
func (c *Client) Decide(ctx context.Context, req Request) (Response, error) {
	if err := validateRequest(req); err != nil {
		return Response{}, err
	}
	lock := c.modelLock(req.Model)
	lock.Lock()
	defer lock.Unlock()
	var out Response
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		out = Response{}
		err = c.call(ctx, http.MethodPost, "/api/decide", req, &out)
		if err == nil {
			break
		}
		var apiErr *APIError
		var netErr net.Error
		canRetry := errors.As(err, &apiErr) && retryable(apiErr) || errors.As(err, &netErr) && ctx.Err() == nil
		if !canRetry || attempt == 2 {
			return Response{}, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Response{}, ctx.Err()
		case <-timer.C:
		}
	}
	if err != nil {
		return Response{}, err
	}
	if out.StateTruncated {
		return out, fmt.Errorf("%w for model %q; reduce evidence packet", ErrStateTruncated, out.Model)
	}
	if err := validateResponse(req, out); err != nil {
		return Response{}, fmt.Errorf("invalid Ollaya decision response: %w", err)
	}
	return out, nil
}

func (c *Client) modelLock(model string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(model))
	if c.locks[key] == nil {
		c.locks[key] = new(sync.Mutex)
	}
	return c.locks[key]
}

func retryable(e *APIError) bool {
	switch e.Code {
	case "QUEUE_FULL", "INFERENCE_FAILED", "INTERNAL":
		return true
	case "":
		return e.StatusCode == http.StatusServiceUnavailable || e.StatusCode == http.StatusBadGateway
	default:
		return false
	}
}

func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	var src io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		src = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, src)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var wire struct {
			Error  string          `json:"error"`
			Code   string          `json:"code"`
			Detail json.RawMessage `json:"detail"`
		}
		if json.Unmarshal(data, &wire) != nil {
			wire.Error = strings.TrimSpace(string(data))
		}
		return &APIError{StatusCode: resp.StatusCode, Code: wire.Code, Message: wire.Error, RequestID: resp.Header.Get("X-Request-Id"), Detail: wire.Detail}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode Ollaya response: %w", err)
	}
	if decision, ok := out.(*Response); ok {
		if err := validateWireAnswers(data); err != nil {
			return fmt.Errorf("decode Ollaya response: %w", err)
		}
		decision.RequestID = resp.Header.Get("X-Request-Id")
	}
	return nil
}

func validateWireAnswers(data []byte) error {
	var wire struct {
		Answers map[string]map[string]json.RawMessage `json:"answers"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	for id, answer := range wire.Answers {
		var kind string
		if err := json.Unmarshal(answer["type"], &kind); err != nil {
			return fmt.Errorf("answer %q lacks type", id)
		}
		required := []string{}
		switch kind {
		case "choice":
			required = []string{"choice", "confidence", "probabilities"}
		case "score":
			required = []string{"score", "confidence", "legend", "probabilities"}
		case "noul":
			required = []string{"noul"}
		default:
			return fmt.Errorf("answer %q has unknown type %q", id, kind)
		}
		for _, name := range required {
			if len(answer[name]) == 0 || string(answer[name]) == "null" {
				return fmt.Errorf("answer %q lacks %s", id, name)
			}
		}
	}
	return nil
}

func validateRequest(req Request) error {
	if strings.TrimSpace(req.Model) == "" {
		return errors.New("decision model is required")
	}
	if req.State == nil {
		return errors.New("decision state is required")
	}
	if len(req.Questions) == 0 || len(req.Questions) > 256 {
		return fmt.Errorf("decision requires 1–256 questions, got %d", len(req.Questions))
	}
	for id, q := range req.Questions {
		if strings.TrimSpace(id) == "" {
			return errors.New("decision question ID is empty")
		}
		if q.Type != "choice" && q.Type != "score" && q.Type != "noul" {
			return fmt.Errorf("question %q has unsupported type %q", id, q.Type)
		}
		if q.Type != "noul" {
			if _, err := labels(q); err != nil {
				return fmt.Errorf("question %q: %w", id, err)
			}
		}
	}
	return nil
}

func labels(q Question) ([]string, error) {
	var result []string
	switch v := q.Criteria.(type) {
	case []string:
		result = append(result, v...)
	case []any:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, errors.New("criteria labels must be strings")
			}
			result = append(result, s)
		}
	case map[string]string:
		for label := range v {
			result = append(result, label)
		}
		sort.Strings(result)
	case map[string]any:
		for label := range v {
			result = append(result, label)
		}
		sort.Strings(result)
	default:
		return nil, errors.New("criteria must be a label array or label-description object")
	}
	max := 255
	if q.Type == "score" {
		max = 10
	}
	if len(result) < 2 || len(result) > max {
		return nil, fmt.Errorf("criteria must contain 2–%d labels", max)
	}
	for _, label := range result {
		if strings.TrimSpace(label) == "" {
			return nil, errors.New("criteria contains an empty label")
		}
	}
	return result, nil
}

func validateResponse(req Request, resp Response) error {
	if resp.Model == "" {
		return errors.New("missing answering model")
	}
	if resp.DoneReason != "decide" {
		return fmt.Errorf("unexpected done_reason %q", resp.DoneReason)
	}
	if len(resp.Answers) != len(req.Questions) {
		return fmt.Errorf("got %d answers for %d questions", len(resp.Answers), len(req.Questions))
	}
	for id, q := range req.Questions {
		a, ok := resp.Answers[id]
		if !ok {
			return fmt.Errorf("missing answer %q", id)
		}
		if a.Type != q.Type {
			return fmt.Errorf("answer %q type %q differs from %q", id, a.Type, q.Type)
		}
		if q.Type == "noul" {
			if !unit(a.Noul) {
				return fmt.Errorf("answer %q has invalid noul", id)
			}
			continue
		}
		if !unit(a.Confidence) {
			return fmt.Errorf("answer %q has invalid confidence", id)
		}
		labels, _ := labels(q)
		if len(a.Probabilities) != len(labels) {
			return fmt.Errorf("answer %q has incomplete probabilities", id)
		}
		if q.Type == "score" {
			if math.IsNaN(a.Score) || a.Score < 0 || a.Score > float64(len(labels)-1) {
				return fmt.Errorf("answer %q has invalid score", id)
			}
			sum := 0.0
			for i := range labels {
				p, ok := a.Probabilities[strconv.Itoa(i)]
				if !ok || !unit(p) {
					return fmt.Errorf("answer %q has invalid score probability", id)
				}
				sum += p
			}
			if math.Abs(sum-1) > 0.02 {
				return fmt.Errorf("answer %q score probabilities do not sum to one", id)
			}
			continue
		}
		found := false
		sum := 0.0
		for _, label := range labels {
			if label == a.Choice {
				found = true
			}
			p, ok := a.Probabilities[label]
			if !ok || !unit(p) {
				return fmt.Errorf("answer %q has invalid choice probability", id)
			}
			sum += p
		}
		if !found {
			return fmt.Errorf("answer %q chose unknown label %q", id, a.Choice)
		}
		if math.Abs(sum-1) > 0.02 {
			return fmt.Errorf("answer %q choice probabilities do not sum to one", id)
		}
	}
	return nil
}

func unit(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1 }
