package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestContractMailCounter(t *testing.T) {
	var cases []struct {
		Name  string
		Steps []struct {
			After                        int
			Seat, Client, Stdout, Stderr string
			Exit, Pad                    int
			Want                         struct {
				Asked bool
				Seats map[string]Mail
				Error string
			}
		}
	}
	contractCases(t, "collector/mail-counter.json", &cases)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, body string, mode os.FileMode) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("client", "#!/bin/sh\nd=${0%/*}\necho \"$@\" >> \"$d/calls\"\ncat \"$d/stdout\"\ncat \"$d/stderr\" >&2\nexit \"$(cat \"$d/exit\")\"\n", 0700)
			var m mailCounter
			calls := ""
			for i, s := range c.Steps {
				client := s.Client
				if client == "" {
					client = "client"
				}
				write("stdout", s.Stdout+strings.Repeat(" ", s.Pad), 0600)
				write("stderr", s.Stderr, 0600)
				write("exit", strconv.Itoa(s.Exit), 0600)
				config := Config{MailSeat: s.Seat, MailClient: filepath.Join(dir, client)}
				got, asked, err := m.read(context.Background(), config, time.Unix(1767225600+int64(s.After), 0))
				said := ""
				if err != nil {
					said = err.Error()
				}
				if asked != s.Want.Asked || said != s.Want.Error || !reflect.DeepEqual(got, s.Want.Seats) {
					t.Fatalf("step %d: asked %v, %q, %v", i, asked, said, got)
				}
				// The client is run only for a mailbox name, and only as asked.
				if asked && client == "client" && validID(s.Seat) {
					calls += "--seat " + s.Seat + " mail-counts\n"
				}
				if b, _ := os.ReadFile(filepath.Join(dir, "calls")); string(b) != calls {
					t.Fatalf("step %d: calls %q", i, b)
				}
			}
		})
	}
}
