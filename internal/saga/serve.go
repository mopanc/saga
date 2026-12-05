package saga

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Read-only views over the index for `saga serve`. None of them logs a
// lembrança: browsing your own memory is not the agent using it, and logging
// it would distort the usage history recall and curate rely on.

// ScopeCount is one layer scope and how many notes it holds.
type ScopeCount struct {
	Scope string `json:"scope"`
	Notes int    `json:"notes"`
}

// ScopeCounts lists every scope in the index, largest first.
func (s *Service) ScopeCounts() ([]ScopeCount, error) {
	rows, err := s.db.Query(`SELECT scope, COUNT(*) FROM topic_index GROUP BY scope ORDER BY COUNT(*) DESC, scope`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScopeCount
	for rows.Next() {
		var c ScopeCount
		if err := rows.Scan(&c.Scope, &c.Notes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TimelineItem is a note placed on a project's timeline.
type TimelineItem struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	Scope       string   `json:"scope"`
	CreatedAt   int64    `json:"created_at"`
	UpdatedAt   int64    `json:"updated_at"`
	Synonyms    []string `json:"synonyms,omitempty"`
	Injected30d int      `json:"injected_30d"`
	Uses30d     int      `json:"uses_30d"`
	Status      bool     `json:"status"`
}

// Timeline returns the notes of one scope in creation order, with their usage
// in the last 30 days. Notes without a creation date sort last.
func (s *Service) Timeline(scope string, now time.Time) ([]TimelineItem, error) {
	injected, uses, _, err := s.curateUsage(now)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
		SELECT id, title, type, scope, created_at, updated_at, synonyms
		FROM topic_index WHERE scope = ?
		ORDER BY CASE WHEN created_at > 0 THEN 0 ELSE 1 END, created_at, title`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TimelineItem
	for rows.Next() {
		var it TimelineItem
		var syn string
		if err := rows.Scan(&it.ID, &it.Title, &it.Type, &it.Scope, &it.CreatedAt, &it.UpdatedAt, &syn); err != nil {
			return nil, err
		}
		it.Synonyms = decodeStrings(syn)
		it.Injected30d, it.Uses30d = injected[it.ID], uses[it.ID]
		it.Status = stateTitleRe.MatchString(it.Title)
		out = append(out, it)
	}
	return out, rows.Err()
}

// RelatedByText returns up to k notes of the same scope that share the most
// distinctive words with the note's title and synonyms. Typed relations are
// rare in real stores; shared vocabulary is what links most notes.
func (s *Service) RelatedByText(id string, k int) ([]TopicSnippet, error) {
	var title, scope, syn string
	if err := s.db.QueryRow(`SELECT title, scope, synonyms FROM topic_index WHERE id = ?`, id).Scan(&title, &scope, &syn); err != nil {
		return nil, err
	}
	query := title + " " + strings.Join(decodeStrings(syn), " ")
	res, err := s.Recall(RecallArgs{Query: query, K: k + 1, Scope: scope})
	if err != nil {
		return nil, err
	}
	out := make([]TopicSnippet, 0, k)
	for _, r := range res {
		if r.ID != id && len(out) < k {
			out = append(out, r)
		}
	}
	return out, nil
}

// SearchAll runs recall over one scope, or every scope when scope is empty.
func (s *Service) SearchAll(query, scope string, k int) ([]TopicSnippet, error) {
	if scope != "" {
		return s.Recall(RecallArgs{Query: query, K: k, Scope: scope})
	}
	scopes, err := s.ScopeCounts()
	if err != nil {
		return nil, err
	}
	var out []TopicSnippet
	for _, sc := range scopes {
		r, err := s.Recall(RecallArgs{Query: query, K: k, Scope: sc.Scope})
		if err != nil {
			return nil, err
		}
		out = append(out, r...)
	}
	sortSnippets(out)
	if len(out) > k {
		out = out[:k]
	}
	return out, nil
}

func decodeStrings(s string) []string {
	var out []string
	_ = json.Unmarshal([]byte(s), &out)
	return out
}

func sortSnippets(l []TopicSnippet) {
	sort.SliceStable(l, func(i, j int) bool { return l[i].Score > l[j].Score })
}

// ProjectBrief is the at-a-glance summary of one scope: what it is about,
// where it stands, what was decided, what to watch. Field stores hold 200+
// notes per project; a timeline alone shows when things happened, not what
// the project is.
type ProjectBrief struct {
	Scope      string         `json:"scope"`
	Notes      int            `json:"notes"`
	FirstAt    int64          `json:"first_at"`
	UpdatedAt  int64          `json:"updated_at"`
	Themes     []BriefTheme   `json:"themes"`
	Status     *BriefNote     `json:"status"`
	Decisions  []BriefNote    `json:"decisions"`
	Watch      []BriefNote    `json:"watch"`
	MostUsed   []BriefNote    `json:"most_used"`
	Rules      []BriefNote    `json:"rules"`
	Months     []BriefMonth   `json:"months"`
	TypeCounts map[string]int `json:"type_counts"`
}

// BriefTheme is a word that recurs in this project's titles and synonyms more
// than in the rest of the store.
type BriefTheme struct {
	Term  string `json:"term"`
	Notes int    `json:"notes"`
}

// BriefNote is a note with a short excerpt of its body.
type BriefNote struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Type      string `json:"type"`
	UpdatedAt int64  `json:"updated_at"`
	CreatedAt int64  `json:"created_at"`
	Excerpt   string `json:"excerpt,omitempty"`
	Uses      int    `json:"uses,omitempty"`
}

// BriefMonth is one month of the project with its headline note.
type BriefMonth struct {
	Month    string         `json:"month"` // YYYY-MM, or "" for undated notes
	Notes    int            `json:"notes"`
	Headline BriefNote      `json:"headline"`
	Types    map[string]int `json:"types"`
}

// headlineRank orders note kinds by how much they say about a month.
var headlineRank = map[string]int{"decision": 5, "incident": 4, "investigation": 3, "runbook": 2, "policy": 2}

// ProjectBrief builds the brief for one scope.
func (s *Service) ProjectBrief(scope string, now time.Time) (*ProjectBrief, error) {
	items, err := s.Timeline(scope, now)
	if err != nil {
		return nil, err
	}
	b := &ProjectBrief{
		Scope: scope, Notes: len(items), TypeCounts: map[string]int{},
		Themes: []BriefTheme{}, Decisions: []BriefNote{}, Watch: []BriefNote{}, MostUsed: []BriefNote{}, Rules: []BriefNote{}, Months: []BriefMonth{},
	}
	if len(items) == 0 {
		return b, nil
	}
	superseded, err := s.supersededIDs()
	if err != nil {
		return nil, err
	}
	paths, err := s.pathsByID(scope)
	if err != nil {
		return nil, err
	}
	excerpt := func(id string) string { return noteExcerpt(paths[id], 240) }
	brief := func(it TimelineItem, withExcerpt bool) BriefNote {
		n := BriefNote{ID: it.ID, Title: it.Title, Type: it.Type, UpdatedAt: it.UpdatedAt, CreatedAt: it.CreatedAt, Uses: it.Uses30d + it.Injected30d}
		if withExcerpt {
			n.Excerpt = excerpt(it.ID)
		}
		return n
	}

	byUpdated := append([]TimelineItem(nil), items...)
	sort.SliceStable(byUpdated, func(i, j int) bool { return byUpdated[i].UpdatedAt > byUpdated[j].UpdatedAt })
	b.UpdatedAt = byUpdated[0].UpdatedAt
	for _, it := range items {
		if it.CreatedAt > 0 && (b.FirstAt == 0 || it.CreatedAt < b.FirstAt) {
			b.FirstAt = it.CreatedAt
		}
		b.TypeCounts[it.Type]++
	}

	// Prefer a living status note ("estado-qilo", "Status: ...") over the
	// latest dated handoff.
	for _, it := range byUpdated {
		if it.Type != "policy" && livingStatusRe.MatchString(it.Title) {
			n := brief(it, true)
			b.Status = &n
			break
		}
	}
	for _, it := range byUpdated {
		switch {
		case it.Status && b.Status == nil && it.Type != "policy":
			n := brief(it, true)
			b.Status = &n
		case it.Type == "decision" && !superseded[it.ID] && len(b.Decisions) < 6:
			b.Decisions = append(b.Decisions, brief(it, true))
		case (it.Type == "incident" || it.Type == "investigation") && len(b.Watch) < 5:
			b.Watch = append(b.Watch, brief(it, true))
		case (it.Type == "policy" || it.Type == "convention") && len(b.Rules) < 8:
			b.Rules = append(b.Rules, brief(it, false))
		}
	}

	byUse := append([]TimelineItem(nil), items...)
	sort.SliceStable(byUse, func(i, j int) bool {
		return byUse[i].Uses30d*3+byUse[i].Injected30d > byUse[j].Uses30d*3+byUse[j].Injected30d
	})
	for _, it := range byUse {
		if it.Uses30d+it.Injected30d == 0 || len(b.MostUsed) == 5 {
			break
		}
		b.MostUsed = append(b.MostUsed, brief(it, false))
	}

	months := map[string]*BriefMonth{}
	var order []string
	for _, it := range items {
		k := ""
		if it.CreatedAt > 0 {
			k = time.UnixMilli(it.CreatedAt).Format("2006-01")
		}
		m := months[k]
		if m == nil {
			m = &BriefMonth{Month: k, Types: map[string]int{}}
			months[k] = m
			order = append(order, k)
		}
		m.Notes++
		m.Types[it.Type]++
		if m.Notes == 1 || headlineScore(it) > headlineScore(TimelineItem{ID: m.Headline.ID, Type: m.Headline.Type, Uses30d: m.Headline.Uses}) {
			m.Headline = brief(it, false)
		}
	}
	for _, k := range order {
		b.Months = append(b.Months, *months[k])
	}

	if b.Themes, err = s.projectThemes(scope, items); err != nil {
		return nil, err
	}
	return b, nil
}

// themeNoise are words that describe the kind of note, not the project.
var themeNoise = map[string]bool{
	"handoff": true, "estado": true, "status": true, "retomar": true, "stopped": true, "parámos": true, "paramos": true,
	"notes": true, "notas": true, "revision": true, "revisao": true, "follow": true, "open": true, "points": true,
	"pendentes": true, "sessao": true, "session": true, "next": true, "steps": true, "plano": true, "plan": true,
	"decisao": true, "decisoes": true, "decision": true, "where": true, "work": true, "state": true,
}

func headlineScore(it TimelineItem) int {
	return headlineRank[it.Type]*100 + it.Uses30d + it.Injected30d
}

// projectThemes finds the words that characterise a scope: present in at
// least three of its notes' titles and synonyms, and rarer in the rest of
// the store.
func (s *Service) projectThemes(scope string, items []TimelineItem) ([]BriefTheme, error) {
	inScope := map[string]int{}
	scopeWords := map[string]bool{}
	for _, w := range splitTokens(strings.TrimPrefix(scope, "project:")) {
		scopeWords[foldToken(w)] = true
	}
	for _, it := range items {
		seen := map[string]bool{}
		for _, tok := range splitTokens(it.Title + " " + strings.Join(it.Synonyms, " ")) {
			f := foldToken(tok)
			if len([]rune(f)) < 4 || isStopword(f) || scopeWords[f] || seen[f] || isNumeric(f) || themeNoise[f] {
				continue
			}
			seen[f] = true
			inScope[f]++
		}
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM topic_index`).Scan(&total); err != nil {
		return nil, err
	}
	type cand struct {
		term  string
		n     int
		score float64
	}
	var cands []cand
	for t, n := range inScope {
		if n < 3 {
			continue
		}
		var df int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM topic_fts WHERE topic_fts MATCH ?`, `"`+t+`"`).Scan(&df); err != nil {
			return nil, err
		}
		if df == 0 {
			df = n
		}
		cands = append(cands, cand{t, n, float64(n) * math.Log(float64(total+1)/float64(df))})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	out := []BriefTheme{}
	for _, c := range cands {
		if len(out) == 10 {
			break
		}
		out = append(out, BriefTheme{Term: c.term, Notes: c.n})
	}
	return out, nil
}

// ThemeNoteIDs returns the ids of a scope's notes that contain term.
func (s *Service) ThemeNoteIDs(scope, term string) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT t.id FROM topic_fts JOIN topic_index t ON t.id = topic_fts.id
		WHERE topic_fts MATCH ? AND t.scope = ?`, `"`+foldToken(term)+`"`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Service) supersededIDs() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT target_id FROM topic_relation WHERE op = 'supersedes'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (s *Service) pathsByID(scope string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT id, file_path FROM topic_index WHERE scope = ?`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

var livingStatusRe = regexp.MustCompile(`(?i)^(estado|status)\b|[-_ ](estado|status)$|^estado-`)

var (
	excerptSkipRe = regexp.MustCompile(`^(#|_scope=|synonyms:|---|\||` + "```" + `|>)`)
	mdNoiseRe     = regexp.MustCompile("[*`_]{1,2}")
)

// noteExcerpt returns the first prose paragraph of a note, cut at a sentence
// or word boundary near max characters.
func noteExcerpt(path string, max int) string {
	content, err := os.ReadFile(path) // #nosec G304 -- path from saga's own index
	if err != nil {
		return ""
	}
	t, err := ParseTopic(content)
	if err != nil {
		return ""
	}
	for _, para := range strings.Split(t.Body, "\n\n") {
		p := strings.TrimSpace(para)
		if p == "" || excerptSkipRe.MatchString(p) {
			continue
		}
		p = strings.Join(strings.Fields(mdNoiseRe.ReplaceAllString(p, "")), " ")
		p = strings.TrimLeft(p, "-• ")
		if len([]rune(p)) <= max {
			return p
		}
		r := []rune(p)[:max]
		cut := string(r)
		if i := strings.LastIndexAny(cut, ".;!?"); i > max/2 {
			return cut[:i+1]
		}
		if i := strings.LastIndex(cut, " "); i > 0 {
			return cut[:i] + "…"
		}
		return cut + "…"
	}
	return ""
}

func isNumeric(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
