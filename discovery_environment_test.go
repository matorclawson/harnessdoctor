package main

import (
	"encoding/binary"
	"testing"
)

func TestDiscoveryDarwinEnvironment(t *testing.T) {
	data := append(make([]byte, 4), []byte("/bin/runner\x00\x00runner\x00arg\x00ZMAIL_INSTANCE=seat\x00")...)
	binary.NativeEndian.PutUint32(data[:4], 2)
	env, ok := discoveryDarwinEnvironment(data)
	if !ok {
		t.Fatal("valid process argument block refused")
	}
	if seat, ok := discoveryMailInstance(env); !ok || seat != "seat" {
		t.Fatal("structured environment not found")
	}
	for _, broken := range [][]byte{data[:3], data[:len(data)-1], append([]byte{0, 0, 0, 0}, data[4:]...)} {
		if _, ok := discoveryDarwinEnvironment(broken); ok {
			t.Fatal("malformed process argument block accepted")
		}
	}
}

func TestDiscoveryMailInstance(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		ok                bool
	}{
		{"valid", "OTHER=private value\x00ZMAIL_INSTANCE=seat\x00", "seat", true},
		{"embedded", "OTHER=ZMAIL_INSTANCE=seat\x00", "", false},
		{"duplicate", "ZMAIL_INSTANCE=seat\x00ZMAIL_INSTANCE=seat\x00", "", false},
		{"truncated", "ZMAIL_INSTANCE=seat", "", false},
		{"invalid", "ZMAIL_INSTANCE=bad name\x00", "", false},
		{"malformed", "ZMAIL_INSTANCE=seat\x00broken\x00", "", false},
		{"empty entry", "ZMAIL_INSTANCE=seat\x00\x00", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := discoveryMailInstance([]byte(tc.input))
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got %q, %v", got, ok)
			}
		})
	}
}
