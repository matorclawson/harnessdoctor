package main

import "testing"

func TestValidatedAgyCaptureRejectsChangesAndMissingConsent(t *testing.T) {
	original := agyCaptureIdentity{Server: "123.456", Pane: "%1", PaneProcess: processIdentity{PID: 10, StartA: 10}, Runner: processIdentity{PID: 11, StartA: 11}, RunnerCLI: "agy"}
	screen := []byte("harnessdoctor-agy tasks=2 state=idle at=100\n")
	if got, ok := validatedAgyCapture(true, original, original, true, screen, 100); !ok || got.Count != 2 {
		t.Fatalf("got=%+v ok=%v", got, ok)
	}
	changed := []agyCaptureIdentity{original, original, original, original, original}
	changed[0].Server = "other"
	changed[1].Pane = "%2"
	changed[2].PaneProcess.StartB++
	changed[3].Runner.StartB++
	changed[4].RunnerCLI = "Codex"
	for _, after := range changed {
		if _, ok := validatedAgyCapture(true, original, after, true, screen, 100); ok {
			t.Fatal("accepted changed capture identity")
		}
	}
	if _, ok := validatedAgyCapture(false, original, original, true, screen, 100); ok {
		t.Fatal("accepted without consent")
	}
	if _, ok := validatedAgyCapture(true, original, original, false, screen, 100); ok {
		t.Fatal("accepted unjoined capture")
	}
}
