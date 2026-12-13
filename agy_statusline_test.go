package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAgyStatusLineEmitsOnlyBoundedTaskState(t *testing.T) {
	for _, tc := range []struct{ input, want string }{{`{"agent_state":"idle","task_count":2,"email":"private@example.org","cwd":"/private"}`, "harnessdoctor-agy tasks=2 state=idle\n"}, {`{"agent_state":"working"}`, "harnessdoctor-agy tasks=0 state=working\n"}} {
		var out bytes.Buffer
		if err := agyStatusLine(strings.NewReader(tc.input), &out); err != nil || out.String() != tc.want {
			t.Fatalf("out=%q err=%v", out.String(), err)
		}
	}
	for _, input := range []string{`{"agent_state":"idle","task_count":-1}`, `{"agent_state":"fake","task_count":1}`, `{"agent_state":"idle","task_count":"2"}`, `{"agent_state":"idle","task_count":null}`, `{broken`, strings.Repeat("x", (64<<10)+1)} {
		var out bytes.Buffer
		if err := agyStatusLine(strings.NewReader(input), &out); err == nil || out.Len() != 0 {
			t.Fatalf("accepted bad input")
		}
	}
}
