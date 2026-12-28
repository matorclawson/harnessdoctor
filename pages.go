package main

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The snapshot and the HTML share the same read model. Navigation is always a GET.
type sessionDocument struct {
	Session Seat
	History []Transition
	Points  []Point
}
type documentData struct {
	Route    string           `json:"route"`
	TreeID   string           `json:"tree"`
	RepoID   string           `json:"repo"`
	Title    string           `json:"title"`
	Sessions []Seat           `json:"sessions"`
	Cursor   int64            `json:"cursor"`
	Detail   *sessionDocument `json:"detail"`
	Repos    RepoBoard        `json:"repos"`
	Health   map[string]any   `json:"health"`
}
type pageView struct {
	documentData
	Kind   string
	Rows   []Seat
	Repo   *RepoFact
	Tree   *TreeFact
	Query  url.Values
	Owners []OwnerListing
	Names  map[string]string // session ID to the name shown, where they differ
}

func segment(id string) string {
	if id == "." || id == ".." {
		return "~" + id
	}
	return url.PathEscape(id)
}
func sessionPath(id string) string { return "/sessions/" + segment(id) }
func repoPath(id string) string {
	p := strings.Split(id, "/")
	for i := range p {
		p[i] = segment(p[i])
	}
	return "/repositories/" + strings.Join(p, "/")
}
func treePath(repo, id string) string { return repoPath(repo) + "/worktrees/" + segment(id) }

// unknownWhy says why a session's state could not be told.
func unknownWhy(rule string) string {
	switch rule {
	case "screen.unrecognized":
		return "Screen not recognized"
	case "pane.unavailable", "capture.unavailable":
		return "Pane not readable"
	case "pane.ambiguous":
		return "Several panes in this session"
	case "tmux.timeout":
		return "tmux did not answer in time"
	case "tmux.missing":
		return "tmux not found by the collector"
	case "tmux.failed":
		return "tmux reported an error"
	case "mail.unavailable":
		return "Message service not answering"
	}
	return "No reason recorded"
}

func branchState(b BranchFact) string {
	switch {
	case b.Merged != nil && *b.Merged:
		return "merged"
	case b.Unpushed == nil:
		return "could not be counted"
	case *b.Unpushed == 0:
		return "pushed, not merged"
	}
	return plural(*b.Unpushed, "unpushed commit")
}

var statusNames = map[string]string{"collector-stale": "Collector stale", "collector-revoked": "Collector revoked", "auth-required": "Sign-in required", "quota-exhausted": "Usage limit reached", "waiting-for-approval": "Awaiting approval", "context-heavy": "Context heavy", "idle-owing": "Idle with open work", "idle-ok": "Idle", "working": "Working", "gone": "Process stopped", "no-runner": "No runner on this host", "offline": "Offline", "stale": "Messages waiting", "looping": "Possible loop", "unknown": "Unknown"}

func statusName(k string) string {
	if v := statusNames[k]; v != "" {
		return v
	}
	return k
}
func band(k string) string {
	switch k {
	case "working", "idle-ok", "unknown":
		return k
	case "offline", "no-runner":
		return "unknown"
	case "gone":
		// A stopped process is dead, not waiting for anyone: its own tab.
		return "stopped"
	}
	return "attention"
}
func harnessKey(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "-")) }

func visibleRows(rows []Seat, repos RepoBoard, focus bool, q url.Values) []Seat {
	type checkout struct{ repo, branch string }
	links := map[string]checkout{}
	for _, r := range repos.Repos {
		for _, t := range r.Trees {
			for _, s := range t.Sessions {
				links[s] = checkout{r.Name, t.Branch}
			}
		}
	}
	var out []Seat
	for _, s := range rows {
		state := band(s.State)
		// A session closed on purpose is listed when it is asked for: by its
		// own filter or by a search.
		if s.State == "offline" {
			if x := q.Get("status"); x != "offline" && !((x == "" || x == "all") && q.Get("q") != "") {
				continue
			}
			state = "offline"
		}
		// A session whose process stopped is dead: it is listed under Stopped only,
		// never among the live ones, a search or not.
		if s.State == "gone" && q.Get("status") != "stopped" {
			continue
		}
		if focus && state != "attention" {
			continue
		}
		if x := q.Get("status"); x != "" && x != "all" && x != state {
			continue
		}
		if x := q.Get("harness"); x != "" && x != "All harnesses" && harnessKey(x) != "all-harnesses" && harnessKey(x) != harnessKey(s.CLI) {
			continue
		}
		l := links[s.ID]
		haystack := strings.Join([]string{s.ID, s.Name, s.CLI, s.Host, statusName(s.State), l.repo, l.branch}, " ")
		if strings.Contains(strings.ToLower(haystack), strings.ToLower(q.Get("q"))) {
			out = append(out, s)
		}
	}
	sortRows(out, q.Get("sort"), q.Get("dir"))
	return out
}

