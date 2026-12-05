package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/mopanc/saga/internal/saga"
)

const (
	hookTopK = 3

	// maxTopicBodyChars caps the per-topic body inlined in the hook output.
	// The model can call mcp__saga__topic_read to fetch the full body when
	// the snippet is enough to know the topic is relevant. Without this cap
	// a single ~13KB topic body blows past Claude Code's hook output limit
	// and the entire <saga-context> block gets truncated to a 2KB preview.
	maxTopicBodyChars = 1000

	// promptOnlyTopicBodyChars is the per-topic body cap when identity and
	// rules arrive once per session (`saga session`) and the prompt hook carries
	// recalled topics alone. Three topics at this size stay under
	// maxHookOutputBytes with room for the tags.
	promptOnlyTopicBodyChars = 1500

	// maxHookOutputBytes is a defensive total cap on hook stdout. Above this,
	// Claude Code persists the output to disk and only injects a 2KB preview
	// into the model's context — defeating the purpose of the hook. We cap
	// well below that limit.
	maxHookOutputBytes = 8 * 1024

	// hookMinRelativeScore drops recalled topics scoring under half the best
	// one, so a prompt one note answers well does not also pay for two
	// loosely matching ones.
	hookMinRelativeScore = 0.5

	// hookMinTermCoverage: a recalled note must contain at least two distinct
	// words of the prompt (or every word, for a one-word query). One shared
	// word is how unrelated notes got in.
	hookMinTermCoverage = 2
)

// hookRecallArgs is the recall the prompt hook runs, in both modes.
func hookRecallArgs(query string) saga.RecallArgs {
	return saga.RecallArgs{
		Query:             query,
		K:                 hookTopK,
		MinRelativeScore:  hookMinRelativeScore,
		ExcludeTypes:      hookExcludedTypes,
		EnsureProjectNote: true,
		MinTermCoverage:   hookMinTermCoverage,
	}
}

// hookExcludedTypes are delivered by `saga session` (profile, preference,
// policy) and `saga guard` (policy with triggers), so the prompt hook does not
// spend its budget recalling them again.
var hookExcludedTypes = []string{"profile", "preference", "policy"}

const (
	// truncationMarker is appended to bodies that exceed maxTopicBodyChars,
	// signalling the model that the full content is one tool call away.
	truncationMarker = "\n[truncated — call mcp__saga__topic_read for full body]"
)

type hookEvent struct {
	Prompt string `json:"prompt"`
	Cwd    string `json:"cwd"`
}

// runHook is the Claude Code UserPromptSubmit hook. Always returns nil
// regardless of internal failure — never block the prompt on a hook fault.
// Errors are logged to stderr.
func runHook(args []string) error {
	fs := flag.NewFlagSet("hook", flag.ExitOnError)
	promptOnly := fs.Bool("prompt-only", false,
		"emit only the topics recalled for this prompt; identity and rules come once per session from `saga session` (SessionStart)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "saga hook — Claude Code UserPromptSubmit hook. Invoked by Claude Code with event JSON on stdin; not normally run by hand.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}

	if err := runHookInner(*promptOnly); err != nil {
		fmt.Fprintf(os.Stderr, "saga hook: %v\n", err)
	}
	return nil
}

