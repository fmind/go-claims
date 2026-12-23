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
      Draft 2020-12 schema
    Safety
      Secret scrubbing
      Path confinement
      Zero drift in CI
```

## Highlights

- **Spec-first without drift**: Planned `todo` specs stay green while failing and fail loudly once they pass.
- **Safe to commit**: Secrets, local paths, and unsafe Unicode are scrubbed eagerly into byte-identical output.
- **Standard Go, zero bloat**: Library and CLI use only the Go 1.27 standard library with no `TestMain` hook.

Browse [claims/README.md](claims/README.md) and [claims/CONTEXT.md](claims/CONTEXT.md) for a live dogfood example.

## Prerequisites

Requires Go 1.27 or newer.

## Installation

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

Or run the CLI directly without adding a tool dependency:

```bash
go run github.com/fmind/go-claims/cmd/go-claims check ./...
```

## Usage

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
	Slug:        "auth",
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

Running `generate` writes a module page (such as `claims/auth.md`), an index at `claims/README.md`, and JSON reports under `claims/json/` matching the embedded [Draft 2020-12 JSON Schema v1](schemas/v1.json).

For real generated output, browse [claims/lifecycle.md](claims/lifecycle.md) and [claims/README.md](claims/README.md).

## Spec-first workflow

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

Once the feature passes, the test fails loudly so you remove `claims.Todo`.

Put background decisions, assumptions, and non-goals in hand-written `claims/CONTEXT.md`.

`go-claims` links to it from `claims/README.md` and preserves it across runs.

## CLI reference

| Command            | Purpose                                                                 |
| ------------------ | ----------------------------------------------------------------------- |
| `generate` (`gen`) | Run `go test -json -count=1`, validate full scope, and write `claims/`  |
| `check`            | Verify committed `claims/` match test execution without writing to disk |
| `preview`          | Print rendered Markdown to stdout without writing files (allows `-run`) |
| `schema`           | Print the embedded [Draft 2020-12 JSON Schema v1](schemas/v1.json)      |
| `version`          | Print the `go-claims` version from Go build info                        |

- **Shared flags**: `-dir` (default `claims`), `-root` (default cwd), `-source-lines`, `-race`, and `-stdin`.
- **Command-specific flags**: `-formats` (default `json,markdown`), `-draft`, and `-test-json` on `generate` and `check`. Use `-run` on `preview`.
- **Extra `go test` flags**: Pass build or test flags after `--`.
- **Exit codes**: `0` on success, `1` on runtime failure or report drift, and `2` on invalid usage.

Stream raw `go test -json` events through `-test-json` into `gotestsum --raw-command` for single-pass CI:

```bash
gotestsum --format pkgname --format-hide-empty-pkg --raw-command -- go tool go-claims check -test-json -race ./... -- -shuffle=on
```

With `-test-json`, `go-claims` omits its summary line on success and writes errors or diffs to `stderr`.

You can also pipe a complete `go test -json -count=1` stream into `check -stdin`:

```bash
go test -json -race -count=1 ./... > test.jsonl
go tool go-claims check -stdin < test.jsonl
```

Because `-stdin` skips `go list` scope checks, always pass a complete suite stream rather than a filtered subset.

Pass build tags after `--`. `go-claims` forwards `-tags`, `-mod`, `-overlay`, `-race`, `-msan`, and `-asan` to scope checks automatically:

```bash
go tool go-claims generate ./... -- -tags=acceptance
go tool go-claims check ./... -- -tags=acceptance
```

## Good to know

- **Use `c.*` inside `claims.Test`**: Call methods on `*claims.C` instead of outer `t.*` so `claims.Todo` isolation and `<tmp>/` scrubbing work. In parameterized claims, call `Step`, `Note`, and `Record` on each `c.Case` sub-handle because parent evidence is not emitted on success.
- **Keep claim files separate**: Put specs in `claim_<domain>_test.go` and avoid the reserved slugs `context`, `index`, and `readme`.
- **Record JSON-safe values**: Pass scalars, slices, and string-keyed maps, converting raw `[]byte` with `string(b)` or `claims.Mask(b)`.
- **Fail-closed safety**: Writes stay confined to the repo root while secrets, host paths, and HTML comments are scrubbed before emission.
- **No filtering on full runs**: Put `go-claims` flags before `--` and `go test` flags after `--`. Full runs reject `go test` flags before `--`, narrowing flags or `-count` values other than `1`, and matching `GOFLAGS` entries.
- **Right-sized scope**: Skip `go-claims` for browser screenshots, videos, timing histograms, trend dashboards, or Go older than 1.27.

Coding agents can install the bundled [skills/go-claims/SKILL.md](skills/go-claims/SKILL.md) skill directly:

```bash
npx skills add fmind/go-claims
```

## Development

```bash
mise run install       # download Go modules and install Git hooks
mise run format        # format Go sources, docs, and config files
mise run claims        # regenerate dogfood living specs under claims/
mise run test          # run offline test suite (-race, -shuffle=on) and verify claims/
mise run all           # checks, tests with claims verification, and build
mise run vuln          # online vulnerability scan via govulncheck
```

## Security

Report vulnerabilities via the [security policy](https://github.com/fmind/go-claims/security/policy).

## License

[MIT](LICENSE) © Médéric Hurier (Fmind)
