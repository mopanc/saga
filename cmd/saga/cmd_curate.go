package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mopanc/saga/internal/saga"
)

// curateRowLimit caps the rows printed per section in markdown; JSON output
// carries everything.
const curateRowLimit = 25

func runCurate(args []string) error {
	fs := flag.NewFlagSet("curate", flag.ExitOnError)
	home, _ := os.UserHomeDir()
	defaultClaudeMD := filepath.Join(home, ".claude", "CLAUDE.md")
	claudeMD := fs.String("claude-md", defaultClaudeMD, "CLAUDE.md to compare identity and rule notes against (empty to skip)")
	format := fs.String("format", "md", "output format: md or json")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, `saga curate — read-only review of the whole store, with proposals.

Reports dated status notes that keep being injected, notes over the size cap,
duplicate titles, identity and rule notes that repeat CLAUDE.md, rules that
name an action but have no triggers (with suggested triggers), notes never
used, project layers living in more than one directory, and index entries
that no longer match the disk.

It changes nothing. Act on it by editing the notes, then run saga reindex.`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *format != "md" && *format != "json" {
		return fmt.Errorf("--format must be md or json")
	}
	if *claudeMD != "" {
		if _, err := os.Stat(*claudeMD); err != nil {
			*claudeMD = ""
		}
	}

	cfg, err := saga.LoadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	db, err := saga.OpenDB(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer db.Close()
	cwd, _ := os.Getwd()
	rep, err := saga.NewService(db, cfg, cwd).CurateReport(saga.CurateOptions{ClaudeMDPath: *claudeMD})
	if err != nil {
		return err
	}

	if *format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	writeCurateMarkdown(os.Stdout, rep)
	return nil
}

func writeCurateMarkdown(w io.Writer, r *saga.CurateReport) {
	fmt.Fprintf(w, "# saga curate report (%s)\n\n", r.GeneratedAt.Format("2006-01-02 15:04 MST"))
	fmt.Fprintln(w, "Read-only. Nothing was changed. Act on a proposal by editing the note, then `saga reindex`.")
	fmt.Fprintln(w)

	fmt.Fprintf(w, "## Totals\n\n%d notes.\n\n", r.Totals.Notes)
	fmt.Fprintf(w, "By type: %s\n\n", joinCounts(r.Totals.ByType))
	fmt.Fprintf(w, "By scope: %s\n\n", joinCounts(r.Totals.ByScope))
	fmt.Fprintf(w, "Always-on body size: profile %s, preference %s, policy %s.\n\n",
		kb(r.AlwaysOnBytes["profile"]), kb(r.AlwaysOnBytes["preference"]), kb(r.AlwaysOnBytes["policy"]))

	section := func(title, why string, n int) bool {
		fmt.Fprintf(w, "## %s (%d)\n\n%s\n\n", title, n, why)
		if n == 0 {
			fmt.Fprintln(w, "Nothing found.")
			fmt.Fprintln(w)
			return false
		}
		return true
	}
	more := func(n int) {
		if n > curateRowLimit {
			fmt.Fprintf(w, "\n…and %d more (`--format json` lists all).\n", n-curateRowLimit)
		}
		fmt.Fprintln(w)
	}

	if section("Stale status notes",
		"Handoffs and status snapshots that are dated or untouched for 30+ days. True when written, misleading now, and they keep matching the project's words. Proposal: archive, or replace with one current status note per project.",
		len(r.StaleState)) {
		fmt.Fprintln(w, "| Injected 30d | Updated (days ago) | Scope | Title |")
		fmt.Fprintln(w, "|---|---|---|---|")
		for i, n := range r.StaleState {
			if i == curateRowLimit {
				break
			}
			fmt.Fprintf(w, "| %d | %d | %s | %s%s |\n", n.Injected30d, n.UpdatedDays, n.Scope, cell(n.Title), targetWarning(n))
		}
		more(len(r.StaleState))
	}

	if section("Notes over the size cap",
		fmt.Sprintf("Bodies over %d characters (the topic_write cap). Recall can only show the start. Proposal: split by section into narrower notes.", saga.MaxTopicBodyChars),
		len(r.Oversized)) {
		fmt.Fprintln(w, "| Size | Sections | Scope | Title |")
		fmt.Fprintln(w, "|---|---|---|---|")
		for i, n := range r.Oversized {
			if i == curateRowLimit {
				break
			}
			fmt.Fprintf(w, "| %s | %d | %s | %s |\n", kb(n.Bytes), n.Sections, n.Scope, cell(n.Title))
		}
		more(len(r.Oversized))
	}

	if section("Duplicate titles",
		"Same or near-identical titles, often the same note in a personal and a project layer. Proposal: keep one, in the layer it belongs to.",
		len(r.Duplicates)) {
		for i, g := range r.Duplicates {
			if i == curateRowLimit {
				break
			}
			var parts []string
			for _, n := range g {
				parts = append(parts, fmt.Sprintf("`%s` %s%s", n.Scope, cell(n.Title), targetWarning(n)))
			}
			fmt.Fprintf(w, "- %s\n", strings.Join(parts, " / "))
		}
		more(len(r.Duplicates))
	}

	why := "Identity and rule notes whose distinctive words mostly appear in CLAUDE.md, which the agent already reads at startup. Proposal: keep the rule in one place."
	if r.ClaudeMDUsed == "" {
		why += " Skipped: no CLAUDE.md found (pass --claude-md)."
	} else {
		why += " Compared with " + r.ClaudeMDUsed + "."
	}
	if section("Repeated in CLAUDE.md", why, len(r.InClaudeMD)) {
		fmt.Fprintln(w, "| Overlap | Type | Title |")
		fmt.Fprintln(w, "|---|---|---|")
		for i, n := range r.InClaudeMD {
			if i == curateRowLimit {
				break
			}
			fmt.Fprintf(w, "| %.0f%% | %s | %s%s |\n", n.ClaudeOverlap*100, n.Type, cell(n.Title), targetWarning(n))
		}
		more(len(r.InClaudeMD))
	}

	if section("Rules that could be delivered by saga guard",
		"Policies with no `triggers` whose title or synonyms name an action. With triggers, `saga guard` delivers the rule when the action happens, and it leaves the session catalogue. Suggestions only: confirm each against the rule.",
		len(r.RuleTriggers)) {
		fmt.Fprintln(w, "| Scope | Rule | Suggested triggers |")
		fmt.Fprintln(w, "|---|---|---|")
		for i, n := range r.RuleTriggers {
			if i == curateRowLimit {
				break
			}
			fmt.Fprintf(w, "| %s | %s | `%s` |\n", n.Scope, cell(n.Title), strings.Join(n.Suggested, "`, `"))
		}
		more(len(r.RuleTriggers))
	}

	if section("Never used",
		"No lembrança of any kind (never injected, recalled or read) and not updated for 60+ days. Proposal: delete, or improve the title and synonyms if it should be found.",
		len(r.NeverUsed)) {
		for i, n := range r.NeverUsed {
			if i == curateRowLimit {
				break
			}
			fmt.Fprintf(w, "- `%s` %s (%s, %d days)%s\n", n.Scope, cell(n.Title), n.Type, n.UpdatedDays, targetWarning(n))
		}
		more(len(r.NeverUsed))
	}

	if section("Most injected in the last 30 days",
		"For context: injections versus times the agent chose to recall or read the note.",
		len(r.TopInjected)) {
		fmt.Fprintln(w, "| Injected | Model uses | Scope | Type | Title |")
		fmt.Fprintln(w, "|---|---|---|---|---|")
		for _, n := range r.TopInjected {
			fmt.Fprintf(w, "| %d | %d | %s | %s | %s |\n", n.Injected30d, n.ModelUses30d, n.Scope, n.Type, cell(n.Title))
		}
		fmt.Fprintln(w)
	}

	var issues []saga.CurateLayer
	for _, l := range r.Layers {
		if l.Issue != "" {
			issues = append(issues, l)
		}
	}
	if section("Project layers with a problem",
		fmt.Sprintf("%d project layers in the index. Listed: a scope whose notes live in several directories, or a layer directory that contains another.", len(r.Layers)),
		len(issues)) {
		for _, l := range issues {
			fmt.Fprintf(w, "- `%s` (%d notes): %s. Directories: %s\n", l.Scope, l.Notes, l.Issue, strings.Join(l.Roots, ", "))
		}
		fmt.Fprintln(w)
	}

	if section("Note files the index does not hold",
		"Files in a layer that are not in the index, with the likely reason. Two files with the same title in one scope: the index keeps one, and the other appears when the first is archived. Proposal: merge or retitle.",
		len(r.Unindexed)) {
		for i, u := range r.Unindexed {
			if i == curateRowLimit {
				break
			}
			fmt.Fprintf(w, "- %s: %s\n", u.Path, u.Reason)
		}
		more(len(r.Unindexed))
	}

	in := r.Integrity
	fmt.Fprintf(w, "## Index integrity\n\n")
	fmt.Fprintf(w, "- Indexed notes whose file is gone: %d\n", len(in.MissingFiles))
	for _, n := range in.MissingFiles {
		fmt.Fprintf(w, "  - `%s` %s (%s)\n", n.Scope, cell(n.Title), n.Path)
	}
	fmt.Fprintf(w, "- Notes with no creation date: %d\n", len(in.ZeroCreatedAt))
	for _, n := range in.ZeroCreatedAt {
		fmt.Fprintf(w, "  - `%s` %s\n", n.Scope, cell(n.Title))
	}
	fmt.Fprintf(w, "- Lembrança history of topics not in the index: %d rows across %d topic ids (`saga gc` reviews them)\n", in.OrphanLembrancas, in.OrphanTopicGroups)
	if len(in.MissingFiles) > 0 {
		fmt.Fprintln(w, "\nMissing files leave the index on the next `saga reindex`.")
	}
}

// targetWarning flags a note other notes point at: archiving it leaves their
// relation dangling.
func targetWarning(n saga.CurateNote) string {
	if len(n.TargetOf) == 0 {
		return ""
	}
	return " (**target of " + cell(strings.Join(n.TargetOf, "; ")) + ": archiving it breaks that relation**)"
}

func joinCounts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] || (m[keys[i]] == m[keys[j]] && keys[i] < keys[j]) })
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func kb(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}

// cell keeps a title from breaking a markdown table.
func cell(s string) string {
	return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s)
}
