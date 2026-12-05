# Changelog

All notable changes to Saga are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and Saga adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Each release is also published on the GitHub releases page with the
goreleaser-generated commit-level changelog and signed checksums.

## [Unreleased]

## [1.0.0-rc.12] — 2026-12-05

### Added
- **`saga serve`**: browse your memory in a local web page. Each project opens
  on a brief built from its notes: what it is mostly about (recurring words in
  titles and synonyms), where it stands (the latest status note), the
  decisions in force (superseded ones left out), what to watch (recent
  incidents and investigations), what the agent reaches for, and the rules
  that apply. Below, the story so far: one column per month with the notes by
  kind and the month's headline note. Click a theme or a month to list its
  notes; open a note to read it, step through time with the arrow keys, and
  follow its links and the notes that share its vocabulary. Search every
  project with `/`.

  Read-only and local: it listens on 127.0.0.1 only, refuses requests for any
  other host name (DNS rebinding), accepts GET only, and does not log
  lembranças, so browsing never counts as the agent using a note.

### Security
- **Built with Go 1.26.11.** Go 1.25 is out of security support, and
  `govulncheck` reports nine standard-library vulnerabilities in it (net/http,
  net/textproto, crypto/tls, crypto/x509; GO-2026-6603 to GO-2026-6859) that
  are fixed only in 1.26. They became reachable once `saga serve` brought in
  net/http, and the release binaries are built with the standard library, so
  every user should move to this release. `go install` now needs Go 1.26 (the
  Go toolchain downloads it automatically). `govulncheck` is back on its
  current release.

## [1.0.0-rc.11] — 2026-12-05

From the first `saga curate` clean-up on the 985-note field store.

### Added
- **`saga reindex --all`** reindexes every project layer the index knows
  about. A clean-up across repositories needed one run per repository.
- **`saga curate`** now lists note files the index does not hold, with the
  reason (a second file with the same scope and title is skipped by the index
  and surfaces when the first is archived), and flags notes that other notes
  point at, since archiving them leaves a dangling `@supersedes`.

### Fixed
- **Symlinked project layers were indexed twice.** Six field projects reach
  their repository's `.saga` through a symlink in the parent folder; the index
  held the same notes under two paths. Layers now resolve to their real path.
- **`saga guard` blocked commands that only wrote text.** A blocking rule on
  commits stopped a command whose heredoc mentioned "git commit". Triggers now
  ignore heredoc bodies and match each command of a chain (`&&`, `||`, `;`,
  `|`), so `Bash(git commit*)` also catches `cd repo && git commit`.
- **The two-word coverage filter filtered nothing.** Field notes share words
  like "corrigir", "sessão" and "outro" with almost any prompt. Only
  distinctive words count now: words in more than 15% of notes, words no note
  contains, and generic request verbs do not. A long prompt with at most one
  distinctive word gets no recall.
