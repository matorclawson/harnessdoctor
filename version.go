package main

import (
	"strconv"
	"strings"
)

// minCollector is the oldest collector this server supports without an upgrade.
const minCollector = "0.4.3"

func versionParts(v string) [3]int {
	var out [3]int
	for i, part := range strings.SplitN(v, ".", 3) {
		end := 0
		for end < len(part) && part[end] >= '0' && part[end] <= '9' {
			end++
		}
		out[i], _ = strconv.Atoi(part[:end])
	}
	return out
}

// before reports whether v is an earlier release than other. No version is
// earlier than any.
func before(v, other string) bool {
	if v == "" {
		return true
	}
	a, b := versionParts(v), versionParts(other)
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// outdated reports whether a collector's reported version is below the minimum.
// Collectors that report none are from 0.4.3, which is still supported.
func outdated(v string) bool {
	return v != "" && before(v, minCollector)
}
