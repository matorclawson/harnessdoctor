package main

import (
	"fmt"
	"regexp"
	"sync/atomic"
	"syscall"
	"time"
)

// The collector reports its own cost, so that it can be seen next to it.
type usageMeter struct {
	at      time.Time
	cpu     time.Duration
	in, out int64
	git     time.Duration
}

var usageReport atomic.Value // string, sent as the HD-Usage header

var usagePattern = regexp.MustCompile(`^cpu=[0-9]{1,4}\.[0-9] read=[0-9]{1,9} write=[0-9]{1,9} git=[0-9]{1,4}\.[0-9] scan=(on|off) rules=[0-9]{1,3}$`)

// resources totals this process and the processes it has waited for.
func resources() (cpu time.Duration, in, out int64) {
	for _, who := range []int{syscall.RUSAGE_SELF, syscall.RUSAGE_CHILDREN} {
		var r syscall.Rusage
		if syscall.Getrusage(who, &r) != nil {
			continue
		}
		cpu += time.Duration(r.Utime.Nano() + r.Stime.Nano())
		in += int64(r.Inblock)
		out += int64(r.Oublock)
	}
	return
}

// sample records the share used since the last sample, at most once a minute.
func (m *usageMeter) sample(scanning bool, rules int) {
	state := "off"
	if scanning {
		state = "on"
	}
	elapsed := time.Since(m.at)
	if !m.at.IsZero() && elapsed < time.Minute {
		return
	}
	cpu, in, out := resources()
	_, git := gitUsage()
	if !m.at.IsZero() {
		minutes := elapsed.Minutes()
		usageReport.Store(fmt.Sprintf("cpu=%.1f read=%d write=%d git=%.1f scan=%s rules=%d",
			100*float64(cpu-m.cpu)/float64(elapsed), int64(float64(in-m.in)/minutes), int64(float64(out-m.out)/minutes), (git-m.git).Seconds()/minutes, state, rules))
	} else {
		usageReport.Store(fmt.Sprintf("cpu=0.0 read=0 write=0 git=0.0 scan=%s rules=%d", state, rules))
	}
	m.at, m.cpu, m.in, m.out, m.git = time.Now(), cpu, in, out, git
}

// usageSentence renders a validated report for the Devices page.
func usageSentence(v string) string {
	if !usagePattern.MatchString(v) {
		return ""
	}
	var cpu, git float64
	var in, out, rules int64
	var scan string
	if _, err := fmt.Sscanf(v, "cpu=%f read=%d write=%d git=%f scan=%s rules=%d", &cpu, &in, &out, &git, &scan, &rules); err != nil {
		return ""
	}
	return fmt.Sprintf("Using %.1f%% of one CPU core, %d disk reads and %d writes a minute, %.1f s of Git a minute. Repository scanning is %s. State rules %d.", cpu, in, out, git, scan, rules)
}
