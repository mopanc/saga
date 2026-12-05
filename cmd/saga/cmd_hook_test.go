package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mopanc/saga/internal/saga"
)

func TestTruncateTopicBody_underLimitUntouched(t *testing.T) {
	body := "short body content"
	got := truncateTopicBody(body, 100)
	if got != body {
		t.Fatalf("expected untouched body, got %q", got)
	}
}

func TestTruncateTopicBody_cutsAtParagraphBoundary(t *testing.T) {
	body := "first paragraph here\n\nsecond paragraph here\n\nthird paragraph here"
	got := truncateTopicBody(body, 30)
	if !strings.HasPrefix(got, "first paragraph here") {
		t.Fatalf("expected to keep first paragraph, got %q", got)
	}
	if strings.Contains(got, "second paragraph") {
		t.Fatalf("expected second paragraph dropped, got %q", got)
	}
	if !strings.Contains(got, "topic_read") {
		t.Fatalf("expected truncation marker, got %q", got)
	}
}

func TestTruncateTopicBody_cutsAtLineBoundaryWhenNoParagraph(t *testing.T) {
	body := "line one is here\nline two is here\nline three is here"
	got := truncateTopicBody(body, 20)
	if !strings.HasPrefix(got, "line one is here") {
		t.Fatalf("expected first line preserved, got %q", got)
	}
	if !strings.Contains(got, "topic_read") {
		t.Fatalf("expected truncation marker, got %q", got)
	}
}

func TestTruncateTopicBody_hardCutWhenNoBoundary(t *testing.T) {
	body := strings.Repeat("a", 200)
	got := truncateTopicBody(body, 50)
	if !strings.Contains(got, "topic_read") {
		t.Fatalf("expected truncation marker, got %q", got)
	}
	// 50 chars + marker
	if len(got) > 50+len(truncationMarker) {
		t.Fatalf("expected hard cut at 50 chars + marker, got %d", len(got))
	}
}

func TestCapHookOutput_underLimitUntouched(t *testing.T) {
	out := []byte("small output\n")
	got := capHookOutput(out, 1024)
	if !bytes.Equal(got, out) {
		t.Fatalf("expected untouched, got %q", got)
	}
}

func TestCapHookOutput_cutsAndAnnotates(t *testing.T) {
	out := []byte(strings.Repeat("line of text here\n", 100))
	got := capHookOutput(out, 200)
	if len(got) > 400 {
		t.Fatalf("expected output close to cap, got %d bytes", len(got))
	}
	if !strings.Contains(string(got), "capped at 200 bytes") {
		t.Fatalf("expected cap marker, got %q", got)
	}
}

func TestEmitLensBlock_capsLargeBodies(t *testing.T) {
	cfg := &saga.Config{DBPath: "/tmp/saga.db"}
	// Three topics, each with a body that would individually exceed the
	// per-topic cap. Without truncation the block would be ~30KB; with
	// truncation it must fit comfortably.
	results := []saga.TopicSnippet{
		{Title: "topic-a", Scope: "personal", FilePath: "/nonexistent-a.md"},
		{Title: "topic-b", Scope: "personal", FilePath: "/nonexistent-b.md"},
		{Title: "topic-c", Scope: "personal", FilePath: "/nonexistent-c.md"},
	}
	var buf bytes.Buffer
	emitLensBlock(&buf, cfg, 3, "identity body here", "- **A rule** `[personal]`", results)

	if buf.Len() > maxHookOutputBytes {
		t.Fatalf("output exceeded hard cap: %d > %d", buf.Len(), maxHookOutputBytes)
	}
	got := buf.String()
	if !strings.Contains(got, "<saga-meta>") {
		t.Errorf("expected <saga-meta> block")
	}
	if !strings.Contains(got, "<saga-identity>") {
		t.Errorf("expected <saga-identity> block")
	}
	if !strings.Contains(got, "<saga-context>") {
		t.Errorf("expected <saga-context> block")
	}
	if !strings.Contains(got, "<saga-rules>") {
		t.Errorf("expected <saga-rules> block")
	}
}

