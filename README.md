# story

Story is a local-first Go workspace for fiction manuscripts. In v0.2, it owns
durable manuscript identity, recovery, evidence, explicit host-agent tasks,
and immutable analysis candidates; your host agent owns reasoning and model access.
Story does not configure or contact model servers.

The normative contract is [docs/cli-spec.md](docs/cli-spec.md). Upgrade
guidance is in [docs/v0.2-migration.md](docs/v0.2-migration.md). The packaged
agent workflow is [integrations/agent/skills/story-analysis](integrations/agent/skills/story-analysis/SKILL.md).

## v0.2 quick start

```powershell
story init C:\story-projects\my-novel --title "My Novel"
story --project C:\story-projects\my-novel import md C:\drafts\my-novel.md
story --project C:\story-projects\my-novel doctor
story --project C:\story-projects\my-novel context "Who knows about the letter?" --json
```

Canonical prose lives in clean Markdown under `manuscript/`; root-level
`story.sqlite` is durable canonical state and must not be deleted or edited by
hand. `.story/index.sqlite` is a rebuildable projection. After editing
Markdown, inspect and apply identity reconciliation explicitly:

```powershell
story --project C:\story-projects\my-novel sync --dry-run
story --project C:\story-projects\my-novel sync
```

For host-agent work, have the agent retrieve evidence, reason in its own
conversation, then submit the bounded result:

```powershell
story --project C:\story-projects\my-novel compile --plan --goal scene-analysis --chapter ch-0001
story --project C:\story-projects\my-novel compile --goal scene-analysis --chapter ch-0001
story --project C:\story-projects\my-novel tasks next <run-id> --json
story --project C:\story-projects\my-novel tasks submit <task-id> --file result.json
story --project C:\story-projects\my-novel analysis list --json
story --project C:\story-projects\my-novel analysis compare <left-candidate> <right-candidate>
story --project C:\story-projects\my-novel analysis select <candidate-id>
```

Before migration or material edits, create an operational backup. Portable
export is documented interchange, not the sole rollback mechanism:

```powershell
story --project C:\story-projects\my-novel backup C:\story-backups\my-novel
story --project C:\story-projects\my-novel export C:\story-exports\my-novel
story export verify C:\story-exports\my-novel
story export restore C:\story-exports\my-novel --into C:\story-projects\restored-copy
```

Use the exact response schema and evidence window returned by `tasks next --json`.
Submissions publish immutable candidates; refreshes retain alternatives and explicit
selection does not transfer review acceptance. Author declarations use
`story author context`; they remain separate from manuscript evidence.
`story ask` is retired in v0.2; use `story context` with the host agent.
The embedded provider/Ollaya runtime has been removed. Historical settings and
prompt files remain provenance; project opening never probes or upgrades them.
Use `analysis list` and `tasks status <run-id>` for current analysis. The
compatible `compile status` command reports legacy model-artifact counts.

A local stdio MCP server supports all six analysis goals across chapter or
whole-manuscript scope. Plans bind the approved goal and scope to sequential,
resumable tasks with paged evidence; candidate, author-context, and review
records have separate bounded read tools. For Hermes installation, start with
the [setup guide](integrations/agent/SETUP.md); the
[Hermes walkthrough](integrations/agent/hermes.md) covers a disposable
acceptance exercise. The portable plugin package is at
[integrations/agent/hermes-plugin](integrations/agent/hermes-plugin/README.md).
Candidate selection, author-context updates, and review decisions remain
separate author actions. Live full-book use through an active Hermes session
has not yet been recorded as a host acceptance run.

---

## Historical v0.1 README appendix (non-normative)

The material below is retained for legacy projects only. Its provider,
Ollaya, `env.toml`, inline-marker, and embedded `ask` instructions do not apply
to v0.2 projects.

> **v0.2 transition preview.** The provider/Ollaya instructions below describe
> the historical v0.1 engine. New v0.2 projects are provider-free: Story does
> not contact a model server or read `env.toml`. Use your host agent with
> `story context`, `story compile --plan --goal <goal>`, `story compile --goal
> <goal>`, and `story tasks next|submit|status`. The packaged instructions are
> [integrations/agent/skills/story-analysis](integrations/agent/skills/story-analysis/SKILL.md).
> Root-level `story.sqlite` is durable canonical state; `.story/index.sqlite`
> remains a disposable projection. `story ask` is a migration tombstone—use
> retrieved evidence with your host agent instead.

