package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	d "github.com/rodriveracom/dostoevsky"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"

	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Release builds must stamp these values from the exact tag and commit.
var version = "0.6.2"
var buildCommit = "unknown"

func versionLine() string {
	return fmt.Sprintf("harnessdoctor v%s (%s, %s/%s)", strings.TrimPrefix(version, "v"), buildCommit, runtime.GOOS, runtime.GOARCH)
}

func jsonOut(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
func handler(e *Engine, demo bool, web string) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/discovery", func(w http.ResponseWriter, r *http.Request) { v := discovery(); v["demo"] = demo; jsonOut(w, v) })
	m.HandleFunc("GET /api/repositories", func(w http.ResponseWriter, r *http.Request) {
		// With ?after=VERSION the answer waits, at most 20 s, for a newer board.
		if text := r.URL.Query().Get("after"); text != "" {
			after, err := strconv.ParseInt(text, 10, 64)
			if err != nil || after < 0 {
				http.Error(w, "invalid version", 400)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			defer cancel()
			e.repoWait(ctx, after)
		}
		jsonOut(w, e.repoView())
	})
	m.HandleFunc("GET /api/github", func(w http.ResponseWriter, r *http.Request) {
		if !e.ownerSignIn {
			http.Error(w, "the GitHub listing requires owner sign-in", 403)
			return
		}
		jsonOut(w, e.owners.view())
	})
	m.HandleFunc("GET /api/repositories/local", func(w http.ResponseWriter, r *http.Request) {
		inventory := localInventory(e.repoSnapshot())
		if demo {
			inventory.Complete = false
		}
		jsonOut(w, inventory)
	})
	m.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, e.health(demo))
	})
	for _, name := range []string{"sessions", "seats"} {
		resource := name
		m.HandleFunc("GET /api/"+resource, func(w http.ResponseWriter, r *http.Request) {
			rows, cursor := e.board()
			jsonOut(w, map[string]any{resource: rows, "cursor": cursor})
		})
		m.HandleFunc("GET /api/"+resource+"/{id}", func(w http.ResponseWriter, r *http.Request) {
			v := e.detailCopy(r.PathValue("id"))
			if v == nil {
				http.NotFound(w, r)
				return
			}
			if resource == "sessions" {
				jsonOut(w, v)
				return
			}
			jsonOut(w, Detail{Seat: v.Session, History: v.History, Points: v.Points})
		})
	}
	m.HandleFunc("GET /api/watch", func(w http.ResponseWriter, r *http.Request) {
		i, err := strconv.ParseInt(r.URL.Query().Get("cursor"), 10, 64)
		e.mu.RLock()
		high := e.next
		e.mu.RUnlock()
		if err != nil || i < 0 || i > high {
			http.Error(w, "invalid cursor", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		var changes []Seat
		for len(changes) < 128 {
			rec, err := e.node.Read(ctx, part, i, len(changes) == 0)
			if errors.Is(err, d.ErrEmpty) || errors.Is(err, context.DeadlineExceeded) {
				break
			}
			if errors.Is(err, d.ErrExpired) {
				http.Error(w, "expired cursor; reload sessions", 410)
				return
			}
			if err != nil {
				http.Error(w, "stream unavailable", 503)
				return
			}
			var s Seat
			if json.Unmarshal(rec.Value, &s) != nil {
				http.Error(w, "invalid record", 500)
				return
			}
			changes = append(changes, s)
			i++
		}
		e.showCollectorState(changes)
		jsonOut(w, map[string]any{"changes": changes, "cursor": i})
	})
	pageRoutes(m, e, demo, web)
	return m
}

var states = []string{"working", "working", "idle-ok", "working", "idle-ok", "working", "working", "stale", "waiting-for-approval", "context-heavy", "working", "idle-ok", "auth-required", "working", "idle-ok", "working", "working", "idle-ok", "quota-exhausted", "working", "looping", "working", "idle-ok", "working"}

func seed(ctx context.Context, e *Engine) error {
	names := strings.Fields("api-refactor search-index dependency-upgrade notifications build-cache billing-api data-import support-inbox checkout-flow test-migration search-ui database-backup auth-service email-templates markdown-parser upload-form job-runner image-pipeline sdk-tests changelog flaky-tests task-scheduler query-planner release-build")
	base := now()
	if e.next > 0 {
		rec, err := e.node.Read(ctx, part, 0, false)
		if err != nil {
			return err
		}
		var first Seat
		if err = json.Unmarshal(rec.Value, &first); err != nil {
			return err
		}
		if first.ID != names[0] && e.next < int64(len(names)*12) {
			return errors.New("this demo data was started by an earlier release and is incomplete: use an empty data directory")
		}
		base = first.At + 11*75
	}
	for i, name := range names {
		state := states[i]
		s := Seat{ID: name, CLI: []string{"Codex", "Claude Code"}[i%2], Host: "lab-mini", Window: 128000, Mail: &Mail{}}
		for j := 0; j < 12; j++ {
			if int64(i*12+j) < e.next {
				continue
			}
			s.At = base - int64((11-j)*75+i*4)
			s.Activity = s.At
			s.Usage = Usage{At: s.At, Tokens: 19000 + i*981 + j*(420+i*32)}
			s.State = "working"
			s.Rule = "turn.progress"
			if j >= 8 {
				s.State = state
				s.Rule = map[string]string{"working": "turn.progress", "idle-ok": "prompt.ready", "stale": "mail.unanswered", "waiting-for-approval": "permission.dialog", "context-heavy": "context.threshold", "auth-required": "auth.prompt", "quota-exhausted": "quota.banner", "looping": "progress.unchanged"}[state]
			}
			if s.State == "context-heavy" {
				s.Usage.Tokens += 75000
			}
			if s.State == "stale" {
				s.Mail = &Mail{4, 2, base - 740}
			}
			s.Hash = fmt.Sprintf("%024x", i*17+j)
			s.Since = e.prior(name).Since
			if s.State != e.prior(name).State {
				s.Since = s.At
			}
			if err := e.put(ctx, s); err != nil {
				return err
			}
		}
	}
	return nil
}
func watchAlerts(ctx context.Context, e *Engine, c Config) {
	p := d.Partition{Topic: "seat-alerts"}
	sent := map[string]int64{}
	pos, err := e.node.Position(ctx, p, "alert-retention")
	if err != nil {
		return
	}
	i := pos.Next
	if len(pos.State) > 0 && json.Unmarshal(pos.State, &sent) != nil {
		return
	}
	remember := func(next int64) bool {
		state, err := json.Marshal(sent)
		if err != nil {
			return false
		}
		if err = e.node.CommitBatch(ctx, p, "alert-retention", i, next, state); err != nil {
			return false
		}
		i = next
		return true
	}
	start := i
	for {
		r, err := e.node.Read(ctx, p, i, false)
		if errors.Is(err, d.ErrEmpty) {
			break
		}
		if err != nil {
			return
		}
		var since int64
		if json.Unmarshal(r.Value, &since) != nil {
			return
		}
		sent[r.Key] = since
		i++
	}
	if i > start {
		end := i
		i = start
		if !remember(end) {
			return
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		a, _ := e.board()
		for _, s := range a {
			if rank(s.State) > 1 || sent[s.ID] == s.Since || now()-s.Since < int64(c.AlertSeconds) || now()-s.At > 30 {
				continue
			}
			if alert(ctx, c.AlertURL, s) != nil {
				continue
			}
			b, _ := json.Marshal(s.Since)
			if rec, err := e.node.Publish(ctx, p.Topic, d.Message{Key: s.ID, Value: b}); err == nil {
				sent[s.ID] = s.Since
				if !remember(rec.Offset + 1) {
					return
				}
			}
		}
	}
}
func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "version") || len(os.Args) == 3 && (os.Args[1] == "server" || os.Args[1] == "collector") && os.Args[2] == "--version" {
		fmt.Println(versionLine())
		return
	}
	first := ""
	if len(os.Args) > 1 {
		first = os.Args[1]
	}
	must(rootRefusal(os.Getuid(), os.Args[1:]))
	switch first {
	case "discover", "server", "claim", "setup", "license", "count-pairings", "repositories", "census":
	default:
		// Messages go to stderr so that JSON output stays clean.
		must(migrateConfig(os.Stderr))
	}
	remoteMode := false
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "collector":
			err := collectorCommand(os.Args[2:])
			// The running collector's last words go to its log, with the time.
			if err != nil && (len(os.Args) == 2 || strings.HasPrefix(os.Args[2], "-")) {
				note(err)
				os.Exit(1)
			}
			must(err)
			return
		case "repositories":
			must(repositoriesCommand(os.Args[2:], os.Stdout))
			return
		case "upgrade":
			must(upgradeCommand(os.Args[2:]))
			return
		case "count-pairings":
			must(countCommand(os.Args[2:]))
			return
		case "census":
			must(censusCommand(os.Args[2:], os.Stdout))
			return
		case "claim":
			must(claimCommand(os.Args[2:]))
			return
		case "setup":
			must(setupCommand(os.Args[2:], os.Stdout))
			return
		case "login":
			must(loginCommand(os.Args[2:], false))
			return
		case "reader":
			must(readerCommand(os.Args[2:]))
			return
		case "server":
			remoteMode = true
			os.Args = append(os.Args[:1], os.Args[2:]...)
		case "license":
			fmt.Print(binaryNotices)
			return
		case "install":
			must(installRelease())
			return
		case "register", "discover", "status":
			v, err := onboardingCommand(os.Args[1], os.Args[2:])
			if err != nil {
				_ = json.NewEncoder(os.Stderr).Encode(map[string]string{"error": err.Error()})
				os.Exit(1)
			}
			must(json.NewEncoder(os.Stdout).Encode(v))
			return
		}
	}
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Start the monitor: ./run\nCommands: login https://SERVER | reader pair https://SERVER | collector | repositories on|off|status|check | census | register [--harness NAME] [--pane %N] [--id ID] [--config FILE] | status [--id ID] [--url URL] | discover")
		flag.PrintDefaults()
	}

	demo := flag.Bool("demo", false, "use a separate synthetic fleet")
	storage := os.Getenv("HARNESSDOCTOR_DATA_DIR")
	if storage == "" {
		storage = "data"
	}
	dir := flag.String("data", storage, "directory for engine files")
	addr := flag.String("listen", "127.0.0.1:8812", "HTTP listen address")
	web := flag.String("web", "web/out", "static Next.js export")
	conf := flag.String("config", "", "session inventory (default config/sessions.json)")
	rp := flag.String("rules", "config/rules.json", "versioned rules")
	board := flag.String("board", "", "terminal board daemon URL")
	boardSort := flag.String("sort", "priority", "terminal sort: priority, context, age or name")
	owner := flag.String("owner-secret-file", "", "file containing owner access key")
	names := flag.String("allowed-hosts", "", "comma-separated external HTTP Host values")
	retentionBytes := flag.Int64("journal-bytes", 1<<30, "server observation journal budget")
	retentionAge := flag.Duration("journal-age", 30*24*time.Hour, "server observation retention")
	cert := flag.String("tls-cert", "", "PEM certificate chain for direct HTTPS")
	key := flag.String("tls-key", "", "PEM private key for direct HTTPS")
	flag.Parse()
	if (*cert == "") != (*key == "") {
		must(errors.New("supply both -tls-cert and -tls-key"))
	}
	if *retentionBytes <= 0 || *retentionAge <= 0 {
		must(errors.New("positive retention bounds required"))
	}
	access, err := listenerAccess(*addr, *names, *owner, *cert != "")
	must(err)
	if remoteMode && !access.enabled {
		must(errors.New("server mode requires -owner-secret-file"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *board != "" {
		for {
			r, err := http.Get(strings.TrimRight(*board, "/") + "/api/seats")
			must(err)
			var v struct{ Seats []Seat }
			err = json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&v)
			r.Body.Close()
			must(err)
			switch *boardSort {
			case "context":
				sort.SliceStable(v.Seats, func(i, j int) bool { return v.Seats[i].Usage.Tokens > v.Seats[j].Usage.Tokens })
			case "age":
				sort.SliceStable(v.Seats, func(i, j int) bool { return v.Seats[i].Since < v.Seats[j].Since })
			case "name":
				sort.SliceStable(v.Seats, func(i, j int) bool { return v.Seats[i].ID < v.Seats[j].ID })
			case "priority":
			default:
				must(errors.New("invalid terminal sort"))
			}
			fmt.Print("\033[H\033[2J")
			fmt.Printf("%-22s %-24s %8s %9s %9s %8s\n", "SESSION", "STATUS", "AGE(s)", "CONTEXT", "ACTIVE(s)", "MAIL")
			for _, s := range v.Seats {
				mail := "—"
				if s.Mail != nil {
					mail = fmt.Sprint(s.Mail.Unread + s.Mail.Pending)
				}
				tokens, active := "—", "—"
				if s.Usage.At > 0 {
					tokens = strconv.Itoa(s.Usage.Tokens)
				}
				if s.Activity > 0 {
					active = strconv.FormatInt(now()-s.Activity, 10)
				}
				fmt.Printf("%-22s %-24s %8d %9s %9s %8s\n", s.Label(), s.State, now()-s.Since, tokens, active, mail)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
	var wg sync.WaitGroup
	var initial []byte
	var c Config
	var r Rules
	if !remoteMode {
		r, err = loadRules(*rp)
		must(err)
	}
	if *demo {
		*dir += "/demo"
	} else {
		*dir += "/live"
		custom := *conf != ""
		*conf = inventoryPath(*conf)
		if _, statErr := os.Stat(*conf); !custom && os.IsNotExist(statErr) {
			must(editInventory(*conf, func(b []byte) ([]byte, error) { return nil, nil }))
		}
		initial, err = os.ReadFile(*conf)
		must(err)
		c, err = parseInventory(initial)
		must(err)
	}
	must(os.MkdirAll(*dir, 0700))
	lock, err := os.OpenFile(*dir+"/daemon.lock", os.O_CREATE|os.O_RDWR, 0600)
	must(err)
	defer lock.Close()
	must(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	e, err := open(*dir)
	must(err)
	defer e.node.Close()
	defer func() {
		if err := e.saveCheckpoint(); err != nil {
			log.Print("projection checkpoint failed")
		}
	}()
	e.split = remoteMode
	e.ownerSignIn = access.enabled
	if !*demo {
		// Before serving and before anything reads GitHub.
		tokens := false
		for _, o := range c.GitHubOwners {
			tokens = tokens || o.TokenFile != ""
			ownerTokens[strings.ToLower(o.Name)] = o.TokenFile
		}
		if ghBinary, e.ghProblem = settleGH(ctx, c.GHPath, tokens); e.ghProblem != "" {
			log.Print(e.ghProblem)
		}
	}
	e.release = releaseChecksum()
	// The upgrade script records in a root-owned directory beside the releases.
	if u, ok := readUpgrade(filepath.Join(releaseDir, "..", "..", "state")); ok {
		e.release, e.upgraded = u.SHA256, u.sentence()+" "+time.Unix(u.At, 0).UTC().Format("2006-01-02 15:04 UTC")
		access.feed.add(e.upgraded)
	}
	var fleetServer *fleet
	if access.enabled {
		// A monitor with an owner secret needs the same sign-in records.
		fleetServer, err = openFleet(*dir, e)
		must(err)
		fleetServer.signInOnly = !remoteMode
		// Without this the setup command cannot print a link; the rest works.
		if !*demo {
			address := setupAddress{Public: publicAddress(*addr, *names, *cert != "")}
			if err := atomicJSON(filepath.Join(filepath.Dir(fleetServer.path), setupAddressFile), address); err != nil {
				log.Print("could not record the address for setup links: ", err)
			}
		}
		if remoteMode {
			e.fleet = fleetServer
		}
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(2 * time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if !*demo {
					if err := e.trim(ctx, *retentionBytes, *retentionAge); err != nil && ctx.Err() == nil {
						log.Print("journal retention failed: ", err)
					}
				}
				if err := e.saveCheckpoint(); err != nil {
					log.Print("projection checkpoint failed")
				}
			}
		}
	}()
	if !*demo && !remoteMode {
		must(retireMissing(ctx, e, c))
	}

	if len(c.GitHubOwners) > 0 && !*demo && !access.enabled {
		log.Print("githubOwners ignored: listing private repositories requires owner sign-in")
	}
	if listsOwners(c, *demo, access.enabled) {
		wg.Add(1)
		go func() { defer wg.Done(); e.owners.run(ctx, c.GitHubOwners, ghOwnerPage) }()
	}
	if remoteMode {
		wg.Add(1)
		go func() { defer wg.Done(); fleetServer.repositories(ctx, c) }()
		if c.AlertURL != "" {
			wg.Add(1)
			go func() { defer wg.Done(); watchAlerts(ctx, e, c) }()
		}
	} else if *demo {
		if e.next < int64(len(states)*12) {
			must(seed(ctx, e))
		}
		if e.repoSnapshot().At == 0 {
			must(seedRepositories(ctx, e))
		}
	} else {
		wg.Add(1)
		go func() { defer wg.Done(); monitorInventory(ctx, *conf, c, initial, e, r) }()
	}
	srv := &http.Server{Addr: *addr, Handler: access.wrap(handler(e, *demo, *web), fleetServer), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, IdleTimeout: 90 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()
	scheme := "http"
	if *cert != "" {
		scheme = "https"
	}
	log.Printf("Harnessdoctor %s · open %s://%s/start", version, scheme, *addr)
	if *cert != "" {
		err = srv.ListenAndServeTLS(*cert, *key)
	} else {
		err = srv.ListenAndServe()
	}
	stop()
	wg.Wait()
	if !errors.Is(err, http.ErrServerClosed) {
		must(err)
	}
}
