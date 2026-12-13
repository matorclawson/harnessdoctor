package main

import "testing"

func TestObserveAgyTargetRejectsChangedPaneAndAmbiguousRunner(t *testing.T) {
	pid := 10
	table := []censusProcess{{PID: 10, Parent: 1, Name: "sh"}, {PID: 11, Parent: 10, Name: "agy"}}
	reads := 0
	changed := false
	runnerName := "agy"
	observation := func() (agyTargetObservation, bool) {
		reads = 0
		return observeAgyTargetWith("123.456", "%1", func() (int, bool) {
			reads++
			if changed && reads == 2 {
				return 12, true
			}
			return pid, true
		}, func() ([]censusProcess, error) { return table, nil },
			func(pid int) (processIdentity, error) {
				name := "sh"
				if pid == 11 {
					name = runnerName
				}
				return processIdentity{PID: pid, StartA: uint64(pid), Name: name}, nil
			},
			func(pane, runner processIdentity) bool { return pane.PID == 10 && runner.PID == 11 })
	}
	if got, ok := observation(); !ok || got.PaneProcess.PID != 10 || got.Runner.PID != 11 {
		t.Fatalf("observation: %+v %v", got, ok)
	}
	changed = true
	if _, ok := observation(); ok {
		t.Fatal("accepted replaced pane")
	}
	changed = false
	runnerName = "other"
	if _, ok := observation(); ok {
		t.Fatal("accepted stale agy classification")
	}
	runnerName = "agy"
	table = append(table, censusProcess{PID: 12, Parent: 10, Name: "agy"})
	if _, ok := observation(); ok {
		t.Fatal("accepted ambiguous runners")
	}
}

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

type fakeAgyWatch struct {
	valid  bool
	closed bool
}

func (w *fakeAgyWatch) unchanged() bool { return w.valid }
func (w *fakeAgyWatch) close()          { w.closed = true }

