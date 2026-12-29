package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// censusCLICase is one run of the census command against a fake tmux and ps.
// In Args and Stderr, {dir} is a directory of the run; {uid} in a process
// listing is the account running it.
type censusCLICase struct {
	Name    string
	Args    []string
	Sockets []string // sockets in this account's tmux directory
	Files   []string // other files there
	Tmux    map[string]struct {
		Listing, Stderr string
		Exit            int
		Hangs           bool
	}
	NoTmux, PSFails bool
	Names, Process  string
	// Home is files of the home folder. Starts and LSOF are what those commands
	// print when asked for that list of processes, and nothing for another.
	Home, Starts, LSOF   map[string]string
	StartsExit, LSOFExit int
	Darwin               bool // Linux reads /proc in place of lsof
	Want                 struct {
		Exit           int
		Stdout, Stderr string
		StderrPrefix   string // where the rest is the implementation's own wording
	}
}

var censusAt = regexp.MustCompile(`\n "at": [0-9]+,`)

func TestContractCensusCommand(t *testing.T) {
	var cases []censusCLICase
	contractCases(t, "collector/census-cli.json", &cases)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Darwin && runtime.GOOS != "darwin" {
				t.Skip("asks lsof")
			}
			// A socket's path must be short.
			dir, err := os.MkdirTemp("/tmp", "hd")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			bin, fake := filepath.Join(dir, "bin"), filepath.Join(dir, "fake")
			sockets := filepath.Join(dir, "tmux-"+strconv.Itoa(os.Getuid()))
			for _, d := range []string{bin, fake, sockets} {
				if err = os.Mkdir(d, 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path, content string, mode os.FileMode) {
				if err := os.WriteFile(path, []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			if !c.NoTmux {
				// tmux -S PATH list-panes -a -F FORMAT
				write(filepath.Join(bin, "tmux"), "#!/bin/sh\nn=${2##*/}\n[ -f "+fake+"/$n.hangs ] && exec /bin/sleep 5\n/bin/cat "+fake+"/$n.out\n/bin/cat "+fake+"/$n.err >&2\nexit $(/bin/cat "+fake+"/$n.exit)\n", 0700)
			}
			for name, v := range c.Tmux {
				write(filepath.Join(fake, name+".out"), v.Listing, 0600)
				write(filepath.Join(fake, name+".err"), v.Stderr, 0600)
				write(filepath.Join(fake, name+".exit"), strconv.Itoa(v.Exit), 0600)
				if v.Hangs {
					write(filepath.Join(fake, name+".hangs"), "", 0600)
				}
			}
			uid := strconv.Itoa(os.Getuid())
			write(filepath.Join(fake, "comm"), strings.ReplaceAll(c.Names, "{uid}", uid), 0600)
			write(filepath.Join(fake, "args"), strings.ReplaceAll(c.Process, "{uid}", uid), 0600)
			exit := "0"
			if c.PSFails {
				exit = "1"
			}
			for path, content := range c.Home {
				path = filepath.Join(dir, path)
				if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				write(path, strings.ReplaceAll(content, "{dir}", dir), 0600)
			}
			for pids, content := range c.Starts {
				write(filepath.Join(fake, "starts."+pids), content, 0600)
			}
			for pids, content := range c.LSOF {
				write(filepath.Join(fake, "lsof."+pids), strings.ReplaceAll(content, "{dir}", dir), 0600)
			}
			// ps -o pid=,lstart= -p LIST, in UTC and the C locale, or
			// ps -axww -o pid=,ppid=,uid=,FORMAT=
			write(filepath.Join(bin, "ps"), "#!/bin/sh\nif [ \"$1\" = -o ]; then\n[ \"$LC_ALL,$TZ\" = C,UTC0 ] && /bin/cat "+fake+"/starts.$4\nexit "+strconv.Itoa(c.StartsExit)+"\nfi\nf=${3##*,}\n/bin/cat "+fake+"/${f%=}\nexit "+exit+"\n", 0700)
			// lsof -n -P -a -p LIST -Fpn
			write(filepath.Join(bin, "lsof"), "#!/bin/sh\n/bin/cat "+fake+"/lsof.$5\nexit "+strconv.Itoa(c.LSOFExit)+"\n", 0700)
			for _, name := range c.Sockets {
				l, err := net.Listen("unix", filepath.Join(sockets, name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { l.Close() })
			}
			for _, name := range c.Files {
				write(filepath.Join(sockets, name), "", 0600)
			}
			t.Setenv("PATH", bin)
			t.Setenv("TMUX_TMPDIR", dir)
			t.Setenv("HOME", dir)
			args := make([]string, len(c.Args))
			for i, a := range c.Args {
				args[i] = strings.ReplaceAll(a, "{dir}", dir)
			}
			previous, stderr := tmuxSocket, os.Stderr
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			tmuxSocket, os.Stderr = "", w
			said := make(chan []byte)
			go func() { b, _ := io.ReadAll(r); said <- b }()
			var out bytes.Buffer
			failed := censusCommand(args, &out)
			code := 0
			if failed != nil {
				// As must ends the program.
				io.WriteString(w, failed.Error()+"\n")
				code = 1
			}
			w.Close()
			tmuxSocket, os.Stderr = previous, stderr
			printed := censusAt.ReplaceAllString(strings.ReplaceAll(out.String(), dir, "{dir}"), "\n \"at\": 0,")
			complaint := strings.ReplaceAll(string(<-said), dir, "{dir}")
			if code != c.Want.Exit || printed != c.Want.Stdout {
				t.Errorf("exit %d, printed %q; want %d, %q", code, printed, c.Want.Exit, c.Want.Stdout)
			}
			if p := c.Want.StderrPrefix; p != "" {
				if !strings.HasPrefix(complaint, p) {
					t.Errorf("stderr %q, want it to begin %q", complaint, p)
				}
			} else if complaint != c.Want.Stderr {
				t.Errorf("stderr %q, want %q", complaint, c.Want.Stderr)
			}
		})
	}
}
