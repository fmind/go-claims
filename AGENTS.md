# AGENTS.md

`go-claims` turns Go black-box acceptance tests into deterministic, redacted Markdown and JSON living specifications.

Generated reports under `claims/` are committed contracts verified by `mise run test`. Edit tests or [claims/CONTEXT.md](claims/CONTEXT.md), never generated outputs.

## Principles

### Architecture

- **Keep the core small**: Public API lives in the root package, cohesive internals live under `internal/`, and `cmd/go-claims/` stays thin.
- **Zero external dependencies**: Library, CLI, and tests use only the Go standard library (`CGO_ENABLED=0`) with no `go.sum`.
- **Keep outputs deterministic and compatible**: Omit transient metadata so reports stay byte-identical across runs, matching the embedded Draft 2020-12 JSON Schema v1.

### Privacy, safety, and lifecycle

- **Scrub eagerly and render safely**: Redact secrets, host paths, and unsafe Unicode before emission. Escape Markdown while keeping JSON plain.
- **Fail closed**: Reject symlinks, escaping paths, unowned overwrites, tampered indexes, and partial or errored runs. Prune only index-tracked files (or marker-owned files in Markdown-only mode).
- **Enforce strict `todo` semantics**: Planned specs stay green while failing and fail loudly once they pass.

### Testing

- **Test offline at public boundaries**: Write `package <pkg>_test` tests against real temp modules with literal expectations and scanner-safe synthetic secrets.
- **Separate specs from unit tests**: Put `claims.Test` suites in `claim_<domain>_test.go` and fast unit tests in `<domain>_test.go`.

## Commands

- **Install**: `mise run install`
- **Format**: `mise run format`
- **Test**: `mise run test` (offline suite and `claims/` drift check)
- **Focused test**: `TZ=UTC go test -race -count=1 -run TestName ./...`
- **Regenerate claims**: `mise run claims`
- **Coverage gate**: `mise run coverage` (merged unit and `GOCOVERDIR` binary coverage)
- **Vulnerability scan (online)**: `mise run vuln`
- **Full gate**: `mise run all` (list all via `mise tasks`)
- **Release**: follow [.agents/skills/release/SKILL.md](.agents/skills/release/SKILL.md)

## Gotchas

- **Use `c.*`, not outer `t.*`, inside `claims.Test`**: Calling `t.Fatal` bypasses `todo` isolation and calling `t.TempDir()` skips deterministic `<tmp>/` scrubbing.
- **Skip `TestMain` for aggregation**: Cross-package reporting runs in `cmd/go-claims`, so test packages need no `TestMain` boilerplate.

## Layout

- **Root package & `cmd/go-claims/`**: Public library API and thin CLI frontend.
- **`internal/`**: Cohesive internals for schema modeling, sanitization, rendering, confined storage, test running, coverage gating (`covcheck`), and CLI wiring.
- **`schemas/`**: Embedded Draft 2020-12 JSON Schema v1.
- **`skills/go-claims/SKILL.md` & `.agents/skills/`**: Bundled user skill and repo release procedure.
- **`claim_*_test.go` & `claims/`**: Dogfood black-box specs and committed living specifications (`claims/CONTEXT.md` is hand-written).
- **`testdata/`**: Fixture modules exercised offline by the acceptance suite.
- **Config & docs**: `go.mod`, `.golangci.yml`, `.vale.ini`, and `mise.toml` own pins and tasks. [README.md](README.md) owns usage, and community defaults inherit from `fmind/.github`.
