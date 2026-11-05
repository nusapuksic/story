package taskcontract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

const (
	ContractVersion    = "story-task-v1"
	InstructionVersion = "story-analysis-v1"
	MaxSubmissionBytes = 256 * 1024
	ResultVersion      = "story-task-result-v1"
	maxResultItems     = 256
	maxResultTextBytes = 16 * 1024
	MaxResultItems     = maxResultItems
	MaxResultTextBytes = maxResultTextBytes
)

type Citation struct {
	ParagraphID         string `json:"paragraph_id"`
	ParagraphRevisionID string `json:"paragraph_revision_id"`
	SourceRevisionID    string `json:"source_revision_id"`
}

type Dependency struct {
	LogicalKey        string          `json:"logical_key"`
	TaskID            string          `json:"task_id"`
	Signature         string          `json:"signature"`
	PayloadHash       string          `json:"payload_hash"`
	Payload           json.RawMessage `json:"payload,omitempty"`
	CandidateID       string          `json:"candidate_id,omitempty"`
	SelectionRevision string          `json:"selection_revision,omitempty"`
}

type Contract struct {
	Version            string          `json:"version"`
	InstructionVersion string          `json:"instruction_version"`
	Kind               string          `json:"kind"`
	LogicalKey         string          `json:"logical_key"`
	ChapterID          string          `json:"chapter_id,omitempty"`
	SourceSignature    string          `json:"source_signature"`
	ContextSignature   string          `json:"context_signature,omitempty"`
	SelectionSignature string          `json:"selection_signature,omitempty"`
	AllowedEvidence    []Citation      `json:"allowed_evidence"`
	Dependencies       []Dependency    `json:"dependencies"`
	ResponseSchema     json.RawMessage `json:"response_schema"`
	MaxSubmissionBytes int             `json:"max_submission_bytes"`
}

// NewContract creates the code-owned result schema and immutable evidence window
// for one host task. No inference or persistent identifier assignment occurs.
func NewContract(kind, logicalKey, chapterID, sourceSig, contextSig string, evidence []Citation, deps []Dependency) (Contract, error) {
	if !contractKind(kind) {
		return Contract{}, fmt.Errorf("unsupported task kind %q", kind)
	}
	if strings.TrimSpace(logicalKey) == "" || strings.TrimSpace(sourceSig) == "" {
		return Contract{}, errors.New("task logical key and source signature are required")
	}
	seen := map[string]bool{}
	for _, ref := range evidence {
		if !validCitation(ref) || seen[ref.ParagraphID] {
			return Contract{}, errors.New("issued evidence must contain complete, unique paragraph revision references")
		}
		seen[ref.ParagraphID] = true
	}
	for _, dep := range deps {
		if strings.TrimSpace(dep.LogicalKey) == "" {
			return Contract{}, errors.New("task dependency requires a logical key")
		}
		if dep.TaskID == "" && dep.Signature == "" {
			// A ready task may name work still pending in this sequential run.
			// The service must bind all placeholders before issuing the task.
			if dep.PayloadHash != "" || len(dep.Payload) != 0 {
				return Contract{}, errors.New("unresolved task dependency cannot carry a payload or hash")
			}
			continue
		}
		if strings.TrimSpace(dep.TaskID) == "" || strings.TrimSpace(dep.Signature) == "" {
			return Contract{}, errors.New("bound task dependency requires both task ID and signature")
		}
		if len(dep.Payload) > MaxSubmissionBytes || (len(dep.Payload) != 0 && !json.Valid(dep.Payload)) {
			return Contract{}, errors.New("invalid or oversized dependency payload")
		}
		if len(dep.Payload) != 0 {
			if _, err := decodeUniqueJSON(dep.Payload); err != nil {
				return Contract{}, fmt.Errorf("invalid dependency payload: %w", err)
			}
		}
	}
	schema, err := json.Marshal(responseSchema(kind))
	if err != nil {
		return Contract{}, err
	}
	refs := append([]Citation{}, evidence...)
	dependencies := make([]Dependency, 0, len(deps))
	for _, dep := range deps {
		dep.Payload = append(json.RawMessage(nil), dep.Payload...)
		dependencies = append(dependencies, dep)
	}
	return Contract{Version: ContractVersion, InstructionVersion: InstructionVersion, Kind: kind, LogicalKey: logicalKey, ChapterID: chapterID, SourceSignature: sourceSig, ContextSignature: contextSig, AllowedEvidence: refs, Dependencies: dependencies, ResponseSchema: schema, MaxSubmissionBytes: MaxSubmissionBytes}, nil
}

