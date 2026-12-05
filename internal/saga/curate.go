package saga

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// CurateOptions configures a curation report.
type CurateOptions struct {
	// ClaudeMDPath, when set, is compared against identity and rule notes to
	// find notes that repeat what the agent already reads at startup.
	ClaudeMDPath string
	// Now is the reference time; zero means time.Now().
	Now time.Time
}

// CurateReport is a read-only review of the whole index: every layer the
// index has seen, not only the layers active in the current directory. It
// proposes; it changes nothing.
type CurateReport struct {
	GeneratedAt   time.Time         `json:"generated_at"`
	Totals        CurateTotals      `json:"totals"`
	StaleState    []CurateNote      `json:"stale_state"`
	Oversized     []CurateNote      `json:"oversized"`
	Duplicates    [][]CurateNote    `json:"duplicates"`
	InClaudeMD    []CurateNote      `json:"in_claude_md"`
	RuleTriggers  []CurateRule      `json:"rule_triggers"`
	NeverUsed     []CurateNote      `json:"never_used"`
	TopInjected   []CurateNote      `json:"top_injected_30d"`
	Layers        []CurateLayer     `json:"layers"`
	Integrity     CurateIntegrity   `json:"integrity"`
	Unindexed     []CurateUnindexed `json:"unindexed"`
	ClaudeMDUsed  string            `json:"claude_md,omitempty"`
	AlwaysOnBytes map[string]int    `json:"always_on_bytes"`
	Notes         map[string]string `json:"notes,omitempty"`
}

// CurateTotals counts notes by type and by scope.
type CurateTotals struct {
	Notes   int            `json:"notes"`
	ByType  map[string]int `json:"by_type"`
	ByScope map[string]int `json:"by_scope"`
}

// CurateNote is one note in a report section, with the facts that put it there.
type CurateNote struct {
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	Scope         string  `json:"scope"`
	Type          string  `json:"type"`
	Path          string  `json:"path"`
	Bytes         int     `json:"bytes,omitempty"`
	Sections      int     `json:"sections,omitempty"`
	UpdatedDays   int     `json:"updated_days_ago"`
	Injected30d   int     `json:"injected_30d,omitempty"`
	ModelUses30d  int     `json:"model_uses_30d,omitempty"`
	ClaudeOverlap float64 `json:"claude_md_overlap,omitempty"`
	// TargetOf lists relations other notes hold to this one ("@supersedes
	// from <title>"). Archiving such a note leaves the source's relation
	// dangling, which saga lint reports.
	TargetOf []string `json:"target_of,omitempty"`
}

// CurateUnindexed is a note file in a layer that the index does not hold.
type CurateUnindexed struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// CurateRule is a policy without triggers whose text names an action, with
// the triggers that would let `saga guard` deliver it at that moment.
type CurateRule struct {
	CurateNote
	Suggested []string `json:"suggested_triggers"`
}

// CurateLayer is a project scope and the directories its notes live in.
type CurateLayer struct {
	Scope string   `json:"scope"`
	Roots []string `json:"roots"`
	Notes int      `json:"notes"`
	Issue string   `json:"issue,omitempty"`
}

// CurateIntegrity lists index entries that no longer match the disk.
type CurateIntegrity struct {
	MissingFiles      []CurateNote `json:"missing_files"`
	ZeroCreatedAt     []CurateNote `json:"zero_created_at"`
	OrphanLembrancas  int          `json:"orphan_lembranca_rows"`
	OrphanTopicGroups int          `json:"orphan_topic_ids"`
}

const (
	staleStateDays      = 30
	liveStateDays       = 7
	neverUsedDays       = 60
	duplicateJaccard    = 0.8
	claudeMDOverlapFlag = 0.6
	day                 = 24 * time.Hour
)