- **`saga curate` took technical uses of "estado" for status notes** ("byte de
  estado", "estado por socket"), and proposed archiving dated status notes that
  were still being updated. Suggested triggers now open with `*`.

### Known limits
- The CLAUDE.md comparison is lexical: it misses a rule CLAUDE.md states in
  other words, and can flag a note that shares vocabulary without the rule.
  Treat it as a pointer to check, not a verdict.

## [1.0.0-rc.10] — 2026-12-05

### Added
- **`saga curate`**: a read-only review of the whole store, every layer the
  index has seen. It reports dated status notes and handoffs that keep being
  injected, notes over the size cap, duplicate titles (often the same note in a
  personal and a project layer), identity and rule notes that repeat
  `~/.claude/CLAUDE.md`, rules that name an action but have no `triggers` (with
  suggested triggers so `saga guard` can deliver them), notes never used,
  project layers split across or nested inside directories, and index entries
  that no longer match the disk. `--format json` lists everything. It changes
  nothing.

### Fixed
- **Weak matches still got through when every match was weak.** The relative
  floor keeps them all, so a field prompt drew three unrelated notes on the word
  "handbook" alone. The prompt hook now requires a note to contain at least two
  distinct words of the prompt, or every word of a one-word prompt.
- **The topic body cap counted bytes, not characters.** A note of 5000 accented
  characters was refused as 10000 "chars". The cap is 8000 characters, as
  documented.
- Accent folding in queries strips every diacritic, not a hand-picked list.

## [1.0.0-rc.9] — 2026-12-05

Measured on the 985-note field store after installing rc.8.

### Fixed
- **A vague prompt in a project recalled nothing from that project.** Personal
  notes outnumber a project's and won on score, not on ties, so the rc.8 boost
  was not enough. When any note from the cwd's project matches the prompt and
  none made the top 3, the last slot now goes to the best project match.
- **The prompt hook recalled profile, preference and policy notes**, which
  `saga session` and `saga guard` already deliver. They matched on single
  incidental words (one prompt drew two preferences through the word
  "handbook"). The prompt hook now recalls only other note types. The MCP
  `recall` tool is unchanged and still returns every type.
- **Relayed subagent reports were not recognised.** Claude Code prefixes them
  with "Another Claude session sent a message:" before the `<agent-message>`
  tag; rc.8 looked for the tag at the very start and missed all of them. Only
  the start of the prompt is checked, so text the user pastes containing the
  tag is still treated as the user's prompt.

### Decided
- **The session block stays at 8 KB.** Claude Code replaces larger hook output
  with a short preview, which would lose more than the budget trims. On the
  field store the block lists 27 of up to 39 rules and the profile notes; the
  rest are named in overflow notices pointing to `saga rules` and to `recall`
  with `type=preference`. The lasting fix is in the store: rules tied to an
  action should declare `triggers`, so `saga guard` delivers them at the moment
  of the action and they leave the session catalogue.

## [1.0.0-rc.8] — 2026-12-05

Measured on the 985-note field store after installing rc.7.

### Fixed
- **The session block still hit the output cap.** rc.7 sized identity (1000
  tokens) and rules (1200) independently; with meta they passed 8 KB and the
  last rules were cut at every session start. Rules now get first claim and
  identity takes what remains. Rule budget 1200 -> 1600 tokens.
- **Conversational filler decided recall.** Query words were OR-ed, so "chat",
  "vamos", "ver" and "esta" matched most of the store: "ok chat vamos ver mais
  esta issue critica do backend" recalled three unrelated notes. Portuguese and
  English stopwords and common filler are dropped from queries (MCP `recall`
  too), case- and accent-insensitively.
- **Notes from the project you are in had no advantage** over personal notes or
  another project's notes sharing a word. They get a +1.5 score boost, enough to
  win a close call (BM25 runs ~3 to ~13) but not to beat a clear winner.
- **The hook paid for weak matches.** Recalled topics scoring under half the
  best one are dropped.

## [1.0.0-rc.7] — 2026-12-05

Fixes from a field report on a 985-note store, where the hook spent ~2k tokens
per prompt and delivered no topic content.

### Changed
- **Identity and rules now arrive once per session.** New `saga session`
  (SessionStart hook, also fired after `/clear` and compaction) carries
  saga-meta, identity and the rule catalogue. `saga hook --prompt-only` carries
  only the topics recalled for the prompt, with 1500-char bodies. Run
  `saga setup-claude --apply` to switch; `saga doctor` flags the old wiring.
  Without `--prompt-only`, `saga hook` behaves as before.
- Identity budget 400 -> 1000 tokens and rule catalogue 700 -> 1200 tokens,
  sized for once-per-session delivery.

### Fixed
- **Recall boosted what it had just injected.** The recency boost counted the
  hook's and the baseline's own lembranças, logged on every prompt, so an
  injected topic won the next prompt's ties and kept itself on top (one note in
  51% of prompts; an always-on policy as the most injected note on another
  store). Only `recall` and `topic_read` earn the boost now.
- **The identity block ignored its budget on large stores.** With 80
  preference notes the titles alone exceeded it: bodies got zero, and the block
  was a title list at three times its budget. Notes are admitted while they
  still get a useful body, freshest preferences first, and the rest are counted.
- **The rule catalogue fitted 7 of 39 rules**, because each entry listed every
  synonym. Entries list at most 4 trigger phrases.
- **Lembranças recorded what the output cap had cut** as injected. Only
  sections and topics present in the final output are logged.
- **Recall ran on prompts the user did not type** (task notifications, subagent
  reports), on prompts under three words, and on pasted blocks: 22% of prompts
  on the field store. These get no recall.
- **`topic_write` rejected `synonyms` sent as a string**, losing the note: 43 of
  96 write failures in a month. A comma- or newline-separated string, or a JSON
  array encoded as a string, is accepted.

## [1.0.0-rc.6] — 2026-08-15

Six defects found running rc.5 against a 414-note store, all reproduced before
being fixed.

