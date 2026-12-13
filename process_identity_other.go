//go:build !darwin && !linux

package main

import "errors"

func processGeneration(pid int) (processIdentity, error) {
	return processIdentity{}, errors.New("process identity unavailable")
}
