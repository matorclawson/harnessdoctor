package main

import (
	"errors"
	"os"
)

var errBoundUpgradeConflict = errors.New("upgrade request conflicts with retained job")

// lookupBoundUpgradeRetry resolves only an already retained request. It never
// creates a job: a missing or unreadable journal is an error, not an empty
// queue. A trusted caller supplies an ID known before initial submission and
// must hold the directory lock until it has consumed the result.
func lookupBoundUpgradeRetry(dir *os.File, jobID, tag string) (boundUpgradeState, error) {
	if !lowerHex(jobID, 16) || !stableReleaseTag(tag) {
		return boundUpgradeState{}, errors.New("invalid upgrade request")
	}
	s, err := readBoundUpgradeState(dir)
	if err != nil {
		return boundUpgradeState{}, err
	}
	if s.JobID != jobID || s.Tag != tag {
		return boundUpgradeState{}, errBoundUpgradeConflict
	}
	return s, nil
}
