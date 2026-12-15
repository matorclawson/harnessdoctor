package main

import (
	"bytes"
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
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "", errors.New("invalid release response")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err = dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return "", errors.New("invalid release response")
		}
		lower := strings.ToLower(key)
		if _, exists := fields[lower]; exists || ((lower == "tag_name" || lower == "draft" || lower == "prerelease") && key != lower) {
			return "", errors.New("ambiguous release response")
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return "", errors.New("invalid release response")
		}
		fields[lower] = value
	}
	if tok, err = dec.Token(); err != nil || tok != json.Delim('}') {
		return "", errors.New("invalid release response")
	}
	if _, err = dec.Token(); err != io.EOF {
		return "", errors.New("trailing release response")
	}
	var tag string
	var draft, prerelease *bool
	if json.Unmarshal(fields["tag_name"], &tag) != nil || json.Unmarshal(fields["draft"], &draft) != nil || json.Unmarshal(fields["prerelease"], &prerelease) != nil || draft == nil || prerelease == nil || *draft || *prerelease || !stableReleaseTag(tag) {
		return "", errors.New("release response has no stable version")
	}
	return tag, nil
}

// compareStableRelease compares canonical tags without integer conversion, so
// unusually large components cannot overflow. Invalid input fails closed.
func compareStableRelease(a, b string) (int, error) {
	if !stableReleaseTag(a) || !stableReleaseTag(b) {
		return 0, errors.New("invalid stable release tag")
	}
	ap, bp := strings.Split(a[1:], "."), strings.Split(b[1:], ".")
	for i := range ap {
		if len(ap[i]) < len(bp[i]) {
			return -1, nil
		}
		if len(ap[i]) > len(bp[i]) {
			return 1, nil
		}
		if ap[i] < bp[i] {
			return -1, nil
		}
		if ap[i] > bp[i] {
			return 1, nil
		}
	}
	return 0, nil
}
