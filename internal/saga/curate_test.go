package saga

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCurateReport(t *testing.T) {
	svc, db := setupServiceTest(t)
	write := func(name, scope, typ, body string, syn ...string) string {
		t.Helper()
		res, err := svc.TopicWrite(TopicWriteArgs{Name: name, Scope: scope, Type: typ, Body: body, Synonyms: syn, Mode: "create"})
		if err != nil {
			t.Fatal(err)
		}
		return res.ID
	}
	old := time.Now().Add(-90 * 24 * time.Hour).UnixMilli()

	staleID := write("Backend HANDOFF 2026-06-02", "project:demo", "topic", "where we stopped")
	write("Current architecture", "project:demo", "topic", "how it works")
	write("API externa da plataforma", "personal", "topic", "notes")
	write("API externa da plataforma", "project:demo", "topic", "notes")
	write("No commits by the agent", "personal", "policy", "The user makes every commit. Mentioned in PR 96.", "never commit", "commit attribution")
	write("Docs in English", "personal", "policy", "Fixed in PR 96, see the deploy notes.")
	prefID := write("Commit messages", "personal", "preference",
		"Always show the full commit message before committing, in English, imperative mood, short subject line.")
	unusedID := write("Forgotten idea", "personal", "topic", "never looked at")

	// Age everything, then mark one note as used, so "never used" means it.
	if _, err := db.Exec("UPDATE topic_index SET updated_at = ?", old); err != nil {
		t.Fatal(err)
	}
	if err := svc.LogLembrancas([]string{staleID}, LembrancaKindHook, "q"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM lembranca WHERE kind = 'topic_read'"); err != nil {
		t.Fatal(err)
	}

	claude := filepath.Join(t.TempDir(), "CLAUDE.md")
	if err := os.WriteFile(claude, []byte("## Commits\nAlways show the full commit message before committing. English, imperative mood, short subject line."), 0o600); err != nil {
		t.Fatal(err)
	}

	rep, err := svc.CurateReport(CurateOptions{ClaudeMDPath: claude})
	if err != nil {
		t.Fatal(err)
	}

	if !hasID(rep.StaleState, staleID) || len(rep.StaleState) != 1 {
		t.Errorf("stale state = %+v, want only the dated handoff", titles(rep.StaleState))
	}
	if rep.StaleState[0].Injected30d != 1 {
		t.Errorf("stale note injections = %d, want 1", rep.StaleState[0].Injected30d)
	}
	if len(rep.Duplicates) != 1 || len(rep.Duplicates[0]) != 2 {
		t.Errorf("duplicates = %+v, want the one cross-layer pair", rep.Duplicates)
	}
	if !hasID(rep.InClaudeMD, prefID) {
		t.Errorf("preference repeated in CLAUDE.md not reported: %+v", titles(rep.InClaudeMD))
	}
	if len(rep.RuleTriggers) != 1 || !strings.Contains(strings.Join(rep.RuleTriggers[0].Suggested, ","), "Bash(git commit*)") {
		t.Errorf("rule triggers = %+v, want only the commit rule (bodies are not searched)", rep.RuleTriggers)
	}
	if !hasID(rep.NeverUsed, unusedID) || hasID(rep.NeverUsed, staleID) {
		t.Errorf("never used = %+v", titles(rep.NeverUsed))
	}
	if rep.Totals.Notes != 8 || rep.Totals.ByType["policy"] != 2 {
		t.Errorf("totals = %+v", rep.Totals)
	}
}

func TestCurateReport_oversizedCountsCharactersNotBytes(t *testing.T) {
	svc, db := setupServiceTest(t)
	// 5000 two-byte runes: 10000 bytes but under the 8000-character cap.
	if _, err := svc.TopicWrite(TopicWriteArgs{Name: "accents", Scope: "personal", Body: strings.Repeat("ç", 5000)}); err != nil {
		t.Fatal(err)
	}
	// Written directly: topic_write itself refuses bodies over the cap.
	big := filepath.Join(t.TempDir(), "big.md")
	if err := os.WriteFile(big, []byte("---\nid: x\nscope: personal\ntype: topic\ntitle: big\n---\n"+strings.Repeat("a", 9000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO topic_index (id, scope, type, title, file_path, file_hash, source_layer, created_at, updated_at)
		VALUES ('big', 'personal', 'topic', 'big', ?, 'h', 'personal', 1, 1)`, big); err != nil {
		t.Fatal(err)
	}
	rep, err := svc.CurateReport(CurateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Oversized) != 1 || rep.Oversized[0].ID != "big" {
		t.Errorf("oversized = %+v, want only the 9000-character note", titles(rep.Oversized))
	}
}

func TestCurateLayers_flagsNestedAndSplitLayers(t *testing.T) {
	roots := map[string]map[string]bool{
		"project:a": {"/w/qilo": true},
		"project:b": {"/w/qilo/backend": true},
		"project:c": {"/w/one": true, "/w/two": true},
	}
	got := map[string]string{}
	for _, l := range curateLayers(roots, map[string]int{}) {
		got[l.Scope] = l.Issue
	}
	if !strings.HasPrefix(got["project:a"], "contains another layer") {
		t.Errorf("nested layer not flagged: %q", got["project:a"])
	}
	if got["project:b"] != "" {
		t.Errorf("inner layer flagged: %q", got["project:b"])
	}
	if got["project:c"] != "one scope, several directories" {
		t.Errorf("split scope not flagged: %q", got["project:c"])
	}
}

func hasID(l []CurateNote, id string) bool {
	for _, n := range l {
		if n.ID == id {
			return true
		}
	}
	return false
}

func titles(l []CurateNote) []string {
	var out []string
	for _, n := range l {
		out = append(out, n.Title)
	}
	return out
}