var (
	// stateTitleRe marks notes that record where work stood at a moment:
	// handoffs, "where we left off", status snapshots. They are true when
	// written and mislead later, yet keep matching the project's words.
	//
	// "estado" and "status" alone are not enough: field titles used them in a
	// technical sense ("byte de estado", "estado por socket", "mapa de
	// estados"). They count when they open the title or are followed by a
	// date or "a"/"em"/"real".
	stateTitleRe = regexp.MustCompile(`(?i)(\b(handoff|hand-off|retomar|onde param\w*|onde parámos|where we left|wip|work state|next steps|ponto de situa\w*)\b|^(estado|status)\b|\b(estado|status) (a|em|real|as of|on) |\b(estado|status) \(?20\d\d|[-_ ](estado|status)$)`)
	dateRe       = regexp.MustCompile(`\b20\d\d-\d\d-\d\d\b`)

	// actionTriggers maps wording in a rule's title or synonyms to the guard
	// triggers that would deliver it when the action happens. Bodies are not
	// searched: they mention actions in passing ("fixed in PR 96"). These are
	// suggestions for a human to confirm, not rules applied automatically.
	// Every pattern opens with * so a chained command ("cd x && git commit")
	// matches too.
	actionTriggers = []struct {
		re       *regexp.Regexp
		triggers []string
	}{
		{regexp.MustCompile(`(?i)\bcommits?\b`), []string{"Bash(*git commit*)"}},
		{regexp.MustCompile(`(?i)\bpush\b`), []string{"Bash(*git push*)"}},
		{regexp.MustCompile(`(?i)\b(pull requests?|PRs|gh pr)\b`), []string{"Bash(*gh pr create*)"}},
		{regexp.MustCompile(`(?i)\bmerge\b`), []string{"Bash(*gh pr merge*)", "Bash(*git merge*)"}},
		{regexp.MustCompile(`(?i)\b(npm|pnpm|yarn) publish\b`), []string{"Bash(*npm publish*)"}},
		{regexp.MustCompile(`(?i)\brm -rf\b`), []string{"Bash(*rm -rf*)"}},
		{regexp.MustCompile(`(?i)\b(git tag|release tags?)\b`), []string{"Bash(*git tag*)"}},
		{regexp.MustCompile(`(?i)\bdeploy\b`), []string{"Bash(*deploy*)"}},
	}
)

type curateRow struct {
	id, scope, typ, title, path, triggers, synonyms string
	createdAt, updatedAt                            int64
}

