package main

import "bytes"

// discoveryMailInstance extracts only the mail instance from a complete,
// NUL-delimited environment block. The caller must establish that the block
// belongs to the watched process; this parser grants no identity authority.
func discoveryMailInstance(block []byte) (string, bool) {
	if len(block) == 0 || len(block) > 1<<20 || block[len(block)-1] != 0 {
		return "", false
	}
	var value string
	found := false
	for len(block) > 0 {
		i := bytes.IndexByte(block, 0)
		if i < 0 || i == 0 {
			return "", false
		}
		entry := block[:i]
		block = block[i+1:]
		key, v, ok := bytes.Cut(entry, []byte{'='})
		if !ok || len(key) == 0 {
			return "", false
		}
		if bytes.Equal(key, []byte("ZMAIL_INSTANCE")) {
			if found || !validID(string(v)) {
				return "", false
			}
			found, value = true, string(v)
		}
	}
	return value, found
}
