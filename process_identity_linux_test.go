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
	n, _, err := parseProcStart([]byte("42 (name with ) spaces) "+strings.Join(fields, " ")), 42)
	if err != nil || n != 12345 {
		t.Fatalf("start=%d err=%v", n, err)
	}
}

func TestParseProcStartRejectsDeadAndWrongPID(t *testing.T) {
	fields := []string{"Z"}
	fields = append(fields, strings.Fields("1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18")...)
	fields = append(fields, "12345")
	if _, _, err := parseProcStart([]byte("42 (name) "+strings.Join(fields, " ")), 42); err == nil {
		t.Fatal("accepted zombie")
	}
	fields[0] = "S"
	if _, _, err := parseProcStart([]byte("41 (name) "+strings.Join(fields, " ")), 42); err == nil {
		t.Fatal("accepted another PID")
	}
}
