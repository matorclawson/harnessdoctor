package main

// What the collector says goes to its log, where a line without a time cannot
// be tied to anything else that happened.

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// stamp is the form log.Print writes with the flags the collector sets, so
// that every line of the log reads alike.
const stamp = "2006/01/02 15:04:05"

func noteTo(w io.Writer, at time.Time, text string) {
	fmt.Fprintf(w, "%s %s\n", at.UTC().Format(stamp), strings.TrimRight(text, "\n"))
}

func note(a ...any) { noteTo(os.Stderr, time.Now(), fmt.Sprintln(a...)) }

func notef(format string, a ...any) { noteTo(os.Stderr, time.Now(), fmt.Sprintf(format, a...)) }
