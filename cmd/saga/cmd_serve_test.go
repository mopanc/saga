package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mopanc/saga/internal/saga"
)

func newServeTest(t *testing.T) (http.Handler, *saga.Service, *saga.DB) {
	t.Helper()
	t.Setenv("SAGA_HOME", t.TempDir())
	cfg, err := saga.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	db, err := saga.OpenDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := saga.NewService(db, cfg, t.TempDir())
	for _, n := range []struct{ name, typ, body string }{
		{"Auth refresh rotation", "decision", "Refresh tokens rotate on every use."},
		{"Auth 401 storm in staging", "incident", "Clients retried with the old refresh token."},
		{"Unrelated typography", "topic", "Fonts and spacing."},
	} {
		if _, err := svc.TopicWrite(saga.TopicWriteArgs{Name: n.name, Type: n.typ, Body: n.body, Scope: "personal", Mode: "create"}); err != nil {
			t.Fatal(err)
		}
	}
	return serveHandler(svc, 7531), svc, db
}

func get(t *testing.T, h http.Handler, path, host string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestServe_refusesForeignHost(t *testing.T) {
	h, _, _ := newServeTest(t)
	if rec := get(t, h, "/api/scopes", "evil.example:7531"); rec.Code != http.StatusForbidden {
		t.Errorf("foreign Host answered %d, want 403 (DNS rebinding guard)", rec.Code)
	}
	if rec := get(t, h, "/api/scopes", "127.0.0.1:7531"); rec.Code != http.StatusOK {
		t.Errorf("local Host answered %d", rec.Code)
	}
}

func TestServe_readOnly(t *testing.T) {
	h, _, _ := newServeTest(t)
	req := httptest.NewRequest(http.MethodPost, "/api/scopes", strings.NewReader("{}"))
	req.Host = "127.0.0.1:7531"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST answered %d, want 405", rec.Code)
	}
}

func TestServe_timelineNoteAndSearch(t *testing.T) {
	h, _, db := newServeTest(t)
	host := "localhost:7531"

	var tl []saga.TimelineItem
	if err := json.Unmarshal(get(t, h, "/api/timeline?scope=personal", host).Body.Bytes(), &tl); err != nil || len(tl) != 3 {
		t.Fatalf("timeline: %v (%d items)", err, len(tl))
	}
	var id string
	for _, it := range tl {
		if it.Title == "Auth refresh rotation" {
			id = it.ID
		}
	}

	var note noteJSON
	if err := json.Unmarshal(get(t, h, "/api/note?id="+id, host).Body.Bytes(), &note); err != nil {
		t.Fatal(err)
	}
	if note.Type != "decision" || !strings.Contains(note.Body, "rotate") {
		t.Errorf("note = %+v", note)
	}
	if len(note.Related) == 0 || note.Related[0].Title != "Auth 401 storm in staging" {
		t.Errorf("related = %+v, want the other auth note first", note.Related)
	}

	var found []saga.TopicSnippet
	if err := json.Unmarshal(get(t, h, "/api/search?q=refresh+token", host).Body.Bytes(), &found); err != nil || len(found) == 0 {
		t.Errorf("search: %v (%d results)", err, len(found))
	}

	// Browsing is not the agent using a note: nothing may be logged.
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM lembranca`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("serve logged %d lembranças", n)
	}

	if rec := get(t, h, "/", host); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>saga</title>") {
		t.Errorf("page: %d", rec.Code)
	}
}
