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

func validAgyCaptureIdentity(identity agyCaptureIdentity) bool {
	return identity.ExecutionVerified && validID(identity.ExecutionGeneration) && identity.GenerationObservedAt > 0 && validID(identity.Server) && exactPane.MatchString(identity.Pane) && identity.RunnerCLI == "agy" && identity.PaneProcess.PID > 0 && identity.PaneProcess.StartA != 0 && identity.PaneProcess.ExecutablePathTarget != (fileID{}) && identity.PaneProcess.Name != "" && identity.Runner.PID > 0 && identity.Runner.StartA != 0 && identity.Runner.ExecutablePathTarget != (fileID{}) && identity.Runner.Name != ""
}

func validatedAgyCapture(consentBefore, consentAfter string, before, after agyCaptureIdentity, joined bool, screen []byte, capturedAt, now int64) (agyCaptureResult, bool) {
	if !validID(consentBefore) || consentBefore != consentAfter || !validAgyCaptureIdentity(before) || before != after {
		return agyCaptureResult{}, false
	}
	count, state, at, ok := parseAgyTaskMarker(screen, now, joined)
	if !ok || capturedAt <= before.GenerationObservedAt || capturedAt > now || at > capturedAt || at <= before.GenerationObservedAt {
		return agyCaptureResult{}, false
	}
	return agyCaptureResult{Count: count, State: state, RenderedAt: at}, true
}

// agyLocalWatch stays open for the entire local capture. It is not a lease:
// a successful return cannot authorize later publication after this watch closes.
type agyLocalWatch interface {
	unchanged() bool
	close()
}

type agyCaptureSource struct {
	consent  func() string
	identity func() (agyCaptureIdentity, error)
	watch    func(processIdentity) (agyLocalWatch, error)
	capture  func() (screen []byte, joined bool, capturedAt int64, err error)
	now      func() int64
}

// captureAgyLocal reads a pane only after consent and a live runner watch. The
// source must bind its capture to the identified tmux server and pane and prove
// the runner generation; this helper does not establish either fact.
// Its result is local evidence only; publication needs a separate bounded lease
// and revocation protocol, including a watch held through that protocol.
func captureAgyLocal(source agyCaptureSource) (agyCaptureResult, bool) {
	if source.consent == nil || source.identity == nil || source.watch == nil || source.capture == nil || source.now == nil {
		return agyCaptureResult{}, false
	}
	consent := source.consent()
	if !validID(consent) {
		return agyCaptureResult{}, false
	}
	before, err := source.identity()
	if err != nil || !validAgyCaptureIdentity(before) || source.now() < before.GenerationObservedAt {
		return agyCaptureResult{}, false
	}
	watch, err := source.watch(before.Runner)
	if err != nil || watch == nil {
		return agyCaptureResult{}, false
	}
	defer watch.close()
	if !watch.unchanged() || source.consent() != consent {
		return agyCaptureResult{}, false
	}
	// A same-binary exec before watch installation may preserve process
	// identity. Only markers rendered after the watch was established can
	// belong to the generation observed by this capture.
	boundary := source.now()
	if boundary <= 0 || boundary < before.GenerationObservedAt {
		return agyCaptureResult{}, false
	}
	screen, joined, capturedAt, err := source.capture()
	if err != nil || !watch.unchanged() {
		return agyCaptureResult{}, false
	}
	after, err := source.identity()
	if err != nil || !watch.unchanged() {
		return agyCaptureResult{}, false
	}
	if before != after {
		return agyCaptureResult{}, false
	}
	before.GenerationObservedAt = boundary
	after.GenerationObservedAt = boundary
	return validatedAgyCapture(consent, source.consent(), before, after, joined, screen, capturedAt, source.now())
}