// Instruction describes the host's task without choosing a model or contacting
// an inference service. The attached contract is the full machine-readable rule.
func Instruction(c Contract) string {
	return fmt.Sprintf("Perform %s for logical output %s. Follow contract %s and instruction %s. Use only the exact issued paragraph/source revision triples; preserve uncertainty and distinguish author declarations from manuscript evidence. Return one JSON object matching response_schema, at most %d bytes. Every concrete claim or row requires evidence; copy its citations into the top-level citations array. Supported scene-analysis must cover every issued paragraph in ordered, contiguous, nonoverlapping ranges from the first through the last paragraph; uncertain outcomes may leave gaps. Do not invent persistent IDs. Host executor provenance is optional; never infer a model name. Source signature: %s. Author-context signature: %s. Selected-analysis signature: %s.", c.Kind, c.LogicalKey, c.Version, c.InstructionVersion, c.MaxSubmissionBytes, c.SourceSignature, c.ContextSignature, c.SelectionSignature)
}

// DecodeContract rejects unsupported versions and altered result schemas rather
// than letting stored or host-supplied JSON redefine the validation rules.
func DecodeContract(raw string) (Contract, error) {
	if len(raw) > 32*1024*1024 {
		return Contract{}, errors.New("task contract exceeds byte limit")
	}
	value, err := decodeUniqueJSON([]byte(raw))
	if err != nil {
		return Contract{}, fmt.Errorf("decode task contract: %w", err)
	}
	if err := exactContractKeys(value); err != nil {
		return Contract{}, err
	}
	var c Contract
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return Contract{}, fmt.Errorf("decode task contract: %w", err)
	}
	if c.Version != ContractVersion || c.InstructionVersion != InstructionVersion || c.MaxSubmissionBytes < 1 || c.MaxSubmissionBytes > MaxSubmissionBytes {
		return Contract{}, errors.New("unsupported task contract, instruction, or submission limit")
	}
	canonical, err := NewContract(c.Kind, c.LogicalKey, c.ChapterID, c.SourceSignature, c.ContextSignature, c.AllowedEvidence, c.Dependencies)
	if err != nil {
		return Contract{}, err
	}
	var actual, expected any
	if err := json.Unmarshal(c.ResponseSchema, &actual); err != nil {
		return Contract{}, errors.New("invalid task response schema")
	}
	_ = json.Unmarshal(canonical.ResponseSchema, &expected)
	if !reflect.DeepEqual(actual, expected) {
		return Contract{}, errors.New("task response schema does not match the registered contract")
	}
	return c, nil
}

