# Structured output migration plan

## Decision

Adopt task-specific JSON Schemas for text-model calls through Story's existing OpenAI-compatible provider. Ollama documents schema-constrained output through both its native `format` field and the OpenAI-compatible `response_format` field. Story already uses the latter API (`/v1/chat/completions`), so a native Ollama adapter is unnecessary for this change. Keep the provider abstraction and support for other compatible servers.

Source: [Ollama structured outputs](https://docs.ollama.com/capabilities/structured-outputs) and [chat API](https://docs.ollama.com/api/chat). Ollama Cloud currently does not support structured outputs; local model/server support must be checked in practice.

## Current behavior compared with the docs

| Area | Story today | Migration implication |
| --- | --- | --- |
| API | A generic OpenAI-compatible provider calls `/chat/completions`; the default base URL is `http://127.0.0.1:11434/v1`. | Keep this route and use `response_format` for Ollama and other compatible servers. |
| JSON request | `GenerationRequest.JSONMode` sends `json_schema` with only `{"type":"object","additionalProperties":true}`. On a response-format HTTP 400 it retries with `json_object`. | This constrains syntax/top-level shape, but no task fields. Pass a named, versioned schema for each task; make fallback explicit and observable. |
| Prompt | Versioned prompts and task prompts describe desired JSON in prose or examples. | Keep concise task instructions. Include the actual schema in the prompt only where testing shows it helps; account for its token cost. |
| Validation | Compiler and query parsers decode JSON and check many task rules, including paragraph IDs, claims, coverage, and unknown entities. Some parsers accept legacy wrappers, code fences, or flexible types. | Retain application validation. A server-enforced schema cannot prove citations, source support, or other semantic rules. Tighten compatibility parsing only after measuring real outputs. |
| Audit | Compile saves prompts and raw model content; ask records request and response details. | Record schema name/version and requested versus effective response mode, including downgrade, so runs can be reproduced and compared. |
| Capability check | `Capabilities` probes generic JSON mode; success after fallback counts as JSON support. | Distinguish schema support from JSON-object support. A schema-enabled rollout needs a representative schema probe. |
| Separate decision service | Laya/Ollaya uses `/api/decide` for bounded judgments. | Out of scope: it has a different typed contract, not Ollama chat output. |

## Proposed implementation

1. **Add a schema contract to generation requests.** Extend `internal/provider/provider.go` with an optional named/versioned JSON Schema while retaining `JSONMode` for existing callers. Keep the schema in a small central catalog, with the raw model response shape as its source of truth. Do not serialize compiler-owned fields such as `scene_id`, run IDs, status, or generation metadata as model outputs.
2. **Send the requested schema.** Update `internal/provider/openai.go` to construct `response_format: {"type":"json_schema","json_schema":{"name":...,"schema":...}}` from the request. Preserve the existing generic JSON behavior for callers without a task schema. Reject unsupported or invalid schema requests before making a generation call. Distinguish errors that prove schema incompatibility from malformed requests or unrelated HTTP 400s.
3. **Make compatibility behavior deliberate.** For a compatible server that rejects schema mode, use an explicit policy: either fail clearly or downgrade to `json_object` for that request. Default to a documented compatibility mode only if it still passes Story's current parser and validator; expose the downgrade in audit and doctor output. Never treat a downgraded call as schema-constrained. Probe and cache capability per endpoint/model if this avoids a second network call on every generation.
4. **Start with stable, high-value shapes.** First add schemas for strict decision-compile scene cards (title, summary, 1–4 claims with statement/evidence, optional signal arrays) and ask answers (`answer`, `uncertainties`). Preserve a separate contract for nonstrict/legacy scene-card generation, which currently tolerates sparse output. Then add scene boundaries, chapter and book summaries, entity candidates, identity/role resolution, verification, evidence condensation, and custom decision questions. Use separate schemas where outputs differ; do not force one permissive shared schema. Keep optional arrays optional if accepted behavior relies on their omission. Make the schema precise about primitive types, required fields, array item types, and where practical `minItems`/`maxItems`; test which JSON Schema keywords target servers actually honor.
5. **Keep validation and recovery at the application boundary.** Reuse existing parsers and evidence checks after every model response. Preserve scene-card retry, timeout, deterministic fallback, skip marker, and strict-extraction behavior. Schema failures or unsupported features must not bypass those policies or enter accepted story state. Retain compatibility parsing for historical runs and unstructured/downgraded providers until removal is separately justified.
6. **Expose and document the result.** Update `story llm doctor`, README, and `docs/cli-spec.md` to distinguish JSON-object capability from task-schema capability and describe fallback. Version changed prompt/schema contracts and include the effective mode in compile and ask audit records. Only consider a native `/api/chat` adapter later if a tested Ollama model cannot use the compatible route and the native route demonstrably fixes that problem.

## Acceptance and testing

- HTTP provider tests assert exact schema transport and response parsing for schema support, unsupported schema, JSON-object downgrade, unrelated HTTP 400, and absent schema.
- Task tests cover missing/wrong-type fields, collection wrappers, empty claims, too many claims, invented/out-of-window paragraph IDs, malformed/truncated JSON, and valid minimal/optional outputs. Verify that a schema-shaped but semantically unsupported claim still receives the existing verification/review outcome rather than automatic acceptance.
- Scene-card integration tests preserve retry/fallback/skip and strict behavior, with no invalid record promoted. Ask and audit tests confirm schema identity and effective mode are recorded.
- Run a small local Ollama smoke test using the configured model plus one other compatible server if available. Compare schema success, retries, output length, latency, and validation failures against the current mode before enabling task schemas by default. Live-server results are an implementation gate, not assumed from the docs.

## Rollout and compatibility

Land the provider request/response plumbing first, then enable schemas by task. Keep existing projects' provider URLs and model IDs. Gate each task's default switch on its tests and local-server smoke result; allow a clear compatibility fallback for servers with JSON-object support only. A schema/prompt version change should invalidate generated outputs where Story's existing freshness rules require it. No manuscript, canonical ID, or SQLite schema migration is required by this plan.

## Spec compliance

The change touches `docs/cli-spec.md` §10.5 structured extraction and §11.1 LLM health checks. Deterministic code continues to own persistent IDs; LLM output remains an untrusted candidate; evidence IDs must exist within the input window; invalid output must not become accepted state. Import behavior and the rebuildable SQLite projection are unaffected. This plan makes the provider's enforcement stronger without replacing Story's semantic checks.

## Open decisions before implementation

- Which configured local Ollama models and other OpenAI-compatible servers must be supported and tested?
- Should unsupported schema mode fail for a task or automatically downgrade to `json_object`? Recommendation: observable downgrade in normal compatibility mode, with a strict option for operators who require schema enforcement.
- Are additional JSON Schema constraints (for example `additionalProperties: false`, string length, enums) reliably honored by the required servers? Keep application validation authoritative regardless.
