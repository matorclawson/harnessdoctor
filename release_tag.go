package main

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// stableReleaseTag accepts only canonical vMAJOR.MINOR.PATCH tags, bounded
// before parsing, so a browser or API cannot supply a path or option to a helper.
func stableReleaseTag(tag string) bool {
	if len(tag) < 6 || len(tag) > 64 || tag[0] != 'v' {
		return false
	}
	parts := strings.Split(tag[1:], ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

// parseLatestRelease interprets a bounded GitHub latest-release response. It
// never accepts API-supplied download URLs or prerelease/draft records.
func parseLatestRelease(body io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(body, 65537))
	if err != nil || len(b) > 65536 {
		return "", errors.New("release response unavailable or too large")
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      *bool  `json:"draft"`
		Prerelease *bool  `json:"prerelease"`
	}
	if json.Unmarshal(b, &release) != nil || release.Draft == nil || release.Prerelease == nil || *release.Draft || *release.Prerelease || !stableReleaseTag(release.Tag) {
		return "", errors.New("release response has no stable version")
	}
	return release.Tag, nil
}
