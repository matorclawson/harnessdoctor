package main

// agyCaptureIdentity is local-only evidence sampled before and after capture.
// The future capture caller must obtain it from tmux and the live process tree,
// reject ambiguous runners, and pass a joined, bounded visible frame. It must
// check consent before capture, not only when validating the result.
type agyCaptureIdentity struct {
	Server, Pane        string
	PaneProcess, Runner processIdentity
	RunnerCLI           string
}

// agyCaptureResult is advisory screen evidence. It contains no pane text or
// local process identity and cannot authorize grants or other automation.
type agyCaptureResult struct {
	Count      int
	State      string
	RenderedAt int64
}

func validatedAgyCapture(consented bool, before, after agyCaptureIdentity, joined bool, screen []byte, now int64) (agyCaptureResult, bool) {
	if !consented || before != after || !validID(before.Server) || !exactPane.MatchString(before.Pane) || before.RunnerCLI != "agy" || before.PaneProcess.PID <= 0 || before.PaneProcess.StartA == 0 || before.Runner.PID <= 0 || before.Runner.StartA == 0 {
		return agyCaptureResult{}, false
	}
	count, state, at, ok := parseAgyTaskMarker(screen, now, joined)
	if !ok {
		return agyCaptureResult{}, false
	}
	return agyCaptureResult{Count: count, State: state, RenderedAt: at}, true
}
