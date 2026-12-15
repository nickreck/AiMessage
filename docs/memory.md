# Memory

Memory lets both agents remember what you decided and learned. It is a local graph in `~/.aimessage/memory/memory.db` that the agents read and write through an MCP server (`aimessage mcp`) and through hooks. Nothing leaves your machine.

## What it stores

Decisions (with rationale and the options chosen, considered and rejected), lessons, problems with their solutions, preferences, facts, ideas, open questions, and relations between named things (systems, teams, people, technologies). It also stores excerpts of files you ingest, such as meeting transcripts. Each record has a confidence, a scope (this project or global) and a status; a newer record can supersede an older one and history is kept.

## Turning it on

```bash
aimessage memory wire      # install hooks and the MCP server for Claude and Grok
aimessage memory unwire    # remove aimessage's hooks and MCP entries
```

`aimessage setup` runs `wire` unless you pass `--no-memory`. `wire` writes:

- Claude: hooks merged into `~/.claude/settings.json` and an `aimessage-memory` server in `~/.claude.json`.
- Grok: `~/.grok/hooks/aimessage.json` and `~/.grok/mcp.json`.

When the daemon starts with `memory_enabled` on, it runs wire itself unless everything already points at its binary. A preview build never does. `memory unwire` sets `memory_enabled` off so a deliberate removal stays removed, and `memory wire` sets it on.

Wire keeps your own hooks: it first removes only the AiMessage entries it wrote before (recognized by the `aimessage ... hook` command), then adds the current ones next to yours. `unwire` removes only AiMessage's hook entries from Claude's settings, deletes Grok's `aimessage.json`, and removes the `aimessage-memory` entry from `~/.claude.json` and `~/.grok/mcp.json`; your other hooks and MCP servers stay. The MCP files are merged the same way: only the `aimessage-memory` server is replaced, other servers and unknown keys are kept, and the file is written atomically. A settings or MCP file that is not valid JSON is left unchanged and the command stops with an error.

The hooks: session start and each prompt add context from memory; a stop can ask the agent once per 20 minutes to save anything durable; compaction and session end queue the transcript for capture. The daemon turns queued transcripts into records with a headless agent run, after redacting secrets. Hooks only enqueue, so they return immediately. If the daemon is not running they use the database directly, and they never fail the agent. Agent runs that AiMessage starts itself for drafting and capture never trigger hooks.

In Claude Code, a recall also prints a line to you (`memory: 6 items recalled (#140 #183 ...)`, or that nothing relevant was found), so you can see memory was checked before the agent started. The repo's `CLAUDE.md` additionally asks the agent to run `memory_search` itself for non-trivial work and name the entries it used. Each recall and each memory tool call is logged by the daemon (kind, session, repo, query, hit count and ids; never the memory text), and the Mac app's Analytics > Memory tab and `aimessage analytics explore memory` show how often memory was recalled, searched and saved.

Grok's prompt hook cannot inject context, so for a session started with a prompt, AiMessage passes Grok the memory pack as a rules file (`--rules`). Set `grok_no_builtin_memory` to start Grok with `--no-memory`. Set `memory_enabled` to false to stop giving new sessions context.

## The command line

```bash
aimessage memory status            # counts, mode, embedder, jobs, storage advisory (JSON)
aimessage memory search QUERY...
aimessage memory ingest PATH
aimessage memory sources           # ingested files with their ids
aimessage memory explore NAME      # an entity and what connects to it, two hops
aimessage memory review            # records flagged for review
aimessage memory tidy [--apply]
aimessage memory projects [--json]
```

`search` prints up to 8 hits as type, name and summary.

## MCP tools

`aimessage mcp` speaks MCP over stdio and exposes 18 tools. Every tool that takes `repo_path` defaults to the current directory. It also understands `project_key`, `cwd` and `project` as synonyms.

