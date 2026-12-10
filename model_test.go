package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRulesAndStates(t *testing.T) {
	r, e := loadRules("config/rules.json")
	if e != nil {
		t.Fatal(e)
	}
	for input, want := range map[string]string{"Usage limit reached": "quota-exhausted", "Please sign in": "auth-required", "Would you like to run this command?": "waiting-for-approval", "thinking…": "working", "› ": "idle-ok", "explain a usage limit reached message": "unknown"} {
		s, _, h := r.classify([]byte(input))
		if s != want || len(h) != 24 {
			t.Fatal(input, s, h)
		}
	}
	c := Config{StaleSeconds: 10, ContextFraction: .8, LoopSamples: 3, MailURL: "http://127.0.0.1:1/mail"}
	for _, v := range []struct {
		prev, cur Seat
		want      string
	}{
		{Seat{}, Seat{State: "idle-ok", Hash: "a", At: 50, Mail: &Mail{1, 2, 5}}, "stale"},
		{Seat{}, Seat{State: "idle-ok", Hash: "a", Mail: &Mail{}}, "idle-ok"},
		{Seat{}, Seat{State: "idle-ok", Hash: "a"}, "unknown"},
		{Seat{}, Seat{State: "working", Hash: "a", Window: 100, Usage: Usage{Tokens: 91}}, "context-heavy"},
		{Seat{Hash: "a", Repeats: 2}, Seat{State: "working", Hash: "a"}, "looping"},
		{Seat{Hash: "a"}, Seat{State: "unknown", Rule: "capture.unavailable"}, "unknown"},
		{Seat{}, Seat{State: "gone", Usage: Usage{Tokens: 99}, Window: 100}, "gone"},
	} {
		if got := derive(v.prev, v.cur, c); got.State != v.want {
			t.Fatalf("%+v -> %+v", v, got)
		}
	}
}
func TestIncrementalUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	line := `{"type":"assistant","timestamp":"2026-01-01T10:00:00Z","message":{"content":"SECRET_TEST","usage":{"input_tokens":5,"cache_read_input_tokens":6,"cache_creation_input_tokens":7}}}`
	os.WriteFile(path, []byte(line), 0600)
	window := 0
	u, e := tail(path, "Claude Code", Usage{}, &window)
	if e != nil || u.Offset != 0 {
		t.Fatal(u, e)
	}
	os.WriteFile(path, []byte(line+"\n"), 0600)
	u, e = tail(path, "Claude Code", u, &window)
	if e != nil || u.Tokens != 18 || u.Offset != int64(len(line)+1) {
		t.Fatal(u, e)
	}
	again, e := tail(path, "Claude Code", u, &window)
	if e != nil || again != u {
		t.Fatal(again, e)
	}
	os.Rename(path, path+".old")
	line = `{"type":"event_msg","timestamp":"2026-01-01T10:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":30,"cached_input_tokens":20},"model_context_window":400}}}`
	os.WriteFile(path, []byte(line+"\n"), 0600)
	u, e = tail(path, "Codex", u, &window)
	if e != nil || u.Tokens != 30 || window != 400 || u.File == again.File {
		t.Fatal(u, e)
	}
}
func TestJournalCursorPrivacyAndRestart(t *testing.T) {
	dir := t.TempDir()
	en, e := open(dir)
	if e != nil {
		t.Fatal(e)
	}
	r, _ := loadRules("config/rules.json")
	screen := "fake-password-SHOULD-NEVER-PERSIST\nApprove this command"
	st, rule, h := r.classify([]byte(screen))
	s := Seat{ID: "test", State: st, Hash: h, Rule: rule, Since: 1}
	if err := en.put(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	_, n := en.board()
	srv := httptest.NewServer(handler(en, false, t.TempDir()))
	defer srv.Close()
	errc := make(chan error, 1)
	go func() {
		resp, err := http.Get(fmt.Sprintf("%s/api/watch?cursor=%d", srv.URL, n))
		if err == nil {
			defer resp.Body.Close()
			var result struct {
				Cursor  int64
				Changes []Seat
			}
			err = json.NewDecoder(resp.Body).Decode(&result)
			if err == nil && (result.Cursor != 2 || len(result.Changes) != 1 || result.Changes[0].State != "working") {
				err = fmt.Errorf("bad resume %+v", result)
			}
		}
		errc <- err
	}()
	s.State = "working"
	s.Rule = "turn.progress"
	s.Since = 2
	if err := en.put(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watch timed out")
	}
	srv.Close()
	en.node.Close()
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		b, _ := os.ReadFile(filepath.Join(dir, f.Name()))
		if bytes.Contains(b, []byte("SHOULD-NEVER-PERSIST")) {
			t.Fatal("secret in journal")
		}
	}
	en, e = open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer en.node.Close()
	if en.next != 2 || len(en.seats["test"].History) != 2 {
		t.Fatal("replay")
	}
}
func TestMailContract(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `{"Unread":2,"Pending":3,"Oldest":45}`)
			return
		}
		if r.Header.Get("Idempotency-Key") != "test/100/stale" {
			t.Error("idempotency")
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "mail.unanswered") {
			t.Error("missing rule")
		}
	}))
	defer s.Close()
	m := mailFor(context.Background(), s.URL, "test")
	if m == nil || m.Unread != 2 {
		t.Fatal(m)
	}
	if err := alert(context.Background(), s.URL, Seat{ID: "test", Since: 100, State: "stale", Rule: "mail.unanswered"}); err != nil {
		t.Fatal(err)
	}
}
func TestCollectorThroughTmux(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\ndisplay-message) echo '0 123 %1';;\ncapture-pane) echo 'Usage limit reached';;\n*) exit 1;;\nesac"
	if e := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin)
	en, e := open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer en.node.Close()
	rules, _ := loadRules("config/rules.json")
	if e = collect(context.Background(), Target{ID: "one", CLI: "Codex", Pane: "%1"}, Config{LoopSamples: 3}, rules, en); e != nil {
		t.Fatal(e)
	}
	if en.prior("one").State != "quota-exhausted" {
		t.Fatal(en.prior("one"))
	}
}

