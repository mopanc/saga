package saga

import (
	"strings"
	"testing"
	"time"
)

func TestProjectBrief(t *testing.T) {
	svc, db := setupServiceTest(t)
	w := func(name, typ, body string, syn ...string) string {
		t.Helper()
		res, err := svc.TopicWrite(TopicWriteArgs{Name: name, Scope: "project:demo", Type: typ, Body: body, Synonyms: syn, Mode: "create"})
		if err != nil {
			t.Fatal(err)
		}
		return res.ID
	}
	for i := 0; i < 4; i++ {
		w("Licences part "+string(rune('a'+i)), "topic", "licences detail", "licences")
	}
	oldDec := w("Auth: long-lived refresh tokens", "decision", "Old decision.")
	newDec := w("Auth: refresh rotation", "decision", "Refresh tokens rotate on every use. Access tokens stay at fifteen minutes.")
	w("Auth 401 storm in staging", "incident", "Clients retried with the old token.")
	w("Qilo handoff 2026-07-17: where we stopped", "topic", "Old handoff.")
	living := w("estado-demo", "topic", "Delivered to QA; staging and production online.")
	if _, err := db.Exec(`INSERT INTO topic_relation (source_id, op, target_id) VALUES (?, 'supersedes', ?)`, newDec, oldDec); err != nil {
		t.Fatal(err)
	}
	// The living status note was updated before the handoff; it still wins.
	if _, err := db.Exec(`UPDATE topic_index SET updated_at = 1 WHERE id = ?`, living); err != nil {
		t.Fatal(err)
	}

	b, err := svc.ProjectBrief("project:demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if b.Notes != 9 {
		t.Errorf("notes = %d", b.Notes)
	}
	if b.Status == nil || b.Status.ID != living {
		t.Errorf("status = %+v, want the living estado note over the dated handoff", b.Status)
	}
	if len(b.Decisions) != 1 || b.Decisions[0].ID != newDec {
		t.Errorf("decisions = %+v, want only the one not superseded", b.Decisions)
	}
	if !strings.HasPrefix(b.Decisions[0].Excerpt, "Refresh tokens rotate") {
		t.Errorf("excerpt = %q", b.Decisions[0].Excerpt)
	}
	if len(b.Watch) != 1 {
		t.Errorf("watch = %+v", b.Watch)
	}
	found := false
	for _, th := range b.Themes {
		if th.Term == "licences" {
			found = true
		}
		if th.Term == "handoff" || th.Term == "demo" {
			t.Errorf("noise theme %q", th.Term)
		}
	}
	if !found {
		t.Errorf("themes = %+v, want licences", b.Themes)
	}
	ids, err := svc.ThemeNoteIDs("project:demo", "Licences")
	if err != nil || len(ids) != 4 {
		t.Errorf("theme notes = %v %v", ids, err)
	}
}