// sortRows orders the overview. Each sort starts in its useful direction, which
// dir "asc" or "desc" overrides; names break ties.
func sortRows(rows []Seat, by, dir string) {
	priorities := map[string]int{"attention": 0, "unknown": 1, "working": 2, "idle-ok": 3}
	var ascending func(a, b Seat) int
	descending := false
	switch by {
	case "context", "Context":
		ascending, descending = func(a, b Seat) int { return cmp.Compare(a.Usage.Tokens, b.Usage.Tokens) }, true
	case "name", "Session name":
		ascending = func(a, b Seat) int { return strings.Compare(a.Label(), b.Label()) }
	case "age", "Oldest state":
		ascending = func(a, b Seat) int { return cmp.Compare(a.Since, b.Since) }
	case "active", "Last active":
		ascending, descending = func(a, b Seat) int { return cmp.Compare(a.Activity, b.Activity) }, true
	default:
		ascending = func(a, b Seat) int {
			return cmp.Or(cmp.Compare(priorities[band(a.State)], priorities[band(b.State)]), cmp.Compare(a.Since, b.Since))
		}
	}
	if dir == "asc" || dir == "desc" {
		descending = dir == "desc"
	}
	active := by == "active" || by == "Last active"
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		// Never seen active goes last, whichever way round.
		if active && (a.Activity == 0) != (b.Activity == 0) {
			return b.Activity == 0
		}
		order := ascending(a, b)
		if descending {
			order = -order
		}
		if order != 0 {
			return order < 0
		}
		return a.Label() < b.Label()
	})
}

//go:embed pages.html
var pageHTML string
var snapshotTemplate = template.Must(template.New("document").Funcs(template.FuncMap{
	"sessionPath": sessionPath, "named": func(names map[string]string, id string) string {
		if v := names[id]; v != "" {
			return v
		}
		return id
	}, "repoPath": repoPath, "treePath": treePath, "statusName": statusName, "unknownWhy": unknownWhy, "branchState": branchState,
	"deref": func(n *int) int {
		if n == nil {
			return 0
		}
		return *n
	},
	"stamp": func(n int64) string {
		if n == 0 {
			return "—"
		}
		return time.Unix(n, 0).UTC().Format("2006-01-02 15:04 UTC")
	},
	"plural": plural,
	"seated": func(trees []TreeFact, want bool) []TreeFact {
		var out []TreeFact
		for _, t := range trees {
			if (len(t.Sessions) > 0) == want {
				out = append(out, t)
			}
		}
		return out
	},
	"seat": func(rows []Seat, id string) Seat {
		for _, s := range rows {
			if s.ID == id {
				return s
			}
		}
		return Seat{ID: id}
	},
	"branch": func(s string) string {
		if s == "" {
			return "Detached HEAD"
		}
		return s
	},
}).Parse(pageHTML))

