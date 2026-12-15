# Disposable release manifest vector

`manifest.json` is the exact signed byte sequence, without a trailing newline.
`signature.hex` encodes the 64 raw Ed25519 signature bytes, over UTF-8
`zeo.release-manifest/v1`, a zero byte, then those exact manifest bytes.
`public-key.hex` encodes the 32-byte public key derived from an all-zero
Ed25519 test seed. `fixture.bin` is the artifact whose length and SHA-256 are
in the manifest. Hex files include a trailing newline; decode them before use.

The key is public and compromised by design. This vector tests byte-level
interoperability only. It does not specify production trust, policy, complete
schema validation, archive safety, upgrade authorization, health or rollback.
