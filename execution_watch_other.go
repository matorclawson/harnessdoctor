//go:build !darwin

package main

import "errors"

type executionWatch struct{}

func watchExecution(pid int) (*executionWatch, error) {
	return nil, errors.New("execution generation unavailable")
}
func (w *executionWatch) unchanged() bool { return false }
func (w *executionWatch) close()          {}