| Tool | Parameters (required in bold) |
| --- | --- |
| `memory_context` | `task`, `repo_path` |
| `memory_search` | **`query`**, `labels`, `all_projects`, `include_history`, `min_confidence`, `limit` (default 10, max 50), `repo_path` |
| `memory_explore` | **`entity`**, `predicate`, `direction` (`in`, `out`, `both`), `depth` (1 to 4), `include_history` |
| `memory_ingest` | **`path`**, `title`, `recursive`, `project_only`, `repo_path` |
| `memory_read_source` | **`source_id`**, `start_seq` |
| `memory_sources` | `limit` (default 20), `repo_path` |
| `memory_status` | none |
| `record_decision` | **`title`**, **`rationale`**, `selected`, `considered`, `rejected`, `component`, `confidence`, `source_ids`, `repo_path` |
| `record_lesson` | **`title`**, **`detail`**, `technologies`, `global_scope`, `confidence`, `source_ids`, `repo_path` |
| `record_problem_solution` | **`problem`**, **`solution`**, `outcome` (`worked`, `partial`, `abandoned`), `problem_detail`, `solution_detail`, `lesson`, `technologies`, `confidence`, `source_ids`, `repo_path` |
| `record_preference` | **`subject`**, **`stance`**, `technologies`, `project_only`, `source_ids`, `repo_path` |
| `record_idea` | **`title`**, `detail`, `technologies`, `source_ids`, `repo_path` |
| `record_fact` | **`statement`**, `topic`, `detail`, `about`, `project_only`, `confidence`, `source_ids`, `repo_path` |
| `record_relation` | **`subject`**, **`predicate`**, **`object`**, `subject_type`, `object_type`, `subject_kind`, `object_kind`, `detail`, `former`, `confidence`, `source_ids`, `repo_path` |
| `record_question` | **`question`**, `context`, `answer`, `about`, `source_ids`, `repo_path` |
| `record_batch` | **`items`** (up to 200, each with a `type`), `source_ids`, `repo_path` |
| `supersede` | **`old_id`**, **`new_id`**, `reason` |
| `flag_incorrect` | **`node_id`**, `note` |

Entity types are `system`, `team`, `person`, `technology`. Confidence is 0 to 1, default 0.9. Preferences, facts, questions and relations are global by default; decisions, lessons, problem-solutions and ideas belong to the project. Writes through MCP are queued as jobs and applied by a writer; the call answers `queued` with a job id. `memory_search` and `memory_context` remind the agent to save new knowledge with `record_batch`.

## How search ranks

`memory_search` combines two rankings: nearest vectors (cosine similarity, ignoring anything under 0.08) and full-text matches, merged by reciprocal rank fusion. Each result's score is that fused score multiplied by:

- its confidence;
- recency: halves every 180 days, never below 0.25;
- its scope: the current project 1.0, global memory 0.8, a related project 0.5, any other project 0.4 (other projects only when `all_projects` is set).

Related projects are ones that chose at least two of the same technologies, share a remote owner or organization, or reference at least three of the same systems. Superseded and flagged records are hidden unless `include_history` is set. The top hits are expanded one hop: their neighbors show with them, and up to three useful neighbors (a problem's solution, a decision's lesson) join the list at half score. Matching ingested excerpts and entities named in the query come back alongside.

## Projects and identity

A project is identified by its git remote, so every clone and worktree of one repository shares memory. `git@github.com:Org/Repo.git` becomes `github.com/org/repo`. A repo with no remote gets a key from a hash of its path (`local/...`); a folder that is not a git repo uses its lower-cased name. `aimessage memory projects` shows the file, what the current directory resolves to, and every known project with its record count.

`~/.aimessage/memory/projects.toml` (override the location with `AIMESSAGE_PROJECTS_FILE`) groups and hides projects:

```toml
exclude = ["github.com/me/private-notes", "~/Documents/clients"]

[[project]]
key = "payments"
name = "Payments"
repos = ["github.com/acme/billing-api", "github.com/acme/ledger"]
paths = ["~/work/payments"]
aliases = ["pay"]
```

`key` and `name` are optional. `repos` takes remotes in any git URL form or bare repo names, `paths` takes folder prefixes, `aliases` takes plain names that resolve to the project. `exclude` takes remotes, repo names or absolute folder prefixes. Only this small TOML subset is read, and the file is re-read when it changes.

An excluded project is not captured and not ingested from. A `.memoryignore` file in a repo does the same for files: blank lines and `#` comments are skipped, each other line is a pattern matched against file names and paths relative to the file, and a `.memoryignore` with no patterns (or with `*`) excludes the whole repo.

## Ingesting files

```bash
aimessage memory ingest ~/Downloads/standup.vtt
aimessage memory ingest ~/notes/architecture
```

