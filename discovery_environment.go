package main

import (
	"bytes"
	"encoding/binary"
)

// discoveryDarwinEnvironment locates the NUL-delimited environment in a
// KERN_PROCARGS2-shaped buffer. A well-formed buffer is not evidence that it
// belongs to the intended execution, nor that the kernel supplied all data.
func discoveryDarwinEnvironment(data []byte) ([]byte, bool) {
	if len(data) < 6 || len(data) > 1<<20 {
		return nil, false
	}
	argc := binary.NativeEndian.Uint32(data[:4])
	if argc == 0 || argc > 4096 {
		return nil, false
	}
	data = data[4:]
	i := bytes.IndexByte(data, 0)
	if i <= 0 { // executable path must be present
		return nil, false
	}
	data = data[i+1:]
	for len(data) > 0 && data[0] == 0 { // kernel padding after executable
		data = data[1:]
	}
	for n := uint32(0); n < argc; n++ {
		i = bytes.IndexByte(data, 0)
		if i < 0 || n == 0 && i == 0 {
			return nil, false
		}
		data = data[i+1:]
	}
	if len(data) == 0 || data[len(data)-1] != 0 {
		return nil, false
	}
	return data, true
}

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