// CurateReport builds the report. Read-only: it queries the index and reads
// note files, and writes nothing.
func (s *Service) CurateReport(opts CurateOptions) (*CurateReport, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	rows, err := s.db.Query(`SELECT id, scope, type, title, file_path, triggers, synonyms, created_at, updated_at FROM topic_index ORDER BY scope, title`)
	if err != nil {
		return nil, fmt.Errorf("query index: %w", err)
	}
	var all []curateRow
	for rows.Next() {
		var r curateRow
		if err := rows.Scan(&r.id, &r.scope, &r.typ, &r.title, &r.path, &r.triggers, &r.synonyms, &r.createdAt, &r.updatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	injected, modelUses, everUsed, err := s.curateUsage(now)
	if err != nil {
		return nil, err
	}

	rep := &CurateReport{
		GeneratedAt:   now.UTC(),
		Totals:        CurateTotals{Notes: len(all), ByType: map[string]int{}, ByScope: map[string]int{}},
		AlwaysOnBytes: map[string]int{},
	}

	var claudeTokens map[string]bool
	if opts.ClaudeMDPath != "" {
		if data, err := os.ReadFile(opts.ClaudeMDPath); err == nil { // #nosec G304 -- path given by the user on the command line
			claudeTokens = tokenSet(string(data))
			rep.ClaudeMDUsed = opts.ClaudeMDPath
		} else {
			rep.Notes = map[string]string{"claude_md": "could not read " + opts.ClaudeMDPath + ": " + err.Error()}
		}
	}

	byTitle := map[string][]CurateNote{}
	titleTok := make([]map[string]bool, len(all))
	notes := make([]CurateNote, len(all))
	layerRoots := map[string]map[string]bool{}
	layerCount := map[string]int{}

	for i, r := range all {
		rep.Totals.ByType[r.typ]++
		rep.Totals.ByScope[r.scope]++
		n := CurateNote{
			ID: r.id, Title: r.title, Scope: r.scope, Type: r.typ, Path: r.path,
			UpdatedDays:  int(now.Sub(time.UnixMilli(r.updatedAt)) / day),
			Injected30d:  injected[r.id],
			ModelUses30d: modelUses[r.id],
		}
		content, readErr := os.ReadFile(r.path) // #nosec G304 -- path from saga's own index
		if readErr != nil {
			rep.Integrity.MissingFiles = append(rep.Integrity.MissingFiles, n)
			notes[i] = n
			continue
		}
		body := string(content)
		if t, err := ParseTopic(content); err == nil {
			body = t.Body
		}
		n.Bytes = len(body)
		n.Sections = strings.Count("\n"+body, "\n## ")
		notes[i] = n

		if r.createdAt <= 0 {
			rep.Integrity.ZeroCreatedAt = append(rep.Integrity.ZeroCreatedAt, n)
		}
		if r.typ == "profile" || r.typ == "preference" || r.typ == "policy" {
			rep.AlwaysOnBytes[r.typ] += n.Bytes
		}

		// Stale state: a dated status note, or any status note untouched for a month.
		// A dated status note still being updated is live; leave it alone.
		if stateTitleRe.MatchString(r.title) &&
			(n.UpdatedDays >= staleStateDays || (dateRe.MatchString(r.title) && n.UpdatedDays >= liveStateDays)) {
			rep.StaleState = append(rep.StaleState, n)
		}
		if utf8.RuneCountInString(body) > MaxTopicBodyChars {
			rep.Oversized = append(rep.Oversized, n)
		}
		if !everUsed[r.id] && n.UpdatedDays >= neverUsedDays {
			rep.NeverUsed = append(rep.NeverUsed, n)
		}

		// Notes the agent already reads in CLAUDE.md at startup.
		if claudeTokens != nil && (r.typ == "preference" || r.typ == "policy" || r.typ == "profile") {
			if ov := overlap(r.title+"\n"+firstChars(body, 600), claudeTokens); ov >= claudeMDOverlapFlag {
				c := n
				c.ClaudeOverlap = ov
				rep.InClaudeMD = append(rep.InClaudeMD, c)
			}
		}

		// Rules that name an action but have no triggers.
		if r.typ == "policy" {
			var syn []string
			_ = json.Unmarshal([]byte(r.synonyms), &syn)
			var trig []string
			_ = json.Unmarshal([]byte(r.triggers), &trig)
			if len(trig) == 0 {
				if sug := suggestTriggers(r.title + "\n" + strings.Join(syn, "\n")); len(sug) > 0 {
					rep.RuleTriggers = append(rep.RuleTriggers, CurateRule{CurateNote: n, Suggested: sug})
				}
			}
		}

		key := foldToken(strings.Join(splitTokens(r.title), " "))
		byTitle[key] = append(byTitle[key], n)
		titleTok[i] = titleTokens(r.title)

		if strings.HasPrefix(r.scope, "project:") {
			root := layerRoot(r.path)
			if layerRoots[r.scope] == nil {
				layerRoots[r.scope] = map[string]bool{}
			}
			layerRoots[r.scope][root] = true
			layerCount[r.scope]++
		}
	}

	targets, err := s.relationTargets()
	if err != nil {
		return nil, err
	}
	for i := range notes {
		notes[i].TargetOf = targets[notes[i].ID]
	}
	withTargets := func(l []CurateNote) {
		for i := range l {
			l[i].TargetOf = targets[l[i].ID]
		}
	}
	withTargets(rep.StaleState)
	withTargets(rep.NeverUsed)
	withTargets(rep.InClaudeMD)

	// Duplicates: identical titles first, then near-identical ones.
	seen := map[string]bool{}
	for _, group := range byTitle {
		if len(group) > 1 {
			rep.Duplicates = append(rep.Duplicates, group)
			for _, g := range group {
				seen[g.ID] = true
			}
		}
	}
	for i := range all {
		if seen[notes[i].ID] || titleTok[i] == nil {
			continue
		}
		for j := i + 1; j < len(all); j++ {
			if seen[notes[j].ID] || titleTok[j] == nil {
				continue
			}
			if jaccard(titleTok[i], titleTok[j]) >= duplicateJaccard {
				rep.Duplicates = append(rep.Duplicates, []CurateNote{notes[i], notes[j]})
				seen[notes[i].ID], seen[notes[j].ID] = true, true
				break
			}
		}
	}
	sort.Slice(rep.Duplicates, func(i, j int) bool { return rep.Duplicates[i][0].Title < rep.Duplicates[j][0].Title })
	for _, g := range rep.Duplicates {
		withTargets(g)
	}

	// Top injected over the last 30 days.
	ranked := append([]CurateNote(nil), notes...)
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].Injected30d > ranked[j].Injected30d })
	for _, n := range ranked {
		if n.Injected30d == 0 || len(rep.TopInjected) == 15 {
			break
		}
		rep.TopInjected = append(rep.TopInjected, n)
	}

	rep.Layers = curateLayers(layerRoots, layerCount)
	if rep.Unindexed, err = s.curateUnindexed(all); err != nil {
		return nil, err
	}

	orphans, err := s.db.OrphanedLembrancas()
	if err == nil {
		rep.Integrity.OrphanTopicGroups = len(orphans)
		for _, o := range orphans {
			rep.Integrity.OrphanLembrancas += o.Count
		}
	}

	bySize := func(l []CurateNote) {
		sort.SliceStable(l, func(i, j int) bool { return l[i].Bytes > l[j].Bytes })
	}
	bySize(rep.Oversized)
	sort.SliceStable(rep.StaleState, func(i, j int) bool { return rep.StaleState[i].Injected30d > rep.StaleState[j].Injected30d })
	sort.SliceStable(rep.InClaudeMD, func(i, j int) bool { return rep.InClaudeMD[i].ClaudeOverlap > rep.InClaudeMD[j].ClaudeOverlap })
	return rep, nil
}