var result Seat

func BenchmarkReduce(b *testing.B) {
	p := Seat{State: "working", Hash: "abc", Since: 1}
	s := Seat{State: "working", Hash: "def", At: 100}
	c := Config{LoopSamples: 8, ContextFraction: .85}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		result = derive(p, s, c)
	}
}
func TestCheckpointTailAndDamagedFallback(t *testing.T) {
	dir := t.TempDir()
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err = e.put(ctx, Seat{ID: "one", At: int64(i), State: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if err = e.saveCheckpoint(); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.node.Close()
	for i := 0; i < 2; i++ {
		e, err = open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if e.next != 3 || len(e.seats["one"].History) != 3 {
			t.Fatalf("bad recovery %d", i)
		}
		e.node.Close()
		os.WriteFile(filepath.Join(dir, "projection.json"), []byte("partial"), 0600)
	}
}
func BenchmarkJournalAndProjection(b *testing.B) {
	dir := b.TempDir()
	e, err := open(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer e.node.Close()
	seats := make([]Seat, 100)
	for i := range seats {
		seats[i] = Seat{ID: fmt.Sprintf("s%03d", i), State: "working", Since: 1, Hash: "abcdef", Rule: "turn.progress"}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := seats[i%100]
		s.At = int64(i)
		if err := e.put(context.Background(), s); err != nil {
			b.Fatal(err)
		}
	}
}
func TestAlertThresholdAndRestart(t *testing.T) {
	count := make(chan string, 4)
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count <- r.Header.Get("Idempotency-Key") }))
	defer dst.Close()
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	ctx, cancel := context.WithCancel(context.Background())
	s := Seat{ID: "test", State: "stale", Since: now() - 10, At: now()}
	if err = e.put(ctx, s); err != nil {
		t.Fatal(err)
	}
	cfg := Config{AlertURL: dst.URL, AlertSeconds: 3}
	end := make(chan struct{})
	go func() { watchAlerts(ctx, e, cfg); close(end) }()
	select {
	case <-count:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("no delayed alert")
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-end
	ctx, cancel = context.WithTimeout(context.Background(), 1300*time.Millisecond)
	defer cancel()
	watchAlerts(ctx, e, cfg)
	if len(count) != 0 {
		t.Fatal("duplicate after restart")
	}
}
func TestInterruptedDemoSeed(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	ctx := context.Background()
	err = e.put(ctx, Seat{ID: "api-refactor", CLI: "Codex", State: "working", Rule: "turn.progress", At: 1000, Since: 1000, Usage: Usage{At: 1000, Tokens: 19000}})
	if err != nil {
		t.Fatal(err)
	}
	if err = seed(ctx, e); err != nil {
		t.Fatal(err)
	}
	a, n := e.board()
	if len(a) != 24 || n != 288 || len(e.seats["api-refactor"].Points) != 12 {
		t.Fatal(len(a), n)
	}
}

// An incomplete demo started under other names is refused, not resumed with a
// second set of names.
func TestInterruptedDemoSeedFromOtherNames(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	ctx := context.Background()
	if err = e.put(ctx, Seat{ID: "earlier-name", CLI: "Codex", State: "working", Rule: "turn.progress", At: 1000, Since: 1000}); err != nil {
		t.Fatal(err)
	}
	if err = seed(ctx, e); err == nil {
		t.Fatal("resumed another release's demo")
	}
	if a, n := e.board(); len(a) != 1 || n != 1 {
		t.Fatal(len(a), n)
	}
}

func TestSessionAPIAliases(t *testing.T) {
	e, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	if err = e.put(context.Background(), Seat{ID: "api-refactor", State: "working"}); err != nil {
		t.Fatal(err)
	}
	h := handler(e, false, t.TempDir())
	for _, name := range []string{"sessions", "seats"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/"+name, nil))
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(rr.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		var rows []Seat
		if err := json.Unmarshal(envelope[name], &rows); err != nil || len(rows) != 1 || rows[0].ID != "api-refactor" {
			t.Fatalf("invalid %s listing", name)
		}
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/"+name+"/api-refactor", nil))
		key := "Session"
		if name == "seats" {
			key = "Seat"
		}
		var detail map[string]json.RawMessage
		if err := json.Unmarshal(rr.Body.Bytes(), &detail); err != nil || len(detail[key]) == 0 {
			t.Fatalf("invalid %s detail", name)
		}
	}
}

// A question with choices waits for a person; the same words higher up, or in a
// sentence, do not.
func TestAQuestionWithChoicesAwaitsAnAnswer(t *testing.T) {
	r, err := loadRules("config/rules.json")
	if err != nil {
		t.Fatal(err)
	}
	footer := "Enter to select · ↑/↓ to navigate · Esc to cancel"
	menu := "  1. First choice\n     What it does.\n  4. Type something.\n────────\n  5. Chat about this\n\n" + footer + "\n"
	for screen, want := range map[string]string{
		menu: "question.dialog",
		strings.Replace(menu, "↑/↓", "Tab/Arrow keys", 1):      "question.dialog",
		"the footer says " + footer + " when a menu is open\n": "screen.unrecognized",
		footer + "\none\ntwo\n❯ \n":                            "prompt.ready",
	} {
		if _, rule, _ := r.classify([]byte(screen)); rule != want {
			t.Errorf("%q: %q, want %q", screen, rule, want)
		}
	}
}