### Fixed
- **The hook emitted invalid UTF-8 on every prompt.** Truncation cut at a byte
  offset, and where no newline sat above the budget the fallback sliced through
  a multi-byte rune: `Comunicação` became `Comunica\xc3`, a lone leading byte.
  Cuts now back up to a rune boundary. Introduced by the fair-share identity
  baseline in rc.5, so it shipped and broke within hours; the end-to-end check
  that catches it is piping `saga hook` to a strict UTF-8 decode.
- **`<saga-context>` was left unclosed whenever the output cap fired**, handing
  the client malformed markup. The cap trims raw bytes, which can land inside
  any section; the closers for whatever the cut left open are now appended.
- **The hook overran the byte cap it announces** (8250 against 8192), because
  the truncation notice was appended after trimming to the limit. The notice and
  the closing tags are now reserved before trimming.
- **`saga doctor` under-reported the store.** The Content line printed a fixed
  list of the four types with specialised behaviour, so a 414-note store showed
  four counts summing to 367 and said nothing about the other 47 notes across
  `decision`, `runbook`, `investigation`, `incident`, `fact` and `workflow`.
  Every type present is now listed, commonest first.
- **`saga help <command>` printed the general usage** — the exact form the
  general usage recommends. It now hands the request to that command's own flag
  set, so each command documents itself once.
- **`saga init` wrote a README with no frontmatter into every new layer**, so
  every layer reported `failed=1` on every reindex and `saga lint` exited 2 on a
  store with nothing wrong with it. The indexer and the linter now skip
  `README.md`: a README explains a directory, it is not content of it. A
  genuinely malformed note still fails.
- **The duplicate-topic warning suggested a syntax that does nothing.** It
  recommended `@supersedes <id>`, which is silently ignored in a note body;
  relations live in frontmatter. The hint now shows the YAML.

## [1.0.0-rc.5] — 2026-08-15

### Fixed
- **Critical data loss: moving a note between layers destroyed its usage
  history.** Filing a personal note into a project layer (same `id`, new
  `scope`) wiped every `lembranca` row for it. `pruneUnseenTopics` drops index
  rows for notes no longer on disk *in that layer*, and from inside one layer's
  pass a deleted note and a moved one are indistinguishable; `ON DELETE
  CASCADE` then took the history before the destination layer re-inserted the
  same id. Found by dogfooding: 8 notes moved, 76 rows lost, recovered only
  because a backup existed.

  Migration 005 rebuilds `lembranca` without the foreign key. The relationship
  was backwards: `topic_index` is a derived cache that `saga reindex` rebuilds
  from the `.md` files, while `lembranca` is an append-only record of what
  happened, reconstructible from nothing. `ON DELETE SET NULL` was rejected
  because `topic_id` is the only handle back to the note, and nulling it
  discards exactly what is needed to reconnect history when the note reappears
  under a new layer. This is the third member of the family after the two
  cascade bugs fixed in rc.3, and closes the design question left open in
  `002_lembrancas.sql`.
- **Empty `synonyms` and `triggers` were stored as `null`, not `[]`.**
  `json.Marshal` of a nil slice yields `"null"`, so a note with no entries and
  one with an empty list were stored differently, and queries of the obvious
  form (`WHERE triggers != '[]'`) read as correct while matching every note
  that simply had none. Existing rows normalise on the next reindex.

### Added
- **Always-on rule catalogue.** `policy` notes were invisible to the always-on
  path, which queried `profile` + `preference` only, so a rule reached the model
  only when a prompt happened to match it lexically. Rules the user had written
  were therefore broken in silence. The hook now emits `<saga-rules>`: an index
  of every policy in force for the working directory, by name and trigger
  phrase, with the bodies left to `topic_read`. Pointers rather than content —
  the bodies would cost roughly ten times as much on every prompt.
- **Activation triggers (spec 1.1).** A topic can declare `triggers` — patterns
  over host-supplied action identifiers — and `enforcement` (`advise` or
  `block`). Documented in §2.4 of the topic spec as backward-compatible v1.x
  additions. Deliberately host-neutral: an action identifier is an opaque
  string owned by the host, so the same mechanism serves a coding agent
  (`Bash(git commit*)`) and any other domain (`emr.write(patient/*)`). The
  engine matches patterns and never interprets what an action means.
- **`saga guard`**, a `PreToolUse` hook that supplies the rules governing the
  action about to run, or denies it when a matching rule declares
  `enforcement: block`. Deterministic where the catalogue depends on attention,
  and free when nothing matches. A rule delivered this way drops out of the
  catalogue, so the always-on cost falls as coverage improves instead of growing
  with the store. `saga setup-claude` now registers both hook events.
