package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func release(tag, body string, mods ...func(map[string]any)) []byte {
	m := map[string]any{"tag_name": tag, "body": body, "html_url": "https://github.com/rodriveracom/harnessdoctor/releases/tag/" + tag, "published_at": "2026-12-23T10:00:00Z"}
	for _, f := range mods {
		f(m)
	}
	b, _ := json.Marshal(m)
	return b
}

func TestParseReleaseOffersOnlyStableReleases(t *testing.T) {
	got, err := parseRelease(release("v0.6.3", "Fixes <b>things</b>."))
	if err != nil || got.Version != "0.6.3" || got.Notes != "Fixes <b>things</b>." || got.Published == 0 || !strings.HasPrefix(got.URL, "https://github.com/rodriveracom/harnessdoctor/") {
		t.Fatalf("%+v %v", got, err)
	}
	for name, b := range map[string][]byte{
		"prerelease": release("v0.7.0", "", func(m map[string]any) { m["prerelease"] = true }),
		"draft":      release("v0.7.0", "", func(m map[string]any) { m["draft"] = true }),
		"suffix":     release("v0.7.0-rc.1", ""),
		"no v":       release("0.7.0", ""),
		"four parts": release("v0.7.0.1", ""),
		"leading 0":  release("v01.2.3", ""),
		"garbage":    []byte("<html>"),
	} {
		if _, err := parseRelease(b); err == nil {
			t.Errorf("%s was offered", name)
		}
	}
	// A page on another site is not linked.
	other, _ := parseRelease(release("v0.6.3", "", func(m map[string]any) { m["html_url"] = "https://evil.example/x" }))
	if other.URL != "" {
		t.Errorf("a foreign page was linked: %q", other.URL)
	}
}

func TestNotesAreCutAtACharacterAndKeptAsText(t *testing.T) {
	long := strings.Repeat("é", releaseNotes+50)
	got := trimNotes("  " + long + "  ")
	if r := []rune(got); len(r) != releaseNotes+1 || r[releaseNotes] != '…' || !strings.HasPrefix(got, "éé") {
		t.Fatalf("%d runes", len(r))
	}
	if trimNotes("short") != "short" {
		t.Fatal("short notes changed")
	}
}

func TestLatestIsCachedAndAskedForAtMostOncePerMinute(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	calls, answer := 0, release("v0.6.3", "n")
	var failing bool
	u := &updater{clock: func() time.Time { return now }, fetch: func(ctx context.Context, url string) ([]byte, error) {
		calls++
		if url != releaseAPI {
			t.Fatal("asked", url)
		}
		if failing {
			return nil, errors.New("GitHub answered 403")
		}
		return answer, nil
	}}
	ctx := context.Background()
	if c := u.latest(ctx, false); c.Info == nil || c.Info.Version != "0.6.3" || calls != 1 {
		t.Fatal("first ask", c, calls)
	}
	now = now.Add(time.Hour)
	u.latest(ctx, false)
	if calls != 1 {
		t.Fatal("a fresh answer was asked for again", calls)
	}
	// A forced check inside a minute of the last ask is the cached answer.
	now = now.Add(10 * time.Second)
	u.tried = now.Add(-30 * time.Second)
	u.latest(ctx, true)
	if calls != 1 {
		t.Fatal("forced checks were not limited", calls)
	}
	u.tried = now.Add(-2 * time.Minute)
	answer = release("v0.6.4", "")
	if c := u.latest(ctx, true); calls != 2 || c.Info.Version != "0.6.4" {
		t.Fatal("a forced check after a minute", calls, c)
	}
	// Six hours on it is asked again, and a failure keeps the older answer and says why.
	now = now.Add(7 * time.Hour)
	failing = true
	c := u.latest(ctx, false)
	if calls != 3 || c.Info == nil || c.Info.Version != "0.6.4" || !strings.Contains(c.Error, "403") || c.Age < 7*time.Hour {
		t.Fatal("failure", calls, c)
	}
}

func TestOnlyTheLatestNewerReleaseCanBeRequestedAndOnlyOnce(t *testing.T) {
	was := currentVersion
	currentVersion = func() string { return "0.6.2" }
	defer func() { currentVersion = was }()
	u := &updater{fetch: func(context.Context, string) ([]byte, error) { return release("v0.6.3", ""), nil }}
	dir, base := t.TempDir(), t.TempDir()
	if err := u.requestUpgrade(dir, base, "0.6.3", "owner"); err == nil {
		t.Fatal("a release nothing has read was accepted")
	}
	u.latest(context.Background(), false)
	for _, v := range []string{"0.6.4", "0.6.2", "0.6.1", "../0.6.3", "0.6.3 ", "v0.6.3", ""} {
		if err := u.requestUpgrade(dir, base, v, "owner"); err == nil {
			t.Errorf("%q was accepted", v)
		}
	}
	if err := u.requestUpgrade(dir, base, "0.6.3", "owner"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, requestName))
	if err != nil {
		t.Fatal(err)
	}
	// Only intent: a version and a nonce, who asked and when. No path, no URL, no file.
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || len(m) != 4 || m["version"] != "0.6.3" || len(m["nonce"].(string)) != 32 || m["by"] != "owner" {
		t.Fatalf("%s", b)
	}
	if info, _ := os.Stat(filepath.Join(dir, requestName)); info.Mode().Perm() != 0600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
	if err := u.requestUpgrade(dir, base, "0.6.3", "owner"); err == nil || !strings.Contains(err.Error(), "already waiting") {
		t.Fatalf("a second request: %v", err)
	}
	if !waitingRequest(dir) {
		t.Fatal("the request is not seen as waiting")
	}
}

