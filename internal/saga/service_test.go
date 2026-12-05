package saga

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupServiceTest(t *testing.T) (*Service, *DB) {
	t.Helper()
	cfg, _ := withTempHome(t)
	db, err := OpenDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	repo := t.TempDir()
	sagaDir := filepath.Join(repo, ".saga")
	if err := os.MkdirAll(filepath.Join(sagaDir, "topics"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := []byte("scope: project:demo\nwrite_policy: direct\nnotes_dir: topics/\n")
	if err := os.WriteFile(filepath.Join(sagaDir, "meta.yml"), meta, 0o644); err != nil {
		t.Fatal(err)
	}

	return NewService(db, cfg, repo), db
}

func TestService_TopicWrite_create(t *testing.T) {
	svc, db := setupServiceTest(t)

	res, err := svc.TopicWrite(TopicWriteArgs{
		Name:  "MJPEG performance",
		Scope: "project:demo",
		Body:  "Initial investigation notes.",
	})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if res.Action != "created" {
		t.Errorf("action = %q, want created", res.Action)
	}
	if !strings.HasSuffix(res.Path, "mjpeg-performance.md") {
		t.Errorf("path = %q", res.Path)
	}
	if _, err := os.Stat(res.Path); err != nil {
		t.Errorf("file: %v", err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM topic_index WHERE scope = 'project:demo'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("indexed count = %d, want 1", count)
	}
}

func TestService_TopicWrite_appendDefault(t *testing.T) {
	svc, _ := setupServiceTest(t)

	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "demo", Scope: "project:demo", Body: "first",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.TopicWrite(TopicWriteArgs{
		Name: "demo", Scope: "project:demo", Body: "second update",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "appended" {
		t.Errorf("action = %q, want appended", res.Action)
	}
	content, _ := os.ReadFile(res.Path)
	s := string(content)
	if !strings.Contains(s, "first") {
		t.Errorf("body missing 'first':\n%s", s)
	}
	if !strings.Contains(s, "second update") {
		t.Errorf("body missing 'second update':\n%s", s)
	}
	if !strings.Contains(s, "## Update ") {
		t.Errorf("body missing append separator:\n%s", s)
	}
}

func TestService_TopicWrite_createDuplicateRejected(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "demo", Scope: "project:demo", Body: "x", Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "demo", Scope: "project:demo", Body: "y", Mode: "create",
	}); err == nil {
		t.Error("expected error on duplicate create")
	}
}

func TestService_TopicWrite_bodyAtCapAccepted(t *testing.T) {
	svc, _ := setupServiceTest(t)
	body := strings.Repeat("x", MaxTopicBodyChars)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "at-cap", Scope: "project:demo", Body: body,
	}); err != nil {
		t.Fatalf("body of exactly MaxTopicBodyChars must be accepted: %v", err)
	}
}

func TestService_TopicWrite_bodyOverCapRejected(t *testing.T) {
	svc, _ := setupServiceTest(t)
	body := strings.Repeat("x", MaxTopicBodyChars+1)
	_, err := svc.TopicWrite(TopicWriteArgs{
		Name: "over-cap", Scope: "project:demo", Body: body,
	})
	if err == nil {
		t.Fatal("expected error for body > MaxTopicBodyChars")
	}
	if !strings.Contains(err.Error(), "body too large") {
		t.Errorf("error should mention 'body too large', got: %v", err)
	}
	if !strings.Contains(err.Error(), "Split") && !strings.Contains(err.Error(), "split") {
		t.Errorf("error should suggest splitting, got: %v", err)
	}
}

func TestService_TopicWrite_appendCannotExceedCap(t *testing.T) {
	svc, _ := setupServiceTest(t)
	half := strings.Repeat("x", MaxTopicBodyChars-100)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "growing", Scope: "project:demo", Body: half, Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	// First append fits.
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "growing", Scope: "project:demo", Body: "small", Mode: "append",
	}); err != nil {
		t.Fatalf("small append should fit: %v", err)
	}
	// Second append blows past the cap.
	bigAppend := strings.Repeat("y", 200)
	_, err := svc.TopicWrite(TopicWriteArgs{
		Name: "growing", Scope: "project:demo", Body: bigAppend, Mode: "append",
	})
	if err == nil {
		t.Fatal("append that pushes final body over cap should be rejected")
	}
	if !strings.Contains(err.Error(), "resulting body too large") {
		t.Errorf("error should mention 'resulting body too large', got: %v", err)
	}
}

