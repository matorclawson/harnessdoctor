package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestVerifyReleaseAsset(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	asset := []byte("release archive")
	hash := sha256.Sum256(asset)
	sums := []byte(fmt.Sprintf("%x  harnessdoctor.zip\n", hash))
	signed := func(b []byte) []byte { return ed25519.Sign(priv, b) }
	tests := []struct {
		name      string
		key       ed25519.PublicKey
		sums, sig []byte
		filename  string
		asset     []byte
		ok        bool
	}{
		{"valid", pub, sums, signed(sums), "harnessdoctor.zip", asset, true},
		{"wrong key", other, sums, signed(sums), "harnessdoctor.zip", asset, false},
		{"tampered checksums", pub, append(append([]byte{}, sums...), 'x'), signed(sums), "harnessdoctor.zip", asset, false},
		{"tampered asset", pub, sums, signed(sums), "harnessdoctor.zip", []byte("other"), false},
		{"missing asset", pub, sums, signed(sums), "other.zip", asset, false},
		{"unsafe name", pub, sums, signed(sums), "../harnessdoctor.zip", asset, false},
	}
	duplicate := append(append([]byte{}, sums...), sums...)
	tests = append(tests, struct {
		name      string
		key       ed25519.PublicKey
		sums, sig []byte
		filename  string
		asset     []byte
		ok        bool
	}{"duplicate", pub, duplicate, signed(duplicate), "harnessdoctor.zip", asset, false})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := verifyReleaseAsset(tt.key, tt.sums, tt.sig, tt.filename, tt.asset)
			if (err == nil) != tt.ok {
				t.Fatalf("error = %v, want success %v", err, tt.ok)
			}
		})
	}
}
