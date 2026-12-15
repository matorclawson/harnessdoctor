package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

func TestUpgradeManifestSignatureEnvelope(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`{"schema":1}`)
	message := append([]byte("zeo.release-manifest/v1\x00"), manifest...)
	sig := ed25519.Sign(priv, message)
	if err := verifyUpgradeManifestSignature(pub, manifest, sig); err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ key, body, sig []byte }{
		"wrong key":       {other, manifest, sig},
		"changed bytes":   {pub, []byte(`{"schema": 1}`), sig},
		"wrong domain":    {pub, manifest, ed25519.Sign(priv, manifest)},
		"short key":       {pub[:31], manifest, sig},
		"short signature": {pub, manifest, sig[:63]},
		"invalid utf8":    {pub, []byte{0xff}, sig},
		"empty":           {pub, nil, sig},
		"oversized":       {pub, make([]byte, (1<<20)+1), sig},
	} {
		t.Run(name, func(t *testing.T) {
			if verifyUpgradeManifestSignature(tc.key, tc.body, tc.sig) == nil {
				t.Fatal("accepted invalid envelope")
			}
		})
	}
}
