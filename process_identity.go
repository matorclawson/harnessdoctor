package main

// processIdentity stays on the collector. The PID and kernel start marker are
// sampled around a capture; only an opaque generation token may leave the host.
// Start and executable observations do not prove an execution generation: an
// exec of the same executable can preserve them. Ambiguity remains unknown.
type processIdentity struct {
	PID            int
	StartA, StartB uint64
	// On Darwin this is the current stat target of the reported executable
	// pathname, not proof of the file backing the running process image.
	ExecutablePathTarget fileID
	Name                 string
}
