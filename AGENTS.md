# AGENTS.md

`go-claims` turns Go black-box acceptance tests into deterministic, redacted Markdown and JSON living specifications.

It keeps committed `claims/` contracts synced with test execution without `TestMain` hooks, leaving screenshots, videos, timing histograms, and trend dashboards out of scope.

## Principles

- **Edit sources, never reports**: Update tests or [claims/CONTEXT.md](claims/CONTEXT.md), never generated outputs under `claims/`, and verify with `mise run test`.
- **Keep the core small**: Root `github.com/fmind/go-claims` stays an `os/exec`-free SDK, `report/` exposes programmatic reporting, `internal/` holds cohesive layers, and `cmd/go-claims/` stays thin.
- **Enforce the library DAG**: Keep production imports acyclic per [architecture_test.go](architecture_test.go), with no `func init()` and no `os.Exit` outside `cmd/go-claims/`.
- **Zero external dependencies**: Library, CLI, and tests use only the Go standard library (`CGO_ENABLED=0`) with no `go.sum`.
- **Keep outputs deterministic**: Omit transient metadata so reports stay byte-identical across runs, matching the embedded Draft 2020-12 [JSON Schema](report/schemas/v2.json).
- **Scrub eagerly and render safely**: Redact secrets, host paths, and unsafe Unicode before emission, escaping Markdown while keeping JSON plain.
- **Fail closed**: Reject symlinks, escaping paths, unowned overwrites, tampered indexes, and partial or errored runs, pruning only files tracked in `claims/json/index.json`.
- **Enforce strict `todo` semantics**: Planned specs stay green while failing and fail loudly once they pass.
- **Test offline at public boundaries**: Write `package <pkg>_test` tests against real temp modules with literal expectations and scanner-safe synthetic secrets.
- **Separate specs from unit tests**: Put `Module.Test` and `Section.Test` suites in `claim_<domain>_test.go` and fast unit tests in `<domain>_test.go`.

## Commands

- **Full CI gate**: `mise run all` (runs `check`, `test`, `build`). List tasks via `mise tasks`.
- **Install & format**: `mise run install` and `mise run format`.
- **Test & drift check**: `mise run test` (offline `-race -shuffle=on -cover` suite and `claims/` drift check).
- **Focused test**: `TZ=UTC go test -race -count=1 -run TestName ./...`.
- **Regenerate claims**: `mise run claims`.
- **Online security**: `mise run vuln` and `mise run secure`.
- **Release**: Follow [release](.agents/skills/release/SKILL.md).

## Layout

- **Root package, `report/`, & `cmd/go-claims/`**: Authoring SDK, reporting API with embedded [JSON Schema](report/schemas/v2.json), and thin CLI.
- **`internal/`**: Cohesive internals for sanitization, modeling, rendering, confined storage, test running, and CLI wiring.
- **`claim_*_test.go` & `claims/`**: Dogfood black-box specs and committed living specifications ([CONTEXT.md](claims/CONTEXT.md) is hand-written, [claims/README.md](claims/README.md) indexes modules).
- **`testdata/`**: Offline fixture modules exercised by the acceptance suite.
- **`skills/` & `.agents/skills/`**: Bundled user skill ([go-claims](skills/go-claims/SKILL.md)) and repo [release](.agents/skills/release/SKILL.md) procedure.
- **Config, tools, & docs**: `go.mod`, `.golangci.yml`, `.vale.ini`, `tools/govulncheck.mod`, and `mise.toml` own pins and tasks. [README.md](README.md) owns usage, and community defaults inherit from `fmind/.github`.

## Gotchas

- **Use `c.*`, not `t.*`, in claims**: Calling outer `t.Fatal` bypasses `todo` isolation and calling `t.TempDir()` skips deterministic `<tmp>/` scrubbing.
- **Record `c.Case` evidence on `sub`**: Calling `c.Step`, `c.Note`, or `c.Record` on the parent handle fails parameterized claims, so use `c.Redact`, `c.TempDir`, or `c.ArtifactDir` for shared setup.
- **Skip `TestMain` for aggregation**: Cross-package reporting runs in `cmd/go-claims/`, so test packages need no `TestMain` boilerplate.
