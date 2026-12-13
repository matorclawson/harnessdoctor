package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
)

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

// agyCaptureResult is advisory screen evidence. The unexported grant binds it
// to the locally observed capability; it is not proof of server admission.
type agyCaptureResult struct {
	Count      int
	State      string
	RenderedAt int64
	grant      string // local publication capability; never part of the screen sample
}

func validAgyCaptureIdentity(identity agyCaptureIdentity) bool {
	return identity.ExecutionVerified && validID(identity.ExecutionGeneration) && identity.GenerationObservedAt > 0 && validAgyServerID(identity.Server) && exactPane.MatchString(identity.Pane) && identity.RunnerCLI == "agy" && identity.PaneProcess.PID > 0 && identity.PaneProcess.StartA != 0 && identity.PaneProcess.ExecutablePathTarget != (fileID{}) && identity.PaneProcess.Name != "" && identity.Runner.PID > 0 && identity.Runner.StartA != 0 && identity.Runner.ExecutablePathTarget != (fileID{}) && identity.Runner.Name != ""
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
	grant    func() string
	identity func() (agyCaptureIdentity, error)
	watch    func(processIdentity) (agyLocalWatch, error)
	capture  func() (screen []byte, joined bool, capturedAt int64, err error)
	now      func() int64
}

// captureAgyLocal reads a pane only after consent and live watches on the pane
// process and runner. The
// source must bind its capture to the identified tmux server and pane and prove
// the runner generation; this helper does not establish either fact.
// The source must supply an authenticated, unique grant that cannot be reused
// after withdrawal. The marker must be newer than the boundary sampled after
// the grant and watches. Clock continuity remains a caller obligation. Its
// result is local evidence only; publication needs a separate bounded lease and
// revocation protocol, including a watch held through that protocol.
func captureAgyLocal(source agyCaptureSource) (agyCaptureResult, bool) {
	if source.consent == nil || source.grant == nil || source.identity == nil || source.watch == nil || source.capture == nil || source.now == nil {
		return agyCaptureResult{}, false
	}
	consent := source.consent()
	if !validID(consent) {
		return agyCaptureResult{}, false
	}
	grant := source.grant()
	if !validID(grant) {
		return agyCaptureResult{}, false
	}
	before, err := source.identity()
	if err != nil || !validAgyCaptureIdentity(before) || source.now() < before.GenerationObservedAt {
		return agyCaptureResult{}, false
	}
	paneWatch, err := source.watch(before.PaneProcess)
	if err != nil || paneWatch == nil {
		return agyCaptureResult{}, false
	}
	defer paneWatch.close()
	runnerWatch, err := source.watch(before.Runner)
	if err != nil || runnerWatch == nil {
		return agyCaptureResult{}, false
	}
	defer runnerWatch.close()
	unchanged := func() bool { return paneWatch.unchanged() && runnerWatch.unchanged() }
	if !unchanged() || source.consent() != consent || source.grant() != grant {
		return agyCaptureResult{}, false
	}
	// Watches protect the processes, not the tmux pane mapping. Revalidate the
	// target after installing them so a replacement during setup is not read.
	ready, err := source.identity()
	if err != nil || ready != before || !unchanged() || source.consent() != consent || source.grant() != grant {
		return agyCaptureResult{}, false
	}
	// A same-binary exec before watch installation may preserve process
	// identity. Only markers rendered after both watches were established can
	// belong to the generation observed by this capture.
	boundary := source.now()
	if boundary <= 0 || boundary < before.GenerationObservedAt {
		return agyCaptureResult{}, false
	}
	screen, joined, capturedAt, err := source.capture()
	if err != nil || !unchanged() {
		return agyCaptureResult{}, false
	}
	after, err := source.identity()
	if err != nil || !unchanged() {
		return agyCaptureResult{}, false
	}
	if before != after {
		return agyCaptureResult{}, false
	}
	before.GenerationObservedAt = boundary
	after.GenerationObservedAt = boundary
	result, ok := validatedAgyCapture(consent, source.consent(), before, after, joined, screen, capturedAt, source.now())
	if !ok || !unchanged() || source.grant() != grant || !unchanged() {
		return agyCaptureResult{}, false
	}
	result.grant = grant
	return result, true
}