func TestEmitLensBlock_emptyResultsSkipsContextBlock(t *testing.T) {
	cfg := &saga.Config{DBPath: "/tmp/saga.db"}
	var buf bytes.Buffer
	emitLensBlock(&buf, cfg, 0, "", "", nil)
	if strings.Contains(buf.String(), "<saga-context>") {
		t.Fatalf("did not expect <saga-context> for empty results, got %q", buf.String())
	}
	if strings.Contains(buf.String(), "<saga-identity>") {
		t.Fatalf("did not expect <saga-identity> for empty baseline, got %q", buf.String())
	}
	if strings.Contains(buf.String(), "<saga-rules>") {
		t.Fatalf("did not expect <saga-rules> for empty catalogue, got %q", buf.String())
	}
	if !strings.Contains(buf.String(), "<saga-meta>") {
		t.Fatalf("expected <saga-meta> always, got %q", buf.String())
	}
}

// TestCapHookOutput_closesTruncatedSections is the regression for the field
// report: a cut through <saga-context> emitted an opening tag with no closer,
// handing the client malformed markup on every capped prompt.
func TestCapHookOutput_closesTruncatedSections(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("<saga-meta>\nmeta\n</saga-meta>\n")
	buf.WriteString("<saga-context>\n")
	for i := 0; i < 500; i++ {
		buf.WriteString("a line of topic body that will be cut somewhere in here\n")
	}
	buf.WriteString("</saga-context>\n")

	const cap = 2048
	got := string(capHookOutput(buf.Bytes(), cap))

	if strings.Count(got, "<saga-context>") != strings.Count(got, "</saga-context>") {
		t.Errorf("<saga-context> left unclosed after truncation:\n%q", tail(got, 200))
	}
	if strings.Count(got, "<saga-meta>") != strings.Count(got, "</saga-meta>") {
		t.Error("<saga-meta> left unclosed after truncation")
	}
	if !strings.Contains(got, "capped at") {
		t.Error("truncation must be announced, not silent")
	}
	// The cap is a promise about the output, not about the part before the
	// notice: the field report measured 8250 bytes against an announced 8192.
	if len(got) > cap {
		t.Errorf("output overran the cap it announces: %d > %d", len(got), cap)
	}
}

func TestCapHookOutput_untouchedBelowCap(t *testing.T) {
	in := []byte("<saga-meta>\nsmall\n</saga-meta>\n")
	if got := capHookOutput(in, 8192); string(got) != string(in) {
		t.Errorf("output below the cap was modified: %q", got)
	}
}