// curateUsage returns, per topic: hook injections in the last 30 days,
// model-initiated uses (recall, topic_read) in the last 30 days, and whether
// the topic has any lembrança at all.
func (s *Service) curateUsage(now time.Time) (injected, modelUses map[string]int, everUsed map[string]bool, err error) {
	injected, modelUses, everUsed = map[string]int{}, map[string]int{}, map[string]bool{}
	since := now.Add(-30 * day).UnixMilli()
	rows, err := s.db.Query(`
		SELECT topic_id,
		       SUM(CASE WHEN kind = 'hook' AND triggered_at >= ? THEN 1 ELSE 0 END),
		       SUM(CASE WHEN kind IN ('recall','topic_read') AND triggered_at >= ? THEN 1 ELSE 0 END)
		FROM lembranca GROUP BY topic_id`, since, since)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query lembranca: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var h, m int
		if err := rows.Scan(&id, &h, &m); err != nil {
			return nil, nil, nil, err
		}
		injected[id], modelUses[id], everUsed[id] = h, m, true
	}
	return injected, modelUses, everUsed, rows.Err()
}

func curateLayers(roots map[string]map[string]bool, counts map[string]int) []CurateLayer {
	var out []CurateLayer
	var allRoots []string
	for _, set := range roots {
		for r := range set {
			allRoots = append(allRoots, r)
		}
	}
	for scope, set := range roots {
		l := CurateLayer{Scope: scope, Notes: counts[scope]}
		for r := range set {
			l.Roots = append(l.Roots, r)
		}
		sort.Strings(l.Roots)
		switch {
		case len(l.Roots) > 1:
			l.Issue = "one scope, several directories"
		default:
			for _, other := range allRoots {
				if other != l.Roots[0] && strings.HasPrefix(other, l.Roots[0]+string(filepath.Separator)) {
					l.Issue = "contains another layer: " + other
					break
				}
			}
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Scope < out[j].Scope })
	return out
}

// layerRoot returns the directory that holds the .saga folder for a note path,
// or the note's directory when there is no .saga component.
func layerRoot(path string) string {
	sep := string(filepath.Separator)
	if i := strings.LastIndex(path, sep+".saga"+sep); i >= 0 {
		return path[:i]
	}
	return filepath.Dir(path)
}

