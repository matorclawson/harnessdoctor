package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAgyStatusLineEmitsOnlyBoundedTaskState(t *testing.T) {
	for _, tc := range []struct{ input, want string }{{`{"agent_state":"idle","task_count":2,"email":"private@example.org","cwd":"/private"}`, "harnessdoctor-agy tasks=2 state=idle at=123\n"}, {`{"agent_state":"working"}`, "harnessdoctor-agy tasks=unknown state=working at=123\n"}} {
		var out bytes.Buffer
		if err := agyStatusLineAt(strings.NewReader(tc.input), &out, 123); err != nil || out.String() != tc.want {
			t.Fatalf("out=%q err=%v", out.String(), err)
		}
	}
	for _, input := range []string{`{"agent_state":"idle","task_count":null}`, `{"agent_state":"idle","task_count":   null  }`} {
		var out bytes.Buffer
		if err := agyStatusLineAt(strings.NewReader(input), &out, 123); err != nil || out.String() != "harnessdoctor-agy tasks=unknown state=idle at=123\n" {
			t.Fatalf("null output=%q err=%v", out.String(), err)
		}
	}
	for _, input := range []string{`{"agent_state":"idle","task_count":-1}`, `{"agent_state":"fake","task_count":1}`, `{"agent_state":"idle","task_count":"2"}`, `{broken`, strings.Repeat("x", (64<<10)+1)} {
		var out bytes.Buffer
		if err := agyStatusLineAt(strings.NewReader(input), &out, 123); err == nil || out.Len() != 0 {
			t.Fatalf("accepted bad input")
		}
	}
}

func TestAgyTaskMarkerRequiresOneFreshBottomLine(t *testing.T) {
	for _, tc := range []struct {
		screen string
		ok     bool
	}{{"prompt\nharnessdoctor-agy tasks=3 state=idle at=100\n", true}, {"harnessdoctor-agy tasks=0 state=idle at=100\n", true}, {"harnessdoctor-agy tasks=unknown state=idle at=100\n", false}, {"harnessdoctor-agy tasks=3 state=idle at=69\n", false}, {"harnessdoctor-agy tasks=3 state=idle at=106\n", false}, {"harnessdoctor-agy tasks=3 state=idle at=100\nmore", false}, {"harnessdoctor-agy tasks=3 state=idle at=100\nharnessdoctor-agy tasks=3 state=idle at=100", false}, {"harnessdoctor-agy tasks=123456 state=idle at=100", false}} {
		_, _, _, ok := parseAgyTaskMarker([]byte(tc.screen), 100, true)
		if ok != tc.ok {
			t.Fatalf("screen %q: got %v", tc.screen, ok)
		}
	}
}

func TestAgyTaskMarkerRejectsAmbiguousCapture(t *testing.T) {
	marker := []byte("harnessdoctor-agy tasks=1 state=idle at=100\n")
	if _, _, _, ok := parseAgyTaskMarker(marker, 100, false); ok {
		t.Fatal("accepted unverified wrap boundary")
	}
	if _, _, _, ok := parseAgyTaskMarker(append([]byte("wrapped continuation "), marker...), 100, true); ok {
		t.Fatal("accepted marker on continuation")
	}
	if _, _, _, ok := parseAgyTaskMarker(append([]byte(strings.Repeat("x", 64<<10)), marker...), 100, true); ok {
		t.Fatal("accepted oversized capture")
	}
	if _, _, _, ok := parseAgyTaskMarker([]byte("quoted harnessdoctor-agy tasks=1 state=idle at=100\nharnessdoctor-agy tasks=1 state=idle at=100"), 100, true); ok {
		t.Fatal("accepted echoed marker")
	}
}
