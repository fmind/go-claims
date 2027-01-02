<p align="center">
  <img src=".github/assets/banner.svg" alt="go-claims: Living specs and grounded diagrams from Go tests" width="760">
</p>

# go-claims

[![CI](https://github.com/fmind/go-claims/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/fmind/go-claims/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/fmind/go-claims.svg)](https://pkg.go.dev/github.com/fmind/go-claims) [![Release](https://img.shields.io/github/v/release/fmind/go-claims)](https://github.com/fmind/go-claims/releases/latest) [![Go Version](https://img.shields.io/github/go-mod/go-version/fmind/go-claims)](go.mod) [![License: MIT](https://img.shields.io/badge/license-MIT-174EA6)](LICENSE)

Turn Go acceptance tests into grounded living specifications and high-level diagrams that never go stale.

## Features

- **Small composable core**: Build helpers in plain Go on top of rules, view descriptors, and optional adapters.
- **Execution-grounded specs**: Every boundary, package layer, entity, state, and sequence must run and pass.
- **Spec-first lifecycle**: Track implemented, todo, skipped, and broken contracts, failing when a todo starts passing.
- **Requirements traceability**: Link claims across modules to validate acyclic prerequisites and dependency graphs.
- **Deterministic and dependency-free**: Emit byte-identical Markdown, Mermaid, and [JSON reports](report/schemas/) with stdlib only.

Browse live output in [claims/README.md](claims/README.md) ([requirements](claims/diagrams/requirements.md), [system](claims/diagrams/system.md), [packages](claims/diagrams/packages.md), [SDK](claims/diagrams/sdk.md)) and [claims/CONTEXT.md](claims/CONTEXT.md).

## Install

Requires Go 1.27+ (see [go.mod](go.mod)).

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

Or run the CLI directly without adding a tool dependency:

```bash
go run github.com/fmind/go-claims/cmd/go-claims check ./...
```

## Usage

<img src=".github/assets/demo.gif" alt="go-claims terminal demo: preview Markdown claim output and verify zero drift across all modules." width="760">

### 1. Write black-box specs

Write acceptance tests in `claim_<domain>_test.go` files using external test packages:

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
		Title:       "Admin assigns editor roles while viewers are rejected",
		Description: "Signed-in admins grant editor permissions while viewers fail with ErrForbidden.",
		Tags:        []string{"auth", "security"},
	}, func(c *claims.C) {
		c.Rules(
			claims.AcceptErr("admin grants editor role", func() error {
				session, err := auth.SignIn("admin@example.com")
				if err != nil {
					return err
				}
				c.Record("session_token", claims.Mask(session.Token))
				return auth.AssignRole(session, "alice@example.com", "editor")
			}),
			claims.RejectErr("viewer cannot grant roles", func() error {
				session, err := auth.SignIn("viewer@example.com")
				if err != nil {
					return err
				}
				return auth.AssignRole(session, "alice@example.com", "editor")
			}, auth.ErrForbidden),
		)
	})
}
```

### 2. Generate, diff, preview, and verify

```bash
go tool go-claims generate ./...
go tool go-claims diff ./...
go tool go-claims check ./...
go tool go-claims preview -run TestAdminAssignsRole ./...

# Single-pass CI: run race checks, coverage, and drift verification together
go tool go-claims check -race ./... -- -shuffle=on -cover
```

Pass CLI flags before `--` and extra test flags after `--`.

Run `go tool go-claims help` for the full command and exit-code reference.

Generated layout under `claims/` (all files are generated except hand-written [claims/CONTEXT.md](claims/CONTEXT.md)):

- `claims/README.md`: Overview index with summary, status counts, modules, open items, diagrams, and tags.
- `claims/<slug>.md` and `claims/json/*.json`: Per-module Markdown specs and [JSON reports](report/schemas/).
- `claims/diagrams/<group>.md`: High-level Mermaid diagrams for visualizing the project.

See the [Go reference](https://pkg.go.dev/github.com/fmind/go-claims) for API docs and the [authoring skill](skills/go-claims/SKILL.md) for view recipes and helper patterns.

## Development

| Task               | Purpose                                                                   |
| :----------------- | :------------------------------------------------------------------------ |
| `mise run install` | Download Go modules and install Git hooks                                 |
| `mise run format`  | Format Go sources, docs, and config files                                 |
| `mise run claims`  | Regenerate dogfood living specs under `claims/`                           |
| `mise run test`    | Run offline tests (`-race -shuffle=on -cover`) and verify `claims/` drift |
| `mise run all`     | Run checks, tests with coverage and claims verification, and build        |
| `mise run secure`  | Run online security, link, and vulnerability audits                       |

## AI Agents

- **Skill**: Install the repository [skills/go-claims/SKILL.md](skills/go-claims/SKILL.md) via `gh skill install fmind/go-claims go-claims`.
- **CLI and SDK**: Use `go tool go-claims help` or `go doc github.com/fmind/go-claims` ([pkg.go.dev](https://pkg.go.dev/github.com/fmind/go-claims)).
- **Specs and rules**: Read [claims/README.md](claims/README.md), [claims/CONTEXT.md](claims/CONTEXT.md), and contributor [AGENTS.md](AGENTS.md).

## Security

Output writes stay confined to the target directory, active Markdown code fences downgrade to plain text, and secrets, URL credentials, host paths, and HTML comments are scrubbed before emission.

Report vulnerabilities via the [security policy](https://github.com/fmind/go-claims/security/policy).

## License

[MIT](LICENSE) © Médéric Hurier (Fmind)
