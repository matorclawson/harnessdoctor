//go:build linux

package main

import (
	"strings"
	"testing"
)

func TestParseProcStartHandlesParentheses(t *testing.T) {
	fields := []string{"S"}
	fields = append(fields, strings.Fields("1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18")...)
	fields = append(fields, "12345")
	n, err := parseProcStart([]byte("42 (name with ) spaces) " + strings.Join(fields, " ")))
	if err != nil || n != 12345 {
		t.Fatalf("start=%d err=%v", n, err)
	}
}
