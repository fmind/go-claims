---
name: go-claims
description: "Write Go black-box acceptance tests with go-claims and generate or verify deterministic Markdown and JSON living specifications."
---

# go-claims

Use `github.com/fmind/go-claims` to turn Go `package <pkg>_test` acceptance tests into deterministic, redacted living specifications under `claims/`.

Keep unit tests plain and reserve `Module.Test` and `Section.Test` for high-value behavioral contracts.

## Workflow

### 1. Install the library and CLI tool

- Add the zero-dependency library and Go tool dependency to the target module.

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

### 2. Author black-box specs in `claim_<domain>_test.go`

- Put specs in `claim_<domain>_test.go` using `package <pkg>_test` so tests exercise public boundaries.
- Define a `claims.Module` (omit `Slug` to derive it from `claim_<domain>_test.go`), optionally group claims with `mod.Section(title, desc)`, and call `mod.Test(...)` or `sec.Test(...)`.
- Structure execution with `c.Step`, record prose with `c.Note`, record structured data with `c.Record`, and group variants with `c.Case`.
- Wrap secrets in `claims.Mask`, and mark planned behaviors with `claims.Todo` and a short `Reason` until they pass.
- Record cross-claim assumptions, boundaries, and non-goals in hand-written `claims/CONTEXT.md`.

```go
var modAuth = claims.Module{
	Title:       "Auth",
	Description: "Access control rules for admins and editors.",
}

func TestAdminAssignsRole(t *testing.T) {
	t.Parallel()

	modAuth.Test(t, claims.Spec{
		ID:     "AUTH-ADMIN",
		Title:  "Admin can assign roles",
		Status: claims.Todo,
		Reason: "Role service lands next milestone",
		Tags:   []string{"auth", "security"},
	}, func(c *claims.C) {
		c.Step("Grant editor role", func() {
			c.Record("role", "editor")
			c.Record("token", claims.Mask(sessionToken))
		})
	})
}
```

### 3. Generate, preview, and verify

- Regenerate `claims/` after spec or behavior changes, preview Markdown or JSON (`-format json`) for a single test without touching disk, and verify zero drift in CI.
- Pass `-no-markdown` on `generate` and `check` to emit JSON reports only (`claims/json/` is always written using Schema v2).
- Pass `-draft` on `generate` and `check` when a suite has zero claims or only `claims.Todo` entries.
- Put `go-claims` flags (`-race`, `-timeout`, `-draft`, `-no-markdown`, `-json`, `-test-json`, `-stdin`) before `--` and extra `go test` flags after `--`. `-tags`, `-mod`, `-modfile`, `-overlay`, `-msan`, and `-asan` (plus `-race` if passed after `--`) forward to scope checks automatically.
- Pass `-json` on `generate`, `check`, or `version` for machine-readable stdout JSON and stderr error envelopes (`error_code`, `message`, optional `diffs` and `hint`).
- Import `github.com/fmind/go-claims/report` when driving `Generate`, `Check`, `Preview`, or `Schema` programmatically from Go.

```bash
go tool go-claims generate ./...
go tool go-claims generate -draft ./... # when all claims are still Todo
go tool go-claims preview -run TestAdminAssignsRole ./...
go tool go-claims preview -format json -run TestAdminAssignsRole ./...
go tool go-claims check ./...
# Single-pass CI with gotestsum (avoids running slow suites twice):
gotestsum --format pkgname --format-hide-empty-pkg --raw-command -- go tool go-claims check -test-json -race ./... -- -shuffle=on
# Or reuse a pre-recorded go test -json stream:
go test -json -race -count=1 ./... > test.jsonl
go tool go-claims check -stdin < test.jsonl
# With build tags:
go tool go-claims generate ./... -- -tags=acceptance
go tool go-claims check ./... -- -tags=acceptance
```

## Gotchas

### Test lifecycle and isolation

- **Use `c.*`, not outer `t.*`, inside `Module.Test` and `Section.Test`**: Calling `t.Fatal` bypasses `claims.Todo` isolation. `c.TempDir()` and `c.ArtifactDir()` scrub local paths to `<tmp>/`, and `c.Output()` scrubs harvested secrets and local paths from streamed test output.
- **Record case evidence on the `c.Case` handle**: Each sub-case emits its own event. Calling `c.Step`, `c.Note`, or `c.Record` on the parent handle before or after `c.Case` fails the test. Use `c.Redact` for shared secrets, and use `c.TempDir` or `c.ArtifactDir` for shared temp paths.
- **Remove `claims.Todo` once tests pass**: Planned specs stay green while failing and fail loudly the moment assertions pass.
- **Skip `TestMain` hooks**: Cross-package aggregation runs in `cmd/go-claims`, so test packages need no `TestMain` boilerplate.

### Files, safety, and flags

- **Never hand-edit generated reports**: Edit tests or `claims/CONTEXT.md` instead, and let `generate` update `claims/` files.
- **Avoid reserved module slugs**: The slugs `context`, `index`, and `readme` are reserved for repository-level files.
- **Record JSON-safe values only**: Pass scalars, slices, and string-keyed maps to `c.Record` and `claims.Params`, converting raw `[]byte` with `string(b)` or `claims.Mask(b)`.
- **Keep full runs unfiltered**: Put `go-claims` flags before `--` and `go test` flags after `--`. `generate` and `check` reject `go test` flags before `--`, `-count` values other than `1`, `-args`, and narrowing `-test.*` flags.

## Documentation

- [go-claims repository](https://github.com/fmind/go-claims)
- [go-claims Go reference](https://pkg.go.dev/github.com/fmind/go-claims)