func TestCaptureAgyLocalRequiresConsentAndStableWatch(t *testing.T) {
	identity := agyCaptureIdentity{Server: "123.456", Pane: "%1", PaneProcess: processIdentity{PID: 10, StartA: 10, ExecutablePathTarget: fileID{device: 1, inode: 10}, Name: "sh"}, Runner: processIdentity{PID: 11, StartA: 11, ExecutablePathTarget: fileID{device: 1, inode: 11}, Name: "agy"}, RunnerCLI: "agy", ExecutionGeneration: "generation", GenerationObservedAt: 90, ExecutionVerified: true}
	consent := "consent"
	captures := 0
	watch := &fakeAgyWatch{valid: true}
	source := agyCaptureSource{
		grant:    func() string { return "grant-one" },
		consent:  func() string { return consent },
		identity: func() (agyCaptureIdentity, error) { return identity, nil },
		watch:    func(processIdentity) (agyLocalWatch, error) { return watch, nil },
		capture: func() ([]byte, bool, int64, error) {
			captures++
			return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
		},
		now: func() int64 { return 90 },
	}
	consent = ""
	if _, ok := captureAgyLocal(source); ok || captures != 0 {
		t.Fatal("capture without consent")
	}
	consent = "consent"
	invalid := []agyCaptureIdentity{identity, identity, identity, identity, identity, identity, identity, identity, identity}
	invalid[0].Server = "123."
	invalid[1].Pane = "%bad"
	invalid[2].PaneProcess = processIdentity{}
	invalid[3].Runner = processIdentity{}
	invalid[4].GenerationObservedAt = 0
	invalid[5].GenerationObservedAt = 101
	invalid[6].ExecutionGeneration = ""
	invalid[7].RunnerCLI = "other"
	invalid[8].Server = ""
	validIdentity := identity
	for _, bad := range invalid {
		identity = bad
		if _, ok := captureAgyLocal(source); ok || captures != 0 || watch.closed {
			t.Fatal("invalid target was read or watched")
		}
	}
	identity = validIdentity
	source.now = func() int64 {
		if captures == 0 {
			return 90
		}
		return 100
	}
	if got, ok := captureAgyLocal(source); !ok || got.Count != 2 || got.grant != "grant-one" || !watch.closed {
		t.Fatal("stable capture failed", got)
	}
	grant := "grant-one"
	source.grant = func() string { return grant }
	captured := false
	source.now = func() int64 {
		if captured {
			return 100
		}
		return 90
	}
	source.capture = func() ([]byte, bool, int64, error) {
		captured = true
		return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
	}
	watch = &fakeAgyWatch{valid: true}
	if _, ok := captureAgyLocal(source); !ok {
		t.Fatal("grant fixture control failed")
	}
	captured = false
	watch = &fakeAgyWatch{valid: true}
	source.capture = func() ([]byte, bool, int64, error) {
		captured = true
		grant = "grant-two"
		return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
	}
	if _, ok := captureAgyLocal(source); ok || !watch.closed {
		t.Fatal("accepted capture across grant replacement")
	}
	grant = "grant-one"
	captured = false
	watch = &fakeAgyWatch{valid: true}
	checks := 0
	source.grant = func() string {
		checks++
		if checks == 4 {
			watch.valid = false
		}
		return grant
	}
	source.capture = func() ([]byte, bool, int64, error) {
		captured = true
		return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
	}
	if _, ok := captureAgyLocal(source); ok || checks != 4 || !watch.closed {
		t.Fatal("accepted watch change during final grant check")
	}
	source.grant = func() string { return grant }
	grant = ""
	if _, ok := captureAgyLocal(source); ok {
		t.Fatal("accepted capture without a grant")
	}
	grant = "grant-two"
	watch = &fakeAgyWatch{valid: true}
	source.now = func() int64 { return 100 }
	source.capture = func() ([]byte, bool, int64, error) {
		return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
	}
	if _, ok := captureAgyLocal(source); ok {
		t.Fatal("accepted an old marker after grant renewal")
	}
	source.now = func() int64 {
		if !watch.closed {
			return 90
		}
		return 100
	}
	watch = &fakeAgyWatch{valid: true}
	source.capture = func() ([]byte, bool, int64, error) {
		watch.valid = false
		return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
	}
	if _, ok := captureAgyLocal(source); ok || !watch.closed {
		t.Fatal("accepted execution change")
	}
	watch = &fakeAgyWatch{valid: true}
	source.capture = func() ([]byte, bool, int64, error) {
		consent = "withdrawn"
		return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
	}
	if _, ok := captureAgyLocal(source); ok || !watch.closed {
		t.Fatal("accepted withdrawal")
	}
	consent = "consent"
	watch = &fakeAgyWatch{valid: true}
	source.now = func() int64 { return 100 }
	source.capture = func() ([]byte, bool, int64, error) {
		return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
	}
	if _, ok := captureAgyLocal(source); ok || !watch.closed {
		t.Fatal("accepted marker from before the watch boundary")
	}
}

func TestCaptureAgyLocalRejectsPaneWatchChange(t *testing.T) {
	identity := agyCaptureIdentity{Server: "123.456", Pane: "%1", PaneProcess: processIdentity{PID: 10, StartA: 10, ExecutablePathTarget: fileID{device: 1, inode: 10}, Name: "sh"}, Runner: processIdentity{PID: 11, StartA: 11, ExecutablePathTarget: fileID{device: 1, inode: 11}, Name: "agy"}, RunnerCLI: "agy", ExecutionGeneration: "generation", GenerationObservedAt: 90, ExecutionVerified: true}
	paneWatch, runnerWatch := &fakeAgyWatch{valid: true}, &fakeAgyWatch{valid: true}
	captured, invalidate := false, false
	source := agyCaptureSource{
		grant:    func() string { return "grant-one" },
		consent:  func() string { return "consent" },
		identity: func() (agyCaptureIdentity, error) { return identity, nil },
		watch: func(p processIdentity) (agyLocalWatch, error) {
			if p.PID == identity.PaneProcess.PID {
				return paneWatch, nil
			}
			return runnerWatch, nil
		},
		capture: func() ([]byte, bool, int64, error) {
			captured = true
			if invalidate {
				paneWatch.valid = false
			}
			return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
		},
		now: func() int64 {
			if captured {
				return 100
			}
			return 90
		},
	}
	if _, ok := captureAgyLocal(source); !ok {
		t.Fatal("stable watches should accept a fresh marker")
	}
	paneWatch, runnerWatch = &fakeAgyWatch{valid: true}, &fakeAgyWatch{valid: true}
	captured, invalidate = false, true
	if _, ok := captureAgyLocal(source); ok || !paneWatch.closed || !runnerWatch.closed {
		t.Fatal("accepted changed pane process or leaked watches")
	}
}

