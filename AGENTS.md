# AGENTS.md

go-claims turns Go black-box acceptance tests into deterministic living specifications, grounded Mermaid diagrams, and JSON reports.

Code holds details and `claims/` holds high-level intent, so read [claims/README.md](claims/README.md) and [claims/CONTEXT.md](claims/CONTEXT.md) before inspecting source code.

## Principles

- **Claims first, edit sources only**: Edit tests or [claims/CONTEXT.md](claims/CONTEXT.md), never generated files under `claims/`, and verify with `mise run test`.
- **Small stdlib-only core**: Keep the root SDK tiny and dependency-free (`CGO_ENABLED=0`) while isolating adapters in subpackages.
- **Grounded proof over ceremony**: Every spec, diagram, and planned todo must reflect real test execution and fail closed when proof is incomplete.
- **Scalable diagrams**: Keep diagrams small, legible, and compatible with grouping and zooming by module.
- **Safe and deterministic**: Scrub secrets and host paths before emission so generated reports stay safe to commit and byte-identical in Git.
- **Black-box specs, fast offline tests**: Verify only public APIs in `claim_<domain>_test.go` (`package <pkg>_test`) and keep fast offline unit tests in `<domain>_test.go`.

## Commands

- **Full CI gate**: `mise run all` (`check`, `test`, `build`).
- **Install & format**: `mise run install` and `mise run format`.
- **Test & drift check**: `mise run test` (offline `-race -shuffle=on -cover` plus `claims/` drift check).
- **Focused test**: `TZ=UTC go test -race -count=1 -run TestName ./...`.
- **Regenerate & diff**: `mise run claims` and `TZ=UTC go run ./cmd/go-claims diff ./...` (or `-base` / `-head`).
- **Pre-release**: Run `mise run all` and `mise run secure` before tagging.

## Layout

- **Living specs**: Committed specs and diagrams in [claims/README.md](claims/README.md) ([requirements](claims/diagrams/requirements.md), [system](claims/diagrams/system.md), [packages](claims/diagrams/packages.md)) and [claims/CONTEXT.md](claims/CONTEXT.md).
- **Code surface**: Root SDK, subpackage adapters (`report`, `packages`, `httpseq`), CLI in `cmd/go-claims/`, and private packages in `internal/`.
- **Tests & skill**: Dogfood `claim_*_test.go` specs, unit `*_test.go` suites, offline `testdata/` fixtures, and consumer skill in [SKILL.md](skills/go-claims/SKILL.md).
- **Config & docs**: `go.mod`, `.golangci.yml`, `tools/govulncheck.mod`, `mise.toml`, and [README.md](README.md) (org defaults inherit from `fmind/.github`).
