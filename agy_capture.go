package main

// agyCaptureIdentity is local-only evidence sampled before and after capture.
// The future capture caller must obtain it from tmux and the live process tree,
// reject ambiguous runners, and pass a joined, bounded visible frame. It must
// check consent before capture, not only when validating the result. Kernel
// PID/start/executable observations alone do not prove execution generation;
// the caller must establish that separately or leave ExecutionVerified false.
type agyCaptureIdentity struct {
	Server, Pane         string
	PaneProcess, Runner  processIdentity
	RunnerCLI            string
	ExecutionGeneration  string
	GenerationObservedAt int64
	ExecutionVerified    bool
}

// agyCaptureResult is advisory screen evidence. It contains no pane text or
// local process identity and cannot authorize grants or other automation.
type agyCaptureResult struct {
	Count      int
	State      string
	RenderedAt int64
}

func validatedAgyCapture(consentBefore, consentAfter string, before, after agyCaptureIdentity, joined bool, screen []byte, capturedAt, now int64) (agyCaptureResult, bool) {
	if !validID(consentBefore) || consentBefore != consentAfter || !before.ExecutionVerified || !validID(before.ExecutionGeneration) || before.GenerationObservedAt <= 0 || before != after || !validID(before.Server) || !exactPane.MatchString(before.Pane) || before.RunnerCLI != "agy" || before.PaneProcess.PID <= 0 || before.PaneProcess.StartA == 0 || before.PaneProcess.ExecutablePathTarget == (fileID{}) || before.PaneProcess.Name == "" || before.Runner.PID <= 0 || before.Runner.StartA == 0 || before.Runner.ExecutablePathTarget == (fileID{}) || before.Runner.Name == "" {
		return agyCaptureResult{}, false
	}
	count, state, at, ok := parseAgyTaskMarker(screen, now, joined)
	if !ok || capturedAt <= before.GenerationObservedAt || capturedAt > now || at > capturedAt || at <= before.GenerationObservedAt {
		return agyCaptureResult{}, false
	}
	return agyCaptureResult{Count: count, State: state, RenderedAt: at}, true
}