- **`saga vault`**, assembling every layer into one directory that opens as a
  single Obsidian vault: one graph across personal and every project, rather
  than a graph per repository. Symlinks, not copies, so the notes stay where
  they are and saga remains the only writer of record. Refuses to replace
  anything that is not already a symlink.
- **`saga rules`** lists the policies in force, with `--budget` to reproduce
  exactly what the hook injects.
- **`saga gc`** reports usage history whose topic is no longer indexed, and
  deletes only topic ids handed to it explicitly. Blind pruning is deliberately
  absent: a note filed in a layer that is inactive in the current directory is
  indistinguishable from a deleted one.

### Changed
- **The identity baseline now represents every note instead of the first few.**
  Nine notes totalling ~17.9k characters were concatenated and cut at a 400-token
  cap, so the first profile note consumed the whole budget and every
  `preference` note was dropped — stated preferences had never reached the
  model. Each note now receives a share of the budget, surplus from short notes
  is redistributed, and each is cut at a paragraph boundary. Measured on a real
  store: 9 of 9 notes present, in fewer characters than before.
- The rule catalogue and the baseline hold separate budgets. Sharing one is how
  policies became invisible in the first place.

## [1.0.0-rc.4] — 2026-07-24

### Fixed
- **Reindex regression introduced in rc.3: a note that kept its title but
  changed id vanished from the index.** The rc.3 reindex upserted by id and
  pruned stale rows *after*, so a re-id'd note collided with its own stale row
  on `UNIQUE(scope, title)`, failed to insert, and was then pruned — losing the
  topic (the `.md` on disk was untouched). `IndexLayer` now runs in three
  phases: parse all notes, **prune stale ids first**, then persist. The stale
  row is gone before the insert, so the title is free. Genuine duplicates (two
  files sharing scope+title) still surface as a per-file error, and one row
  survives. Regression tests cover both.

## [1.0.0-rc.3] — 2026-07-22

### Security
- Bumped `golang.org/x/text` 0.37.0 → 0.39.0 to resolve GO-2026-5970
  (infinite loop on invalid input), which `saga.Slugify` reaches through
  `transform.String`.

### Fixed
- **Critical data loss: `lembranca` history was wiped on upgrade and on
  reindex.** Two independent bugs destroyed the episodic usage history
  (39k+ rows in the field), both via `ON DELETE CASCADE` from
  `lembranca.topic_id`:
  - The migration runner rebuilt `topic_index` (migrations 003/004) inside a
    transaction with foreign keys enabled. `DROP TABLE topic_index` cascaded
    and emptied `lembranca`. `PRAGMA defer_foreign_keys` does not help — it
    defers constraint *checking*, not cascade *actions*. The runner now
    applies each migration on a pinned connection with `PRAGMA
    foreign_keys=OFF` (which cannot be toggled inside a transaction), then
    verifies integrity with `PRAGMA foreign_key_check`.
  - `saga reindex` wiped-and-rebuilt each layer (`DELETE FROM topic_index
    WHERE source_layer`), cascading away history on every run. `IndexLayer`
    now upserts topics by id and prunes only rows whose note file is gone, so
    surviving topics keep their history.
  - Regression tests seed a beta.3 DB, apply the rebuild migrations, reindex,
    and assert `lembranca` and `foreign_key_check` survive intact.

### Added
- CycloneDX SBOM (one per archive) and Cosign keyless signature of the
  `checksums.txt` manifest are now generated and published on every tagged
  release via the `release` workflow. Verification recipe documented in
  `.goreleaser.yaml`.
- Sequence diagram (prompt lifecycle) and storage flowchart in `README.md`
  to explain how recall, hook injection, and `topic_write` compose at
  request time.

### Changed
- `SECURITY.md` "What Saga protects" no longer claims supply-chain
  guarantees that the previous release artifacts did not actually produce.
  The claim returns automatically as truth from the next tagged release
  forward.

## [1.0.0-rc.1] — 2026-05-11

First release candidate. Sprint 0 closed: every spec-mandated surface that
gates Saga Topic Spec v1.0 Level-2 conformance is implemented.