func TestService_TopicWrite_unknownScopeRejected(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "x", Scope: "dept:not-loaded", Body: "y",
	}); err == nil {
		t.Error("expected error on unknown scope")
	}
}

func TestService_TopicWrite_secretBlockedByDefault(t *testing.T) {
	svc, _ := setupServiceTest(t)
	_, err := svc.TopicWrite(TopicWriteArgs{
		Name:  "credentials note",
		Scope: "personal",
		Body:  "the prod key is AKIAIOSFODNN7EXAMPLE — rotate weekly",
	})
	if err == nil {
		t.Fatal("expected secret-block error")
	}
	if !strings.Contains(err.Error(), "secret pattern detected") {
		t.Errorf("error = %q, want secret-pattern message", err.Error())
	}
}

func TestService_TopicWrite_secretAllowedWithFlag(t *testing.T) {
	svc, _ := setupServiceTest(t)
	_, err := svc.TopicWrite(TopicWriteArgs{
		Name:        "credentials format note",
		Scope:       "personal",
		Body:        "AKIA prefix marks AWS access keys (e.g. AKIAIOSFODNN7EXAMPLE).",
		AllowSecret: true,
	})
	if err != nil {
		t.Fatalf("AllowSecret=true should bypass detection: %v", err)
	}
}

