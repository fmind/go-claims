<p align="center">
  <img src="docs/assets/banner.svg" alt="go-claims: Living specifications from Go acceptance tests" width="760">
</p>

# go-claims

[![CI](https://github.com/fmind/go-claims/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/fmind/go-claims/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/fmind/go-claims.svg)](https://pkg.go.dev/github.com/fmind/go-claims) [![Release](https://img.shields.io/github/v/release/fmind/go-claims)](https://github.com/fmind/go-claims/releases/latest) [![Go Version](https://img.shields.io/github/go-mod/go-version/fmind/go-claims)](go.mod) [![License: MIT](https://img.shields.io/badge/license-MIT-174EA6)](LICENSE)

Turn Go acceptance tests into living specifications that never go stale.

`go-claims` writes readable Markdown and structured JSON committed alongside your code for humans and coding agents.

```mermaid
mindmap
  root((go-claims))
    Specs
      Acceptance tests
      Todo workflow
      CONTEXT.md
    CLI
      generate
      check
      preview
      schema
    Outputs
      claims Markdown
      claims JSON
      Draft 2020-12 schema v2
    Safety
      Secret scrubbing
      Path confinement
      Zero drift in CI
```

## Features

- **Spec-first without drift**: Planned `todo` specs stay green while failing and fail loudly once they pass.
- **Safe to commit**: Secrets, local paths, and unsafe Unicode are scrubbed eagerly into byte-identical output.
- **Standard Go, zero bloat**: Library and CLI use only the Go standard library with no `TestMain` hook.

Browse [claims/README.md](claims/README.md) and [claims/CONTEXT.md](claims/CONTEXT.md) for a live dogfood example.

## Install

Requires Go (see [go.mod](go.mod)).

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

Or run the CLI directly without adding a tool dependency:

```bash
go run github.com/fmind/go-claims/cmd/go-claims check ./...
```

## Usage

<img src="docs/assets/demo.gif" alt="go-claims terminal demo: preview Markdown claim output and verify zero drift across all modules." width="760">

### Quick start

Write a black-box acceptance test in `claim_<domain>_test.go` (`package <pkg>_test`):

```go
// claim_auth_test.go
package auth_test

import (
	"testing"

	"github.com/fmind/go-claims"
	"myorg/myapp/auth"
)

var modAuth = claims.Module{
	Title:       "Auth",
	Description: "Access control rules for admins and editors.",
}

func TestAdminAssignsRole(t *testing.T) {
	t.Parallel()

	modAuth.Test(t, claims.Spec{
		ID:          "AUTH-ADMIN",
		Title:       "Admin can assign roles to other users",
		Description: "When signed in, admins can grant or revoke editor permissions.",
		Tags:        []string{"auth", "security"},
	}, func(c *claims.C) {
		c.Step("Sign in as admin and grant the editor role", func() {
			session, err := auth.SignIn("admin@example.com")
			if err != nil {
				c.Fatalf("sign in failed: %v", err)
			}
			role, err := auth.AssignRole(session, "alice@example.com", "editor")
			if err != nil {
				c.Fatalf("assign role failed: %v", err)
			}
			if role != "editor" {
				c.Fatalf("got role %q, want %q", role, "editor")
			}

			c.Note("Admin granted editor permissions")
			c.Record("role", role)
			c.Record("session_token", claims.Mask(session.Token))
		})
	})
}
```

Generate the living specs, verify zero drift in CI, or preview one claim without writing files:

```bash
go tool go-claims generate ./...
go tool go-claims check ./...
go tool go-claims preview -run TestAdminAssignsRole ./...
```

Running `generate` derives the module slug from `claim_<domain>_test.go` (set `Module.Slug` to override), writes `claims/<slug>.md`, `claims/README.md`, and JSON reports under `claims/json/` matching the embedded [Draft 2020-12 JSON Schema v2](report/schemas/v2.json). Group related claims inside a module with `sec := modAuth.Section("Roles", "Role management rules.")` and `sec.Test(...)`.

For programmatic report generation or verification in Go, import `github.com/fmind/go-claims/report`.

For real output, browse [claims/lifecycle.md](claims/lifecycle.md) and [claims/README.md](claims/README.md).

### Todo workflow

Mark agreed behavior with `claims.Todo` before building it:

```go
modAuth.Test(t, claims.Spec{
	ID:     "AUTH-AUDIT",
	Title:  "Role changes emit an audit event",
	Status: claims.Todo,
	Reason: "Audit log lands in the next milestone",
}, func(c *claims.C) {
	// Assertions written before the feature exists.
})
```

While assertions fail, the suite stays green and lists the item under **Open Items** in `claims/README.md`.

Suites with zero claims or only `claims.Todo` entries require `-draft` on `generate` and `check` (for example, `go tool go-claims generate -draft ./...`).

Once the feature passes, the test fails loudly so you remove `claims.Todo`.

Put background decisions, assumptions, and non-goals in hand-written `claims/CONTEXT.md`. `go-claims` links it and preserves it across runs.

### Commands

| Command            | Purpose                                                                          |
| :----------------- | :------------------------------------------------------------------------------- |
| `generate` (`gen`) | Run `go test -json -count=1`, validate full scope, and write `claims/`           |
| `check`            | Verify committed `claims/` match test execution without writing to disk          |
| `preview`          | Print rendered Markdown or JSON to stdout without writing files (`-run` allowed) |
| `schema`           | Print the embedded [Draft 2020-12 JSON Schema v2](report/schemas/v2.json)        |
| `version`          | Print the `go-claims` version from Go build info                                 |
| `help`             | Show usage, flags, and exit codes (supports `help <command>`)                    |

Common flags include `-dir`, `-no-markdown`, `-draft`, `-race`, `-timeout`, `-json`, `-test-json`, `-stdin`, plus `-format` (`markdown` or `json`) and `-run` on `preview`.

Run `go tool go-claims help` or `go tool go-claims help <command>` for the full flag and exit-code reference.

Put `go-claims` flags (including `-race`) before `--` and extra `go test` flags after `--`. `-tags`, `-mod`, `-modfile`, `-overlay`, `-msan`, and `-asan` (plus `-race` if passed after `--`) forward to scope checks automatically.

Stream raw `go test -json` events through `-test-json` into `gotestsum --raw-command` for single-pass CI:

```bash
gotestsum --format pkgname --format-hide-empty-pkg --raw-command -- go tool go-claims check -test-json -race ./... -- -shuffle=on
```

Or pipe a complete `go test -json -count=1` stream into `check -stdin`:

```bash
go test -json -race -count=1 ./... > test.jsonl
go tool go-claims check -stdin < test.jsonl
```

Because `-stdin` skips `go list` scope checks, always pass a complete suite stream rather than a filtered subset.

Pass build tags after `--`:

```bash
go tool go-claims generate ./... -- -tags=acceptance
go tool go-claims check ./... -- -tags=acceptance
```

### Rules

- **Use `c.*` inside `Module.Test` and `Section.Test`**: Call methods on `*claims.C` instead of outer `t.*` so `claims.Todo` isolation and `<tmp>/` scrubbing work.
- **Record case evidence on `sub`**: In parameterized claims, call `Step`, `Note`, and `Record` on each `c.Case` handle. Parent calls before or after `c.Case` fail the test, so use `c.Redact` for shared secrets.
- **Separate claim files**: Put specs in `claim_<domain>_test.go` and avoid reserved slugs `context`, `index`, and `readme`.
- **JSON-safe records**: Pass scalars, slices, and string-keyed maps, converting raw `[]byte` with `string(b)` or `claims.Mask(b)`.
- **No filtering on full runs**: Put `go-claims` flags before `--` and `go test` flags after `--`. Full runs reject narrowing flags or `-count` other than `1`.
- **Scope**: Skip `go-claims` for browser screenshots, videos, timing histograms, or trend dashboards.

Coding agents can install the bundled [skills/go-claims/SKILL.md](skills/go-claims/SKILL.md) skill:

```bash
npx skills add fmind/go-claims
```

## Development

| Task                | Purpose                                                               |
| :------------------ | :-------------------------------------------------------------------- |
| `mise run install`  | Download Go modules and install Git hooks                             |
| `mise run format`   | Format Go sources, docs, and config files                             |
| `mise run claims`   | Regenerate dogfood living specs under `claims/`                       |
| `mise run test`     | Run offline tests (`-race`, `-shuffle=on`) and verify `claims/` drift |
| `mise run coverage` | Run merged unit and `GOCOVERDIR` coverage floors (80% total, 70% pkg) |
| `mise run all`      | Run checks, tests with claims verification, coverage, and build       |
| `mise run vuln`     | Online vulnerability scan via `govulncheck`                           |

## Security

Writes stay confined to the repo root while secrets, host paths, and HTML comments are scrubbed before emission.

Report vulnerabilities via the [security policy](https://github.com/fmind/go-claims/security/policy).

## License

[MIT](LICENSE) © Médéric Hurier (Fmind)
