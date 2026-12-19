package main

// A read-only key lets a program read the board, and nothing else. Its owner
// allows it once in a signed-in browser, through the same two codes as any
// pairing, and can revoke it under Devices. Keys are kept apart from devices,
// so that nothing that accepts a device accepts them, and a release without
// them never mistakes one for a collector.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const boardPath = "/api/reader/board"

var readerClock = now

type reader struct {
	ID, Status, Host, User, Flow string
	Public                       []byte
	PendingUntil, Seen           int64
	Nonces                       map[string]int64
}

// holdsKey reports whether a public key is already stored under another ID,
// whatever kind it is. The caller holds the fleet lock.
func (f *fleet) holdsKey(public []byte, except string) bool {
	for id, d := range f.state.Devices {
		if id != except && bytes.Equal(d.Public, public) {
			return true
		}
	}
	for id, k := range f.state.Readers {
		if id != except && bytes.Equal(k.Public, public) {
			return true
		}
	}
	return false
}

// boardRow is a row of the overview as a read-only key sees it: these fields
// and no others, whatever a row comes to hold. Names are those of /api/sessions.
type boardRow struct {
	ID, CLI, Host, State, Rule string
	Name                       string `json:",omitempty"`
	Since, Activity, At        int64
	Window                     int
	Usage                      boardUsage
	Mail                       *boardMail
	// The folder the harness is configured from, when its process began, and
	// what the state was read from and when. No config email.
	Config     string
	Started    int64
	FlagSource string
	FlagAt     int64
}
type boardMail struct {
	Unread, Pending int
	Oldest          int64
}
type boardUsage struct {
	Tokens              int
	At                  int64
	Model, Effort       string // of the latest turn; empty is unknown
	Version             string // of the harness
	ModelAt, ModelSince int64
	ModelOpen           bool // the model may be older than ModelSince
}

// boardAnswer is what a read-only key is given: the rows of the overview, and
// for each configured owner how old its open pull requests are.
type boardAnswer struct {
	At           int64         `json:"at"`
	Sessions     []boardRow    `json:"sessions"`
	PullRequests []ownerCounts `json:"pullRequests"`
}
type ownerCounts struct {
	Owner, Status string
	At            int64
	Old, Quiet    int
	Partial       bool
	OldSince      time.Time
	Repositories  []repoCounts
}
type repoCounts struct {
	Name             string
	Archived         bool
	Open, Old, Quiet int
	More, AgeUnknown bool
	OldSince         time.Time
}

// readBoard leaves out what a reader has no use for: the activity lines, which
// are the owner's to read, screen fingerprints, process and transcript
// bookkeeping, and pull request titles.
func (e *Engine) readBoard() boardAnswer {
	rows, _ := e.board()
	answer := boardAnswer{At: now(), Sessions: []boardRow{}, PullRequests: []ownerCounts{}}
	for _, s := range rows {
		var mail *boardMail
		if s.Mail != nil {
			mail = &boardMail{s.Mail.Unread, s.Mail.Pending, s.Mail.Oldest}
		}
		answer.Sessions = append(answer.Sessions, boardRow{ID: s.ID, Name: s.Name, CLI: s.CLI, Host: s.Host, State: s.State, Rule: s.Rule, Since: s.Since, Activity: s.Activity, At: s.At, Window: s.Window, Usage: boardUsage{s.Usage.Tokens, s.Usage.At, s.Usage.Model, s.Usage.Effort, s.Usage.Version, s.Usage.ModelAt, s.Usage.ModelSince, s.Usage.ModelOpen}, Mail: mail, Config: s.Config, Started: s.Started, FlagSource: s.FlagSource, FlagAt: s.FlagAt})
	}
	for _, o := range e.owners.view() {
		c := ownerCounts{Owner: o.Name, Status: o.Status, At: o.At, Old: o.Old, Quiet: o.Quiet, Partial: o.Partial, OldSince: o.OldSince, Repositories: []repoCounts{}}
		for _, r := range o.Repos {
			if r.Old > 0 || r.Quiet > 0 || r.More || r.AgeUnknown {
				c.Repositories = append(c.Repositories, repoCounts{r.Name, r.Archived, r.Open, r.Old, r.Quiet, r.More, r.AgeUnknown, r.OldSince})
			}
		}
		answer.PullRequests = append(answer.PullRequests, c)
	}
	return answer
}

// readerAPI answers a request signed with an allowed read-only key.
func (f *fleet) readerAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.URL.RawQuery != "" || r.URL.Path != boardPath {
		http.Error(w, "invalid request", 400)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil {
		http.Error(w, "request too large", 413)
		return
	}
	if !f.admitReader(w, r, body) {
		return
	}
	// Built without the fleet lock, which showing the rows takes itself.
	jsonOut(w, f.e.readBoard())
}