### Added
- **`saga lint`** — spec v1.0 conformance validator. Eleven diagnostic
  categories (parse errors, missing fields, invalid type, invalid trait
  enums, scope mismatch, unknown operators, dangling relations,
  `@supersedes` / `@derived_from` cycles, slug ↔ title coherence,
  duplicate ids, missing recommended frontmatter). Flags: `--scope`,
  `--fix` (safe insertions only), `--format human|json`. Exit codes
  0 / 1 / 2. (#19)
- **`saga sync --dry-run`** — preview the push plan (pending changes
  and excluded confidential topics) without committing, pulling, or
  pushing.
- **`sensitivity: confidential` opt-out from sync** — topics with that
  frontmatter value are filtered out of `git add` via an exclude
  pathspec and never reach the remote. Surfaces a warning when a
  confidential file already exists in `origin/<branch>` (was pushed
  before the flip). (#22)
- **`saga show`** — display a topic plus its incoming and outgoing
  relations. (#17)
- **`saga conflicts`** — list `@conflicts_with` topic pairs in active
  layers, deduplicated regardless of which side declared the relation.
  (#16)
- **`saga capabilities`** — print the engine's capability declaration
  (spec version, conformance level, types implemented vs.
  accepted-opaque, operator support, retrieval features). Also exposed
  as MCP tool `saga_capabilities`. (#20)
- **Operator-aware recall** — `@supersedes` skips the superseded target
  by default; `@refines` adds a score boost to the refiner;
  `@conflicts_with` decorates both sides of the pair. (#15, #16, #17)
- **`topic_write` hygiene** — pre-write secret-pattern scanner (AWS,
  GitHub, OpenAI, Anthropic, SSH private keys, JWTs, DB connection
  strings, Stripe, Slack) plus Jaccard similarity warning at ≥ 0.6
  against existing topics in the target scope. (#13, #21)
- **Expanded type vocabulary** — fourteen spec types accepted by the
  engine (four implemented + ten accepted-opaque). Unknown types are
  rejected on write. (#18)
- **Topic relations** — six pure-metadata operators parse and persist
  (`@supersedes`, `@deprecated`, `@derived_from`, `@conflicts_with`,
  `@relates_to`, `@refines`). (#14)
- **`SECURITY.md`** — full threat model: trust boundaries, storage at
  rest, sync transport, secret handling, what `sensitivity: confidential`
  does and does not do, scope of vulnerability reports, disclosure
  timeline. Linked from `README.md`. (#23)
- **Personal layer seed default** is now `sensitivity_default: internal`.
  Confidential is the explicit per-topic opt-out, consistent with sync
  semantics.

### Changed
- README updated to reflect the Sprint 0 surface (relations, capabilities,
  hygiene). (#67)

### Documentation
- Saga Topic Spec v1.0 (draft) published under `docs/spec/`.

### Fixed
- Snapshot build no longer breaks on pre-tag PRs (SemVer-safe template).
- Hook output bounded to keep `<saga-context>` within Claude Code's
  injection budget.

## [1.0.0-beta.3] — 2026-05-06

### Fixed
- Version string in releases and `go install` builds.

## [1.0.0-beta.2] — 2026-05-06

### Added
- Public install instructions in README.

### Changed
- Internal release playbook moved out of the public-facing tree.

## [1.0.0-beta.1] — 2026-05-06

First public pre-release.

### Added
- Single-binary `saga` command with subcommands: `init`, `reindex`, `sync`,
  `lembrancas`, `doctor`, `mcp`, `hook`, `setup-claude`.
- Personal layer (`~/.saga/personal/`) and project layer (`<project>/.saga/`)
  with automatic resolution.
- SQLite + FTS5 + BM25 recall, regenerable from the markdown source of truth.
- `UserPromptSubmit` hook for Claude Code that injects `<saga-meta>`,
  `<saga-identity>`, and `<saga-context>` blocks into every prompt within
  a 2000-token ceiling.
- MCP tools: `recall`, `topic_read`, `topic_list`, `topic_write`,
  `lembranca_log`.
- Multi-machine sync of the personal layer via `saga sync` against the
  user's own private git remote.
- Apache-2.0 license, SECURITY.md, CONTRIBUTING.md, CODE_OF_CONDUCT.md.

[Unreleased]: https://github.com/mopanc/saga/compare/v1.0.0-rc.1...HEAD
[1.0.0-rc.1]: https://github.com/mopanc/saga/compare/v1.0.0-beta.3...v1.0.0-rc.1
[1.0.0-beta.3]: https://github.com/mopanc/saga/compare/v1.0.0-beta.2...v1.0.0-beta.3
[1.0.0-beta.2]: https://github.com/mopanc/saga/compare/v1.0.0-beta.1...v1.0.0-beta.2
[1.0.0-beta.1]: https://github.com/mopanc/saga/releases/tag/v1.0.0-beta.1