func TestCaptureAgyLocalRechecksTargetBeforeReading(t *testing.T) {
	identity := agyCaptureIdentity{Server: "123.456", Pane: "%1", PaneProcess: processIdentity{PID: 10, StartA: 10, ExecutablePathTarget: fileID{device: 1, inode: 10}, Name: "sh"}, Runner: processIdentity{PID: 11, StartA: 11, ExecutablePathTarget: fileID{device: 1, inode: 11}, Name: "agy"}, RunnerCLI: "agy", ExecutionGeneration: "generation", GenerationObservedAt: 90, ExecutionVerified: true}
	reads, captures := 0, 0
	paneWatch, runnerWatch := &fakeAgyWatch{valid: true}, &fakeAgyWatch{valid: true}
	source := agyCaptureSource{
		grant:   func() string { return "grant-one" },
		consent: func() string { return "consent" },
		identity: func() (agyCaptureIdentity, error) {
			reads++
			if reads == 2 {
				changed := identity
				changed.PaneProcess.StartA++
				return changed, nil
			}
			return identity, nil
		},
		watch: func(p processIdentity) (agyLocalWatch, error) {
			if p.PID == identity.PaneProcess.PID {
				return paneWatch, nil
			}
			return runnerWatch, nil
		},
		capture: func() ([]byte, bool, int64, error) { captures++; return nil, false, 0, nil },
		now:     func() int64 { return 90 },
	}
	if _, ok := captureAgyLocal(source); ok || reads != 2 || captures != 0 || !paneWatch.closed || !runnerWatch.closed {
		t.Fatal("read a changed target or leaked watches")
	}
}

func TestCaptureAgyLocalRechecksWatchesAfterValidation(t *testing.T) {
	identity := agyCaptureIdentity{Server: "123.456", Pane: "%1", PaneProcess: processIdentity{PID: 10, StartA: 10, ExecutablePathTarget: fileID{device: 1, inode: 10}, Name: "sh"}, Runner: processIdentity{PID: 11, StartA: 11, ExecutablePathTarget: fileID{device: 1, inode: 11}, Name: "agy"}, RunnerCLI: "agy", ExecutionGeneration: "generation", GenerationObservedAt: 90, ExecutionVerified: true}
	paneWatch, runnerWatch := &fakeAgyWatch{valid: true}, &fakeAgyWatch{valid: true}
	captured := false
	source := agyCaptureSource{
		grant:    func() string { return "grant-one" },
		consent:  func() string { return "consent" },
		identity: func() (agyCaptureIdentity, error) { return identity, nil },
		watch: func(p processIdentity) (agyLocalWatch, error) {
			if p.PID == identity.PaneProcess.PID {
				return paneWatch, nil
			}
			return runnerWatch, nil
		},
		capture: func() ([]byte, bool, int64, error) {
			captured = true
			return []byte("harnessdoctor-agy tasks=2 state=idle at=100\n"), true, 100, nil
		},
		now: func() int64 {
			if captured {
				runnerWatch.valid = false
				return 100
			}
			return 90
		},
	}
	if _, ok := captureAgyLocal(source); ok || !captured || !paneWatch.closed || !runnerWatch.closed {
		t.Fatal("accepted a watch change during final validation or leaked watches")
	}
}