// agyRunnerCandidate selects only an unambiguous same-account harness from a
// single process-table snapshot. This is a candidate, not proof of ancestry or
// execution generation: the caller must revalidate both with live observations
// and hold the execution watch before any pane capture or publication.
func agyRunnerCandidate(processes []censusProcess, panePID int) (int, bool) {
	if panePID <= 0 {
		return 0, false
	}
	seenPID := make(map[int]bool, len(processes))
	for _, p := range processes {
		if p.PID <= 0 || seenPID[p.PID] {
			return 0, false
		}
		seenPID[p.PID] = true
	}
	tree := treeOf(processes)
	if _, ok := tree.byPID[panePID]; !ok {
		return 0, false
	}
	seen := map[int]bool{}
	queue := []int{panePID}
	runner := 0
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] {
			return 0, false
		}
		seen[pid] = true
		p, ok := tree.byPID[pid]
		// The two ps samples may not join, leaving Args empty. A known mail
		// client is ambiguous even when listenerSeat cannot classify it.
		mailClient := strings.HasPrefix(p.Name, "openagentinbox") || (len(p.Args) > 0 && filepath.Base(p.Args[0]) == "openagentinbox-client")
		if !ok || p.Foreign || mailClient || listenerSeat(p) != "" {
			return 0, false
		}
		if cli := censusCLI(p.Name, p.Args); cli != "" {
			if cli != "agy" || runner != 0 {
				return 0, false
			}
			runner = pid
		}
		for _, child := range tree.children[pid] {
			queue = append(queue, child.PID)
		}
	}
	return runner, runner != 0
}

const agyPaneIdentityFormat = "#{pid}.#{start_time}\t#{pane_id}\t#{pane_pid}\t#{pane_dead}"

// agyPanePID only reads tmux metadata. It establishes neither a stable pane
// incarnation nor runner ancestry; callers must recheck around capture and
// hold the relevant watches. In particular a pane ID can be reused by a new
// tmux server, so both server and pane must match the authorized target.
func agyPanePID(ctx context.Context, server, pane string) (int, bool) {
	if !validAgyServerID(server) || !exactPane.MatchString(pane) {
		return 0, false
	}
	data, err := tmux(ctx, "display-message", "-p", "-t", pane, agyPaneIdentityFormat)
	if err != nil {
		return 0, false
	}
	return parseAgyPanePID(data, server, pane)
}

func validAgyServerID(server string) bool {
	parts := strings.Split(server, ".")
	if len(parts) != 2 {
		return false
	}
	for _, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != part {
			return false
		}
	}
	return true
}

// agyTargetObservation joins tmux metadata to a kernel ancestry observation.
// It is a point-in-time candidate only: it does not establish a continuous
// pane incarnation, execution generation, consent, or authority to capture.
type agyTargetObservation struct {
	PaneProcess, Runner processIdentity
}

func observeAgyTarget(ctx context.Context, server, pane string) (agyTargetObservation, bool) {
	return observeAgyTargetWith(server, pane,
		func() (int, bool) { return agyPanePID(ctx, server, pane) },
		func() ([]censusProcess, error) { return processTable(ctx) }, processGeneration, agyRunnerDescendsFrom)
}

func observeAgyTargetWith(server, pane string, panePID func() (int, bool), processes func() ([]censusProcess, error), generation func(int) (processIdentity, error), descends func(processIdentity, processIdentity) bool) (agyTargetObservation, bool) {
	if !validAgyServerID(server) || !exactPane.MatchString(pane) || panePID == nil || processes == nil || generation == nil || descends == nil {
		return agyTargetObservation{}, false
	}
	pid, ok := panePID()
	if !ok || pid <= 0 {
		return agyTargetObservation{}, false
	}
	table, err := processes()
	if err != nil {
		return agyTargetObservation{}, false
	}
	runnerPID, ok := agyRunnerCandidate(table, pid)
	if !ok {
		return agyTargetObservation{}, false
	}
	paneProcess, err := generation(pid)
	if err != nil || paneProcess.PID != pid {
		return agyTargetObservation{}, false
	}
	runner, err := generation(runnerPID)
	// The process may have execed since the census. A PID and ancestry match
	// alone do not bind the census classification to the live process.
	if err != nil || runner.PID != runnerPID || censusCLI(runner.Name, nil) != "agy" || !descends(paneProcess, runner) {
		return agyTargetObservation{}, false
	}
	lastPID, ok := panePID()
	if !ok || lastPID != pid {
		return agyTargetObservation{}, false
	}
	return agyTargetObservation{PaneProcess: paneProcess, Runner: runner}, true
}

func parseAgyPanePID(data []byte, server, pane string) (int, bool) {
	if !validAgyServerID(server) || !exactPane.MatchString(pane) || len(data) > 1024 {
		return 0, false
	}
	fields := strings.Split(strings.TrimSuffix(string(data), "\n"), "\t")
	if len(fields) != 4 || fields[0] != server || fields[1] != pane || fields[3] != "0" {
		return 0, false
	}
	pid, err := strconv.Atoi(fields[2])
	if err != nil || pid <= 0 || strconv.Itoa(pid) != fields[2] {
		return 0, false
	}
	return pid, true
}
