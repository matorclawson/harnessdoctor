package main

import (
	"crypto/ed25519"
	"errors"
	"unicode/utf8"
)

// verifyUpgradeManifestSignature is an unwired primitive for the proposed
// zeo.release-manifest/v1 envelope. Signature verification alone does not
// validate the manifest schema, asset identity, or provenance of the key.
func verifyUpgradeManifestSignature(key, manifest, signature []byte) error {
	if len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || len(manifest) == 0 || len(manifest) > 1<<20 || !utf8.Valid(manifest) {
		return errors.New("invalid release manifest envelope")
	}
	message := make([]byte, 0, len("zeo.release-manifest/v1")+1+len(manifest))
	message = append(message, "zeo.release-manifest/v1"...)
	message = append(message, 0)
	message = append(message, manifest...)
	if !ed25519.Verify(ed25519.PublicKey(key), message, signature) {
		return errors.New("invalid release manifest signature")
	}
	return nil
}