func (f *fleet) admitReader(w http.ResponseWriter, r *http.Request, body []byte) bool {
	f.Lock()
	defer f.Unlock()
	if f.stuck() {
		http.Error(w, "collector store needs recovery", 503)
		return false
	}
	// One reading of the clock: a nonce is forgotten only once its request
	// could no longer pass the time check.
	at := readerClock()
	id, stamp, nonce := r.Header.Get("HD-Device"), r.Header.Get("HD-Time"), r.Header.Get("HD-Nonce")
	k := f.state.Readers[id]
	ts, err := strconv.ParseInt(stamp, 10, 64)
	sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("HD-Signature"))
	if k == nil || k.Status != "approved" || len(k.Public) != ed25519.PublicKeySize || err != nil || ts < at-60 || ts > at+60 || !noncePattern.MatchString(nonce) || !ed25519.Verify(k.Public, signedText(id, r.Method, r.URL.Path, stamp, nonce, body), sig) {
		http.Error(w, "this read-only key is not accepted", 403)
		return false
	}
	for n, exp := range k.Nonces {
		if exp < at {
			delete(k.Nonces, n)
		}
	}
	if _, used := k.Nonces[nonce]; used {
		http.Error(w, "replay", 409)
		return false
	}
	if k.Nonces == nil {
		k.Nonces = map[string]int64{}
	}
	k.Nonces[nonce], k.Seen = ts+60, at
	return f.save(w)
}

// prune drops keys whose pairing was never finished. The caller holds the fleet
// lock.
func (f *fleet) pruneReaders() {
	for id, k := range f.state.Readers {
		if k.Status != "approved" && now() >= k.PendingUntil {
			delete(f.state.Readers, id)
		}
	}
}

func (k *reader) row() deviceRow {
	row := deviceRow{ID: k.ID, Name: named(k.Host, k.User), Kind: "Read-only key", Status: "Ready", Tone: "good", Seen: "Never", Revocable: true}
	if k.Seen > 0 {
		row.Seen = when(k.Seen)
	}
	return row
}

func readerProfilePath() (string, error) {
	path, err := profilePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "reader.json"), nil
}

const readerUsage = "usage: harnessdoctor reader pair https://SERVER"

func readerCommand(args []string) error {
	fs := flag.NewFlagSet("reader", flag.ContinueOnError)
	if len(args) == 0 || args[0] != "pair" {
		return errors.New(readerUsage)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 1 || !serverURL(fs.Arg(0)) {
		return errors.New(readerUsage)
	}
	path, err := readerProfilePath()
	if err != nil {
		return err
	}
	return pairReader(context.Background(), strings.TrimRight(fs.Arg(0), "/"), path, os.Stdin, os.Stdout)
}

func pairReader(ctx context.Context, server, path string, in io.Reader, out io.Writer) error {
	if err := privateProfile(path); err != nil {
		return err
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return fmt.Errorf("%s already holds a key. Revoke it under Devices and move the file aside to pair again", path)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	host, name := reporter()
	body, err := json.Marshal(map[string]any{"public": key.Public(), "telemetry": false, "reader": true, "host": host, "user": name})
	if err != nil {
		return err
	}
	var begun startReply
	status, err := handshakePost(ctx, server, startPath, body, map[string]string{"HD-Version": version}, &begun)
	if err != nil {
		return nextAction(status, server, err)
	}
	fmt.Fprintf(out, "This asks for a key that can only read the board. In a browser signed in as owner, open %s/login?request=%s and paste this code there.\n", server, begun.View)
	fmt.Fprintf(out, "Code from your CLI: %s\nIt expires in ten minutes.\n", begun.Code)
	id, err := confirmCodes(ctx, server, begun.Request, in, out)
	if err != nil {
		return err
	}
	if err = atomicJSON(path, profile{server, id, key}); err != nil {
		return err
	}
	fmt.Fprintln(out, "Code accepted. The browser page finishes by itself. Then read the board with:\nharnessdoctor status --json")
	return nil
}

// boardWithKey reads the board with this account's read-only key. A server
// given must be the one the key was made for.
func boardWithKey(ctx context.Context, server string) (json.RawMessage, error) {
	path, err := readerProfilePath()
	if err != nil {
		return nil, err
	}
	if err = privateProfile(path); err != nil {
		return nil, err
	}
	p, err := readReaderProfile(path)
	if err != nil {
		return nil, err
	}
	if server != "" && strings.TrimRight(server, "/") != p.Server {
		return nil, errors.New("the read-only key here is for another server")
	}
	var board json.RawMessage
	if err = send(ctx, p, boardPath, struct{}{}, &board); err != nil {
		return nil, fmt.Errorf("the board could not be read: %w", err)
	}
	return board, nil
}

// readReaderProfile validates the local key without creating or changing files.
func readReaderProfile(path string) (profile, error) {
	const missing = "no read-only key here: run harnessdoctor reader pair https://SERVER and have the owner allow it"
	info, err := os.Stat(path)
	if err != nil {
		return profile{}, errors.New(missing)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return profile{}, errors.New("read-only key requires a regular file with private permissions (0600)")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return profile{}, errors.New(missing)
	}
	var p profile
	if json.Unmarshal(b, &p) != nil || len(p.Key) != ed25519.PrivateKeySize || !serverURL(p.Server) || p.ID == "" {
		return profile{}, errors.New("invalid read-only key file")
	}
	return p, nil
}

func readerKeyFor(server string) bool {
	path, err := readerProfilePath()
	if err != nil {
		return false
	}
	p, err := readReaderProfile(path)
	return err == nil && p.Server == strings.TrimRight(server, "/")
}
