package analysis

import (
	"encoding/json"
	"strings"
	"testing"
)

var contractRefs = []Citation{
	{ParagraphID: "p-one", ParagraphRevisionID: "r-one", SourceRevisionID: "source-one"},
	{ParagraphID: "p-two", ParagraphRevisionID: "r-two", SourceRevisionID: "source-one"},
	{ParagraphID: "p-three", ParagraphRevisionID: "r-three", SourceRevisionID: "source-one"},
}

func testContract(t *testing.T, kind string) Contract {
	t.Helper()
	c, err := NewContract(kind, kind+":ch-0001", "ch-0001", "source-signature", "context-signature", contractRefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func contractResult(kind string) map[string]any {
	refs := []Citation{contractRefs[0]}
	var payload any
	switch kind {
	case "scene-analysis":
		payload = map[string]any{"scenes": []any{map[string]any{"start_paragraph_id": "p-one", "end_paragraph_id": "p-three", "title": "The encounter", "summary": "Mara meets Ilya.", "evidence": refs}}}
	case "chapter-summary", "book-summary":
		payload = map[string]any{"summary": "Mara meets Ilya.", "claims": []any{map[string]any{"statement": "Mara arrives.", "evidence": refs}}}
	case "character-map":
		payload = map[string]any{"characters": []any{map[string]any{"name": "Mara", "aliases": []string{}, "description": "A visitor.", "evidence": refs}}}
	case "role-analysis":
		payload = map[string]any{"roles": []any{map[string]any{"name": "Mara", "role": "visitor", "explanation": "She arrives at the gate.", "evidence": refs}}}
	case "semantic-review":
		payload = map[string]any{"findings": []any{map[string]any{"category": "continuity", "statement": "The gate is described differently.", "evidence": refs}}}
	}
	return map[string]any{"version": ResultVersion, "kind": kind, "outcome": "supported", "citations": refs, "payload": payload}
}

func resultBytes(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestContractsValidateEveryGoalAndOptionalHostProvenance(t *testing.T) {
	for _, kind := range []string{"scene-analysis", "chapter-summary", "book-summary", "character-map", "role-analysis", "semantic-review"} {
		t.Run(kind, func(t *testing.T) {
			c := testContract(t, kind)
			result := contractResult(kind)
			if err := ValidateResult(c, resultBytes(t, result)); err != nil {
				t.Fatal(err)
			}
			result["executor"] = map[string]any{"host": "local-agent", "name": "author's host", "version": "1"}
			if err := ValidateResult(c, resultBytes(t, result)); err != nil {
				t.Fatalf("model-free provenance: %v", err)
			}
			result["executor"].(map[string]any)["model"] = "host-supplied-model"
			if err := ValidateResult(c, resultBytes(t, result)); err != nil {
				t.Fatalf("optional supplied model: %v", err)
			}
			if strings.Contains(Instruction(c), "host-supplied-model") {
				t.Fatal("instruction inferred model")
			}
			decoded, err := DecodeContract(string(resultBytes(t, c)))
			if err != nil || decoded.Kind != kind || decoded.LogicalKey != c.LogicalKey {
				t.Fatalf("decode=%+v err=%v", decoded, err)
			}
		})
	}
}

func TestContractAllowsEmptyUncertainPayloads(t *testing.T) {
	for kind, collection := range map[string]string{"scene-analysis": "scenes", "chapter-summary": "claims", "book-summary": "claims", "character-map": "characters", "role-analysis": "roles", "semantic-review": "findings"} {
		c := testContract(t, kind)
		payload := map[string]any{collection: []any{}}
		if collection == "claims" {
			payload["summary"] = ""
		}
		for _, outcome := range []string{"unsupported", "ambiguous", "insufficient_evidence"} {
			result := map[string]any{"version": ResultVersion, "kind": kind, "outcome": outcome, "citations": []Citation{}, "payload": payload}
			if err := ValidateResult(c, resultBytes(t, result)); err != nil {
				t.Errorf("%s %s: %v", kind, outcome, err)
			}
			result["outcome"] = "supported"
			result["citations"] = []Citation{contractRefs[0]}
			if err := ValidateResult(c, resultBytes(t, result)); err == nil {
				t.Errorf("%s accepted empty supported payload", kind)
			}
		}
	}
}

func TestResultRejectsUntrustedShapesAndBounds(t *testing.T) {
	c := testContract(t, "chapter-summary")
	cases := map[string]func(map[string]any){
		"missing-version":           func(r map[string]any) { delete(r, "version") },
		"wrong-version":             func(r map[string]any) { r["version"] = "v999" },
		"wrong-kind":                func(r map[string]any) { r["kind"] = "book-summary" },
		"unknown-result-property":   func(r map[string]any) { r["id"] = "invented" },
		"unknown-payload-property":  func(r map[string]any) { r["payload"].(map[string]any)["id"] = "invented" },
		"unknown-executor-property": func(r map[string]any) { r["executor"] = map[string]any{"api_key": "secret"} },
		"null-payload":              func(r map[string]any) { r["payload"] = nil },
		"array-payload":             func(r map[string]any) { r["payload"] = []any{} },
		"wrong-constant-type":       func(r map[string]any) { r["version"] = map[string]any{} },
		"wrong-outcome-type":        func(r map[string]any) { r["outcome"] = []any{} },
		"null-citations":            func(r map[string]any) { r["citations"] = nil },
		"empty-citations":           func(r map[string]any) { r["citations"] = []Citation{} },
		"duplicate-citations":       func(r map[string]any) { r["citations"] = []Citation{contractRefs[0], contractRefs[0]} },
		"uncited-summary": func(r map[string]any) {
			r["outcome"] = "ambiguous"
			r["citations"] = []Citation{}
			r["payload"].(map[string]any)["claims"] = []any{}
		},
		"long-text": func(r map[string]any) {
			r["payload"].(map[string]any)["summary"] = strings.Repeat("a", maxResultTextBytes+1)
		},
		"whitespace-summary": func(r map[string]any) { r["payload"].(map[string]any)["summary"] = " \t " },
		"byte-bounded-unicode": func(r map[string]any) {
			r["payload"].(map[string]any)["summary"] = strings.Repeat("猫", maxResultTextBytes/2)
		},
		"too-many-claims": func(r map[string]any) {
			rows := make([]any, maxResultItems+1)
			for i := range rows {
				rows[i] = map[string]any{"statement": "claim", "evidence": []Citation{contractRefs[0]}}
			}
			r["payload"].(map[string]any)["claims"] = rows
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			r := contractResult(c.Kind)
			change(r)
			if err := ValidateResult(c, resultBytes(t, r)); err == nil {
				t.Fatal("accepted invalid result")
			}
		})
	}
	if err := ValidateResult(c, []byte(strings.Repeat(" ", MaxSubmissionBytes+1))); err == nil {
		t.Fatal("accepted oversized result")
	}
	c.MaxSubmissionBytes = 10
	if err := ValidateResult(c, resultBytes(t, contractResult(c.Kind))); err == nil {
		t.Fatal("ignored configured lower bound")
	}
}

func TestResultRequiresExactIssuedRevisionAndCitedRowsForEveryOutcome(t *testing.T) {
	for _, outcome := range []string{"supported", "unsupported", "ambiguous", "insufficient_evidence"} {
		for _, change := range []string{"outside-paragraph", "wrong-revision", "wrong-source", "missing-source", "uncited-row", "unlisted-row"} {
			t.Run(outcome+"/"+change, func(t *testing.T) {
				c := testContract(t, "semantic-review")
				r := contractResult(c.Kind)
				r["outcome"] = outcome
				row := r["payload"].(map[string]any)["findings"].([]any)[0].(map[string]any)
				ref := contractRefs[0]
				switch change {
				case "outside-paragraph":
					ref.ParagraphID = "invented"
				case "wrong-revision":
					ref.ParagraphRevisionID = "historical-other"
				case "wrong-source":
					ref.SourceRevisionID = "other-source"
				case "missing-source":
					ref.SourceRevisionID = ""
				case "uncited-row":
					row["evidence"] = []Citation{}
				case "unlisted-row":
					ref = contractRefs[1]
				}
				if change != "uncited-row" {
					row["evidence"] = []Citation{ref}
				}
				if err := ValidateResult(c, resultBytes(t, r)); err == nil {
					t.Fatal("accepted uncited or out-of-window claim")
				}
			})
		}
	}
}

func TestResultRejectsDuplicateKeysInvalidUTF8AndNesting(t *testing.T) {
	c := testContract(t, "chapter-summary")
	valid := string(resultBytes(t, contractResult(c.Kind)))
	bad := []string{
		strings.Replace(valid, `"kind":"chapter-summary"`, `"kind":"bad","kind":"chapter-summary"`, 1),
		strings.Replace(valid, `"summary":"Mara meets Ilya."`, `"summary":"bad","\u0073ummary":"Mara meets Ilya."`, 1),
		valid + ` {}`,
		"null",
		strings.Repeat("[", 34) + "0" + strings.Repeat("]", 34),
		strings.Replace(valid, "Mara meets Ilya.", string([]byte{0xff}), 1),
	}
	for _, raw := range bad {
		if err := ValidateResult(c, []byte(raw)); err == nil {
			t.Fatalf("accepted bad JSON: %q", raw)
		}
	}
}

func TestSceneBoundariesAreIssuedOrderedAndContainEvidence(t *testing.T) {
	c := testContract(t, "scene-analysis")
	for _, change := range []string{"unknown-start", "reversed", "overlap", "outside-evidence"} {
		t.Run(change, func(t *testing.T) {
			r := contractResult(c.Kind)
			row := r["payload"].(map[string]any)["scenes"].([]any)[0].(map[string]any)
			switch change {
			case "unknown-start":
				row["start_paragraph_id"] = "invented"
			case "reversed":
				row["start_paragraph_id"] = "p-three"
				row["end_paragraph_id"] = "p-one"
			case "overlap":
				r["payload"].(map[string]any)["scenes"] = []any{row, row}
			case "outside-evidence":
				row["start_paragraph_id"] = "p-two"
			}
			if err := ValidateResult(c, resultBytes(t, r)); err == nil {
				t.Fatal("accepted invalid scene range")
			}
		})
	}
}

func TestSupportedScenesCoverIssuedScopeAndUncertainScenesMayHaveGaps(t *testing.T) {
	c := testContract(t, "scene-analysis")
	for name, ranges := range map[string][][2]int{
		"head":   {{1, 2}},
		"middle": {{0, 0}, {2, 2}},
		"tail":   {{0, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			rows := []any{}
			citations := []Citation{}
			for _, interval := range ranges {
				ref := contractRefs[interval[0]]
				citations = append(citations, ref)
				rows = append(rows, map[string]any{"start_paragraph_id": ref.ParagraphID, "end_paragraph_id": contractRefs[interval[1]].ParagraphID, "title": "A scene", "summary": "An observed event.", "evidence": []Citation{ref}})
			}
			r := map[string]any{"version": ResultVersion, "kind": c.Kind, "outcome": "supported", "citations": citations, "payload": map[string]any{"scenes": rows}}
			if err := ValidateResult(c, resultBytes(t, r)); err == nil {
				t.Fatal("supported scene result skipped issued scope")
			}
			r["outcome"] = "ambiguous"
			if err := ValidateResult(c, resultBytes(t, r)); err != nil {
				t.Fatalf("uncertain partial scope: %v", err)
			}
		})
	}
	complete := contractResult(c.Kind)
	complete["citations"] = []Citation{contractRefs[0], contractRefs[1]}
	complete["payload"] = map[string]any{"scenes": []any{
		map[string]any{"start_paragraph_id": "p-one", "end_paragraph_id": "p-one", "title": "Opening", "summary": "The opening.", "evidence": []Citation{contractRefs[0]}},
		map[string]any{"start_paragraph_id": "p-two", "end_paragraph_id": "p-three", "title": "Ending", "summary": "The ending.", "evidence": []Citation{contractRefs[1]}},
	}}
	if err := ValidateResult(c, resultBytes(t, complete)); err != nil {
		t.Fatalf("contiguous complete scenes: %v", err)
	}
}

func TestContractDecodeRejectsTamperingAndCopiesInputs(t *testing.T) {
	refs := append([]Citation(nil), contractRefs...)
	deps := []Dependency{{LogicalKey: "scene-analysis:ch-0001", TaskID: "task-1", Signature: "sig", PayloadHash: "hash", Payload: json.RawMessage(`{"value":"original"}`)}}
	c, err := NewContract("chapter-summary", "chapter-summary:ch-0001", "ch-0001", "source", "context", refs, deps)
	if err != nil {
		t.Fatal(err)
	}
	refs[0].ParagraphID = "mutated"
	deps[0].Payload[2] = 'X'
	if c.AllowedEvidence[0].ParagraphID != contractRefs[0].ParagraphID || !strings.Contains(string(c.Dependencies[0].Payload), "original") {
		t.Fatal("contract aliases mutable caller inputs")
	}
	c.MaxSubmissionBytes = 1024
	if _, err := DecodeContract(string(resultBytes(t, c))); err != nil {
		t.Fatalf("lower configured limit: %v", err)
	}
	for _, change := range []string{"version", "instruction", "schema", "limit", "duplicate", "case-alias"} {
		t.Run(change, func(t *testing.T) {
			changed := c
			switch change {
			case "version":
				changed.Version = "v9"
			case "instruction":
				changed.InstructionVersion = "v9"
			case "schema":
				changed.ResponseSchema = json.RawMessage(`{"type":"object"}`)
			case "limit":
				changed.MaxSubmissionBytes = MaxSubmissionBytes + 1
			}
			raw := string(resultBytes(t, changed))
			if change == "duplicate" {
				raw = strings.Replace(raw, `"kind":"chapter-summary"`, `"kind":"chapter-summary","kind":"chapter-summary"`, 1)
			}
			if change == "case-alias" {
				raw = strings.Replace(raw, `"kind":"chapter-summary"`, `"Kind":"bad","kind":"chapter-summary"`, 1)
			}
			if _, err := DecodeContract(raw); err == nil {
				t.Fatal("accepted altered contract")
			}
		})
	}
	for _, evidence := range [][]Citation{{{ParagraphID: "p-one"}}, {contractRefs[0], contractRefs[0]}} {
		if _, err := NewContract("scene-analysis", "key", "chapter", "source", "", evidence, nil); err == nil {
			t.Fatal("accepted invalid window")
		}
	}
	if _, err := NewContract("invented", "key", "chapter", "source", "", nil, nil); err == nil {
		t.Fatal("accepted unknown kind")
	}
}

func TestReadyContractAllowsOnlyCompleteOrUnresolvedDependencies(t *testing.T) {
	placeholder := Dependency{LogicalKey: "scene-analysis:ch-0001"}
	c, err := NewContract("chapter-summary", "chapter-summary:ch-0001", "ch-0001", "source", "", contractRefs, []Dependency{placeholder})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeContract(string(resultBytes(t, c))); err != nil {
		t.Fatalf("ready placeholder decode: %v", err)
	}
	for _, invalid := range []Dependency{
		{LogicalKey: placeholder.LogicalKey, TaskID: "task"},
		{LogicalKey: placeholder.LogicalKey, Signature: "signature"},
		{LogicalKey: placeholder.LogicalKey, PayloadHash: "unbound-hash"},
		{LogicalKey: placeholder.LogicalKey, Payload: json.RawMessage(`{}`)},
		{LogicalKey: placeholder.LogicalKey, TaskID: "task", Signature: "signature", Payload: json.RawMessage(`{"kind":"a","kind":"b"}`)},
	} {
		if _, err := NewContract(c.Kind, c.LogicalKey, c.ChapterID, c.SourceSignature, "", contractRefs, []Dependency{invalid}); err == nil {
			t.Fatalf("accepted incomplete or invalid dependency: %+v", invalid)
		}
	}
}