func TestService_TopicWrite_similarityWarning(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "stream cache for SSE", Scope: "personal", Body: "first version",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.TopicWrite(TopicWriteArgs{
		Name: "stream cache for sse handlers", Scope: "personal", Body: "second variant",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Warning == nil {
		t.Fatal("expected a similarity warning when titles share most tokens")
	}
	if res.Warning.Kind != "similar_topic_found" {
		t.Errorf("warning kind = %q", res.Warning.Kind)
	}
	if len(res.Warning.Candidates) == 0 {
		t.Error("warning has no candidates")
	}
	if res.Warning.Hint == "" {
		t.Error("warning hint is empty")
	}
}

func TestService_TopicWrite_similarityNoWarnOnDistinctTitles(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "stream cache base", Scope: "personal", Body: "x",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.TopicWrite(TopicWriteArgs{
		Name: "auth flow rewrite", Scope: "personal", Body: "y",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Warning != nil {
		t.Errorf("unexpected warning between distinct titles: %+v", res.Warning)
	}
}

func TestService_TopicWrite_similaritySuppressedByForceDuplicate(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "stream cache for SSE", Scope: "personal", Body: "first",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.TopicWrite(TopicWriteArgs{
		Name:           "stream cache for sse handlers",
		Scope:          "personal",
		Body:           "second",
		ForceDuplicate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Warning != nil {
		t.Errorf("ForceDuplicate=true should suppress; got %+v", res.Warning)
	}
}

func TestService_TopicWrite_similarityIgnoresSelfOnUpdate(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "stream cache base", Scope: "personal", Body: "first",
	}); err != nil {
		t.Fatal(err)
	}
	// Append-mode (default) on the same name reads the existing topic — the
	// similarity check must not warn about the topic being updated.
	res, err := svc.TopicWrite(TopicWriteArgs{
		Name: "stream cache base", Scope: "personal", Body: "second",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Warning != nil {
		t.Errorf("self update warned about itself: %+v", res.Warning)
	}
}

func TestTitleJaccard_basicShape(t *testing.T) {
	cases := []struct {
		a, b string
		want float64
	}{
		{"", "", 0},
		{"identical", "identical", 1.0},
		{"foo bar", "foo bar baz", float64(2) / float64(3)},
		{"foo", "bar", 0},
	}
	for _, c := range cases {
		got := titleJaccard(c.a, c.b)
		if got != c.want {
			t.Errorf("titleJaccard(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestService_TopicWrite_replace(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "x", Scope: "personal", Body: "v1",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.TopicWrite(TopicWriteArgs{
		Name: "x", Scope: "personal", Body: "v2", Mode: "replace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "replaced" {
		t.Errorf("action = %q", res.Action)
	}
	content, _ := os.ReadFile(res.Path)
	if strings.Contains(string(content), "v1") {
		t.Errorf("replace did not remove old body:\n%s", content)
	}
}

func TestService_Recall_filtersByScope(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "mjpeg perf", Scope: "project:demo", Body: "Stream lento por causa do socket.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "private note", Scope: "personal", Body: "Stream pessoal lento.",
	}); err != nil {
		t.Fatal(err)
	}

	all, err := svc.Recall(RecallArgs{Query: "stream"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Errorf("got %d, want 2", len(all))
	}

	only, err := svc.Recall(RecallArgs{Query: "stream", Scope: "personal"})
	if err != nil {
		t.Fatal(err)
	}
	if len(only) != 1 {
		t.Errorf("got %d, want 1", len(only))
	}
	if only[0].Scope != "personal" {
		t.Errorf("scope = %q", only[0].Scope)
	}
}

func TestService_Recall_kLimit(t *testing.T) {
	svc, _ := setupServiceTest(t)
	for i := 0; i < 5; i++ {
		name := "note-" + string(rune('a'+i))
		if _, err := svc.TopicWrite(TopicWriteArgs{
			Name: name, Scope: "personal", Body: "saga note saga test", Mode: "create",
		}); err != nil {
			t.Fatal(err)
		}
	}
	results, err := svc.Recall(RecallArgs{Query: "saga", K: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Errorf("got %d, want 2", len(results))
	}
}

func TestService_Recall_emptyQueryNoResults(t *testing.T) {
	svc, _ := setupServiceTest(t)
	results, err := svc.Recall(RecallArgs{Query: "***"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Errorf("got %d, want 0", len(results))
	}
}

func TestService_TopicRead_byTitleAndSlug(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "xyz", Scope: "personal", Title: "XYZ Topic", Body: "the body",
	}); err != nil {
		t.Fatal(err)
	}

	// By title
	t1, err := svc.TopicRead(TopicReadArgs{Name: "XYZ Topic"})
	if err != nil {
		t.Fatalf("read by title: %v", err)
	}
	if !strings.Contains(t1.Body, "the body") {
		t.Errorf("body = %q", t1.Body)
	}

	// By slug
	t2, err := svc.TopicRead(TopicReadArgs{Name: "xyz"})
	if err != nil {
		t.Fatalf("read by slug: %v", err)
	}
	if t2.ID != t1.ID {
		t.Errorf("ID mismatch: %s vs %s", t1.ID, t2.ID)
	}
}

func TestService_TopicRead_notFound(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicRead(TopicReadArgs{Name: "ghost"}); err == nil {
		t.Error("expected error for missing topic")
	}
}

// setupRelationTest mirrors setupServiceTest but also returns a Layer
// fixture so tests can seed topics with raw frontmatter (relations) directly.
func setupRelationTest(t *testing.T) (*Service, *DB, Layer) {
	t.Helper()
	cfg, _ := withTempHome(t)
	db, err := OpenDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	repo := t.TempDir()
	sagaDir := filepath.Join(repo, ".saga")
	notesDir := filepath.Join(sagaDir, "topics")
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := []byte("scope: project:demo\nwrite_policy: direct\nnotes_dir: topics/\n")
	if err := os.WriteFile(filepath.Join(sagaDir, "meta.yml"), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	layer := Layer{
		Scope:    "project:demo",
		RootPath: sagaDir,
		NotesDir: notesDir,
		Meta:     Meta{Scope: "project:demo", NotesDir: "topics/"},
	}
	return NewService(db, cfg, repo), db, layer
}

// seedTopic writes a topic .md to disk and reindexes; returns nothing because
// the test only cares the row is in the index.
func seedTopic(t *testing.T, db *DB, layer Layer, slug, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(layer.NotesDir, slug+".md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.IndexLayer(layer); err != nil {
		t.Fatal(err)
	}
}

const topicWithoutRelations = `---
id: 01HAAAAAAAAAAAAAAAAAAAAAAA
scope: project:demo
type: topic
title: stream cache base
sensitivity: internal
confidence: proposed
created_at: 2026-04-01T00:00:00Z
updated_at: 2026-04-01T00:00:00Z
---

stream cache base notes
`

const topicSupersedingBase = `---
id: 01HBBBBBBBBBBBBBBBBBBBBBBB
scope: project:demo
type: topic
title: stream cache redux
sensitivity: internal
confidence: proposed
created_at: 2026-04-15T00:00:00Z
updated_at: 2026-04-15T00:00:00Z
relations:
  - { op: "@supersedes", target: "01HAAAAAAAAAAAAAAAAAAAAAAA" }
---

stream cache redux notes
`

const topicRefiningBase = `---
id: 01HCCCCCCCCCCCCCCCCCCCCCCC
scope: project:demo
type: topic
title: stream cache for SSE
sensitivity: internal
confidence: proposed
created_at: 2026-04-20T00:00:00Z
updated_at: 2026-04-20T00:00:00Z
relations:
  - { op: "@refines", target: "01HAAAAAAAAAAAAAAAAAAAAAAA" }
---

stream cache notes refined for SSE
`

const topicConflictA = `---
id: 01HDDDDDDDDDDDDDDDDDDDDDDD
scope: project:demo
type: preference
title: stream cache prefer redis
sensitivity: internal
confidence: proposed
created_at: 2026-04-22T00:00:00Z
updated_at: 2026-04-22T00:00:00Z
relations:
  - { op: "@conflicts_with", target: "01HEEEEEEEEEEEEEEEEEEEEEEE", note: "swapped to redis April" }
---

prefer redis for stream cache
`

const topicConflictB = `---
id: 01HEEEEEEEEEEEEEEEEEEEEEEE
scope: project:demo
type: preference
title: stream cache prefer memcached
sensitivity: internal
confidence: proposed
created_at: 2026-03-01T00:00:00Z
updated_at: 2026-03-01T00:00:00Z
---

prefer memcached for stream cache
`

func TestService_Recall_excludesSupersededTarget(t *testing.T) {
	svc, db, layer := setupRelationTest(t)
	seedTopic(t, db, layer, "stream-cache-base", topicWithoutRelations)
	seedTopic(t, db, layer, "stream-cache-redux", topicSupersedingBase)

	// Without flag: only the superseder should surface.
	results, err := svc.Recall(RecallArgs{Query: "stream cache"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.ID == "01HAAAAAAAAAAAAAAAAAAAAAAA" {
			t.Errorf("base topic should be excluded by @supersedes; got %+v", r)
		}
	}
	if len(results) == 0 {
		t.Fatal("expected at least the superseder in results")
	}

	// With flag: both surface.
	results, err = svc.Recall(RecallArgs{Query: "stream cache", IncludeSuperseded: true})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range results {
		got[r.ID] = true
	}
	if !got["01HAAAAAAAAAAAAAAAAAAAAAAA"] || !got["01HBBBBBBBBBBBBBBBBBBBBBBB"] {
		t.Errorf("expected both topics with IncludeSuperseded=true; got %v", got)
	}
}

func TestService_Recall_supersedesChain(t *testing.T) {
	svc, db, layer := setupRelationTest(t)
	// A is base, B supersedes A, C supersedes B → only C should be in default recall.
	seedTopic(t, db, layer, "a", topicWithoutRelations)
	seedTopic(t, db, layer, "b", topicSupersedingBase)
	seedTopic(t, db, layer, "c", `---
id: 01HCHAINTOPCHAINTOPCHAINTC
scope: project:demo
type: topic
title: stream cache final
sensitivity: internal
confidence: proposed
created_at: 2026-05-01T00:00:00Z
updated_at: 2026-05-01T00:00:00Z
relations:
  - { op: "@supersedes", target: "01HBBBBBBBBBBBBBBBBBBBBBBB" }
---

final
`)

	results, err := svc.Recall(RecallArgs{Query: "stream cache"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.ID == "01HAAAAAAAAAAAAAAAAAAAAAAA" || r.ID == "01HBBBBBBBBBBBBBBBBBBBBBBB" {
			t.Errorf("chained superseded topic surfaced unexpectedly: %s", r.ID)
		}
	}
	found := false
	for _, r := range results {
		if r.ID == "01HCHAINTOPCHAINTOPCHAINTC" {
			found = true
		}
	}
	if !found {
		t.Errorf("chain leaf should be present in results")
	}
}

func TestService_Recall_refinesBoost(t *testing.T) {
	svc, db, layer := setupRelationTest(t)
	seedTopic(t, db, layer, "stream-cache-base", topicWithoutRelations)
	seedTopic(t, db, layer, "stream-cache-for-sse", topicRefiningBase)

	results, err := svc.Recall(RecallArgs{Query: "stream cache"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) < 2 {
		t.Fatalf("expected both topics in results, got %d", len(results))
	}
	// Refiner should be ranked higher (or at least not lower) than refined.
	var baseIdx, refinerIdx int = -1, -1
	for i, r := range results {
		if r.ID == "01HAAAAAAAAAAAAAAAAAAAAAAA" {
			baseIdx = i
		}
		if r.ID == "01HCCCCCCCCCCCCCCCCCCCCCCC" {
			refinerIdx = i
		}
	}
	if baseIdx < 0 || refinerIdx < 0 {
		t.Fatalf("missing expected topics; baseIdx=%d refinerIdx=%d", baseIdx, refinerIdx)
	}
	if refinerIdx > baseIdx {
		t.Errorf("refiner should rank ≥ base after +%.1f boost; got refiner@%d, base@%d (scores: %v vs %v)",
			refinesScoreBoost, refinerIdx, baseIdx, results[refinerIdx].Score, results[baseIdx].Score)
	}
}

func TestService_Recall_surfacesConflicts(t *testing.T) {
	svc, db, layer := setupRelationTest(t)
	seedTopic(t, db, layer, "stream-cache-prefer-redis", topicConflictA)
	seedTopic(t, db, layer, "stream-cache-prefer-memcached", topicConflictB)

	results, err := svc.Recall(RecallArgs{Query: "stream cache prefer"})
	if err != nil {
		t.Fatal(err)
	}
	annotated := map[string][]string{}
	for _, r := range results {
		if len(r.ConflictsWith) > 0 {
			annotated[r.ID] = r.ConflictsWith
		}
	}
	// Both sides of the conflict must be annotated, regardless of which side
	// declared the relation in frontmatter.
	if peers, ok := annotated["01HDDDDDDDDDDDDDDDDDDDDDDD"]; !ok || len(peers) != 1 || peers[0] != "01HEEEEEEEEEEEEEEEEEEEEEEE" {
		t.Errorf("redis side annotation = %v", peers)
	}
	if peers, ok := annotated["01HEEEEEEEEEEEEEEEEEEEEEEE"]; !ok || len(peers) != 1 || peers[0] != "01HDDDDDDDDDDDDDDDDDDDDDDD" {
		t.Errorf("memcached side annotation = %v (mutual conflicts must surface on both sides)", peers)
	}
}

func TestService_ListConflicts_dedupesPair(t *testing.T) {
	svc, db, layer := setupRelationTest(t)
	seedTopic(t, db, layer, "stream-cache-prefer-redis", topicConflictA)
	seedTopic(t, db, layer, "stream-cache-prefer-memcached", topicConflictB)

	pairs, err := svc.ListConflicts()
	if err != nil {
		t.Fatal(err)
	}
	if len(pairs) != 1 {
		t.Fatalf("expected 1 deduplicated pair, got %d: %+v", len(pairs), pairs)
	}
	if pairs[0].Note != "swapped to redis April" {
		t.Errorf("note not preserved: %q", pairs[0].Note)
	}
}

func TestService_Show_outgoingAndIncomingRelations(t *testing.T) {
	svc, db, layer := setupRelationTest(t)
	seedTopic(t, db, layer, "stream-cache-base", topicWithoutRelations)
	seedTopic(t, db, layer, "stream-cache-redux", topicSupersedingBase)
	seedTopic(t, db, layer, "stream-cache-for-sse", topicRefiningBase)

	// The base topic has incoming @supersedes (from B) and incoming @refines
	// (from C). It should show both.
	res, err := svc.Show("stream-cache-base")
	if err != nil {
		t.Fatal(err)
	}
	gotOps := map[string]string{}
	for _, r := range res.Relations {
		gotOps[r.Op] = r.Direction
	}
	if gotOps["@supersedes"] != "in" {
		t.Errorf("expected incoming @supersedes, got %q", gotOps["@supersedes"])
	}
	if gotOps["@refines"] != "in" {
		t.Errorf("expected incoming @refines, got %q", gotOps["@refines"])
	}
	// The other-end summary should be resolved (not dangling).
	for _, r := range res.Relations {
		if r.Other == nil {
			t.Errorf("relation %s/%s has unresolved other end (should be resolvable in our index)", r.Op, r.OtherID)
		}
	}
}

func TestService_TopicList(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{Name: "a", Scope: "personal", Body: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{Name: "b", Scope: "project:demo", Body: "y"}); err != nil {
		t.Fatal(err)
	}
	all, err := svc.TopicList(TopicListArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Errorf("all: got %d, want 2", len(all))
	}
	only, err := svc.TopicList(TopicListArgs{Scope: "personal"})
	if err != nil {
		t.Fatal(err)
	}
	if len(only) != 1 {
		t.Errorf("personal: got %d, want 1", len(only))
	}
}

// TestService_Recall_recencyIgnoresPassiveInjection locks the fix for a
// self-reinforcing loop found in field data (2026-12): recall boosted any topic
// with a recent lembrança, and the hook and baseline log one on every prompt.
// An injected topic therefore won the next prompt's ties, got injected again,
// and so on; one note reached 51% of all prompts. Only model-initiated use
// (recall, topic_read) is evidence of usefulness and may earn the boost.
func TestService_Recall_recencyIgnoresPassiveInjection(t *testing.T) {
	svc, db := setupServiceTest(t)
	// "strong" matches the query better than "weak" on BM25 alone.
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "strong", Scope: "personal", Body: "broker mqtt broker mqtt config", Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "weak", Scope: "personal", Body: "broker mqtt notes and other unrelated words here", Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	weak, err := svc.TopicRead(TopicReadArgs{Name: "weak"})
	if err != nil {
		t.Fatal(err)
	}

	top := func() string {
		t.Helper()
		res, err := svc.Recall(RecallArgs{Query: "broker mqtt", K: 1})
		if err != nil || len(res) == 0 {
			t.Fatalf("recall: %v (%d results)", err, len(res))
		}
		return res[0].Title
	}

	// Clear the topic_read lembrança TopicRead itself just logged, so the
	// baseline state is "no model-initiated use".
	if _, err := db.Exec("DELETE FROM lembranca"); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{LembrancaKindHook, LembrancaKindBaseline} {
		if err := svc.LogLembrancas([]string{weak.ID}, kind, "broker mqtt"); err != nil {
			t.Fatal(err)
		}
	}
	if got := top(); got != "strong" {
		t.Errorf("passive injection boosted %q over the better BM25 match", got)
	}

	if err := svc.LogLembrancas([]string{weak.ID}, LembrancaKindTopicRead, ""); err != nil {
		t.Fatal(err)
	}
	if got := top(); got != "weak" {
		t.Errorf("model-initiated topic_read should earn the recency boost; top = %q", got)
	}
}

// TestService_Recall_projectNotesWinCloseCalls: in field data a generic prompt
// in one project recalled personal notes and another project's note, and none
// from the project the user was in.
func TestService_Recall_projectNotesWinCloseCalls(t *testing.T) {
	svc, _ := setupServiceTest(t)
	// The personal note matches slightly better on BM25 alone.
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "personal backend", Scope: "personal", Body: "backend issue backend notes", Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "demo backend", Scope: "project:demo", Body: "backend issue in this project and more words", Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Recall(RecallArgs{Query: "backend issue", K: 2})
	if err != nil || len(res) != 2 {
		t.Fatalf("recall: %v (%d)", err, len(res))
	}
	if res[0].Scope != "project:demo" {
		t.Errorf("top = %q (%s); the cwd's project note should win a close call", res[0].Title, res[0].Scope)
	}
}

func TestService_Recall_minRelativeScoreDropsWeakTail(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "mqtt broker mtls", Scope: "personal", Body: "mqtt broker mtls certificate mqtt broker mtls", Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "unrelated", Scope: "personal",
		Body: "a long note about many other things " + strings.Repeat("filler words here ", 40) + "certificate", Mode: "create",
	}); err != nil {
		t.Fatal(err)
	}
	all, err := svc.Recall(RecallArgs{Query: "mqtt broker mtls certificate", K: 3})
	if err != nil || len(all) != 2 {
		t.Fatalf("without a floor: %v (%d results)", err, len(all))
	}
	cut, err := svc.Recall(RecallArgs{Query: "mqtt broker mtls certificate", K: 3, MinRelativeScore: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if len(cut) != 1 || cut[0].Title != "mqtt broker mtls" {
		t.Errorf("floor kept %d results; want only the strong match", len(cut))
	}
}

func TestService_Recall_excludeTypes(t *testing.T) {
	svc, _ := setupServiceTest(t)
	for _, n := range []struct{ name, typ string }{
		{"handbook policy", "policy"}, {"handbook preference", "preference"}, {"handbook topic", "topic"},
	} {
		if _, err := svc.TopicWrite(TopicWriteArgs{
			Name: n.name, Scope: "personal", Type: n.typ, Body: "handbook notes", Mode: "create",
		}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := svc.Recall(RecallArgs{Query: "handbook", K: 3, ExcludeTypes: []string{"profile", "preference", "policy"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Type != "topic" {
		t.Errorf("got %+v, want only the topic", res)
	}
}

// TestService_Recall_ensureProjectNote reproduces field prompt 3: personal
// notes beat the project's on score, not on ties, so the boost alone left the
// project absent. When a project note matches, one slot is guaranteed.
func TestService_Recall_ensureProjectNote(t *testing.T) {
	svc, _ := setupServiceTest(t)
	// Unrelated notes, as in a real store, so the query words carry weight.
	for i := 0; i < 20; i++ {
		if _, err := svc.TopicWrite(TopicWriteArgs{
			Name: fmt.Sprintf("unrelated %d", i), Scope: "personal", Mode: "create",
			Body: "notes about typography, travel and cooking",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		if _, err := svc.TopicWrite(TopicWriteArgs{
			Name: fmt.Sprintf("personal backend %d", i), Scope: "personal", Mode: "create",
			Body: "backend issue backend issue backend issue critica",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "demo sync bug", Scope: "project:demo", Mode: "create",
		Body: "sync stops pulling documents when the fiscal year closes; " + strings.Repeat("detail words ", 40) + "critica",
	}); err != nil {
		t.Fatal(err)
	}
	q := RecallArgs{Query: "issue critica backend", K: 3}
	plain, err := svc.Recall(q)
	if err != nil {
		t.Fatal(err)
	}
	if hasScope(plain, "project:demo") {
		t.Fatal("fixture too weak: the project note already makes the top 3 without the guarantee")
	}
	q.EnsureProjectNote = true
	q.MinRelativeScore = 0.5
	got, err := svc.Recall(q)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2].Scope != "project:demo" {
		t.Errorf("want the project note in the last of 3 slots, got %+v", got)
	}

	// No matching project note: nothing is forced in.
	none, err := svc.Recall(RecallArgs{Query: "backend", K: 3, EnsureProjectNote: true})
	if err != nil {
		t.Fatal(err)
	}
	if hasScope(none, "project:demo") {
		t.Error("a project note that does not match the query was forced in")
	}
}

// TestService_Recall_minTermCoverage reproduces the field prompt "faz o
// handbook de resposta para a sessão do outro pc corrigir isso": three notes
// came back on the word "handbook" alone. Every match was weak, so the
// relative floor kept them all.
func TestService_Recall_minTermCoverage(t *testing.T) {
	svc, _ := setupServiceTest(t)
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "estado do projeto", Scope: "personal", Mode: "create",
		Body: "Guardar o handbook de onboarding na pasta docs.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "handbook de resposta", Scope: "personal", Mode: "create",
		Body: "Como escrever o handbook de resposta para a sessão no outro PC.",
	}); err != nil {
		t.Fatal(err)
	}
	q := "faz o handbook de resposta para a sessão do outro pc corrigir isso"

	all, err := svc.Recall(RecallArgs{Query: q, K: 3})
	if err != nil || len(all) != 2 {
		t.Fatalf("without coverage: %v (%d results)", err, len(all))
	}
	got, err := svc.Recall(RecallArgs{Query: q, K: 3, MinTermCoverage: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "handbook de resposta" {
		t.Errorf("got %+v, want only the note sharing several words", got)
	}

	// Accents fold: "sessao" in the query matches "sessão" in the note.
	folded, err := svc.Recall(RecallArgs{Query: "handbook sessao", K: 3, MinTermCoverage: 2})
	if err != nil || len(folded) != 1 {
		t.Errorf("accent folding: %v (%d results), want 1", err, len(folded))
	}

	// A one-word query needs only that word.
	one, err := svc.Recall(RecallArgs{Query: "handbook", K: 3, MinTermCoverage: 2})
	if err != nil || len(one) != 2 {
		t.Errorf("one-word query: %v (%d results), want 2", err, len(one))
	}
}

func TestQueryTerms(t *testing.T) {
	got := queryTerms("Ok chat, vamos ver a Sessão do backend AND backend")
	want := []string{"sessao", "backend"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("queryTerms = %v, want %v", got, want)
	}
}

// TestService_Recall_coverageIgnoresCommonWords is the rc.10 field result:
// notes shared "corrigir", "sessão" and "outro" with nearly every prompt, so
// requiring two shared words filtered nothing. Only distinctive words count.
func TestService_Recall_coverageIgnoresCommonWords(t *testing.T) {
	svc, _ := setupServiceTest(t)
	for i := 0; i < 40; i++ {
		if _, err := svc.TopicWrite(TopicWriteArgs{
			Name: fmt.Sprintf("work log %d", i), Scope: "personal", Mode: "create",
			Body: "corrigir a sessão no outro ambiente",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := svc.TopicWrite(TopicWriteArgs{
			Name: fmt.Sprintf("estado %d", i), Scope: "personal", Mode: "create",
			Body: "corrigir a sessão; guardar o handbook no outro sítio",
		}); err != nil {
			t.Fatal(err)
		}
	}
	q := "faz o handbook de resposta para a sessão do outro pc corrigir isso"
	got, err := svc.Recall(RecallArgs{Query: q, K: 3, MinTermCoverage: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("notes sharing one distinctive word (handbook) plus common ones came back: %v", got)
	}

	// Control: a note sharing two distinctive words is found.
	if _, err := svc.TopicWrite(TopicWriteArgs{
		Name: "handbook de resposta", Scope: "personal", Mode: "create",
		Body: "Como escrever o handbook de resposta para o outro PC.",
	}); err != nil {
		t.Fatal(err)
	}
	got, err = svc.Recall(RecallArgs{Query: q, K: 3, MinTermCoverage: 2})
	if err != nil || len(got) != 1 || got[0].Title != "handbook de resposta" {
		t.Errorf("control: %v %+v", err, got)
	}

	// A prompt made only of common words recalls nothing.
	none, err := svc.Recall(RecallArgs{Query: "corrigir a sessão no outro", K: 3, MinTermCoverage: 2})
	if err != nil || len(none) != 0 {
		t.Errorf("all-common prompt: %v (%d results)", err, len(none))
	}
}
