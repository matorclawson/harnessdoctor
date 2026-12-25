package main

// What a harness says about its model before a turn records it: its status line,
// the output of its model command, and for Google agy the transcript of the
// conversation its process holds open.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var (
	// The status line agy draws under its input box, and its older spelling.
	agyFooter  = regexp.MustCompile(`(?:^|\s)auto · (Gemini [A-Za-z0-9. ]{1,30}?) · (low|medium|high|xhigh|max)(?: · |\s*$)`)
	agyFooterp = regexp.MustCompile(`(?:^|\s)(Gemini [A-Za-z0-9. ]{1,30}?) \((Low|Medium|High|Xhigh|Max)\)\s*$`)
	// Codex draws the model, its level and the folder on one line.
	codexFooter = regexp.MustCompile(`^\s*(GPT-\d+(?:\.\d+)?(?:[- ][A-Za-z]+)?) (minimal|low|medium|high|xhigh) · [~/]`)
)

// statusModel is the model and reasoning level a harness's status line shows.
// Only the last lines of the screen are read: the same words higher up are
// conversation.
func statusModel(cli string, screen []byte) (model, effort string) {
	lines := strings.Split(string(bytes.TrimRight(screen, " \n")), "\n")
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < 3; i-- {
		line := strings.TrimRight(lines[i], " ")
		if line == "" {
			continue
		}
		seen++
		var m []string
		switch cli {
		case "agy":
			if m = agyFooter.FindStringSubmatch(line); m == nil {
				m = agyFooterp.FindStringSubmatch(line)
			}
		case "Codex":
			m = codexFooter.FindStringSubmatch(line)
		}
		if m != nil {
			return modelName(strings.ToLower(strings.ReplaceAll(strings.TrimSpace(m[1]), " ", "-"))), effortName(strings.ToLower(m[2]))
		}
	}
	return "", ""
}

// showStatus takes what the status line shows over what the last turn recorded.
// agy's line names a family ("Gemini Neon") of which a transcript names the
// version ("gemini-4-neon"); the more exact name stays while they agree.
func showStatus(u *Usage, cli, model, effort string, at int64) {
	if model == "" {
		return
	}
	same := u.Model == model
	if !same && cli == "agy" && u.Model != "" {
		have := map[string]bool{}
		for _, p := range strings.Split(u.Model, "-") {
			have[p] = true
		}
		same = true
		for _, p := range strings.Split(model, "-") {
			same = same && have[p]
		}
	}
	if same {
		model = u.Model
		if effort == "" || effort == u.Effort {
			return
		}
	}
	u.ran(model, effort, at)
}

var (
	claudeSwitched = regexp.MustCompile(`^<local-command-stdout>Set model to (.*?)(?: and saved|</local-command-stdout>|$)`)
	ansiStyle      = regexp.MustCompile("\x1b\\[[0-9;]*m|`")
	claudeFamily   = regexp.MustCompile(`^(Opus|Sonnet|Haiku|Fable) (\d+)(?:\.(\d+))?(?: \(1M context\))?(?: \(default\))?$`)
)

// claudeSwitch is the model a record of Claude Code's model command names, or
// nothing for any other record or a name that is not recognized.
func claudeSwitch(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) != nil {
		return ""
	}
	m := claudeSwitched.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	name := strings.TrimSpace(ansiStyle.ReplaceAllString(m[1], ""))
	if f := claudeFamily.FindStringSubmatch(name); f != nil {
		id := "claude-" + strings.ToLower(f[1]) + "-" + f[2]
		if f[3] != "" {
			id += "-" + f[3]
		}
		if strings.Contains(name, "(1M context)") {
			id += "[1m]"
		}
		return id
	}
	if strings.HasPrefix(name, "claude-") {
		return modelName(name)
	}
	return ""
}

var agyBrainPath = regexp.MustCompile(`^(/.+/\.gemini/antigravity-cli/brain/[0-9a-f-]{36})(?:/|$)`)

// agyConversation is the transcript of the conversation a process holds open.
// Of several, the one written last.
func agyConversation(files []string) string {
	best, at := "", time.Time{}
	for _, f := range files {
		m := agyBrainPath.FindStringSubmatch(f)
		if m == nil {
			continue
		}
		p := m[1] + "/.system_generated/logs/transcript.jsonl"
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() && info.ModTime().After(at) {
			best, at = p, info.ModTime()
		}
	}
	return best
}

// agyTurn is the model, reasoning level, context and time of the latest reply in
// a transcript. Only its end is read, and of a record only those four. file and
// end say which record it is: whole seconds cannot tell a new one from one
// already read.
func agyTurn(path string) (model, effort string, tokens int, at int64, file uint64, end int64) {
	f := openOwn(path)
	if f == nil {
		return "", "", 0, 0, 0, 0
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", 0, 0, 0, 0
	}
	const part = 1 << 20
	start := int64(0)
	if info.Size() > part {
		if start, err = f.Seek(info.Size()-part, io.SeekStart); err != nil {
			return "", "", 0, 0, 0, 0
		}
	}
	text, _ := io.ReadAll(io.LimitReader(f, part))
	lines := bytes.Split(text, []byte("\n"))
	stop := start + int64(len(text))
	for i := len(lines) - 1; i >= 0; i, stop = i-1, stop-int64(len(lines[i]))-1 {
		var v struct {
			Model   string `json:"model"`
			Created string `json:"created_at"`
			Input   int    `json:"input_tokens"`
			Cached  int    `json:"cache_read_tokens"`
		}
		if json.Unmarshal(lines[i], &v) != nil || v.Model == "" || v.Input+v.Cached <= 0 {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, v.Created)
		if err != nil {
			continue
		}
		model = modelName(v.Model)
		for _, level := range []string{"low", "medium", "high", "xhigh", "max"} {
			if rest, ok := strings.CutSuffix(model, "-"+level); ok {
				model, effort = rest, level
				break
			}
		}
		return model, effort, v.Input + v.Cached, t.Unix(), info.Sys().(*syscall.Stat_t).Ino, stop
	}
	return "", "", 0, 0, 0, 0
}