func TestGitHubIsNeverFollowedToAnotherHost(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) }))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, 302)
	}))
	defer first.Close()
	if _, err := githubFetch(context.Background(), first.URL); err == nil || !strings.Contains(err.Error(), "redirected away") {
		t.Fatalf("a redirect to another host was followed: %v", err)
	}
	// A refusal from GitHub is an error with its code.
	deny := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }))
	defer deny.Close()
	if _, err := githubFetch(context.Background(), deny.URL); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("%v", err)
	}
}

func TestUpgradeStatusIsReadOnlyFromTheRootOwnedFile(t *testing.T) {
	base := t.TempDir()
	os.MkdirAll(filepath.Join(base, "state"), 0755)
	write := func(s string) { os.WriteFile(filepath.Join(base, "state", "upgrade-status.json"), []byte(s), 0644) }
	if readUpgradeStatus(base) != nil {
		t.Fatal("a status from nothing")
	}
	write(`{"state":"rolled-back","from":"0.6.2","to":"0.6.3","at":1797950000,"log":["a","b"]}`)
	if s := readUpgradeStatus(base); s == nil || s.State != "rolled-back" || s.To != "0.6.3" || len(s.Log) != 2 {
		t.Fatalf("%+v", s)
	}
	write(`{"state":"succeeded-but-made-up"}`)
	if readUpgradeStatus(base) != nil {
		t.Fatal("an unknown state was believed")
	}
	write("not json")
	if readUpgradeStatus(base) != nil {
		t.Fatal("garbage was believed")
	}
	var many []string
	for i := 0; i < 100; i++ {
		many = append(many, "line")
	}
	b, _ := json.Marshal(map[string]any{"state": "succeeded", "log": many})
	write(string(b))
	if s := readUpgradeStatus(base); s == nil || len(s.Log) != 40 {
		t.Fatalf("%+v", s)
	}
	write(`{"state":"succeeded","log":["` + strings.Repeat("x", 70<<10) + `"]}`)
	if readUpgradeStatus(base) != nil {
		t.Fatal("an oversize file was read")
	}
}

func TestOnlyTheOwnerWithTheFormTokenCanCheckOrRequest(t *testing.T) {
	was := currentVersion
	currentVersion = func() string { return "0.6.2" }
	defer func() { currentVersion = was }()
	s := newSite(t)
	s.a.updates.fetch = func(context.Context, string) ([]byte, error) { return release("v0.6.3", "Notes here"), nil }
	b := s.owner()
	s.pair(b, true)
	_, page := b.do("GET", "/settings/updates", nil)
	for _, want := range []string{"Version 0.6.3 is available.", "Notes here", "Check for updates", "not installed on this server", "installs only a release signed with the release key", "checks checksums only", "MANIFEST.json.sig beside it"} {
		if !strings.Contains(page, want) {
			t.Errorf("Updates lacks %q", want)
		}
	}
	// With no helper the page offers no button.
	if strings.Contains(page, "Upgrade to v0.6.3") {
		t.Error("an Upgrade button without a helper")
	}
	csrf := b.match(page, `name="csrf" value="([^"]+)"`)
	if code, _ := b.do("POST", "/settings/updates/upgrade", url.Values{"version": {"0.6.3"}}); code != 403 {
		t.Errorf("no token: %d", code)
	}
	if code, _ := s.browser().do("POST", "/settings/updates/upgrade", url.Values{"version": {"0.6.3"}, "csrf": {csrf}}); code == 303 || waitingRequest(filepath.Dir(s.f.path)) {
		t.Errorf("another browser: %d", code)
	}
	if code, _ := b.do("POST", "/settings/updates/upgrade", url.Values{"version": {"0.9.9"}, "csrf": {csrf}}); code != 409 || waitingRequest(filepath.Dir(s.f.path)) {
		t.Errorf("a version that is not the latest: %d", code)
	}
	if code, _ := b.do("POST", "/settings/updates/upgrade", url.Values{"version": {"0.6.3"}, "csrf": {csrf}}); code != 303 || !waitingRequest(filepath.Dir(s.f.path)) {
		t.Errorf("the owner's request: %d", code)
	}
	if code, body := b.do("POST", "/settings/updates/upgrade", url.Values{"version": {"0.6.3"}, "csrf": {csrf}}); code != 409 || !strings.Contains(body, "already waiting") {
		t.Errorf("a second request: %d", code)
	}
	if code, _ := b.do("POST", "/settings/updates/check", url.Values{"csrf": {csrf}}); code != 303 {
		t.Errorf("check: %d", code)
	}
}

