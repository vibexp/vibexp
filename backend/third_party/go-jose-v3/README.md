# go-jose v3 (patched)

A copy of `github.com/go-jose/go-jose/v3`, used through a `replace` directive in
`backend/go.mod` (#1698). `ory/fosite` still requires go-jose v3, and upstream ships
no v3 release that fixes GO-2026-6810, GO-2026-6812 and GO-2026-6813.

Contents: the upstream `v3` branch at `0e502b87` (v3.0.5 + the RSA JWK DoS backport,
GO-2026-6810), plus these upstream v4 commits cherry-picked cleanly:

- `a31af258` json: limit stack depth (GO-2026-6812, GO-2026-6813)
- `6b364f3b` cipher/cbc_hmac: don't panic on invalid key (GO-2026-6813)
- `74114c2f` cipher/cbc_hmac: don't panic on empty ciphertext (GO-2026-6813)

Only the library's non-test sources are kept; the upstream test suite passes on this tree.
Delete this directory and the `replace` once fosite moves to go-jose v4.