A local-first Go CLI that compiles a fiction manuscript into a layered, source-addressable story model.

The authoritative specification is [docs/cli-spec.md](docs/cli-spec.md).

## Usage Cycle

The basic loop is: 
- initialize a project folder, 
- import a Markdown manuscript, 
- compile generated artifacts from the canonical manuscript,
- review and correct the compiled records, then
- search and ask questions against those artifacts.

After import, edit the canonical files inside the project `manuscript/` folder. When you change the manuscript, rebuild the index and regenerate the affected artifacts before relying on search or answers again. 

## Releases

Prebuilt release archives are published on the [GitHub Releases](https://github.com/nusapuksic/story/releases) page.

Download the archive for your platform and architecture:

* `story-v<version>-windows-amd64.zip`
* `story-v<version>-linux-amd64.zip`
* `story-v<version>-linux-arm64.zip`
* `story-v<version>-darwin-amd64.zip`
* `story-v<version>-darwin-arm64.zip`

Each archive includes the `story` binary, `env.toml`, `README.md`, and `LICENSE`. For beta testing, the simplest path is to unzip the archive, open a terminal in the extracted folder, edit `env.toml`, and run the executable from there:

* Windows PowerShell: `.\story.exe`
* macOS/Linux: `./story`

Installing the binary on your `PATH` is optional. If you do install it, you can drop the local prefix and type `story` from any folder.

Each release also includes `SHA256SUMS.txt` for verifying downloaded assets:

```
sha256sum -c SHA256SUMS.txt
```

On Windows PowerShell, use `Get-FileHash` and compare the output with the matching line in `SHA256SUMS.txt`:

```powershell
Get-FileHash .\story-v<version>-windows-amd64.zip -Algorithm SHA256
```

## Build

```
go build ./cmd/story
```

## Demo Flow

This flow assumes you just downloaded a release zip and have not installed `story` on your `PATH`.

1. Unzip the archive and open a terminal in the extracted folder.

   The extracted folder contains the executable, `env.toml`, `README.md`, and `LICENSE`. Run the executable from that folder:

   * Windows PowerShell: `.\story.exe`
   * macOS/Linux: `./story`

2. Start or choose an OpenAI-compatible model server.

   Ollama's default local endpoint works with the included fallback config:

   ```
   ollama serve
   ```

   LM Studio or another compatible server can also work; use its `/v1` base URL, for example `http://127.0.0.1:1234/v1`. If the server runs on another machine, use that machine's private LAN URL, for example `http://192.168.1.50:11434/v1`.

3. Find the exact model ID exposed by that server.

   ```
   curl http://127.0.0.1:11434/v1/models
   ```

   Use the value from a model object's `id` field, such as `llama3.1:8b`.

4. Edit `env.toml` in the extracted folder before you create a project.

   ```toml
   [llm]
   default_model = "llama3.1:8b"
   base_url = "http://127.0.0.1:11434/v1"
   api_key_env = ""
   request_timeout_seconds = 3000
   ```

   `default_model` should match the exact model ID from the previous step. If your server is not on the same machine, update `base_url`. If your endpoint requires an API key, put the environment variable name in `api_key_env`; do not put the key itself in this file.

   `env.toml` is copied into the new project's `story.toml` during `init`. Edit it before creating the project; changing it later only affects future projects unless you also edit that project's `story.toml`.

5. Keep your manuscript path handy.

   Use one Markdown file or a folder of chapter Markdown files. The examples below use `C:\Users\YourName\Documents\my-novel\draft.md` and `~/Documents/my-novel/draft.md`; replace that path with your own manuscript.

   Spaces in file or folder names are fine. When any path contains spaces, wrap the whole path in quotes:

   ```powershell
   "C:\Users\YourName\Documents\Obsidian Vault\My Novel Draft.md"
   ```

   ```bash
   "$HOME/Documents/Obsidian Vault/My Novel Draft.md"
   ```

After `env.toml` is configured, create a project and import the manuscript. Import itself does not upload your manuscript. It creates a local project copy and normalizes it into chapters and paragraphs. The `compile` command then builds scenes, scene cards, verification records, entities, character identities, and summaries that manage context for the LLM. With the default local setup, `compile` and `ask` talk to a model server on your machine; if you configure a remote provider, excerpted evidence is sent to that endpoint.

Each command below is shown for Windows PowerShell first, then macOS/Linux.

6. Initialize a Story project.

   Creates the project folder and writes its initial `story.toml`, using the LLM defaults from `env.toml`. Args/options: the first path is the new project folder; `--title` is the book title to store in project metadata.

   In the following example, `my-folder` can exist, but needs to be empty, or it will be created for you within `story-projects`.

   ```powershell
   .\story.exe init "C:\Users\YourName\story-projects\my-novel" --title "My Novel"
   ```

   ```bash
   ./story init ~/story-projects/my-novel --title "My Novel"
   ```

   The project folder is the memory, and the LLM is the brain. The folder contains the canonical manuscript, generated records, and a rebuildable SQLite index. You can move or copy the project folder to another machine, and `story` can rebuild the index and generated records from the canonical files.

7. Import your manuscript.

   Copies the Markdown source into the project and splits it into chapters and paragraphs. Args/options: `--project` is the project folder from step 6; the final path is your manuscript `.md` file or chapter folder. Quote either path if it contains spaces.

   ```powershell
   .\story.exe --project "C:\Users\YourName\story-projects\my-novel" import md "C:\Users\YourName\Documents\my-novel\draft.md"
   ```

   ```bash
   ./story --project ~/story-projects/my-novel import md ~/Documents/my-novel/draft.md
   ```

8. Check project status.

   Shows whether the manuscript is imported and whether the local index is ready. Args/options: `--project` is the same project folder you initialized.

   ```powershell
   .\story.exe --project "C:\Users\YourName\story-projects\my-novel" status
   ```

   ```bash
   ./story --project ~/story-projects/my-novel status
   ```

9. Inspect the first imported chapter.

   Prints chapter details so you can confirm the import split the manuscript correctly. Args/options: `ch-0001` is a chapter ID from the imported project; use a different chapter ID if `status` or import output shows one.

   ```powershell
   .\story.exe --project "C:\Users\YourName\story-projects\my-novel" inspect chapter ch-0001
   ```

   ```bash
   ./story --project ~/story-projects/my-novel inspect chapter ch-0001
   ```

10. Check the LLM connection.

   Contacts the configured model server and verifies that the project can see the configured model. Args/options: `--project` points at the project folder; LLM settings come from that project's `story.toml`.

   ```powershell
   .\story.exe --project "C:\Users\YourName\story-projects\my-novel" llm doctor
   ```

   ```bash
   ./story --project ~/story-projects/my-novel llm doctor
   ```

11. Compile the story model.

   Builds scenes, scene cards, verification records, entities, and summaries from the imported manuscript. Args/options: `--project` points at the project folder; LLM-backed layers expect `llm doctor` to pass first.

   ```powershell
   .\story.exe --project "C:\Users\YourName\story-projects\my-novel" compile
   ```

   ```bash
   ./story --project ~/story-projects/my-novel compile
   ```

   With no `--layer`, compile runs the layers in order: scenes, scene cards,
   verification (when enabled), entities, character identities, principals,
   then summaries. `--layer` runs only the named layer. For example, a
   `--layer scene-cards --chapter ch-0001 --force` run corrects those cards but
   does not rebuild entities, identities, or principals. After reviewing card
   corrections, run the dependent layers explicitly, or run `compile` with no
   `--layer` to process the full pipeline. The final “built” counts describe
   work performed in that run; zero can mean an existing layer was reused.

12. Review the compiled records.

   Open the terminal queue to inspect scene cards, summaries, and character
   identities beside their evidence. Save an edit to create a draft, then
   accept it explicitly. Use `review list` and `review show` in scripts or
   terminals that do not support the interactive view.

   ```powershell
   .\story.exe --project "C:\Users\YourName\story-projects\my-novel" review
   ```

   ```bash
   ./story --project ~/story-projects/my-novel review
   ```

13. Ask a question about the story.

   Ollaya first checks whether the question can be answered as a bounded decision, using one capped compiled book summary, or the matching chapter summary with `--chapter`, when available. This first call only selects the route and receives no paragraph evidence packet. If the question is bounded, a second Ollaya call receives compact evidence; otherwise the question goes to the discussion model with a prompt budget. The response gives the answer and any uncertainties without repeating the evidence or listing source IDs. Args/options: `--project` points at the project folder; the quoted text is your question.

   ```powershell
   .\story.exe --project "C:\Users\YourName\story-projects\my-novel" ask "What does the protagonist want in the opening chapters?"
   ```

   ```bash
   ./story --project ~/story-projects/my-novel ask "What does the protagonist want in the opening chapters?"
   ```

The import preserves your original files under `source/original/`, normalizes the working manuscript into the project folder, and builds a rebuildable local index for `status`, `inspect`, `search`, `compile`, and `ask`.

## Connect a Local or LAN LLM

`story compile` and `story ask` use the LLM settings in each project's `story.toml`. New projects are initialized with a local OpenAI-compatible provider, and `story init` copies defaults from an optional environment config before writing `story.toml`. Put your model ID and server location there once, then every new project starts with the same LLM setup.

Compilation also requires a separate Ollaya decision service. New projects include these defaults in `story.toml`:

```toml
[decision]
base_url = "http://127.0.0.1:11435"
api_key_env = ""
english_model = "laya:en"
multilingual_model = "laya:multilingual"
request_timeout_seconds = 60

[ask]
context_window_tokens = 4096
output_reserve_tokens = 768
```

Start `ollaya serve` and install the configured checkpoints before compiling. Story selects `laya:en` for English projects and `laya:multilingual` for other languages, checks availability before starting, and never downloads a model automatically. Existing projects need `[decision]` added manually for compilation; `ask` can still use its discussion route without Ollaya. The `[ask]` values bound the discussion prompt and reserve answer space; existing projects default to the shown values when the section is absent. Set `context_window_tokens` to your model server's configured context length. The text LLM still extracts scene cards and writes summaries; Laya supplies fast bounded decisions about scene boundaries, aliases and typos, character identities and roles, evidence support, and eligible ask questions.

The release archive and source checkout include an editable `env.toml` template at the root. `story` reads the config in this order:

* `STORY_ENV_CONFIG`, when set to the full path of a TOML file
* `env.toml` in the current working directory
* `env.toml` beside the `story` executable

Missing environment config files are ignored and the built-in fallback uses `http://127.0.0.1:11434/v1`.

1. Start a model server that exposes an OpenAI-compatible API.

   Ollama's default loopback endpoint matches the built-in fallback config.

   LM Studio or another OpenAI-compatible server can also work; use its `/v1` base URL, for example `http://127.0.0.1:1234/v1`.

   If the server runs on another machine, configure it to listen on your LAN and use that machine's private IP in the environment config, for example `http://192.168.1.50:11434/v1`. Make sure the server firewall allows the connection only from machines you trust.

2. List the model IDs exposed by that server.

   ```
   curl http://127.0.0.1:11434/v1/models
   ```

   For a LAN server, replace `127.0.0.1` with the server's private IP.
   Use the exact value from each model object's `id` field. That is the name `story` expects in `default_model`, `--model`, and `story.toml`.

   Example response:

   ```json
   {
     "data": [
       { "id": "llama3.1:8b" },
       { "id": "mistral-small3.1:24b" }
     ]
   }
   ```

   In that case, valid choices would be `llama3.1:8b` or `mistral-small3.1:24b`.

3. Edit the root `env.toml` template once:

   The file ships with the archive/source checkout and looks like this:

   ```toml
   # story environment config
   #
   # This file seeds new project story.toml files. Edit default_model to match
   # the exact model id returned by your OpenAI-compatible server's /v1/models.

   [llm]
   default_model = "llama3.1:8b"
   base_url = "http://127.0.0.1:11434/v1"
   api_key_env = ""
   request_timeout_seconds = 3000
   ```

   Use your LAN server URL for `base_url` when the model server is not on the same machine. New `story init` and `story import md` initializations copy these values into the generated project `story.toml`.

   If your endpoint requires an API key, store the environment variable name in `api_key_env`; do not put the key itself in `story.toml`.

   You can still override these defaults for a single project:

   ```powershell
   .\story.exe init "C:\Users\YourName\story-projects\my-novel" --title "My Novel" --model mistral-small3.1:24b --llm-base-url http://192.168.1.50:11434/v1
   ```

4. Verify the connection for the project:

   Windows PowerShell:

   ```powershell
   .\story.exe --project .\my-novel llm doctor
   ```

   macOS/Linux:

   ```
   ./story --project ./my-novel llm doctor
   ```

   This checks the text LLM connection used by `story ask` and generative compile stages. `story compile` separately checks the configured Ollaya server and selected installed checkpoint before work. Full compile uses `[compile].verification_mode` to choose scene cards for Laya verification; supported modes are `off`, `recovered`, `selective`, and `all`. If `verification_mode` is omitted, legacy `[compile].verification = true` maps to `all` and `false` maps to `off`.

## Usage

These examples use `./story` for a binary in the current folder. In Windows PowerShell, use `.\story.exe` instead. If you installed the binary on your `PATH`, use `story`.

```
./story init ./my-novel --title "My Novel"
./story --project ./my-novel import md ./chapters
./story --project ./my-novel import md ./manuscript.md
./story --project ./my-novel status
./story --project ./my-novel doctor
./story --project ./my-novel inspect chapter ch-0001
./story --project ./my-novel inspect paragraph p-<ULID>
./story --project ./my-novel inspect summary book
./story --project ./my-novel inspect summary ch-0001
./story --project ./my-novel inspect principals
./story --project ./my-novel inspect character-roles
./story --project ./my-novel inspect index theme memory
./story --project ./my-novel import report
./story --project ./my-novel index rebuild
./story --project ./my-novel compile
./story --project ./my-novel compile status
./story --project ./my-novel review
./story --project ./my-novel review list
./story --project ./my-novel compile --layer scenes
./story --project ./my-novel compile --layer scene-cards
./story --project ./my-novel compile --strict-extraction
./story --project ./my-novel compile --layer verification
./story --project ./my-novel compile --layer entities
./story --project ./my-novel compile --layer principals
./story --project ./my-novel compile principals --force
./story --project ./my-novel compile --layer summaries
./story --project ./my-novel search "farmhouse fire"
./story --project ./my-novel search "Mara" --chapter ch-0004 --limit 10
./story --project ./my-novel ask "What does Mara know when she enters the farmhouse?"
./story --project ./my-novel ask --mode continuity "What has the detective already discovered?"
./story --project ./my-novel ask --mode style "How is the fog used as a motif?"
```

Markdown import accepts either a folder of chapter files or one continuous `.md` manuscript. If `--project` points at a directory without `story.toml`, `story import md` initializes the default project layout and generated config before importing, using the same LLM environment defaults as `story init`. Folder import is deterministic: it uses an explicit `toc.toml`/`book.toml` manifest when present (or `--toc <path>`), and otherwise requires unique numeric filename prefixes (`01-road.md`, `2-house.md`). Continuous-file import splits on deterministic chapter headings, or imports the whole file as one chapter with `--single-chapter`. When ordering or chapter boundaries are ambiguous, the import fails without touching the canonical manuscript and writes an actionable report under `source/import-records/<run-id>/` for review.

For a continuous manuscript with a title page, dedication, notes, or other front matter before the first real chapter, front matter is ignored by default once the first chapter boundary is detected. Use a precise chapter selector such as `--chapter-heading-level 2` or `--chapter-regex <regex>` when needed; pass `--ignore-before-first-chapter=false` only if you want import to reject non-empty text before chapter one.

The SQLite index at `.story/index.sqlite` is a rebuildable projection of the canonical project files; deleting it never loses data (`story index rebuild` reconstructs it).

`story review` opens a terminal review queue after compilation. It prioritizes fallback scene cards and records needing review, then lets you read scene cards, summaries, and character identities beside their source evidence. You can save a correction as a draft, then explicitly accept or reject the reviewed version. Review makes no model calls. Decisions are kept in `reviews/decisions.jsonl` and restored by `story index rebuild`; generated originals remain available for comparison. If a later compile replaces a reviewed record, the earlier decision becomes stale and must be revisited. `story review list` and `story review show <target>` provide a noninteractive view.

The index also contains a rebuildable reverse index from scene-card themes, entities, participants, POVs, locations, and unresolved questions. Use `story inspect index <type> <term-or-prefix>` to inspect literal terms and their supporting scene-card refs.

`story compile` builds the story model from the canonical manuscript in layers: `scenes`, `scene-cards`, optional `verification` selected by `[compile].verification_mode`, `entities`, `character-identities`, `principals`, and `summaries`. New projects default to selective verification; legacy `[compile].verification = true` still maps to `all`, and explicit `--layer verification` verifies all otherwise eligible unverified cards. Chapter-only summary compilation does not require entity, identity, or principal layers; whole-book summaries retain those prerequisites. It also rebuilds the deterministic reverse index from current scene-card data without model calls, preserving decoded model-provided terms literally for v0.1.6. Normal terminal runs print live progress by layer, chapter, and long-running scene-card/summary/entity/principal/verification calls. Scene-card provider calls use the bounded `[compile].scene_card_workers` limit (default `4`; legacy omitted/zero values remain serial) and commit in deterministic order; decision calls to the same loaded checkpoint are serialized. Run logs record per-task timing, token totals, provider-call duration, and observed provider concurrency. Entity consolidation uses scene-card reverse-index refs as its evidence packet: it groups aliases and scene-scoped occurrences from terms already extracted into scene cards, and can flag likely typos without rereading chapter prose. Principal classification is a book-level compile stage over resolved character identities and their linked narrative evidence; it persists all role assessments in `model/character_roles.jsonl` and can be rerun with `story compile principals --force` without rebuilding scenes, scene cards, or entities. Book summaries are coverage-first editorial synopses that consume persisted principal classifications directly and require final-state coverage by book-level character ID. Scene-card extraction retries invalid model citations once, retries timed-out scene-card calls with a compact evidence packet, and may write a simple valid fallback card for semantic validation failures instead of stopping the whole compile. Incomplete or truncated JSON after retry is marked skipped rather than saved as a fallback card. Oversized full-chapter scenes get one scene-card attempt; successful cards are kept, but failed first attempts are marked skipped instead of retried or replaced with fallback cards. Use `--strict-extraction` or `[compile].scene_card_failure_policy = "strict"` for developer/debug runs. Recovered scene cards are listed in compile output, `story compile status`, and `.story/runs/<run-id>/summary.json`; fallback cards are marked as regeneration recommended and can be regenerated with `story compile --layer scene-cards --chapter <chapter-id> --force`. If scene detection leaves a long chapter as one full-chapter scene, compile progress and `story compile status` suggest adding an explicit scene break. For deterministic fallback splitting, prefer `[compile].scene_target_count = 3` or `4`; paragraph-count fallback balances scene lengths and avoids one-paragraph tails where the manuscript boundaries allow it. Explicit manuscript scene breaks retain precedence, but every compile checks the configured Ollaya decision service first (see `docs/cli-spec.md`).

In a full decision compile, scene-card responses must contain a single card with title, summary, and 1–4 claims citing paragraphs from the linked scene. The compile stops before verification and summaries if cards are missing or the entire book has no participant, POV, or entity signals. A chapter whose attempted cards all fall back or are skipped stops the run early. Inspect the run's `raw-responses/` and `prompts/` before retrying with `story compile --force`. If `[compile].scene_detection = "paragraph-count"` or `"explicit"`, scene boundaries use that deterministic mode and do not call Laya; use `"hybrid"` for Laya boundary judgments.

## Editing the Manuscript

To split a one-scene chapter, edit the canonical chapter file under the project `manuscript/` folder, not the backup under `source/original/` and not generated files under `model/` or `.story/`. The exact path is listed in `manuscript/toc.toml`; for chapter `ch-0007` it is usually `manuscript/chapters/ch-0007.md`. Insert a configured scene break marker, such as `***`, on its own line between paragraphs, with blank lines around it:

```markdown
A paragraph before the new scene break.

***

A paragraph after the new scene break.
```

After saving the chapter file, refresh the index and rebuild the affected generated records:

```bash
story index rebuild
story compile --layer scenes --chapter ch-0007 --force
story compile --layer scene-cards --chapter ch-0007 --force
```

If verification is enabled for your project, refresh verification for the affected chapter too:

```bash
story compile --layer verification --chapter ch-0007 --force
```

If you changed prose as well as scene breaks, also regenerate the chapter summary and consolidated entity occurrences for that chapter with `story compile --layer summaries --chapter ch-0007 --force` and `story compile --layer entities --chapter ch-0007 --force`.

`story search` runs full-text search over indexed paragraphs and scene cards. The FTS index is populated during indexing; run `story index rebuild` to refresh it.

## Prompts

Every project has editable prompt templates under `prompts/`:

* `scene-boundaries.md`
* `scene-extraction.md`
* `entity-resolution.md`
* `principal-characters.md`
* `record-verification.md`
* `chapter-summary.md`
* `book-summary.md`
* `answer-question.md`
* `condense-evidence.md`

Compiler tasks and `story ask` load these project prompts at runtime. If a prompt file is missing or blank, `story` falls back to its embedded default. When customizing a prompt, keep the `<!-- prompt_version: ... -->` marker so generated records and run tasks keep useful provenance.

## Generated Artifacts

Canonical generated records live in `model/` as JSONL files:

* `scenes.jsonl` stores scene boundaries and scene cards, including verification updates.
* `entities.jsonl` stores consolidated entities, aliases, scene evidence, and typo/review flags.
* `occurrences.jsonl` stores scene-scoped entity occurrence rows derived from scene-card reverse-index signals.
* `character_identities.jsonl` stores book-level identity groupings, aliases, variant flags, and complete snapshots derived from canonical character entities. This pass uses existing canonical entity, alias, surface, and scene-card evidence; a raw-manuscript spelling census remains a future enhancement.
* `character_roles.jsonl` stores narrative-role classifications for resolved character identities.
* `summaries.jsonl` stores chapter and book summaries.

Scene cards now include short claims with paragraph citations. Laya tests claim support and card consistency directly; a card is verified only when every material claim passes. Clear unsupported claims are rejected, while ambiguous or oversized evidence stays generated for review. Laya also classifies supplied alias and identity pairs, likely typos, and character prominence and narrative function. It preserves original spellings, leaves uncertain identities separate, and records probabilities plus scene evidence instead of a prose role rationale. When a template judgment is ambiguous, the text LLM can propose up to four validated custom questions for one additional Laya call. Model decisions never count as author acceptance.

After upgrading an already compiled project, add `[decision]` and run `story compile --force` once for the entire manuscript. Existing decision-free artifacts cannot be used by partial compiles until that rebuild succeeds. Changing the selected checkpoint also requires a full forced recompile. The rebuild preserves canonical manuscript text and paragraph IDs; `model/compile-manifest.json` records the compatible decision checkpoint.

Each compile run also writes `.story/runs/<run-id>/` with `run.json`, `summary.json`, task records, prompt transcripts, errors when present, and raw model responses. Task records include started/finished timestamps and durations; decision audits capture question and template versions, probabilities, answering checkpoint, routing, timing, truncation, and fallback results. `summary.json` rolls up text LLM and decision call counts, decision questions, call durations, observed provider concurrency, retry counts, and recovery counts. These run files are provenance and debugging artifacts; the rebuildable SQLite index is still derived from the canonical project files.

`story ask` first uses Ollaya to classify the question with one brief capped compiled book summary, or the matching chapter summary with `--chapter`, when available. Without a compiled summary, triage uses the question and book domain alone. This call only selects the answer route and receives no paragraph packet. Confident yes/no and fixed-choice questions receive a second, compact evidence decision; open-ended or uncertain questions use the discussion model. If Ollaya is unavailable, ask keeps the discussion route. Both routes draw intent-aware context from the index, generated summaries, character/entity records, principal-role records, scene cards, and, when needed, ask-run evidence digests. A total packet budget preserves room for the discussion answer, and length-truncated output is never accepted as complete. Summary-shaped questions prefer compiled book/chapter summaries; character-shaped questions add compact entity context plus `model/character_roles.jsonl` principal/major/supporting classifications. Ending-shaped fallback questions still use the tail of the scene-card timeline instead of the full scene-card set. Each ask run writes `.story/runs/<query-id>/` with `run.json`, latest `request.json`/`prompt.md`/`raw-response.txt` mirrors, per-call artifacts under `calls/`, response metadata, and `errors.jsonl` when present; completion or failure is also appended to `.story/logs/runs.jsonl`. Human output shows the answer and any uncertainties without source-ID lists; `--json` includes `model_run` plus `run_dir`. Available modes: `recall` (default), `continuity`, `interpretation`, `style`, `development`. When the index does not contain enough evidence to answer, the command exits with code 40.

## Development

```
gofmt -l .
go vet ./...
go test ./...
```
