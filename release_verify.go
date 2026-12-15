package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// verifyReleaseAsset authenticates the exact checksum file before looking up a
// single expected asset. The caller supplies its independently pinned key and
// a fixed asset name, never a name or key received from the release itself.
func verifyReleaseAsset(key ed25519.PublicKey, sums, signature []byte, assetName string, asset []byte) error {
	if len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, sums, signature) {
		return errors.New("release checksum signature is invalid")
	}
	if assetName == "" || strings.ContainsAny(assetName, "/\\\r\n \t") || assetName == "." || assetName == ".." {
		return errors.New("invalid expected release asset name")
	}
	var expected string
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != assetName {
			continue
		}
		if expected != "" {
			return errors.New("duplicate release checksum")
		}
		expected = fields[0]
	}
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size || len(expected) != sha256.Size*2 {
		return errors.New("release checksum missing or invalid")
	}
	actual := sha256.Sum256(asset)
	if !strings.EqualFold(expected, hex.EncodeToString(actual[:])) {
		return errors.New("release asset checksum mismatch")
	}
	return nil
}