func (e *Engine) detailCopy(id string) *sessionDocument {
	e.mu.RLock()
	d := e.seats[id]
	if d == nil {
		e.mu.RUnlock()
		return nil
	}
	v := sessionDocument{Session: d.Seat}
	v.Points = append([]Point(nil), d.Points...)
	v.History = append([]Transition(nil), d.History...)
	e.mu.RUnlock()
	row := []Seat{v.Session}
	e.showCollectorState(row)
	v.Session = row[0]
	return &v
}
func resolvePage(e *Engine, demo bool, r *http.Request) (pageView, bool) {
	v := pageView{Query: r.URL.Query()}
	v.Health = e.health(demo)
	v.Repos = e.repoView()
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch {
	case len(parts) == 1:
		v.Kind = parts[0]
		v.Route = v.Kind
		switch v.Kind {
		case "sessions":
			v.Title = "Sessions"
			v.Route = ""
		case "attention":
			v.Title = "Attention queue"
		case "start":
			v.Title = "Get started"
		case "settings":
			v.Title = "Settings"
		case "repositories":
			v.Title = "Repositories"
			if e.ownerSignIn {
				v.Owners = e.owners.view()
			}
		default:
			return v, false
		}
	case parts[0] == "settings" && len(parts) == 2:
		if _, ok := settingsSection(r.URL.Path); !ok {
			return v, false
		}
		v.Kind, v.Route, v.Title = "settings", "settings", "Settings"
	case parts[0] == "sessions" && len(parts) == 2:
		id := parts[1]
		if id == "~." || id == "~.." {
			id = id[1:]
		}
		v.Detail = e.detailCopy(id)
		if v.Detail == nil {
			return v, false
		}
		v.Kind = "session-detail"
		v.Route = "session/" + id
		v.Title = v.Detail.Session.Label()
	case parts[0] == "repositories":
		key := parts[1:]
		if len(key) >= 3 && key[len(key)-2] == "worktrees" {
			v.TreeID = key[len(key)-1]
			key = key[:len(key)-2]
		}
		v.RepoID = strings.Join(key, "/")
		for i := range v.Repos.Repos {
			if v.Repos.Repos[i].ID == v.RepoID {
				v.Repo = &v.Repos.Repos[i]
				break
			}
		}
		if v.Repo == nil {
			return v, false
		}
		v.Kind = "repository-detail"
		v.Title = v.Repo.Name
		v.Route = "repository/" + v.RepoID
		if v.TreeID != "" {
			for i := range v.Repo.Trees {
				if v.Repo.Trees[i].ID == v.TreeID {
					v.Tree = &v.Repo.Trees[i]
					break
				}
			}
			if v.Tree == nil {
				return v, false
			}
			v.Kind = "worktree-detail"
			v.Route = "worktree"
			v.Title = v.Tree.Branch
			if v.Title == "" {
				v.Title = "Detached HEAD"
			}
		}
	default:
		return v, false
	}
	v.Sessions, v.Cursor = e.board()
	v.Names = map[string]string{}
	for _, s := range v.Sessions {
		v.Names[s.ID] = s.Label()
	}
	if v.Kind == "sessions" || v.Kind == "attention" {
		v.Rows = visibleRows(v.Sessions, v.Repos, v.Kind == "attention", v.Query)
	}
	return v, true
}

func pageRoutes(m *http.ServeMux, e *Engine, demo bool, web string) {
	files := http.FileServer(http.Dir(web))
	for _, p := range []string{"/_next/static/", "/fonts/", "/brand/", "/mark.svg", "/nav-icons.svg"} {
		m.Handle("GET "+p, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/") {
				http.NotFound(w, r)
				return
			}
			files.ServeHTTP(w, r)
		}))
	}
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		// The attention queue is the Needs attention tab of Sessions.
		if r.URL.Path == "/attention" {
			q := r.URL.Query()
			q.Set("status", "attention")
			http.Redirect(w, r, (&url.URL{Path: "/sessions", RawQuery: q.Encode()}).String(), http.StatusPermanentRedirect)
			return
		}
		if r.URL.Path == "/settings" {
			settingsCanonical(w, r)
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			u := url.URL{Path: "/sessions", RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, u.String(), http.StatusPermanentRedirect)
			return
		}
		if strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/") {
			u := url.URL{Path: strings.TrimSuffix(r.URL.Path, "/"), RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, u.String(), http.StatusPermanentRedirect)
			return
		}
		v, ok := resolvePage(e, demo, r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		shell, err := os.ReadFile(filepath.Join(web, v.Kind, "index.html"))
		if err != nil {
			http.Error(w, "UI build unavailable", 503)
			return
		}
		var snapshot bytes.Buffer
		if err = snapshotTemplate.Execute(&snapshot, v); err != nil {
			http.Error(w, "Unable to render document", 500)
			return
		}
		data, err := json.Marshal(v.documentData)
		if err != nil {
			http.Error(w, "Unable to render snapshot", 500)
			return
		}
		// encoding/json escapes HTML delimiters in the inert JSON script.
		snapshot.WriteString(`<script type="application/json" id="hd-data">`)
		snapshot.Write(data)
		snapshot.WriteString("</script>")
		marker := []byte("<!--HD_DOCUMENT-->")
		if !bytes.Contains(shell, marker) {
			http.Error(w, "Incompatible UI build", 503)
			return
		}
		if a := bytes.Index(shell, []byte("<title>")); a >= 0 {
			if n := bytes.Index(shell[a:], []byte("</title>")); n >= 0 {
				shell = bytes.Replace(shell, shell[a:a+n+8], []byte("<title>"+template.HTMLEscapeString(v.Title)+" · Harnessdoctor</title>"), 1)
			}
		}
		body := bytes.Replace(shell, marker, snapshot.Bytes(), 1)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(body)
	})
}
