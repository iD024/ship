# SHIP 0.3.6-new-system: build status

Branch `m36` from `3.5` (`02cde7c`). Spec: `m36-new-system-build.md` (kept outside the repo).

## Phase 0 baseline (18 Dec 2026, before any 0.3.6 change except the version string)

- `go build ./... && go vet ./...`: ok
- `go test ./...`: all packages ok (engine 88 s)
- `python3 scripts/e2e-spec.py bin/ship`: all checks passed
- `python3 scripts/e2e-crew.py bin/ship`: all checks passed
- `python3 scripts/compat-check.py <0.3.5 bin> bin/ship`: all checks passed (0.3.5 built from `3.5` HEAD)

Version parsing: `scripts/compat-check.py` compared versions with `int()` on each dot field, which breaks on
`0.3.6-new-system`. It now uses `vtuple()`, which ignores a pre-release tag. `.github/workflows/release.yml`
compares the tag text exactly (`v0.3.6-new-system` ↔ `ship 0.3.6-new-system`), and `doctor27.go` `rePinned`
already accepts a pre-release tag, so neither needed a change.
