package main

// Google agy keeps its log open in a home of its own. What the page shows of an
// agy seat is read from there and from the process, never from its token file:
// the model from the process arguments, the account and the quota from the log
// the process holds open.

import (
	"context"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// agy compacts a conversation at a little over this many input tokens, and its
// transcript names no window, so this is the ceiling its context is read against.
const agyWindow = 500_000

var agyLogPath = regexp.MustCompile(`^(/.+)/\.gemini/antigravity-cli/log/cli-[0-9_]+\.log$`)

// agyLog is the log a process holds open, and the home it lies in. Of several
// the latest by name wins; no other file the process holds is looked at.
func agyLog(files []string) (home, log string) {
	for _, f := range files {
		if m := agyLogPath.FindStringSubmatch(f); m != nil && f > log {
			home, log = m[1], f
		}
	}
	return home, log
}

// agyModel is the value of --model in a process's arguments. The rest of them
// carry the seat's prompt and are not read.
func agyModel(args []string) string {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--model="); ok {
			return modelName(v)
		}
		if a == "--model" && i+1 < len(args) {
			return modelName(args[i+1])
		}
	}
	return ""
}

var (
	agyAccount = regexp.MustCompile(`applyAuthResult: email=([^\s,]+)`)
	agyStamp   = regexp.MustCompile(`^[IWEF](\d\d)(\d\d) (\d\d):(\d\d):(\d\d)`)
	agyQuota   = regexp.MustCompile(`(?i)individual quota reached.*?resets? in (?:(\d+)\s*h(?:ours?)?)?\s*(?:(\d+)\s*m(?:in(?:ute)?s?)?)?`)
	agyEmail   = regexp.MustCompile(`^[^@\s]{1,64}@[^@\s]{1,255}$`)
)

// agyRead reads an agy log: the account it signed in with and, if its latest
// quota line says when the quota returns, that time as Unix seconds. A log is
// read from its start and its end; a long one is not read between.
func agyRead(path string, now time.Time) (email string, resets int64, ok bool) {
	f := openOwn(path)
	if f == nil {
		return "", 0, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, false
	}
	const part = 256 << 10
	var text []byte
	if info.Size() <= 2*part {
		text, _ = io.ReadAll(io.LimitReader(f, 2*part))
	} else {
		head := make([]byte, part)
		n, _ := io.ReadFull(f, head)
		tail := make([]byte, part)
		m, _ := f.ReadAt(tail, info.Size()-part)
		text = append(head[:n], tail[:m]...)
	}
	for _, line := range strings.Split(string(text), "\n") {
		if m := agyAccount.FindStringSubmatch(line); m != nil && agyEmail.MatchString(m[1]) {
			email = m[1]
		}
		q := agyQuota.FindStringSubmatch(line)
		s := agyStamp.FindStringSubmatch(line)
		if q == nil || s == nil || q[1] == "" && q[2] == "" {
			continue
		}
		num := func(v string) int { n, _ := strconv.Atoi(v); return n }
		at := time.Date(info.ModTime().Year(), time.Month(num(s[1])), num(s[2]), num(s[3]), num(s[4]), num(s[5]), 0, info.ModTime().Location())
		if at.After(info.ModTime().Add(24 * time.Hour)) {
			at = at.AddDate(-1, 0, 0) // a log written across New Year
		}
		resets = at.Add(time.Duration(num(q[1]))*time.Hour + time.Duration(num(q[2]))*time.Minute).Unix()
	}
	if resets <= now.Unix() {
		resets = 0
	}
	return email, resets, true
}

// agyTranscript is what a row learns of the agy process it runs: where its log
// is, and its model from the arguments. The log's contents are read per sweep.
func agyTranscript(h censusHarness, args []string, files []string) transcript {
	home, log := agyLog(files)
	return transcript{cli: "agy", path: log, home: home, model: agyModel(args), talk: agyConversation(files)}
}

// readAgy fills a row from the agy process it runs: its model, and from its log
// the account (where the owner asked for accounts) and a used-up quota with when
// it returns. What an earlier sweep showed stands where the log cannot be read.
func readAgy(ctx context.Context, log transcript, prev Seat, s *Seat) {
	// What the same process showed before stands until a newer reply or status
	// line says otherwise.
	if prev.Started == log.started {
		s.Usage = prev.Usage
	}
	s.Started = log.started
	if s.Window == 0 { // a window set by hand outranks it
		s.Window = agyWindow
	}
	// Only a record not read before counts: one read again must not undo what a
	// status line has shown since. A new reply counts its context, and names the
	// model unless a status line has moved the model past it. Times are whole
	// seconds, so the same second is not older.
	if model, effort, tokens, at, file, end := agyTurn(log.talk); model != "" && (file != s.Usage.File || end != s.Usage.Offset) {
		if at >= s.Usage.ModelAt {
			s.Usage.ran(model, effort, at)
		}
		s.Usage.At, s.Usage.Tokens = at, tokens
		s.Usage.File, s.Usage.Offset = file, end
	}
	if s.Usage.Model == "" {
		s.Usage.Model = log.model
	}
	email, resets, ok := agyRead(log.path, time.Now())
	if !ok {
		// A log that cannot be read says nothing: what was shown stands, as
		// long as its quota time has not passed.
		// Only for the process that showed it: a restarted agy does not inherit
		// the old process's account or quota.
		if prev.Started == log.started {
			email, resets = prev.ConfigEmail, prev.Resets
		}
		if resets <= time.Now().Unix() {
			resets = 0
		}
	}
	if asked, _ := ctx.Value(emailKey{}).(bool); asked {
		s.ConfigEmail = email
	}
	s.Resets = resets
}

// agyHarnessFacts fills the facts of an agy process: its model from the process
// arguments and, where accounts are asked for, the account its log names.
func agyHarnessFacts(f *harnessFacts, args, files []string, emails bool) {
	if m := agyModel(args); m != "" {
		f.Source, f.Model = "the process arguments", m
	}
	if !emails {
		f.ConfigEmail = "not asked"
		return
	}
	if _, log := agyLog(files); log != "" {
		if email, _, ok := agyRead(log, time.Now()); ok && email != "" {
			f.ConfigEmail = email
		}
	}
}