func runHookInner(promptOnly bool) error {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	if len(raw) == 0 {
		return nil
	}

	var event hookEvent
	_ = json.Unmarshal(raw, &event)

	if event.Prompt == "" {
		return nil
	}
	cwd := event.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	cfg, err := saga.LoadConfig()
	if err != nil {
		return err
	}
	db, err := saga.OpenDB(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	svc := saga.NewService(db, cfg, cwd)

	// Prompts the user did not type (background task notifications, subagent
	// reports) and prompts too short to carry a topic ("ok", "siga") get no
	// recall: in field data they were 22% of prompts and every one of them
	// drew three topics matched on noise.
	query, recallable := recallQuery(event.Prompt)

	if promptOnly {
		if !recallable {
			return nil
		}
		results, err := svc.Recall(hookRecallArgs(query))
		if err != nil {
			return err
		}
		if len(results) == 0 {
			return nil
		}
		var buf bytes.Buffer
		writeContextBlock(&buf, results, promptOnlyTopicBodyChars)
		out := capHookOutput(buf.Bytes(), maxHookOutputBytes)
		_, _ = os.Stdout.Write(out)
		if ids := deliveredTopicIDs(out, results); len(ids) > 0 {
			_ = svc.LogLembrancas(ids, saga.LembrancaKindHook, event.Prompt)
		}
		return nil
	}

	noteCount, err := svc.CountTopics()
	if err != nil {
		fmt.Fprintf(os.Stderr, "saga hook: count: %v\n", err)
		noteCount = -1
	}

	// F3 — always-on lens: identity baseline emitted for every prompt,
	// independent of query. Empty when profile is empty (Iter F populates).
	baseline, baselineIDs, err := svc.BuildIdentityBaseline(cfg.BaselineMaxTokens)
	if err != nil {
		// Don't fail the hook on baseline error — prompt still flows through
		// without identity context.
		fmt.Fprintf(os.Stderr, "saga hook: baseline: %v\n", err)
		baseline = ""
		baselineIDs = nil
	}

	// Always-on rule catalogue: the index of `policy` notes in force for this
	// cwd. Separate budget from the identity baseline — rules and identity
	// should never compete for the same tokens, which is how policies ended up
	// invisible in the first place.
	rules, ruleIDs, err := svc.BuildRuleCatalog(cfg.RuleCatalogMaxTokens)
	if err != nil {
		fmt.Fprintf(os.Stderr, "saga hook: rules: %v\n", err)
		rules = ""
		ruleIDs = nil
	}

	// Topic-relevance recall (existing F3.b path).
	var results []saga.TopicSnippet
	if recallable {
		results, err = svc.Recall(hookRecallArgs(query))
		if err != nil {
			return err
		}
	}

	out := renderLensBlock(cfg, noteCount, baseline, rules, results)
	_, _ = os.Stdout.Write(out)

	// Log lembranças only for what reached the model. Logging everything that
	// was considered recorded topics the output cap had cut as injected, so the
	// table claimed three topics per prompt when one header got through.
	// Best-effort — we never block the prompt on logging issues.
	logDelivered(svc, out, baselineIDs, ruleIDs, results, event.Prompt)
	return nil
}

// runSession is the Claude Code SessionStart hook: the always-on half of the
// context (saga-meta, identity, rule catalogue), delivered once per session
// and again after /clear or compaction, which also fire SessionStart. Pair it
// with `saga hook --prompt-only` on UserPromptSubmit.
//
// Sending identity and rules on every prompt cost ~7 KB per prompt on a field
// store and left the recalled topics a few hundred bytes under the output
// cap: in practice the per-prompt hook delivered no topic content at all.
func runSession(args []string) error {
	fs := flag.NewFlagSet("session", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "saga session — Claude Code SessionStart hook. Emits identity and the rule catalogue once per session. Invoked by Claude Code with event JSON on stdin; not normally run by hand.")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := runSessionInner(); err != nil {
		fmt.Fprintf(os.Stderr, "saga session: %v\n", err)
	}
	return nil
}

func runSessionInner() error {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	var event hookEvent
	_ = json.Unmarshal(raw, &event)
	cwd := event.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	cfg, err := saga.LoadConfig()
	if err != nil {
		return err
	}
	db, err := saga.OpenDB(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	svc := saga.NewService(db, cfg, cwd)

	noteCount, err := svc.CountTopics()
	if err != nil {
		noteCount = -1
	}
	// Rules first: they are what the user wrote to be followed, so when the
	// session block cannot hold everything, identity gives way. rc.7 sized the
	// two budgets independently; on a field store they summed past the output
	// cap and the last rules were cut on every session start.
	rules, ruleIDs, err := svc.BuildRuleCatalog(cfg.RuleCatalogMaxTokens)
	if err != nil {
		fmt.Fprintf(os.Stderr, "saga session: rules: %v\n", err)
		rules, ruleIDs = "", nil
	}
	identityTokens := sessionIdentityBudget(cfg, noteCount, rules)
	baseline, baselineIDs, err := svc.BuildIdentityBaseline(identityTokens)
	if err != nil {
		fmt.Fprintf(os.Stderr, "saga session: baseline: %v\n", err)
		baseline, baselineIDs = "", nil
	}
	if identityTokens <= 0 {
		baseline, baselineIDs = "", nil
	}

	out := renderLensBlock(cfg, noteCount, baseline, rules, nil)
	_, _ = os.Stdout.Write(out)
	logDelivered(svc, out, baselineIDs, ruleIDs, nil, "")
	return nil
}

// sessionIdentityBudget returns the identity budget in tokens that still fits
// the session block under maxHookOutputBytes once meta and rules are in, capped
// at the configured budget. Zero or less means no room.
func sessionIdentityBudget(cfg *saga.Config, noteCount int, rules string) int {
	var meta bytes.Buffer
	emitMetaBlock(&meta, cfg, noteCount)
	used := meta.Len() + len(rules) + sessionScaffoldBytes
	free := (maxHookOutputBytes - used) / 4
	if free > cfg.BaselineMaxTokens {
		return cfg.BaselineMaxTokens
	}
	return free
}

// sessionScaffoldBytes covers the section tags and newlines renderLensBlock
// adds around identity and rules, plus margin for the identity block's
// per-note boundary cuts.
const sessionScaffoldBytes = 256

// logDelivered records lembranças for the sections and topics present in the
// final, capped output.
func logDelivered(svc *saga.Service, out []byte, baselineIDs, ruleIDs []string, results []saga.TopicSnippet, prompt string) {
	if len(baselineIDs) > 0 && sectionDelivered(out, "saga-identity") {
		_ = svc.LogLembrancas(baselineIDs, saga.LembrancaKindBaseline, "")
	}
	if len(ruleIDs) > 0 && sectionDelivered(out, "saga-rules") {
		_ = svc.LogLembrancas(ruleIDs, saga.LembrancaKindBaseline, "")
	}
	if ids := deliveredTopicIDs(out, results); len(ids) > 0 {
		_ = svc.LogLembrancas(ids, saga.LembrancaKindHook, prompt)
	}
}

// sectionDelivered reports whether a section closed before any cap notice, ie
// reached the model whole. capHookOutput appends closers after its notice, so a
// closer found only after the notice means the section was cut.
func sectionDelivered(out []byte, name string) bool {
	closeIdx := bytes.Index(out, []byte("</"+name+">"))
	if closeIdx < 0 {
		return false
	}
	notice := bytes.Index(out, []byte(capNoticePrefix))
	return notice < 0 || closeIdx < notice
}

// deliveredTopicIDs returns the ids of recalled topics whose header is in the
// output. A topic cut mid-body still counts: its header told the model it
// exists and how to read it.
func deliveredTopicIDs(out []byte, results []saga.TopicSnippet) []string {
	var ids []string
	for _, r := range results {
		if bytes.Contains(out, []byte(fmt.Sprintf("file=%q", r.FilePath))) {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// recallQuery returns the text to recall on, and false when the prompt should
// get no recall at all.
func recallQuery(prompt string) (string, bool) {
	p := strings.TrimSpace(prompt)
	if isMachinePrompt(p) {
		return "", false
	}
	// Pasted material (logs, shell output) matches every note that shares a
	// word with it; recall on what the user wrote around it.
	p = pastedContentRe.ReplaceAllString(p, " ")
	p = systemReminderRe.ReplaceAllString(p, " ")
	if len(strings.Fields(p)) < minRecallWords {
		return "", false
	}
	return p, true
}

// minRecallWords: prompts shorter than this ("ok", "siga", "fechado",
// "ok chat") continue the conversation rather than open a topic.
const minRecallWords = 3

// machinePromptPrefixes mark prompts Claude Code submits on the user's behalf.
var machinePromptPrefixes = []string{"<task-notification>", "<agent-message"}

// relayPreamble is the line Claude Code puts before an <agent-message> relayed
// from another session. Field transcripts (2026-12): all 94 relayed messages
// in 14 days started with it, none with the tag itself.
const relayPreamble = "Another Claude session sent a message:"

// isMachinePrompt reports whether p (already trimmed) was submitted by Claude
// Code rather than typed. Only the start of the prompt counts: the user also
// pastes text containing these tags, and that is their prompt.
func isMachinePrompt(p string) bool {
	if rest, ok := strings.CutPrefix(p, relayPreamble); ok {
		p = strings.TrimSpace(rest)
	}
	for _, prefix := range machinePromptPrefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

var (
	pastedContentRe  = regexp.MustCompile(`(?s)<pasted_content[^>]*>.*?</pasted_content>`)
	systemReminderRe = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)
)

// emitLensBlock writes the three-section context Claude Code prepends to the
// prompt:
//   - <saga-meta> always — bootstraps a fresh session even when saga is empty.
//     Tells the model the saga is wired in, what tools it exposes, and when
//     to call topic_write. Without this, an empty saga produces no signal at
//     all and the model has no way to discover that saga exists.
//   - <saga-identity> when there is a non-empty baseline (profile/preference
//     notes exist).
//   - <saga-rules> when the active layers hold any `policy` note. Emitted
//     before <saga-context> so rules are in scope before recalled material.
//   - <saga-context> when there are query-matched topics.
//
// The whole block is assembled into a buffer first so we can enforce
// maxHookOutputBytes — a defensive total cap that keeps the hook below
// Claude Code's stdout truncation threshold. Per-topic bodies are also
// individually capped via truncateTopicBody so a single oversized topic
// can't starve the others.
func emitLensBlock(w io.Writer, cfg *saga.Config, noteCount int, baseline, rules string, results []saga.TopicSnippet) {
	_, _ = w.Write(renderLensBlock(cfg, noteCount, baseline, rules, results))
}

// renderLensBlock assembles the block described on emitLensBlock and applies
// the output cap.
func renderLensBlock(cfg *saga.Config, noteCount int, baseline, rules string, results []saga.TopicSnippet) []byte {
	var buf bytes.Buffer
	emitMetaBlock(&buf, cfg, noteCount)

	if baseline != "" {
		fmt.Fprintln(&buf, "<saga-identity>")
		fmt.Fprintln(&buf, baseline)
		fmt.Fprintln(&buf, "</saga-identity>")
	}

	if rules != "" {
		fmt.Fprintln(&buf, "<saga-rules>")
		fmt.Fprintln(&buf, rules)
		fmt.Fprintln(&buf, "</saga-rules>")
	}

	writeContextBlock(&buf, results, maxTopicBodyChars)
	return capHookOutput(buf.Bytes(), maxHookOutputBytes)
}

// writeContextBlock writes <saga-context> with each recalled topic, bodies
// capped at bodyChars. Writes nothing when there are no results.
func writeContextBlock(buf *bytes.Buffer, results []saga.TopicSnippet, bodyChars int) {
	if len(results) == 0 {
		return
	}
	fmt.Fprintln(buf, "<saga-context>")
	for _, r := range results {
		fmt.Fprintf(buf, "<topic name=%q scope=%q confidence=%q file=%q",
			r.Title, r.Scope, r.Confidence, r.FilePath)
		if len(r.ConflictsWith) > 0 {
			// Surface @conflicts_with edges so the model knows this topic
			// has a contested counterpart in the corpus (S0-4).
			fmt.Fprintf(buf, " conflicts-with=%q", strings.Join(r.ConflictsWith, ","))
		}
		fmt.Fprintln(buf, ">")
		if len(r.Synonyms) > 0 {
			fmt.Fprintf(buf, "synonyms: %s\n\n", strings.Join(r.Synonyms, ", "))
		}
		body, err := readBody(r.FilePath)
		if err == nil && body != "" {
			fmt.Fprintln(buf, truncateTopicBody(body, bodyChars))
		}
		fmt.Fprintln(buf, "</topic>")
	}
	fmt.Fprintln(buf, "</saga-context>")
}

// truncateTopicBody trims body to fit within maxChars. Cuts at a paragraph
// boundary when one exists above the limit (\n\n), otherwise at a line
// boundary (\n), otherwise hard-cut. A truncation marker is appended so the
// model knows the full body is reachable via mcp__saga__topic_read.
func truncateTopicBody(body string, maxChars int) string {
	if len(body) <= maxChars {
		return body
	}
	cut := saga.TrimToRuneBoundary(body[:maxChars])
	if idx := strings.LastIndex(cut, "\n\n"); idx > 0 {
		return strings.TrimRight(body[:idx], "\n") + truncationMarker
	}
	if idx := strings.LastIndex(cut, "\n"); idx > 0 {
		return strings.TrimRight(body[:idx], "\n") + truncationMarker
	}
	return cut + truncationMarker
}

// capHookOutput enforces a hard byte ceiling on the hook output. If the
// buffer is at or below the limit, it's returned untouched. Above the
// limit, we cut at the last newline below the cap and append a marker so
// the model knows context was dropped. This is a defensive guard — proper
// per-topic truncation should keep us comfortably below the cap in normal
// operation.
func capHookOutput(out []byte, maxBytes int) []byte {
	if len(out) <= maxBytes {
		return out
	}

	notice := []byte(capNoticePrefix + fmt.Sprint(maxBytes) + " bytes; some context omitted -->\n")

	// Reserve room for the notice and for closing whatever sections the cut
	// lands inside. Appending them after trimming to maxBytes is what pushed
	// the real output past the cap it announces.
	budget := maxBytes - len(notice) - maxClosingTagsBytes
	if budget < 0 {
		budget = 0
	}

	trimmed := out[:budget]
	if idx := bytes.LastIndexByte(trimmed, '\n'); idx > 0 {
		trimmed = trimmed[:idx+1]
	}
	trimmed = []byte(saga.TrimToRuneBoundary(string(trimmed)))

	// Build a fresh slice: appending to `trimmed` would write into the caller's
	// backing array, and closingTagsFor must read the trimmed content, not the
	// content plus whatever was just appended to it.
	out = make([]byte, 0, len(trimmed)+len(notice)+maxClosingTagsBytes)
	out = append(out, trimmed...)
	out = append(out, notice...)
	return append(out, closingTagsFor(trimmed)...)
}

// capNoticePrefix opens the comment capHookOutput leaves where it cut.
const capNoticePrefix = "<!-- saga: hook output capped at "

// hookSections are the blocks emitLensBlock can open, in emission order.
var hookSections = []string{"saga-meta", "saga-identity", "saga-rules", "saga-context"}

// maxClosingTagsBytes bounds what closingTagsFor can append, so capHookOutput
// can reserve room for it up front.
var maxClosingTagsBytes = func() int {
	n := 0
	for _, s := range hookSections {
		n += len(s) + len("</>\n")
	}
	return n
}()

// closingTagsFor returns the closing tags for any section left open by a
// truncation. A cut through <saga-context> used to emit an opening tag with no
// closer, handing the client malformed markup on every capped prompt.
func closingTagsFor(out []byte) []byte {
	var closers []byte
	for _, name := range hookSections {
		open := bytes.Count(out, []byte("<"+name+">"))
		closed := bytes.Count(out, []byte("</"+name+">"))
		for i := 0; i < open-closed; i++ {
			closers = append(closers, []byte("</"+name+">\n")...)
		}
	}
	return closers
}

// emitMetaBlock writes the bootstrap <saga-meta> block. Cheap (~80 tokens),
// emitted on every prompt so the model never has to guess whether saga is
// available. When the saga has notes, it still adds value — the count and
// tool list anchor the model's expectations.
func emitMetaBlock(w io.Writer, cfg *saga.Config, noteCount int) {
	dbPath := ""
	if cfg != nil {
		dbPath = cfg.DBPath
	}
	countStr := fmt.Sprintf("%d notes", noteCount)
	if noteCount < 0 {
		countStr = "note count unavailable"
	}
	state := ""
	if noteCount == 0 {
		state = " (empty — populate via topic_write when the user shares durable info about themselves, their projects, decisions, or preferences)"
	}

	fmt.Fprintln(w, "<saga-meta>")
	fmt.Fprintf(w, "saga v%s wired in. db=%s, %s%s\n", saga.VersionString(), dbPath, countStr, state)
	fmt.Fprintln(w, "tools: mcp__saga__topic_write, mcp__saga__recall, mcp__saga__topic_read, mcp__saga__topic_list, mcp__saga__lembranca_log")
	fmt.Fprintln(w, "use topic_write (type=profile|preference|policy|topic, default scope=personal) to persist anything future sessions should not have to rediscover; use recall before doing investigation already covered by an existing note")
	fmt.Fprintln(w, "</saga-meta>")
}

func readBody(path string) (string, error) {
	content, err := os.ReadFile(path) // #nosec G304 -- path comes from TopicSnippet.FilePath, sourced from saga's own indexed topic_index DB
	if err != nil {
		return "", err
	}
	topic, err := saga.ParseTopic(content)
	if err != nil {
		return "", err
	}
	return topic.Body, nil
}
