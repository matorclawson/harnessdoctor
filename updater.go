package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The Updates & About tab. The server only asks GitHub which release is the
// latest and writes an intent to install it; it never downloads or installs one.
// A separate root-owned helper (upgrade-apply.sh) does that, from the fixed
// release origin and not from anything the service gives it.

const (
	releaseAPI    = "https://api.github.com/repos/rodriveracom/harnessdoctor/releases/latest"
	releaseCache  = 6 * time.Hour
	releaseGap    = time.Minute
	releaseNotes  = 1500
	releaseMaxLen = 1 << 20
	requestName   = "upgrade-request.json"
)

// stableTag is a release tag the updater will offer: v, three numbers, no suffix.
var stableTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// releaseInfo is what is known of the latest release.
type releaseInfo struct {
	Version   string
	Notes     string
	URL       string
	Published int64
}

// updater remembers the latest release for six hours and asks again no more than
// once a minute. fetch is replaced in tests.
type updater struct {
	mu    sync.Mutex
	fetch func(ctx context.Context, url string) ([]byte, error)
	info  *releaseInfo
	at    time.Time // when info was read
	tried time.Time // when GitHub was last asked
	err   string    // why the last ask failed
	clock func() time.Time
}

func (u *updater) now() time.Time {
	if u.clock != nil {
		return u.clock()
	}
	return time.Now()
}

// githubFetch reads one fixed address. A redirect to any other host is refused.
func githubFetch(ctx context.Context, url string) ([]byte, error) {
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.Host != "api.github.com" {
			return errors.New("redirected away from api.github.com")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "harnessdoctor/"+version)
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub answered %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, releaseMaxLen))
}

// parseRelease reads the answer of the latest-release call. A draft, a
// prerelease and a tag that is not three plain numbers are no release.
func parseRelease(b []byte) (releaseInfo, error) {
	var r struct {
		Tag        string `json:"tag_name"`
		Body       string `json:"body"`
		URL        string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Published  string `json:"published_at"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return releaseInfo{}, errors.New("GitHub's answer could not be read")
	}
	if r.Draft || r.Prerelease || !stableTag.MatchString(r.Tag) {
		return releaseInfo{}, errors.New("the latest release is not a stable one")
	}
	info := releaseInfo{Version: strings.TrimPrefix(r.Tag, "v"), Notes: trimNotes(r.Body)}
	// The page of the release, only if it is on github.com.
	if strings.HasPrefix(r.URL, "https://github.com/rodriveracom/harnessdoctor/") {
		info.URL = r.URL
	}
	if t, err := time.Parse(time.RFC3339, r.Published); err == nil {
		info.Published = t.Unix()
	}
	return info, nil
}

// trimNotes is the start of the release notes as text: no more than releaseNotes
// characters, cut at a character boundary. The page shows it as text, never as HTML.
func trimNotes(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= releaseNotes {
		return s
	}
	return string([]rune(s)[:releaseNotes]) + "…"
}

// checked is what the tab shows of the check.
type checked struct {
	Info  *releaseInfo
	Age   time.Duration // since the answer was read
	Error string        // why the last ask failed, with Info the older answer if any
}

// latest returns the cached answer, or asks GitHub: when there is none, when the
// cache is six hours old, or when force is set and a minute has passed.
func (u *updater) latest(ctx context.Context, force bool) checked {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.now()
	stale := u.info == nil || now.Sub(u.at) >= releaseCache
	if !(stale && now.Sub(u.tried) >= releaseGap) && !(force && now.Sub(u.tried) >= releaseGap) {
		return u.view(now)
	}
	fetch := u.fetch
	if fetch == nil {
		fetch = githubFetch
	}
	u.tried = now
	b, err := fetch(ctx, releaseAPI)
	if err == nil {
		var info releaseInfo
		if info, err = parseRelease(b); err == nil {
			u.info, u.at, u.err = &info, now, ""
			return u.view(now)
		}
	}
	u.err = err.Error()
	return u.view(now)
}

func (u *updater) view(now time.Time) checked {
	c := checked{Error: u.err}
	if u.info != nil {
		i := *u.info
		c.Info, c.Age = &i, now.Sub(u.at)
	}
	return c
}

// requestUpgrade writes the intent to install version, and nothing else: no path,
// no URL, no file. The helper checks the version itself and fetches the release
// from the fixed origin. It is refused unless version is the latest release this
// server has read, is newer than the running one, and no request is waiting.
func (u *updater) requestUpgrade(dir, version string, owner string) error {
	u.mu.Lock()
	info := u.info
	u.mu.Unlock()
	if info == nil || info.Version != version || !stableTag.MatchString("v"+version) {
		return errors.New("that is not the latest release this server has read")
	}
	if !before(currentVersion(), version) {
		return errors.New("that release is not newer than the one running")
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	body, _ := json.Marshal(struct {
		Version string `json:"version"`
		Nonce   string `json:"nonce"`
		At      int64  `json:"at"`
		By      string `json:"by"`
	}{version, hex.EncodeToString(nonce), time.Now().Unix(), owner})
	// Exclusive: a request that is waiting is not replaced, so two clicks make one request.
	f, err := os.OpenFile(filepath.Join(dir, requestName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if os.IsExist(err) {
			return errors.New("an upgrade is already waiting to be applied")
		}
		return err
	}
	if _, err = f.Write(body); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(filepath.Join(dir, requestName))
	}
	return err
}

// currentVersion is the version running; a variable in tests.
var currentVersion = func() string { return version }

// upgradeStatus is what the root helper wrote of the last upgrade it ran.
type upgradeStatus struct {
	State string   `json:"state"` // queued, running, succeeded, rolled-back, rollback-failed, refused
	From  string   `json:"from"`
	To    string   `json:"to"`
	At    int64    `json:"at"`
	Log   []string `json:"log"`
}

// readUpgradeStatus reads the helper's status file, which lives in a root-owned
// directory: base/state/upgrade-status.json. Nothing there, or something that is not
// a status, is no status.
func readUpgradeStatus(base string) *upgradeStatus {
	path := filepath.Join(base, "state", "upgrade-status.json")
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return nil
	}
	var s upgradeStatus
	if json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&s) != nil {
		return nil
	}
	switch s.State {
	case "queued", "running", "succeeded", "rolled-back", "rollback-failed", "refused":
	default:
		return nil
	}
	if len(s.Log) > 40 {
		s.Log = s.Log[len(s.Log)-40:]
	}
	return &s
}

// waitingRequest says whether an upgrade request is waiting to be applied.
func waitingRequest(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, requestName))
	return err == nil
}