func TestAgyRunnerCandidateFailsClosedOnAmbiguity(t *testing.T) {
	base := []censusProcess{{PID: 10, Parent: 1, Name: "zsh"}, {PID: 11, Parent: 10, Name: "agy"}}
	if pid, ok := agyRunnerCandidate(base, 10); !ok || pid != 11 {
		t.Fatalf("single agy candidate: %d %v", pid, ok)
	}
	cases := [][]censusProcess{
		{{PID: 10, Parent: 1, Name: "zsh"}},
		append(append([]censusProcess{}, base...), censusProcess{PID: 12, Parent: 10, Name: "agy"}),
		append(append([]censusProcess{}, base...), censusProcess{PID: 12, Parent: 10, Name: "codex"}),
		{{PID: 10, Parent: 1, Name: "zsh"}, {PID: 11, Parent: 10, Name: "agy", Foreign: true}},
		{{PID: 10, Parent: 1, Name: "zsh"}, {PID: 10, Parent: 1, Name: "agy"}},
		{{PID: 10, Parent: 11, Name: "zsh"}, {PID: 11, Parent: 10, Name: "agy"}},
		{{PID: 10, Parent: 1, Name: "zsh"}, {PID: 12, Parent: 10, Name: "openagentinbox-client", Args: []string{"openagentinbox-client", "--seat", "other", "listen"}}, {PID: 11, Parent: 12, Name: "agy"}},
		{{PID: 10, Parent: 1, Name: "zsh"}, {PID: 12, Parent: 10, Name: "openagentinbox-"}, {PID: 11, Parent: 12, Name: "agy"}},
		{{PID: 10, Parent: 1, Name: "zsh"}, {PID: 12, Parent: 10, Name: "other", Args: []string{"/usr/bin/openagentinbox-client"}}, {PID: 11, Parent: 12, Name: "agy"}},
	}
	for i, processes := range cases {
		if pid, ok := agyRunnerCandidate(processes, 10); ok {
			t.Fatalf("case %d accepted ambiguous candidate %d", i, pid)
		}
	}
	if _, ok := agyRunnerCandidate(base, 99); ok {
		t.Fatal("accepted missing pane process")
	}
}

func TestParseAgyPanePIDRequiresMatchingLiveTarget(t *testing.T) {
	if pid, ok := parseAgyPanePID([]byte("123.456\t%1\t42\t0\n"), "123.456", "%1"); !ok || pid != 42 {
		t.Fatalf("valid pane: %d %v", pid, ok)
	}
	for _, row := range []string{
		"124.456\t%1\t42\t0\n", "123.456\t%2\t42\t0\n",
		"123.456\t%1\t42\t1\n", "123.456\t%1\t0\t0\n",
		"123.456\t%1\t-1\t0\n", "123.456\t%1\t042\t0\n",
		"123.456\t%1\t42\t0\n123.456\t%1\t42\t0\n",
		"123.456\t%1\t999999999999999999999999999999999\t0\n",
	} {
		if _, ok := parseAgyPanePID([]byte(row), "123.456", "%1"); ok {
			t.Fatalf("accepted %q", row)
		}
	}
	if _, ok := parseAgyPanePID([]byte("123.456\t%1\t42\t0\n"), "123.456", "%bad"); ok {
		t.Fatal("accepted invalid pane")
	}
	for _, server := range []string{"123.", ".456", "123", "0.456", "123.0", "01.456", "123.+456", "123.456.7", "18446744073709551616.1"} {
		if _, ok := parseAgyPanePID([]byte(server+"\t%1\t42\t0\n"), server, "%1"); ok {
			t.Fatalf("accepted invalid server identity %q", server)
		}
	}
}
