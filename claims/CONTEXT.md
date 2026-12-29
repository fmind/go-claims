# Claims Context

Context for `go-claims` (preserved across `generate` pruning).

Per-claim contracts live in [claims/README.md](README.md).

## Boundaries

1. **Authoring (`package <pkg>_test`)**: Tests declare `claims.Module`, `mod.Section(...)`, and `claims.Spec` to keep claims at public boundaries with zero `os/exec` coupling.
2. **Test-side sanitization**: Sensitive values, host paths, and unsafe Unicode are scrubbed before events leave the test process.
3. **Reporting (`report/` & `cmd/go-claims`)**: Cross-package test output is aggregated without `TestMain`, escaped for Markdown, kept plain for JSON, and written inside the repo.

## Assumptions & Non-Goals

- **Deterministic Git diffs**: Reports omit timestamps and durations so outputs stay byte-identical across runs.
- **Schema parity**: Emitted JSON matches `schema_version: 2` in `report/schemas/v2.json`.
- **Non-goals**: No screenshots, videos, timing histograms, or trend dashboards.

## Durable Decisions

- **Strict `todo` semantics**: Planned specs stay green while failing and fail loudly once they pass.
- **Fail closed**: Reject symlinks, escaping paths, unowned overwrites, tampered indexes, and partial or errored runs.
- **Validated pruning**: Only files tracked in a valid `claims/json/index.json` may be pruned.