func TestCapHookOutput_producesValidUTF8(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("<saga-context>\n")
	buf.WriteString(strings.Repeat("configuração e comunicação ", 200))
	buf.WriteString("\n</saga-context>\n")

	for cap := 200; cap < 1200; cap += 13 {
		got := capHookOutput(buf.Bytes(), cap)
		if !utf8.Valid(got) {
			t.Fatalf("cap=%d produced invalid UTF-8", cap)
		}
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func TestRecallQuery(t *testing.T) {
	cases := []struct {
		prompt string
		want   string
		ok     bool
	}{
		{"como migrar notas do saga para camadas", "como migrar notas do saga para camadas", true},
		{"siga", "", false},
		{"ok chat", "", false},
		{"<task-notification>\n<task-id>x</task-id> done</task-notification>", "", false},
		{"<agent-message from=\"code-reviewer\">report text here</agent-message>", "", false},
		{"<pasted_content id=\"a\">huge log about mqtt broker</pasted_content>", "", false},
		{"<pasted_content id=\"a\">log</pasted_content> porque falha o login", "porque falha o login", true},
		// The real form of a relayed subagent report (field transcripts,
		// 2026-12): a preamble line, then the tag. rc.8 missed all 94.
		{"Another Claude session sent a message:\n<agent-message from=\"code-reviewer\">relatorio do login e token</agent-message>", "", false},
		// The user pasting a tag mid-prompt is still the user's prompt.
		{"olha este relatorio <agent-message from=\"x\">login token falha</agent-message> o que achas", "olha este relatorio <agent-message from=\"x\">login token falha</agent-message> o que achas", true},
		// The preamble alone, without a relayed tag, is not a relay.
		{"Another Claude session sent a message: the login token expires early", "Another Claude session sent a message: the login token expires early", true},
	}
	for _, c := range cases {
		got, ok := recallQuery(c.prompt)
		if ok != c.ok || strings.TrimSpace(got) != c.want {
			t.Errorf("recallQuery(%q) = (%q, %v), want (%q, %v)", c.prompt, got, ok, c.want, c.ok)
		}
	}
}

func TestSectionDelivered(t *testing.T) {
	whole := []byte("<saga-identity>\nx\n</saga-identity>\n")
	if !sectionDelivered(whole, "saga-identity") {
		t.Error("whole section reported as cut")
	}
	cut := capHookOutput([]byte("<saga-identity>\n"+strings.Repeat("line\n", 4000)+"</saga-identity>\n"), 1024)
	if sectionDelivered(cut, "saga-identity") {
		t.Error("section closed only by the cap reported as delivered")
	}
	if sectionDelivered([]byte("nothing"), "saga-rules") {
		t.Error("absent section reported as delivered")
	}
}

// TestDeliveredTopicIDs_onlyWhatSurvivesTheCap is the honesty fix: the hook
// logged three topics per prompt when the cap let one header through.
func TestDeliveredTopicIDs_onlyWhatSurvivesTheCap(t *testing.T) {
	dir := t.TempDir()
	var results []saga.TopicSnippet
	for _, id := range []string{"a", "b", "c"} {
		path := filepath.Join(dir, id+".md")
		body := "---\nid: " + id + "\nscope: personal\ntype: topic\ntitle: " + id + "\n---\n" + strings.Repeat("words ", 400)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		results = append(results, saga.TopicSnippet{ID: id, Title: id, FilePath: path, Scope: "personal"})
	}
	big := strings.Repeat("identity ", 800) // ~7 KB, as on the field store
	out := renderLensBlock(nil, 1, big, "", results)
	ids := deliveredTopicIDs(out, results)
	if len(ids) >= 3 {
		t.Fatalf("all topics reported delivered under a %d-byte output: %v", len(out), ids)
	}
	for _, id := range ids {
		if !bytes.Contains(out, []byte(filepath.Join(dir, id+".md"))) {
			t.Errorf("reported %q but its header is not in the output", id)
		}
	}
}

// rc.7 sized identity and rules independently; together they passed the
// output cap and the session block lost its last rules on every start.
func TestSessionIdentityBudget_yieldsToRules(t *testing.T) {
	cfg := &saga.Config{BaselineMaxTokens: 1000}
	if got := sessionIdentityBudget(cfg, 10, ""); got != 1000 {
		t.Errorf("no rules: budget = %d, want the configured 1000", got)
	}
	rules := strings.Repeat("r", 6400)
	got := sessionIdentityBudget(cfg, 10, rules)
	if got >= 1000 || got <= 0 {
		t.Fatalf("with 6.4 KB of rules: budget = %d, want a reduced positive budget", got)
	}
	var meta bytes.Buffer
	emitMetaBlock(&meta, cfg, 10)
	if total := meta.Len() + len(rules) + sessionScaffoldBytes + got*4; total > maxHookOutputBytes {
		t.Errorf("meta+rules+identity = %d bytes, over the %d cap", total, maxHookOutputBytes)
	}
	if got := sessionIdentityBudget(cfg, 10, strings.Repeat("r", 9000)); got > 0 {
		t.Errorf("rules alone over the cap: budget = %d, want none", got)
	}
}
