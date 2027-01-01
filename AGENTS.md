# AGENTS.md

`go-claims` turns Go black-box acceptance tests into deterministic, redacted living specifications, grounded Mermaid diagrams, and Schema v4 JSON.

Code is for details and `claims/` is for high-level understanding, so inspect [claims/README.md](claims/README.md) and [claims/CONTEXT.md](claims/CONTEXT.md) before reading source code.

## Principles

- **Claims first, edit sources only**: Everything under `claims/` is generated mechanically except hand-written [claims/CONTEXT.md](claims/CONTEXT.md). Change tests or `CONTEXT.md`, never generated reports, and verify via `mise run test`.
- **Small composable core, zero transitive baggage**: Keep the root SDK tiny and pure so callers build domain helpers in plain Go, isolate protocol or toolchain adapters in subpackages, and keep root `go.mod` strictly stdlib-only (`CGO_ENABLED=0`).
- **Grounded proof over ceremony**: Every spec, diagram, and planned `todo` must reflect real runtime execution rather than aspirational docs or boilerplate, failing closed whenever proof is incomplete or untrusted.
- **Safe and deterministic by default**: Treat test evidence as sensitive and reports as committed code, scrubbing secrets and host noise early so outputs stay safe to publish and byte-identical in Git.
- **Black-box specs, fast offline tests**: Model and verify only the public API in `claim_<domain>_test.go` (`package <pkg>_test`) without exposing `internal/` types just for diagrams, and keep fast unit tests in `<domain>_test.go`, running fully offline with scanner-safe synthetic fixtures.

## Commands

- **Full CI gate**: `mise run all` (runs `check`, `test`, `build`). List tasks via `mise tasks`.
- **Install & format**: `mise run install` and `mise run format`.
- **Test & drift check**: `mise run test` (offline `-race -shuffle=on -cover` suite and `claims/` drift check).
- **Focused test**: `TZ=UTC go test -race -count=1 -run TestName ./...`.
- **Regenerate claims**: `mise run claims`.
- **Semantic diff**: `go run ./cmd/go-claims diff ./...` (or `-base` / `-head`).
- **Pre-release**: Run `mise run all` and `mise run secure` before tagging.

## Layout

- **Living specs & architecture**: Committed specs and diagram index in [claims/README.md](claims/README.md) (including [requirements](claims/diagrams/requirements.md), [system](claims/diagrams/system.md), and [packages](claims/diagrams/packages.md)), and rationale in [claims/CONTEXT.md](claims/CONTEXT.md).
- **Code surface**: Public root SDK, optional subpackage adapters, and thin CLI under `cmd/go-claims/`, backed by private packages under `internal/`.
- **Tests, fixtures, & skill**: Dogfood `claim_*_test.go` specs, fast `*_test.go` unit suites, offline `testdata/` modules, and authoring guide in [SKILL.md](skills/go-claims/SKILL.md).
- **Config & docs**: `go.mod`, `.golangci.yml`, `tools/govulncheck.mod`, `mise.toml`, and [README.md](README.md) (community defaults inherit from `fmind/.github`).
