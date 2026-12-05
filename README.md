# Saga: persistent memory for AI coding agents

[![CI](https://github.com/mopanc/saga/actions/workflows/ci.yml/badge.svg)](https://github.com/mopanc/saga/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/mopanc/saga?include_prereleases&sort=semver)](https://github.com/mopanc/saga/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/mopanc/saga.svg)](https://pkg.go.dev/github.com/mopanc/saga)
[![Go Report Card](https://goreportcard.com/badge/github.com/mopanc/saga)](https://goreportcard.com/report/github.com/mopanc/saga)
[![License: Apache-2.0](https://img.shields.io/github/license/mopanc/saga)](LICENSE)
[![CodeQL](https://github.com/mopanc/saga/actions/workflows/codeql.yml/badge.svg)](https://github.com/mopanc/saga/actions/workflows/codeql.yml)

> **Stop re-explaining your codebase to AI every session.** Saga is a topic-grained, layered memory layer for AI coding agents. It lets Claude Code, Cursor, Windsurf, Antigravity and any other [Model Context Protocol](https://modelcontextprotocol.io) (MCP) client remember what they learned across sessions (your codebase, your decisions, your preferences) so the next conversation starts where the last one ended.

Local-first. Single static binary. Markdown notes in git, indexed by SQLite. Cross-IDE, cross-machine.

## Why Saga

AI coding agents have no memory between sessions. Every conversation starts blank: you re-explain your stack, your conventions, the bug you fixed last week. For solo developers and small teams working on real codebases, this re-explanation costs hours every week.

Saga gives the agent a place to **write durable notes** after an investigation, and a fast retrieval path to **read them back** on the next session. The unit of memory is a curated *topic note* (~500 words, self-contained markdown), not a chunked sentence corpus, because investigation work needs coherent context, not scattered phrases.

Think of it as **git for cognition**: notes are versioned by markdown, related by typed operators (`@supersedes`, `@refines`, `@conflicts_with`), surfaced by ranking that respects what the AI has actually used. The retrieval layer doesn't just *search* relevant memories; it tracks which ones are still canonical, which evolved, and which are superseded.

### What happens in a session

```mermaid
sequenceDiagram
    autonumber
    actor U as You
    participant CC as Claude Code
    participant H as saga hooks
    participant DB as ~/.saga<br/>SQLite + markdown
    participant AI as Claude

    CC->>H: SessionStart (saga session)
    H->>DB: identity + rules in force here
    H-->>CC: <saga-identity> + <saga-rules>, once
    U->>CC: prompt
    CC->>H: UserPromptSubmit (saga hook --prompt-only)
    H->>DB: FTS5 + BM25 recall (project-first, relation-aware)
    DB-->>H: top topics, weak matches dropped
    H-->>CC: <saga-context> block, or nothing
    CC->>AI: prompt + injected memory
    AI-->>U: response
    AI->>CC: tool_use (e.g. topic_write)
    CC->>DB: persist new topic
    Note over DB: next session reads it back automatically
```

Identity and the rules you wrote arrive once per session, and again after `/clear` or compaction. Each prompt then carries only the notes that match it. Prompts with nothing to recall ("ok", "go on", background task notifications, subagent reports) cost zero tokens.

Every step is in code: the hooks live in `cmd/saga/cmd_hook.go`, recall and ranking in `internal/saga/service.go`, the MCP tool surface in `internal/mcp/`. The diagram above is the literal call path, not an abstract intention.

## Highlights

- **Topic-grained, not chunk-grained.** ~500-word self-contained notes beat sentence-level chunking for code-investigation workloads.
- **Typed relations between memories.** Six pure-metadata operators (`@supersedes`, `@refines`, `@deprecated`, `@derived_from`, `@conflicts_with`, `@relates_to`) let the corpus evolve over time without becoming a dumpster.
- **Layered scopes.** `personal | project | dept | org`: each layer has an independent owner, sync remote, and sensitivity. Personal travels with you; project travels with the repo.
- **Cross-IDE via MCP.** Six tools (`recall`, `topic_read`, `topic_list`, `topic_write`, `lembranca_log`, `saga_capabilities`) exposed over JSON-RPC 2.0 stdio to any MCP client.
- **Auto-injection on Claude Code, on a budget.** A `SessionStart` hook delivers identity and rules once per session; a `UserPromptSubmit` hook adds the notes that match each prompt, project notes first, and stays silent when nothing matches. A `PreToolUse` hook delivers the rules bound to the action about to run.
- **Multi-machine sync.** `saga sync` keeps your personal layer in step across Mac / Linux / Windows over your own private git remote.
- **Versioned, open spec.** [Saga Topic Spec v1.0](docs/spec/saga-topic-v1.md) is published Apache-2.0 and defines the on-disk contract independent of any engine, on the V8 / ECMAScript model.
- **Local-first, no telemetry.** SQLite index regenerable from markdown. No cloud, no auth, no vendor lock-in.
- **Single static binary.** No runtime, no dependencies. macOS / Linux / Windows × amd64 / arm64.
- **Hardened by default.** Secret-pattern detection at write time (AWS keys, SSH private keys, JWTs, etc.), similarity warnings on near-duplicates, `sensitivity: confidential` opt-out from sync. `gosec`, `govulncheck`, `gitleaks`, `golangci-lint`, CodeQL, all green in CI.

## How memory is organised

```
~/go/bin/saga                    BINARY    one install, used everywhere
~/.saga/personal/                DATA      your private notes (your own git remote)
<project>/.saga/                 DATA      project notes (commits with the project)
```

- **Personal layer** (`~/.saga/personal/`): identity, preferences, policies, personal topics. Auto-created on first invocation. Sync to *your own* private git repo. Visible from any directory.
- **Project layer** (`<project>/.saga/`): topics about this codebase. Created with `saga init`. Lives inside the project's git repo and travels with it. Active only when you `cd` into the project.
- **Automatic resolution.** Saga walks up from `cwd` looking for `.saga/meta.yml`, merges with personal. Switch projects, project layer changes; personal stays.

## Install

Pick whichever fits.

### Option A: `go install` (any OS, needs Go ≥ 1.26)

```bash
go install github.com/mopanc/saga/cmd/saga@latest
```

Make sure `$(go env GOPATH)/bin` is on `PATH` (usually `~/go/bin`).

### Option B: prebuilt binary (no Go required)

Every release ships static binaries for all six common platforms. Pick your asset from the [latest release](https://github.com/mopanc/saga/releases/latest):

| OS | Architecture | Asset |
|---|---|---|
| macOS | Intel | `saga_<version>_macos_amd64.tar.gz` |
| macOS | Apple Silicon (M1/M2/M3/M4) | `saga_<version>_macos_arm64.tar.gz` |
| Linux | amd64 (most x86_64 servers/desktops) | `saga_<version>_linux_amd64.tar.gz` |
| Linux | arm64 (Raspberry Pi 4/5, IMX8, AWS Graviton) | `saga_<version>_linux_arm64.tar.gz` |
| Windows | amd64 | `saga_<version>_windows_amd64.zip` |
| Windows | arm64 | `saga_<version>_windows_arm64.zip` |

`checksums.txt` (SHA-256) is published alongside for verification.

#### One-line install: macOS / Linux

```bash
TAG=$(curl -sL https://api.github.com/repos/mopanc/saga/releases/latest | grep -o '"tag_name":\s*"[^"]*"' | cut -d'"' -f4)
OS=$(uname -s | tr '[:upper:]' '[:lower:]' | sed 's/darwin/macos/')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -L "https://github.com/mopanc/saga/releases/download/${TAG}/saga_${TAG#v}_${OS}_${ARCH}.tar.gz" | tar -xz -C /tmp saga
sudo mv /tmp/saga /usr/local/bin/saga
saga version
```

#### One-line install: Windows (PowerShell)

```powershell
$tag = (Invoke-RestMethod https://api.github.com/repos/mopanc/saga/releases/latest).tag_name
$ver = $tag.TrimStart('v')
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$url = "https://github.com/mopanc/saga/releases/download/$tag/saga_${ver}_windows_$arch.zip"
Invoke-WebRequest $url -OutFile $env:TEMP\saga.zip
Expand-Archive -Force $env:TEMP\saga.zip -DestinationPath $HOME\bin
$env:Path = "$HOME\bin;$env:Path"     # add to PATH for the session
saga version
```

### Option C: Homebrew / Scoop

Coming with `v1.0.0` stable. Watch the repo for the announcement.

### Verify

```bash
saga doctor                       # diagnoses everything that is missing
```

`saga doctor` is your compass: run it on any machine and it tells you exactly what is wired, what is missing, and a copy-paste fix for each gap.

## Quick start

Prerequisite: `saga` on your `PATH` (see [Install](#install)).

### 1. Wire into Claude Code

```bash
saga setup-claude --apply         # registers the MCP server and merges the hooks
```

Saga has two integration points and they live in different files:

- **MCP server** in `~/.claude.json` (managed by `claude mcp add`). Without this, the `mcp__saga__*` tools never appear in any session.
- **Hooks** in `~/.claude/settings.json`:

  | Event | Command | Delivers |
  |---|---|---|
  | `SessionStart` | `saga session` | `<saga-meta>`, `<saga-identity>`, `<saga-rules>`, once per session |
  | `UserPromptSubmit` | `saga hook --prompt-only` | `<saga-context>`: the notes recalled for this prompt |
  | `PreToolUse` | `saga guard` | the rules bound to the action about to run |

`--apply` runs `claude mcp add saga -s user -- $(which saga) mcp` and merges the three hooks into `settings.json`, leaving every other hook and key as it was. It writes `settings.json.bak` first and refuses to touch a file that is not valid JSON. Without `--apply`, it prints the snippet for you to merge by hand.

**Upgrading from rc.6 or earlier?** Run `saga setup-claude --apply` once. It adds `SessionStart` and moves your existing prompt hook to `--prompt-only`. Until then `saga hook` keeps its old behaviour, and `saga doctor` reports the old wiring.

**Restart Claude Code completely (`Cmd+Q` and reopen)**. MCP servers and settings are read at startup.

### 2. Initialise a project layer (optional)

For each project where you want shared, team-visible notes:

```bash
cd ~/code/acme-platform
saga init                         # creates .saga/meta.yml + .saga/topics/
git add .saga/ && git commit -m "init saga layer"
git push                          # ships with the project
```

`saga init` derives the scope name from `git rev-parse --show-toplevel`. The personal layer is auto-created on first invocation; no manual init needed.

### 3. Validate

```bash
saga doctor                       # everything should be ✓
```

From here, any MCP-configured AI gets the tools listed below. On Claude Code:

- **At session start:** `<saga-meta>` (always, even when the index is empty: tells the agent Saga is wired in, lists the tools, and explains when to call `topic_write`), `<saga-identity>` (profile and preference notes) and `<saga-rules>` (an index of the `policy` notes in force for this directory).
- **On each prompt:** `<saga-context>`, when notes match the prompt. Nothing otherwise.

## Browse your memory

```bash
saga serve                        # opens http://127.0.0.1:7531
```

Pick a project and read its story on a timeline: decisions, incidents, status notes, rules and knowledge, month by month. Open a note to read it, step through time with the arrow keys, and follow the notes it relates to. `/` searches every layer.

It is read-only and local: it listens on 127.0.0.1 only, answers only to that host name, and browsing does not count as the agent using a note.

## Multi-machine sync

Saga is built to follow you between PCs. The personal layer is a directory you control: make it a git repo backed by your own private remote, and `saga sync` does the rest.

### One-time setup (first machine)

```bash
cd ~/.saga/personal
git init && git add -A && git commit -m "init"
git branch -M main
git remote add origin git@github.com:<your-user>/saga-personal.git    # private repo
git push -u origin main
```

### Each new machine

```bash
git clone git@github.com:<your-user>/saga-personal.git ~/.saga/personal
saga reindex
```

### Day-to-day

```bash
saga sync             # pull --rebase + push (auto-commits pending changes)
saga sync --status    # report state without changing anything
saga sync --pull      # pull only (useful at session start)
saga sync --push      # push only (useful after a burst of topic_writes)
```

On conflict, `saga sync` stops with clear instructions: resolve manually, `git rebase --continue`, then re-run `saga sync --push`.

`saga doctor` reports the sync state (remote, branch, ahead/behind, uncommitted files).

## CLI

| Command | What it does |
|---|---|
| `saga init` | Create `.saga/meta.yml` and `.saga/topics/` for a project layer in `cwd` |
| `saga reindex` | Rebuild the SQLite index from markdown across active layers (`--all`: every project layer the index knows about) |
| `saga sync` | Pull/push the personal layer between machines (`--pull`, `--push`, `--status`, `--no-auto-commit`) |
| `saga lembrancas` | List recent recall events (filters: `--since`, `--kind`, `--topic`) |
| `saga conflicts` | List unresolved `@conflicts_with` topic pairs in active layers |
| `saga show` | Display a topic plus its incoming and outgoing relations |
| `saga capabilities` | Print engine capability declaration (spec version, conformance level, types, operators) |
| `saga lint` | Validate topics against [Saga Topic Spec v1.0](docs/spec/saga-topic-v1.md): required fields, trait enums, slug ↔ title coherence, relation target resolution, supersedes / derived_from cycles, duplicate ids (`--scope`, `--fix`, `--format json`) |
| `saga doctor` | Diagnose installation, configuration, content, and sync state |
| `saga mcp` | Run as MCP stdio server (invoked by AI clients, not directly) |
| `saga rules` | List the `policy` notes in force for `cwd` (`--budget N` shows exactly what the session hook sends) |
| `saga gc` | Report, and with a flag reclaim, lembrança history of topics no longer in the index |
| `saga serve` | Browse your memory in a local web page: a project's timeline, notes and the notes related to them, search (127.0.0.1 only, read-only) |
| `saga curate` | Read-only review of the store: stale status notes, oversized and duplicate notes, rules that could get `triggers`, notes that repeat CLAUDE.md, unused notes, note files the index skipped, notes other notes point at (`--format json`, `--claude-md`) |
| `saga vault` | Assemble every layer into one directory for Obsidian |
| `saga session` | `SessionStart` hook for Claude Code: identity and rules, once per session |
| `saga hook` | `UserPromptSubmit` hook for Claude Code. Use `--prompt-only` together with `saga session` |
| `saga guard` | `PreToolUse` hook for Claude Code: rules bound to the pending action |
| `saga setup-claude` | Wire saga into Claude Code (`--apply` registers the MCP server and merges the hooks) |
| `saga version` | Print version |
| `saga help` | Help text |

## MCP tools (every compatible AI client)

| Tool | Purpose |
|---|---|
| `recall` | Retrieve topic notes (FTS5 + BM25 + recency + relation-aware ranking) across active scopes |
| `topic_read` | Read a single topic note in full by name (slug or title) |
| `topic_list` | List topic notes visible in the current scope |
| `topic_write` | Create or update a topic note (default scope=personal; modes: `create` / `append` / `replace`). Blocks credential-shaped content by default; warns on near-duplicate titles |
| `lembranca_log` | Inspect the recall history (filters: `since`, `kind`, `topic`, `limit`) |
| `saga_capabilities` | Engine capability declaration for capability-negotiation (spec §10) |

## Performance & limits

Saga is designed so token cost stays **bounded** as your memory grows. The size of the corpus does not change how much context is injected; only retrieval ranking does.

### Injection budgets, hard caps in code

| Block | When | Cap | Source of truth |
|---|---|---|---|
| `<saga-meta>` | session start | ~130 tokens | `cmd/saga/cmd_hook.go::emitMetaBlock` |
| `<saga-rules>` | session start | **1600 tokens**, first claim on the block (`SAGA_RULE_CATALOG_MAX_TOKENS`) | `internal/saga/rules.go::DefaultRuleCatalogMaxTokens` |
| `<saga-identity>` | session start | **1000 tokens**, or what the rules leave (`SAGA_BASELINE_MAX_TOKENS`) | `internal/saga/baseline.go::DefaultBaselineMaxTokens` |
| Session block total | once per session, and after `/clear` or compaction | **8 KB** | `cmd/saga/cmd_hook.go::maxHookOutputBytes` |
| `<saga-context>` | each prompt with a match | top 3 topics × 1500 chars, **8 KB** ceiling | `cmd/saga/cmd_hook.go::hookTopK / promptOnlyTopicBodyChars` |

When a budget cannot hold everything, whole entries are dropped and the block says how many, with the command or tool that lists the rest. Nothing is cut mid-sentence, and the output is always valid UTF-8.

Topics longer than the per-snippet cap are truncated with a `[truncated — call mcp__saga__topic_read for full body]` marker; the AI fetches the rest only when worth it.

### How recall ranks

- **BM25 over title, synonyms and body**, with Portuguese and English stopwords and conversational filler removed from the query. Joined by OR, words like "chat" or "let's" would otherwise match most of the store.
- **Notes from the project you are in win close calls** (+1.5 on a BM25 scale of roughly 3 to 13), over personal notes and over other projects' notes that share a word.
- **Recency counts only what the agent chose to read** (`recall`, `topic_read`). Notes the hooks inject are never boosted for having been injected.
- **Relations apply:** `@supersedes` hides the old note, `@refines` lifts the refinement, `@conflicts_with` is flagged on both sides.
- **The prompt hook recalls topics, not identity or rules.** Profile, preference and policy notes arrive through `saga session` and `saga guard`, so the per-prompt budget goes to everything else. The MCP `recall` tool still returns every type.
- **The project you are in always gets a seat.** When a note from the cwd's project matches the prompt but none ranks in the top 3, the last slot goes to the best project match.
- **A recalled note must share at least two distinctive words with the prompt.** Words found in more than 15% of notes, and generic request verbs ("fix", "check", "corrigir"), do not count. A long prompt with at most one distinctive word gets no recall: it is conversation, not a lookup.
- **The hook drops weak matches** scoring under half the best one, and skips recall for prompts under three words, background task notifications, relayed subagent reports, and pasted blocks.

### Per-write cap: `topic_write` body

| Limit | Value | Source |
|---|---|---|
| Per-topic body | **8000 chars (~2000 tokens, ~3000 words)** | `internal/saga/service.go::MaxTopicBodyChars` |

Writes above the cap are rejected with an actionable error (split into narrower topics, or `mode=append` for evolving knowledge with dated sections). This keeps `topic_read` results bounded too: no surprise 13 KB tool result.

### What grows with the corpus

| Metric | Growth | Practical bound |
|---|---|---|
| Tokens injected | **bounded: ≤ 8 KB per session start, ≤ 8 KB per matching prompt, 0 otherwise** | n/a, by design |
| Reindex time (full) | ~30 ms / topic | 10k topics ≈ 5 min, run on demand |
| Recall latency (FTS5 + BM25) | sub-linear | well under 200 ms for 100k topics in measurements |
| Index DB size | ~30 % overhead over markdown | 10k notes × 2 KB ≈ 26 MB total |
| `git pull/push` of personal layer | linear in history | use `--depth=1` clone for very large layers |

### What can degrade, and the recovery path

1. **Hook timeout.** Claude Code allows ~30 s per hook. Recall on extreme corpora can flirt with this limit. Mitigation in roadmap: `sqlite-vec` extension + Ollama embeddings (Phase 1.5).
2. **Reindex failure.** The index is fully regenerable from markdown. `rm $SAGA_HOME/index.db && saga reindex` recovers 100 % of state.
3. **Sync conflict.** Surfaced by `saga sync` with the conflicting file paths and exit-non-zero. Resolve with `git rebase --continue` and `saga sync --push`.
4. **Wide recall query.** Top-K is bounded; ranking still applies. Worst case is irrelevant snippets, never an injection blow-up.

### Token budget visibility (planned)

`saga doctor` will surface a 7-day token-budget summary (avg/p99 injected, hook truncation count, `topic_read` average size). Backed by the existing `lembrança` log; landing in a future release.

## Security model

Saga is local-first and runs as your user. The short version of who it protects against, and who it does not:

- **Protects.** Recall accidentally leaking across project layers · plaintext credentials drifting into topic bodies (`topic_write` runs a secret-pattern scanner) · sync of topics flagged `sensitivity: confidential` (never staged, never pushed) · common Go supply-chain issues (CI runs `gosec`, `govulncheck`, `gitleaks`, `golangci-lint`, CodeQL on every PR; releases are Cosign-keyless signed and ship a CycloneDX SBOM).
- **Does not protect.** A compromised local user account · a compromised AI agent (whatever writes via `topic_write` is the authoriser) · disk theft without OS-level encryption (Saga does not encrypt at rest in v1; that is on the v2 roadmap as opt-in) · compromise of the sync remote · prompt injection embedded in topic content · PII redaction beyond the credential scanner.

Use **OS-level full-disk encryption** (FileVault / BitLocker / LUKS), keep your sync remote **private**, and mark anything truly sensitive `sensitivity: confidential` so it never leaves the machine.

Full threat model, trust boundaries, and `sensitivity: confidential` semantics: [SECURITY.md](SECURITY.md).

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `SAGA_HOME` | `~/.saga` | Personal layer + index.db location |
| `SAGA_DB_PATH` | `$SAGA_HOME/index.db` | Override the index path |
| `SAGA_BASELINE_MAX_TOKENS` | `1000` | Token budget for `<saga-identity>` at session start (reduced to fit when rules need the room) |
| `SAGA_RULE_CATALOG_MAX_TOKENS` | `1600` | Token budget for `<saga-rules>` at session start |

## Tested clients

| Client | MCP | Auto-injection hook |
|---|---|---|
| [Claude Code](https://claude.com/claude-code) | ✓ | ✓ (`SessionStart`, `UserPromptSubmit`, `PreToolUse`) |
| [Cursor](https://cursor.com) | ✓ | No (manual `recall` / `topic_read` calls) |
| [Windsurf](https://windsurf.com) | ✓ | No |
| [Antigravity](https://antigravity.google.com) | ✓ | No |

Every MCP-conformant client should work; auto-injection is Claude Code-only because no other client exposes comparable hooks.

## Troubleshooting

**`saga: command not found` in one terminal but works in another.**
Often an IDE (Cursor / VS Code / Antigravity) opens a login shell that reads `.zprofile` but not `.zshrc`. Add the `PATH` export to both files.

**Hook does not fire after editing `settings.json`.**
Claude Code does not reload settings at runtime. `Cmd+Q` and reopen.

**`saga doctor` reports "saga MCP server not registered".**
Claude Code reads MCP servers from `~/.claude.json` (not `~/.claude/settings.json`). Run `saga setup-claude --apply`, or manually `claude mcp add saga -s user -- $(which saga) mcp`. If the `claude` CLI is missing, install / repair Claude Code first.

**`saga doctor` reports "UserPromptSubmit hook not wired".**
The hooks are missing from `~/.claude/settings.json`. Run `saga setup-claude --apply`, or run `saga setup-claude` and merge the printed `hooks` block without removing any existing entries.

**`saga doctor` reports "legacy wiring" or "identity and rules sent twice".**
The install predates `saga session`. Run `saga setup-claude --apply`: it adds the `SessionStart` hook and moves the prompt hook to `--prompt-only`. Restart Claude Code afterwards.

**A session block says "N further rule(s) did not fit".**
`saga rules` lists them all. Give rules that govern a specific action a `triggers` list: `saga guard` then delivers them at the moment of the action, and they leave the session catalogue. Or raise `SAGA_RULE_CATALOG_MAX_TOKENS`; identity gives way to fit.

**`saga reindex` reports `failed=N`.**
Invalid YAML frontmatter in some `.md` files. Run `saga reindex` to see exact paths; open and validate the YAML.

## Architecture

| Layer | Choice |
|---|---|
| Language | Go 1.26+ |
| MCP transport | JSON-RPC 2.0 stdio (in-tree, ~200 LOC, no third-party MCP SDK) |
| Index | SQLite via [`modernc.org/sqlite`](https://modernc.org/sqlite) (pure Go, no CGO, cross-compiles trivially) |
| Search | FTS5 + BM25 + custom recency boost; `sanitizeFTSQuery` against keyword injection |
| Vector (Phase 1.5) | `sqlite-vec` (lazy-loaded; `embedding BLOB` column reserved from day one) |
| Embeddings (Phase 1.5) | Ollama local, `nomic-embed-text` |

```
saga/
├── cmd/saga/                  single binary, subcommands in cmd_*.go
├── internal/
│   ├── saga/                  core: parser, indexer, layers, service, baseline, lembrança, sync
│   │   └── migrations/*.sql   schema embedded in the binary
│   └── mcp/                   JSON-RPC 2.0 stdio server
└── docs/                      design notes
```

### Data flow

```mermaid
flowchart LR
    subgraph disk[On disk]
        MD[(markdown<br/>topics/*.md)]
        IDX[(SQLite<br/>index.db)]
    end
    subgraph runtime[saga binary]
        H[saga session / hook / guard<br/>SessionStart, UserPromptSubmit, PreToolUse]
        M[saga mcp<br/>JSON-RPC 2.0 stdio]
        CLI[saga lint / sync /<br/>doctor / show]
    end
    AI((AI agent))
    CC((Claude Code /<br/>Cursor / Windsurf))

    MD -. reindex .-> IDX
    H  -- FTS5 + BM25 + relations --> IDX
    M  -- topic_write atomic --> MD
    M  -- recall --> IDX
    AI <==>|MCP tools| M
    CC -- spawns per session / prompt / tool call --> H
    CLI -- read --> IDX
    CLI -- read --> MD
```

Markdown is the source of truth. The SQLite index is a regenerable cache: `rm ~/.saga/index.db && saga reindex` restores it from disk. The hooks are short-lived processes Claude Code spawns per event; the MCP server is the long-lived process the agent talks to.

## Saga Topic Spec

Saga is a **cognitive substrate over markdown**, not just a memory tool. The on-disk contract (primitives, relations, operators, conformance levels) is published as a versioned specification, separate from any particular engine.

- [`docs/spec/saga-topic-v1.md`](docs/spec/saga-topic-v1.md): Saga Topic Specification v1.0 (draft).
- [`docs/spec/README.md`](docs/spec/README.md): spec/engine separation, versioning, contribution process.

The model is ECMAScript / V8: an open spec that anyone can implement, plus a canonical reference engine (this repository) that catches up to the spec over time. Other engines (IDE lint extensions, cognitive runtimes, hosted services) are welcome and conform by implementing the level (§10) that fits their surface.

## Documentation

- [docs/spec/saga-topic-v1.md](docs/spec/saga-topic-v1.md): **Saga Topic Spec v1.0** (normative on-disk contract).
- [docs/DESIGN_v2.md](docs/DESIGN_v2.md): technical architecture (storage, MCP, SQL).
- [docs/COGNITIVE_MODEL.md](docs/COGNITIVE_MODEL.md): cognitive model (5 layers + 2 cross-cutting); failure modes, anti-creep.
- [docs/PLAN.md](docs/PLAN.md): iterations and utility tests.
- [docs/ROADMAP_v2.md](docs/ROADMAP_v2.md): granular tasks with acceptance criteria.

## Building from source

```bash
go build ./...      # compiles all packages
go test ./...       # runs the test suite
go run ./cmd/saga version
```

Main branch: `main`.

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for the conventions, [SECURITY.md](SECURITY.md) for vulnerability reporting, and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) for community expectations.

## License

[Apache-2.0](LICENSE) © 2026 Jorge Morais
