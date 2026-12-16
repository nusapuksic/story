# Story scene analysis in Hermes

This local exercise records the original one-chapter Hermes acceptance run. It uses the two-paragraph [Harbor Gate fixture](fixtures/harbor-gate.md) and the [Story analysis skill](skills/story-analysis/SKILL.md). The MCP task tools now also support all six analysis goals and whole-manuscript scope.

## Set up a disposable project

Run these commands from the Story checkout in PowerShell. Use a Hermes model route authorized for the fixture in the disposable profile when you run `hermes chat`.

```powershell
$ErrorActionPreference = 'Stop'
$sandbox = Join-Path ([IO.Path]::GetTempPath()) ('story-hermes-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $sandbox | Out-Null
$binary = Join-Path $sandbox 'story.exe'
$project = Join-Path $sandbox 'harbor-gate'
$fixture = (Resolve-Path 'integrations/agent/fixtures/harbor-gate.md').Path
$skill = (Resolve-Path 'integrations/agent/skills/story-analysis').Path
$hermesHome = Join-Path $sandbox 'hermes'
$skillsDir = Join-Path $hermesHome 'skills'
New-Item -ItemType Directory -Path $skillsDir -Force | Out-Null
Copy-Item -LiteralPath $skill -Destination $skillsDir -Recurse

go build -o $binary ./cmd/story
& $binary init $project --title 'The Harbor Gate'
& $binary --project $project import md $fixture --single-chapter

@{
    mcp_servers = @{
        story = @{
            command = $binary
            args = @('--project', $project, 'mcp', 'serve')
        }
    }
    telemetry = @{ shared_metrics = @{ enabled = $false; send = $false } }
} | ConvertTo-Json -Depth 6 | Set-Content -LiteralPath (Join-Path $hermesHome 'config.yaml') -Encoding utf8
```

Set `HERMES_HOME` to `$hermesHome` for the acceptance session. Preserve and restore its previous value when using an existing shell. Run `hermes mcp test story` to check discovery before starting a model session. `hermes chat --oneshot --toolsets mcp-story,skills --skills story-analysis --query-file <prompt-file>` runs one prompt and exits. Add `--format stream-json` to record tool calls and results. Use the same disposable Hermes profile and Story project for each invocation.

## Plan, restart, and submit

1. Ask Hermes to inspect the project, find the revision evidence for `blue key` in chapter `ch-0001`, and preview `scene-analysis` for that chapter using `goals` and `chapter_id`. The same plan tool accepts `all_goals: true`; omitting `chapter_id` selects the whole manuscript. Ask Hermes to report the token, selected goals, scope, task counts, and any prerequisite expansion. Stop this turn after preview.
2. In a new turn, explicitly authorize starting the exact planned goal and scope with its `preview_token`. Ask Hermes to request the next task and report the `run_id`, `task_id`, and task `signature`. End this invocation with the task still outstanding.
3. In a fresh invocation, give Hermes the `run_id` and tell it to resume the authorized scene analysis. Verify that `next` returns the same task and signature. Ask it to read the issued contract and evidence, following any `next_cursor` until `complete`, then submit a valid result and check the run status. Verify that the run completes and the response cites the revision evidence for Nela using the blue key to open the gate. The fixture has one continuous scene covering both paragraphs.

When testing error handling, try a deliberately invalid submission while the task is outstanding and check that Hermes surfaces Story's `invalid_submission` code. Use a fresh idempotency key for the corrected submission. Check the final result with `story --project <project> --json tasks status <run-id>` and `story --project <project> --json analysis list`.

Record the Hermes version, negotiated MCP version, task and contract IDs before and after restart, error code, final run status, and the paragraph revision citations. Discovery verifies the connection and tool catalog. The three model turns verify skill behavior, author-approved execution, and evidence handling.

## Observed result

Hermes Agent v0.23.6 negotiated MCP `2025-11-25` over stdio and discovered the original eight tools at the time of this acceptance run. The current server adds seven candidate, author-context, and review reads. For the configured server name `story`, Hermes registers tools as `mcp__story__story_*`.

The host previewed and started the approved chapter, exited with its task outstanding, and resumed with the same task ID and signature in a fresh process. Hermes surfaced `invalid_submission`, then submitted the corrected result and reported a completed run. The Story CLI confirmed one published candidate. The model identified the blue key and cited the exact paragraph, paragraph revision, and source revision for the gate opening.

## Full-manuscript workflow

For a full-book run, ask Hermes to call `story_compile_plan` with `all_goals: true` and no `chapter_id`. Review the reported goal list, chapter counts, task counts, and any required expansion before authorizing a start. In a later turn, authorize `story_compile_start` with the same options and exact token. Hermes then processes one task at a time through `story_tasks_next`, every page of `story_tasks_read`, and schema-validated `story_tasks_submit`; it resumes with the saved run ID and checks `story_tasks_status` until completion. Candidate selection and review decisions remain separate author actions.

The seven-chapter full-manuscript flow is covered by the in-memory MCP integration test. Live full-book use through an active Hermes session has not yet been recorded as a host acceptance run.