func suggestTriggers(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range actionTriggers {
		if a.re.MatchString(text) {
			for _, t := range a.triggers {
				if !seen[t] {
					seen[t] = true
					out = append(out, t)
				}
			}
		}
	}
	return out
}

// tokenSet returns the folded tokens of text.
func tokenSet(text string) map[string]bool {
	set := map[string]bool{}
	for _, t := range splitTokens(text) {
		set[foldToken(t)] = true
	}
	return set
}

// overlap is the share of a note's distinctive words (four letters or more,
// not stopwords) that also appear in ref.
func overlap(text string, ref map[string]bool) float64 {
	distinct := map[string]bool{}
	for _, t := range splitTokens(text) {
		if len([]rune(t)) < 4 || isStopword(t) {
			continue
		}
		distinct[foldToken(t)] = true
	}
	if len(distinct) < 5 {
		return 0 // too little text to judge
	}
	hit := 0
	for t := range distinct {
		if ref[t] {
			hit++
		}
	}
	return float64(hit) / float64(len(distinct))
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for t := range a {
		if b[t] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

func firstChars(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return TrimToRuneBoundary(s[:n])
}

// relationTargets maps a topic id to the relations other notes hold to it.
func (s *Service) relationTargets() (map[string][]string, error) {
	rows, err := s.db.Query(`
		SELECT r.target_id, r.op, COALESCE(t.title, r.source_id)
		FROM topic_relation r LEFT JOIN topic_index t ON t.id = r.source_id
		ORDER BY r.target_id, r.op`)
	if err != nil {
		return nil, fmt.Errorf("query relations: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var target, op, source string
		if err := rows.Scan(&target, &op, &source); err != nil {
			return nil, err
		}
		out[target] = append(out[target], "@"+op+" from "+source)
	}
	return out, rows.Err()
}

// curateUnindexed walks every known layer's notes directory and reports note
// files the index does not hold, with the likely reason. Field store
// (2026-12): three notes shared a (scope, title) with another file; the index
// keeps one, and when that one was archived the other surfaced unannounced.
func (s *Service) curateUnindexed(all []curateRow) ([]CurateUnindexed, error) {
	indexed := map[string]bool{}
	byScopeTitle := map[string]string{}
	for _, r := range all {
		indexed[canonicalPath(r.path)] = true
		byScopeTitle[r.scope+"\x00"+r.title] = r.path
	}
	dirs, err := s.db.KnownProjectDirs()
	if err != nil {
		return nil, err
	}
	var layers []Layer
	seen := map[string]bool{}
	add := func(found []Layer) {
		for _, l := range found {
			if !seen[l.NotesDir] {
				seen[l.NotesDir] = true
				layers = append(layers, l)
			}
		}
	}
	if found, err := s.resolver.Resolve(s.cwd); err == nil {
		add(found)
	}
	for _, d := range dirs {
		if found, err := s.resolver.Resolve(d); err == nil {
			add(found)
		}
	}

	var out []CurateUnindexed
	for _, l := range layers {
		_ = filepath.WalkDir(l.NotesDir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") || strings.EqualFold(d.Name(), "README.md") {
				return nil
			}
			if indexed[canonicalPath(path)] {
				return nil
			}
			content, err := os.ReadFile(path) // #nosec G304 -- path is inside a layer's notes directory
			if err != nil {
				out = append(out, CurateUnindexed{Path: path, Reason: "unreadable: " + err.Error()})
				return nil
			}
			t, err := ParseTopic(content)
			switch {
			case err != nil:
				out = append(out, CurateUnindexed{Path: path, Reason: "invalid frontmatter: " + err.Error()})
			case byScopeTitle[l.Scope+"\x00"+t.Title] != "":
				out = append(out, CurateUnindexed{Path: path, Reason: "same title as " + byScopeTitle[l.Scope+"\x00"+t.Title] + " (the index keeps one per scope and title)"})
			default:
				out = append(out, CurateUnindexed{Path: path, Reason: "not indexed yet: run saga reindex --all"})
			}
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// canonicalPath resolves symlinks when it can, so a note reached through a
// linked layer compares equal to its real path.
func canonicalPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}
