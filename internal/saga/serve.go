package saga

import (
	"encoding/json"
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
