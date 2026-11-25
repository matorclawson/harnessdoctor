package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// One process census is shared by every seat. ps never receives an argument-list format.
type proc struct {
	pid, ppid int
	cpu       int64
	name      string
}
type census struct {
	mu       sync.Mutex
	at       time.Time
	children map[int][]proc
	rows     map[int]proc
}

func cpuMillis(s string) int64 {
	var d int64
	if a, b, ok := strings.Cut(s, "-"); ok {
		d, _ = strconv.ParseInt(a, 10, 64)
		s = b
	}
	var seconds float64
	for _, f := range strings.Split(s, ":") {
		n, err := strconv.ParseFloat(f, 64)
		if err != nil {
			return 0
		}
		seconds = seconds*60 + n
	}
	return d*86400000 + int64(seconds*1000)
}
func (p *census) sample(ctx context.Context, pid int, expected string) (count int, cpu int64, matched, ok bool) {
	if pid <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.at) >= 2*time.Second {
		c, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		b, e := exec.CommandContext(c, "ps", "-axo", "pid=,ppid=,time=,comm=").Output()
		p.at = time.Now()
		p.rows = nil
		p.children = nil
		if e == nil {
			p.rows = map[int]proc{}
			p.children = map[int][]proc{}
			for _, line := range strings.Split(string(b), "\n") {
				f := strings.Fields(line)
				if len(f) < 4 {
					continue
				}
				id, _ := strconv.Atoi(f[0])
				parent, _ := strconv.Atoi(f[1])
				r := proc{id, parent, cpuMillis(f[2]), filepath.Base(strings.Join(f[3:], " "))}
				p.rows[id] = r
				p.children[parent] = append(p.children[parent], r)
			}
		}
	}
	root, found := p.rows[pid]
	if !found {
		return
	}
	stack := []proc{root}
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		count++
		cpu += v.cpu
		if expected != "" && v.name == expected {
			matched = true
		}
		stack = append(stack, p.children[v.pid]...)
	}
	return count, cpu, matched, true
}
