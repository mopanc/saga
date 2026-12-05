package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mopanc/saga/internal/saga"
)

//go:embed serve_ui.html
var serveUI []byte

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	port := fs.Int("port", 7531, "port on 127.0.0.1")
	open := fs.Bool("open", true, "open the page in the default browser")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, `saga serve — browse your memory in a local web page.

Pick a project and read its story on a timeline: decisions, incidents, status
notes and knowledge, month by month. Open a note to read it and follow the
notes it relates to. Search across everything.

Read-only and local: it listens on 127.0.0.1 only, changes nothing, and does
not count as the agent using a note.`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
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
	svc := saga.NewService(db, cfg, cwd)

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(*port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	url := "http://" + addr + "/"
	fmt.Printf("saga serve: %s (Ctrl+C to stop)\n", url)
	if *open {
		openBrowser(url)
	}
	srv := &http.Server{
		Handler:           serveHandler(svc, *port),
		ReadHeaderTimeout: 5 * time.Second,
	}
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// serveHandler wires the page and the JSON API. Every route is GET-only.
func serveHandler(svc *saga.Service, port int) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:")
		_, _ = w.Write(serveUI)
	})
	mux.HandleFunc("GET /api/scopes", func(w http.ResponseWriter, r *http.Request) {
		v, err := svc.ScopeCounts()
		writeAPIJSON(w, v, err)
	})
	mux.HandleFunc("GET /api/timeline", func(w http.ResponseWriter, r *http.Request) {
		v, err := svc.Timeline(r.URL.Query().Get("scope"), time.Now())
		writeAPIJSON(w, v, err)
	})
	mux.HandleFunc("GET /api/note", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		show, err := svc.Show(id)
		if err != nil {
			writeAPIJSON(w, nil, err)
			return
		}
		related, err := svc.RelatedByText(show.Topic.ID, 5)
		writeAPIJSON(w, noteView(show, related), err)
	})
	mux.HandleFunc("GET /api/brief", func(w http.ResponseWriter, r *http.Request) {
		v, err := svc.ProjectBrief(r.URL.Query().Get("scope"), time.Now())
		writeAPIJSON(w, v, err)
	})
	mux.HandleFunc("GET /api/theme", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		v, err := svc.ThemeNoteIDs(q.Get("scope"), q.Get("term"))
		writeAPIJSON(w, v, err)
	})
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		v, err := svc.SearchAll(q.Get("q"), q.Get("scope"), 20)
		writeAPIJSON(w, v, err)
	})
	return localOnly(mux, port)
}

// localOnly refuses requests whose Host is not this machine, so a web page
// elsewhere cannot reach the API through DNS rebinding.
func localOnly(next http.Handler, port int) http.Handler {
	allowed := map[string]bool{
		fmt.Sprintf("127.0.0.1:%d", port): true,
		fmt.Sprintf("localhost:%d", port): true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Host] {
			http.Error(w, "saga serve answers on 127.0.0.1 only", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

type noteRelation struct {
	Direction string `json:"direction"`
	Op        string `json:"op"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	Type      string `json:"type"`
}

type noteJSON struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Type      string         `json:"type"`
	Scope     string         `json:"scope"`
	Synonyms  []string       `json:"synonyms,omitempty"`
	CreatedAt int64          `json:"created_at"`
	UpdatedAt int64          `json:"updated_at"`
	Body      string         `json:"body"`
	Relations []noteRelation `json:"relations"`
	Related   []noteRelation `json:"related"`
}

func noteView(show *saga.ShowResult, related []saga.TopicSnippet) noteJSON {
	t := show.Topic
	n := noteJSON{
		ID: t.ID, Title: t.Title, Type: t.Type, Scope: t.Scope, Synonyms: t.Synonyms,
		CreatedAt: t.CreatedAt.UnixMilli(), UpdatedAt: t.UpdatedAt.UnixMilli(), Body: t.Body,
		Relations: []noteRelation{}, Related: []noteRelation{},
	}
	if t.CreatedAt.IsZero() {
		n.CreatedAt = 0
	}
	for _, r := range show.Relations {
		nr := noteRelation{Direction: r.Direction, Op: r.Op, ID: r.OtherID, Title: r.OtherID}
		if r.Other != nil {
			nr.Title, nr.Type = r.Other.Title, r.Other.Type
		}
		n.Relations = append(n.Relations, nr)
	}
	for _, r := range related {
		n.Related = append(n.Related, noteRelation{ID: r.ID, Title: r.Title, Type: r.Type})
	}
	return n
}

func writeAPIJSON(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	if v == nil {
		v = []any{}
	}
	_ = json.NewEncoder(w).Encode(v)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if _, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop"); err == nil {
			cmd = exec.Command("cmd.exe", "/c", "start", strings.ReplaceAll(url, "&", "^&"))
		} else {
			cmd = exec.Command("xdg-open", url)
		}
	}
	_ = cmd.Start()
}
