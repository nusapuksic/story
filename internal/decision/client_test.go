package decision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nusapuksic/story/internal/config"
)

func testConfig(server *httptest.Server) config.DecisionConfig {
	return config.DecisionConfig{BaseURL: server.URL, EnglishModel: "laya:en", MultilingualModel: "laya:multilingual", RequestTimeoutSeconds: 3}
}

func testRequest() Request {
	return Request{Model: "laya:en", State: "p-1: A door opens. p-2: A woman enters.", Questions: map[string]Question{
		"boundary": {Type: "choice", Instructions: "New scene?", Criteria: map[string]string{"yes": "new scene", "no": "same scene"}},
		"arrival":  {Type: "noul", Instructions: "Someone arrives"},
	}}
}

func testResponse() string {
	return `{"model":"laya:en","answers":{"boundary":{"type":"choice","choice":"yes","confidence":0.8,"probabilities":{"yes":0.9,"no":0.1}},"arrival":{"type":"noul","noul":0.9}},"state_truncated":false,"done_reason":"decide","total_duration":100,"load_duration":20,"eval_duration":60}`
}

func TestDecideBatchesQuestionsAndReturnsAudit(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/decide" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		var got Request
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		if len(got.Questions) != 2 || got.Model != "laya:en" {
			t.Errorf("request = %+v", got)
		}
		w.Header().Set("X-Request-Id", "decision-1")
		fmt.Fprint(w, testResponse())
	}))
	defer server.Close()
	client, err := New(testConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.Decide(context.Background(), testRequest())
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || got.RequestID != "decision-1" || got.Answers["boundary"].Probabilities["yes"] != 0.9 || got.TotalDuration != 100 {
		t.Fatalf("calls=%d response=%+v", calls.Load(), got)
	}
}

func TestDecideRejectsMalformedProbabilityDistribution(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"model":"laya:en","answers":{"boundary":{"type":"choice","choice":"yes","confidence":0.9,"probabilities":{"yes":0.9,"no":0.9}},"arrival":{"type":"noul","noul":0.9}},"state_truncated":false,"done_reason":"decide"}`)
	}))
	defer server.Close()
	client, err := New(testConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Decide(context.Background(), testRequest()); err == nil || !strings.Contains(err.Error(), "probabilities do not sum to one") {
		t.Fatalf("malformed probabilities accepted: %v", err)
	}
}

func TestCheckReadySelectsLanguageAndDoesNotPull(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		if r.URL.Path == "/api/tags" {
			fmt.Fprint(w, `{"models":[{"name":"laya:en"},{"name":"laya:multilingual"}]}`)
		} else {
			fmt.Fprint(w, `{"done_reason":"load"}`)
		}
	}))
	defer server.Close()
	client, _ := New(testConfig(server))
	for language, want := range map[string]string{"en-US": "laya:en", "de": "laya:multilingual"} {
		got, err := client.CheckReady(context.Background(), language)
		if err != nil || got != want {
			t.Fatalf("%s: %q, %v", language, got, err)
		}
	}
	if len(calls) != 4 || calls[0] != "/api/tags" || calls[1] != "/api/decide" || calls[2] != "/api/tags" || calls[3] != "/api/decide" {
		t.Fatalf("preflight endpoints = %v", calls)
	}
}

func TestCheckReadyMissingModelHasRecovery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"models":[]}`) }))
	defer server.Close()
	client, _ := New(testConfig(server))
	_, err := client.CheckReady(context.Background(), "en")
	if err == nil || !strings.Contains(err.Error(), "ollaya pull laya:en") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckReadyReportsLoadFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			fmt.Fprint(w, `{"models":[{"name":"laya:en"}]}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":"out of memory","code":"MODEL_LOAD_FAILED"}`)
	}))
	defer server.Close()
	client, _ := New(testConfig(server))
	_, err := client.CheckReady(context.Background(), "en")
	if err == nil || !strings.Contains(err.Error(), "could not load") {
		t.Fatalf("error = %v", err)
	}
}

func TestDecideRejectsTruncationAndMalformedAnswers(t *testing.T) {
	for name, body := range map[string]string{
		"truncated":      strings.Replace(testResponse(), `"state_truncated":false`, `"state_truncated":true`, 1),
		"missing-noul":   strings.Replace(testResponse(), `"noul":0.9`, `"nothing":0.9`, 1),
		"unknown-choice": strings.Replace(testResponse(), `"choice":"yes"`, `"choice":"maybe"`, 1),
		"missing-answer": strings.Replace(testResponse(), `,"arrival":{"type":"noul","noul":0.9}`, ``, 1),
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
			defer server.Close()
			client, _ := New(testConfig(server))
			if _, err := client.Decide(context.Background(), testRequest()); err == nil {
				t.Fatal("accepted invalid response")
			}
		})
	}
}

func TestDecideRetriesQueueFullAndPreservesAPIError(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("X-Request-Id", "queued-1")
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":"queue full","code":"QUEUE_FULL"}`)
			return
		}
		fmt.Fprint(w, testResponse())
	}))
	defer server.Close()
	client, _ := New(testConfig(server))
	if _, err := client.Decide(context.Background(), testRequest()); err != nil || calls.Load() != 2 {
		t.Fatalf("calls=%d error=%v", calls.Load(), err)
	}

	missingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "missing-1")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"missing","code":"MODEL_NOT_FOUND"}`)
	}))
	defer missingServer.Close()
	missingClient, _ := New(testConfig(missingServer))
	_, err := missingClient.Decide(context.Background(), testRequest())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "MODEL_NOT_FOUND" || apiErr.RequestID != "missing-1" {
		t.Fatalf("error=%v", err)
	}
}

func TestDecideSerializesSameModel(t *testing.T) {
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		active.Add(-1)
		fmt.Fprint(w, testResponse())
	}))
	defer server.Close()
	client, _ := New(testConfig(server))
	errCh := make(chan error, 6)
	for i := 0; i < 6; i++ {
		go func() { _, err := client.Decide(context.Background(), testRequest()); errCh <- err }()
	}
	for i := 0; i < 6; i++ {
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
	}
	if peak.Load() != 1 {
		t.Fatalf("peak concurrent same-model calls = %d", peak.Load())
	}
}