func TestTheRequestAppearsWholeOrNotAtAll(t *testing.T) {
	was := currentVersion
	currentVersion = func() string { return "0.6.2" }
	defer func() { currentVersion = was; beforePublish = nil }()
	u := &updater{fetch: func(context.Context, string) ([]byte, error) { return release("v0.6.3", ""), nil }}
	u.latest(context.Background(), false)
	dir, base := t.TempDir(), t.TempDir()
	// While the request is written and synced under another name, a job watching the
	// real name sees nothing; once published, what it reads is the whole request.
	beforePublish = func() {
		if waitingRequest(dir) {
			t.Error("the request was visible before it was complete")
		}
	}
	if err := u.requestUpgrade(dir, base, "0.6.3", "owner"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, requestName))
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || len(m) != 4 {
		t.Fatalf("what the job reads: %q", b)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("a temporary file was left: %v", entries)
	}
	// Many clicks at once make one request.
	os.Remove(filepath.Join(dir, requestName))
	beforePublish = nil
	results := make(chan error, 12)
	for i := 0; i < 12; i++ {
		go func() { results <- u.requestUpgrade(dir, base, "0.6.3", "owner") }()
	}
	won := 0
	for i := 0; i < 12; i++ {
		if <-results == nil {
			won++
		}
	}
	if won != 1 {
		t.Fatalf("%d requests were accepted", won)
	}
	if entries, _ = os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("temporary files were left: %v", entries)
	}
}

func writeStatus(t *testing.T, base, state string, beat time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Join(base, "state"), 0755)
	os.WriteFile(filepath.Join(base, "state", "upgrade-status.json"), []byte(`{"state":"`+state+`","from":"0.6.2","to":"0.6.3","at":1,"log":["x"]}`), 0644)
	hb := filepath.Join(base, "state", "upgrade-heartbeat")
	os.Remove(hb)
	if !beat.IsZero() {
		os.WriteFile(hb, []byte(strconv.FormatInt(beat.Unix(), 10)+"\n"), 0644)
	}
}

func TestAWorkingStatusWithoutARecentBeatIsInterruptedNeverSuccess(t *testing.T) {
	base := t.TempDir()
	now := time.Now()
	for _, c := range []struct {
		name  string
		state string
		beat  time.Time
		want  string
	}{
		{"running with a fresh beat", "running", now.Add(-10 * time.Second), "running"},
		{"running with an old beat", "running", now.Add(-5 * time.Minute), "interrupted"},
		{"running with no beat", "running", time.Time{}, "interrupted"},
		{"queued with no beat", "queued", time.Time{}, "interrupted"},
		{"succeeded needs no beat", "succeeded", time.Time{}, "succeeded"},
		{"rolled back needs no beat", "rolled-back", time.Time{}, "rolled-back"},
		{"failed needs no beat", "failed", time.Time{}, "failed"},
		{"the helper's own interrupted", "interrupted", time.Time{}, "interrupted"},
	} {
		writeStatus(t, base, c.state, c.beat)
		s := readUpgradeStatusAt(base, now)
		if s == nil || s.State != c.want {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
	// A beat that is not a time is no beat.
	writeStatus(t, base, "running", time.Time{})
	os.WriteFile(filepath.Join(base, "state", "upgrade-heartbeat"), []byte("soon"), 0644)
	if s := readUpgradeStatusAt(base, now); s.State != "interrupted" {
		t.Errorf("a made-up beat: %+v", s)
	}
}

func TestNoRequestWhileTheHelperIsAtWork(t *testing.T) {
	was := currentVersion
	currentVersion = func() string { return "0.6.2" }
	defer func() { currentVersion = was }()
	u := &updater{fetch: func(context.Context, string) ([]byte, error) { return release("v0.6.3", ""), nil }}
	u.latest(context.Background(), false)
	dir, base := t.TempDir(), t.TempDir()
	// The helper has taken the request and is applying it: no request file, a fresh beat.
	writeStatus(t, base, "running", time.Now())
	if err := u.requestUpgrade(dir, base, "0.6.3", "owner"); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("a second request during the apply: %v", err)
	}
	if waitingRequest(dir) {
		t.Fatal("a request was written")
	}
	// Once it is interrupted, or done, a new request is accepted.
	writeStatus(t, base, "running", time.Now().Add(-10*time.Minute))
	if err := u.requestUpgrade(dir, base, "0.6.3", "owner"); err != nil {
		t.Fatalf("after an interruption: %v", err)
	}
}