Accepted: `.vtt` and `.srt` transcripts, and `.txt`, `.md` and `.markdown` documents, from a file or a folder (recursively). Limits: 200 files and 20 MB per run. Hidden files and folders, credential folders (`~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.kube`, `~/.docker`, gcloud and Azure config, Keychains, Cookies), memory's own folder and anything excluded by `.memoryignore` or `projects.toml` are refused. Transcripts keep speaker and time; text is cut into chunks of about 1,500 characters on turn boundaries. Re-ingesting an unchanged file does nothing; a changed file replaces its old version.

**Redaction.** Before text is stored or embedded, AiMessage replaces private keys, AWS keys, GitHub and Slack tokens, `sk-` style API keys, Google keys, JWTs, bearer tokens, passwords in URLs, `password=`, `token:` and similar assignments with `[REDACTED:...]`, and replaces email addresses and phone numbers too. Captured transcripts are redacted the same way.

The agent flow is: `memory_ingest`, then `memory_read_source` page by page, then `record_batch` with what it learned and `source_ids` pointing back at the file.

## Tidy

```bash
aimessage memory tidy            # report only
aimessage memory tidy --apply    # do it
```

Tidy merges entities that share a name or alias, rewrites vague "related to" relations whose wording has a standard predicate, drops self-loops and duplicate edges, supersedes near-duplicate records (keeping the newer), and queues records under 0.3 confidence for review. `--apply` first writes a backup next to the database (`memory.backup-<time>-pre-tidy.db`) and leaves the database unchanged if anything fails.

## Degraded (read-only) mode and the spool

If the database cannot be written (disk full, read-only folder, locked by another process, or created by a newer AiMessage), memory opens read-only. Searches and reads keep working, `memory_status` reports `mode: read-only` with the reason, and writes are saved to `spool.jsonl` next to the database. The service checks every 5 seconds; when writing works again it becomes read-write and replays the spool. If even the spool cannot be written, the write is reported as not saved.

## Embeddings

By default, memory uses the `nomic-embed-text-v1.5` model (8-bit quantized ONNX, cut to 512 dimensions) run by ONNX Runtime, so search matches meaning and not only words. Until the runtime and model are ready, and whenever they are unavailable, a hash embedder is used: it matches shared words, and full-text search carries exact terms. Vectors from different models are never compared; when the real model comes up, older vectors are re-embedded in the background and are matched by full-text search until then.

The `embedder` setting (`aimessage config set embedder hash`) picks the mode: `auto` and `onnx` bring ONNX up when the runtime and model are available and fall back to hash embeddings when they are not; `hash` never uses ONNX. The daemon applies it at start and the moment you change it, with no restart: switching to `hash` drops ONNX and switching back loads it again. Short-lived processes that open memory directly (hooks without a daemon) read only the environment variable.

**Runtime lookup order** for `libonnxruntime.dylib`: the file named by `AIMESSAGE_ONNXRUNTIME`; `Contents/Frameworks/` of the app bundle (next to the CLI); the folder of the CLI itself; `/opt/homebrew/lib`; `/opt/homebrew/opt/onnxruntime/lib`; `/usr/local/lib`; `/usr/local/opt/onnxruntime/lib`. The release app bundles the runtime.

**Model files** download on first use, by the daemon in the background and never blocking a search, to `~/.aimessage/memory/models/nomic-embed-text-v1.5-q8-512/` (about 137 MB), with the sha256 of each file checked. If the download fails the daemon retries every 10 minutes.

| Variable | Effect |
| --- | --- |
| `AIMESSAGE_EMBEDDER=hash` | Never use ONNX; always hash embeddings. Overrides the `embedder` setting |
| `AIMESSAGE_ONNXRUNTIME` | Path to `libonnxruntime.dylib` |
| `AIMESSAGE_ONNX_MODEL_DIR` | Use model files from this folder (`tokenizer.json`, `model_quantized.onnx`) instead of downloading |
| `AIMESSAGE_MODEL_BASE_URL` | Download from this base URL (same layout as the Hugging Face repository) |
| `AIMESSAGE_NO_MODEL_DOWNLOAD` | Set to anything to forbid downloading |

`aimessage memory status` shows the active embedder, its stage (`downloading`, `loading`, `active`, `failed`, `disabled`), the reason when it is not active, download progress and how many vectors still need re-embedding. Re-embedding is automatic; there is no command for it. See [Troubleshooting](troubleshooting.md) if it seems stuck.

## Related

[Sessions](sessions.md), [Settings](settings.md) for `memory_enabled` and `grok_no_builtin_memory`.