// encoding/json also matches struct fields case-insensitively. Check keys
// before decoding so differently cased aliases cannot overwrite canonical keys.
func exactContractKeys(value any) error {
	check := func(value any, keys string) error {
		object, ok := value.(map[string]any)
		if !ok {
			return errors.New("task contract record must be an object")
		}
		allowed := map[string]bool{}
		for _, key := range strings.Fields(keys) {
			allowed[key] = true
		}
		for key := range object {
			if !allowed[key] {
				return fmt.Errorf("unsupported task contract property %q", key)
			}
		}
		return nil
	}
	if err := check(value, "version instruction_version kind logical_key chapter_id source_signature context_signature selection_signature allowed_evidence dependencies response_schema max_submission_bytes"); err != nil {
		return err
	}
	object := value.(map[string]any)
	if refs, ok := object["allowed_evidence"].([]any); ok {
		for _, ref := range refs {
			if err := check(ref, "paragraph_id paragraph_revision_id source_revision_id"); err != nil {
				return err
			}
		}
	}
	if deps, ok := object["dependencies"].([]any); ok {
		for _, dep := range deps {
			if err := check(dep, "logical_key task_id signature payload_hash payload candidate_id selection_revision"); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateResult treats host output as untrusted. JSON schema checks handle
// shape and bounds; subsequent checks bind every claim to the issued revisions.
func ValidateResult(c Contract, data []byte) error {
	if c.Version != ContractVersion || c.InstructionVersion != InstructionVersion || !contractKind(c.Kind) || c.MaxSubmissionBytes < 1 || c.MaxSubmissionBytes > MaxSubmissionBytes {
		return errors.New("unsupported task contract")
	}
	if len(data) > c.MaxSubmissionBytes {
		return fmt.Errorf("task submission exceeds %d bytes", c.MaxSubmissionBytes)
	}
	value, err := decodeUniqueJSON(data)
	if err != nil {
		return fmt.Errorf("invalid task submission: %w", err)
	}
	if err := validateSchema(value, responseSchema(c.Kind), "result"); err != nil {
		return err
	}
	result := value.(map[string]any)
	allowed, order := map[Citation]bool{}, map[string]int{}
	for i, ref := range c.AllowedEvidence {
		if !validCitation(ref) {
			return errors.New("invalid issued evidence reference")
		}
		if _, duplicate := order[ref.ParagraphID]; duplicate {
			return errors.New("ambiguous issued evidence paragraph")
		}
		allowed[ref], order[ref.ParagraphID] = true, i
	}
	listed := map[Citation]bool{}
	for _, raw := range result["citations"].([]any) {
		ref := objectCitation(raw.(map[string]any))
		if !allowed[ref] {
			return errors.New("citation is outside the issued paragraph revision window")
		}
		if listed[ref] {
			return errors.New("duplicate top-level citation")
		}
		listed[ref] = true
	}
	validateEvidence := func(raw any) error {
		refs := raw.([]any)
		if len(refs) == 0 {
			return errors.New("concrete result rows require manuscript evidence")
		}
		seen := map[Citation]bool{}
		for _, rawRef := range refs {
			ref := objectCitation(rawRef.(map[string]any))
			if !allowed[ref] || !listed[ref] {
				return errors.New("row evidence must reference an issued revision and appear in top-level citations")
			}
			if seen[ref] {
				return errors.New("duplicate row evidence citation")
			}
			seen[ref] = true
		}
		return nil
	}
	payload := result["payload"].(map[string]any)
	collection := map[string]string{"scene-analysis": "scenes", "chapter-summary": "claims", "book-summary": "claims", "character-map": "characters", "role-analysis": "roles", "semantic-review": "findings"}[c.Kind]
	rows := payload[collection].([]any)
	supported := result["outcome"].(string) == "supported"
	previousEnd := -1
	for _, raw := range rows {
		row := raw.(map[string]any)
		if err := validateEvidence(row["evidence"]); err != nil {
			return err
		}
		if c.Kind == "scene-analysis" {
			start, startOK := order[row["start_paragraph_id"].(string)]
			end, endOK := order[row["end_paragraph_id"].(string)]
			if !startOK || !endOK || start > end || start <= previousEnd {
				return errors.New("scene boundaries must be issued paragraph IDs in ordered, nonoverlapping ranges")
			}
			if supported && start != previousEnd+1 {
				return errors.New("supported scene-analysis must cover every issued paragraph without gaps")
			}
			for _, rawRef := range row["evidence"].([]any) {
				index := order[objectCitation(rawRef.(map[string]any)).ParagraphID]
				if index < start || index > end {
					return errors.New("scene evidence lies outside its paragraph range")
				}
			}
			previousEnd = end
		}
	}
	if supported && c.Kind == "scene-analysis" && previousEnd != len(c.AllowedEvidence)-1 {
		return errors.New("supported scene-analysis must include the last issued paragraph")
	}
	if supported && len(listed) == 0 {
		return errors.New("supported results require manuscript citations")
	}
	if c.Kind == "chapter-summary" || c.Kind == "book-summary" {
		summary := strings.TrimSpace(payload["summary"].(string))
		if supported && summary == "" {
			return errors.New("supported summary requires nonempty summary text")
		}
		if summary != "" && len(listed) == 0 {
			return errors.New("summary text requires manuscript citations regardless of outcome")
		}
	} else if supported && len(rows) == 0 {
		return errors.New("supported results require a nonempty goal payload")
	}
	return nil
}

func validCitation(ref Citation) bool {
	return strings.TrimSpace(ref.ParagraphID) != "" && strings.TrimSpace(ref.ParagraphRevisionID) != "" && strings.TrimSpace(ref.SourceRevisionID) != ""
}

func objectCitation(value map[string]any) Citation {
	return Citation{ParagraphID: value["paragraph_id"].(string), ParagraphRevisionID: value["paragraph_revision_id"].(string), SourceRevisionID: value["source_revision_id"].(string)}
}

func contractKind(kind string) bool {
	switch kind {
	case "scene-analysis", "chapter-summary", "book-summary", "character-map", "role-analysis", "semantic-review":
		return true
	}
	return false
}

type schemaObject = map[string]any

func textSchema(nonempty bool) schemaObject {
	s := schemaObject{"type": "string", "maxLength": maxResultTextBytes}
	if nonempty {
		s["minLength"] = 1
	}
	return s
}

func objectSchema(properties schemaObject, required ...string) schemaObject {
	if required == nil {
		required = []string{}
	}
	return schemaObject{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func arraySchema(item schemaObject) schemaObject {
	return schemaObject{"type": "array", "items": item, "maxItems": maxResultItems}
}

func citationSchema() schemaObject {
	return objectSchema(schemaObject{"paragraph_id": textSchema(true), "paragraph_revision_id": textSchema(true), "source_revision_id": textSchema(true)}, "paragraph_id", "paragraph_revision_id", "source_revision_id")
}

func citationArraySchema() schemaObject {
	schema := arraySchema(citationSchema())
	schema["uniqueItems"] = true
	return schema
}

func responseSchema(kind string) schemaObject {
	evidence := citationArraySchema()
	evidence["minItems"] = 1
	var payload schemaObject
	switch kind {
	case "scene-analysis":
		row := objectSchema(schemaObject{"start_paragraph_id": textSchema(true), "end_paragraph_id": textSchema(true), "title": textSchema(true), "summary": textSchema(true), "evidence": evidence}, "start_paragraph_id", "end_paragraph_id", "title", "summary", "evidence")
		payload = objectSchema(schemaObject{"scenes": arraySchema(row)}, "scenes")
	case "chapter-summary", "book-summary":
		row := objectSchema(schemaObject{"statement": textSchema(true), "evidence": evidence}, "statement", "evidence")
		payload = objectSchema(schemaObject{"summary": textSchema(false), "claims": arraySchema(row)}, "summary", "claims")
	case "character-map":
		row := objectSchema(schemaObject{"name": textSchema(true), "aliases": arraySchema(textSchema(true)), "description": textSchema(true), "evidence": evidence}, "name", "aliases", "description", "evidence")
		payload = objectSchema(schemaObject{"characters": arraySchema(row)}, "characters")
	case "role-analysis":
		row := objectSchema(schemaObject{"name": textSchema(true), "role": textSchema(true), "explanation": textSchema(true), "evidence": evidence}, "name", "role", "explanation", "evidence")
		payload = objectSchema(schemaObject{"roles": arraySchema(row)}, "roles")
	case "semantic-review":
		row := objectSchema(schemaObject{"category": textSchema(true), "statement": textSchema(true), "evidence": evidence}, "category", "statement", "evidence")
		payload = objectSchema(schemaObject{"findings": arraySchema(row)}, "findings")
	}
	result := objectSchema(schemaObject{
		"version":   schemaObject{"type": "string", "const": ResultVersion},
		"kind":      schemaObject{"type": "string", "const": kind},
		"outcome":   schemaObject{"type": "string", "enum": []string{"supported", "unsupported", "ambiguous", "insufficient_evidence"}},
		"citations": citationArraySchema(),
		"payload":   payload,
		"executor":  objectSchema(schemaObject{"host": textSchema(true), "name": textSchema(true), "version": textSchema(true), "model": textSchema(true)}),
	}, "version", "kind", "outcome", "citations", "payload")
	result["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	collection := map[string]string{"scene-analysis": "scenes", "chapter-summary": "claims", "book-summary": "claims", "character-map": "characters", "role-analysis": "roles", "semantic-review": "findings"}[kind]
	meaningful := schemaObject{collection: schemaObject{"minItems": 1}}
	if kind == "chapter-summary" || kind == "book-summary" {
		meaningful = schemaObject{"summary": schemaObject{"minLength": 1}}
	}
	result["allOf"] = []any{schemaObject{
		"if":   schemaObject{"properties": schemaObject{"outcome": schemaObject{"const": "supported"}}, "required": []string{"outcome"}},
		"then": schemaObject{"properties": schemaObject{"citations": schemaObject{"minItems": 1}, "payload": schemaObject{"properties": meaningful}}},
	}}
	result["description"] = "Concrete claims require exact issued revision references also listed in top-level citations. Scene ranges follow issued evidence order, do not overlap, and contain their citations. Supported scene-analysis ranges cover every issued paragraph contiguously from the first through the last paragraph; uncertain outcomes may leave gaps. Runtime additionally rejects whitespace-only required text and enforces UTF-8 byte limits."
	return result
}

// validateSchema enforces exactly the JSON Schema keywords emitted above.
// Nonempty strings additionally reject whitespace-only prose and use byte
// limits, which are stricter than JSON Schema's Unicode character counts.
func validateSchema(value any, schema schemaObject, path string) error {
	if constant, ok := schema["const"]; ok && value != constant {
		return fmt.Errorf("%s must equal %v", path, constant)
	}
	if options, ok := schema["enum"].([]string); ok {
		found := false
		for _, option := range options {
			if value == option {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("%s has an unsupported value", path)
		}
	}
	switch schema["type"] {
	case "object":
		object, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be an object", path)
		}
		properties := schema["properties"].(schemaObject)
		for _, key := range schema["required"].([]string) {
			if _, exists := object[key]; !exists {
				return fmt.Errorf("%s.%s is required", path, key)
			}
		}
		for key, child := range object {
			rule, exists := properties[key]
			if !exists {
				return fmt.Errorf("%s contains unsupported property %q", path, key)
			}
			if err := validateSchema(child, rule.(schemaObject), path+"."+key); err != nil {
				return err
			}
		}
	case "array":
		array, ok := value.([]any)
		if !ok {
			return fmt.Errorf("%s must be an array", path)
		}
		if len(array) > schema["maxItems"].(int) {
			return fmt.Errorf("%s exceeds its item limit", path)
		}
		if min, ok := schema["minItems"].(int); ok && len(array) < min {
			return fmt.Errorf("%s requires evidence", path)
		}
		for i, child := range array {
			if err := validateSchema(child, schema["items"].(schemaObject), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case "string":
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", path)
		}
		if max, ok := schema["maxLength"].(int); ok && len(text) > max {
			return fmt.Errorf("%s exceeds its text byte limit", path)
		}
		if _, nonempty := schema["minLength"]; nonempty && strings.TrimSpace(text) == "" {
			return fmt.Errorf("%s must not be empty", path)
		}
	}
	return nil
}

// decodeUniqueJSON avoids encoding/json's last-key-wins behavior, including
// nested objects and escaped equivalent keys. Depth is bounded before parsing.
func decodeUniqueJSON(data []byte) (any, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("JSON must be valid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := readJSONValue(decoder, 0)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("JSON must contain exactly one value")
	}
	return value, nil
}

func readJSONValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, errors.New("JSON nesting exceeds its depth limit")
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, container := token.(json.Delim)
	if !container {
		return token, nil
	}
	switch delim {
	case '{':
		object := map[string]any{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("invalid object key")
			}
			if _, exists := object[key]; exists {
				return nil, fmt.Errorf("duplicate JSON key %q", key)
			}
			value, err := readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case '[':
		array := []any{}
		for decoder.More() {
			value, err := readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return array, nil
	default:
		return nil, errors.New("unexpected JSON delimiter")
	}
}
