package main

import "testing"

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
