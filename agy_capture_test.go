package main

import "testing"

func TestValidatedAgyCaptureRejectsChangesAndMissingConsent(t *testing.T) {
	original := agyCaptureIdentity{Server: "123.456", Pane: "%1", PaneProcess: processIdentity{PID: 10, StartA: 10, ExecutablePathTarget: fileID{device: 1, inode: 10}, Name: "sh"}, Runner: processIdentity{PID: 11, StartA: 11, ExecutablePathTarget: fileID{device: 1, inode: 11}, Name: "agy"}, RunnerCLI: "agy", ExecutionGeneration: "generation", GenerationObservedAt: 90, ExecutionVerified: true}
	screen := []byte("harnessdoctor-agy tasks=2 state=idle at=100\n")
	if got, ok := validatedAgyCapture("consent", "consent", original, original, true, screen, 100, 100); !ok || got.Count != 2 {
		t.Fatalf("got=%+v ok=%v", got, ok)
	}
	changed := []agyCaptureIdentity{original, original, original, original, original}
	changed[0].Server = "other"
	changed[1].Pane = "%2"
	changed[2].PaneProcess.StartB++
	changed[3].Runner.StartB++
	changed[4].RunnerCLI = "Codex"
	for _, after := range changed {
		if _, ok := validatedAgyCapture("consent", "consent", original, after, true, screen, 100, 100); ok {
			t.Fatal("accepted changed capture identity")
		}
	}
	if _, ok := validatedAgyCapture("old", "new", original, original, true, screen, 100, 100); ok {
		t.Fatal("accepted changed consent generation")
	}
	if _, ok := validatedAgyCapture("consent", "consent", original, original, true, screen, 99, 100); ok {
		t.Fatal("accepted marker rendered after capture")
	}
	if _, ok := validatedAgyCapture("consent", "consent", original, original, true, screen, 101, 100); ok {
		t.Fatal("accepted capture cutoff in the future")
	}
	stale := original
	stale.GenerationObservedAt = 100
	if _, ok := validatedAgyCapture("consent", "consent", stale, stale, true, screen, 100, 100); ok {
		t.Fatal("accepted marker before generation boundary")
	}
	unverified := original
	unverified.ExecutionVerified = false
	if _, ok := validatedAgyCapture("consent", "consent", unverified, unverified, true, screen, 100, 100); ok {
		t.Fatal("accepted unverified execution generation")
	}
	if _, ok := validatedAgyCapture("", "", original, original, true, screen, 100, 100); ok {
		t.Fatal("accepted without consent")
	}
	if _, ok := validatedAgyCapture("consent", "consent", original, original, false, screen, 100, 100); ok {
		t.Fatal("accepted unjoined capture")
	}
}
