<p align="center">
  <img src="docs/assets/banner.svg" alt="go-claims: Living specs and grounded diagrams from Go tests" width="760">
</p>

# go-claims

[![CI](https://github.com/fmind/go-claims/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/fmind/go-claims/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/fmind/go-claims.svg)](https://pkg.go.dev/github.com/fmind/go-claims) [![Release](https://img.shields.io/github/v/release/fmind/go-claims)](https://github.com/fmind/go-claims/releases/latest) [![Go Version](https://img.shields.io/github/go-mod/go-version/fmind/go-claims)](go.mod) [![License: MIT](https://img.shields.io/badge/license-MIT-174EA6)](LICENSE)

Turn Go black-box acceptance tests into execution-grounded living specifications and high-level diagrams that never go stale.

Code is for details and `claims/` is for high-level understanding. Ordinary `go test` suites produce verified behavioral specs, Schema v4 JSON contracts, and GitHub-safe Mermaid diagrams without `TestMain` boilerplate.

## Features

- **Zero declarative theater**: Every system boundary, package layer, entity key, state transition, and sequence message must execute and pass before entering `claims/`.
- **Requirements traceability**: Link claims across modules with `Spec.Requires` to validate acyclic grounded prerequisites and compile `claims/diagrams/requirements.md` automatically.
- **Small composable core**: Derive domain helpers in plain Go from pure positive and negative rules plus reusable view descriptors, with optional `packages` and `httpseq` adapters.
- **Strict spec-first lifecycle**: Track `implemented`, `todo`, `skipped`, and `broken` contracts, failing loudly the moment a planned `todo` spec unexpectedly passes.
- **Deterministic and stdlib-only**: Emit byte-identical Markdown, Mermaid, and [Schema v4 JSON](report/schemas/v4.json) with zero external dependencies (`CGO_ENABLED=0`), eager secret scrubbing, and `os.Root`-confined writes.

Browse live dogfood output in [claims/README.md](claims/README.md) (including [requirements](claims/diagrams/requirements.md), [system](claims/diagrams/system.md), [packages](claims/diagrams/packages.md), and [SDK](claims/diagrams/sdk.md)) and [claims/CONTEXT.md](claims/CONTEXT.md).

## Install

Requires Go 1.27+ (see [go.mod](go.mod)).

```bash
go get github.com/fmind/go-claims
go get -tool github.com/fmind/go-claims/cmd/go-claims
```

Run the CLI directly without adding a tool dependency:

```bash
go run github.com/fmind/go-claims/cmd/go-claims check ./...
```

Install the bundled authoring skill for coding agents via GitHub CLI (see [skills/go-claims/SKILL.md](skills/go-claims/SKILL.md)):

```bash
gh skill install fmind/go-claims go-claims
```

## Usage

<img src="docs/assets/demo.gif" alt="go-claims terminal demo: preview Markdown claim output and verify zero drift across all modules." width="760">

### 1. Write black-box specs

Place acceptance tests in `claim_<domain>_test.go` (`package <pkg>_test`), pairing happy paths with refusals and masking secrets eagerly:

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

Mark planned behavior with `Status: claims.Todo` (or `claims.Skipped` for deferred work) so open specs stay green while failing and roll up under **Open Items** in `claims/README.md`.

### 2. Generate, diff, preview, and verify

```bash
go tool go-claims generate ./...
go tool go-claims diff ./...
go tool go-claims check ./...
go tool go-claims preview -run TestAdminAssignsRole ./...

# Single-pass CI: run race checks, coverage, and drift verification together
go tool go-claims check -race ./... -- -shuffle=on -cover
```

Put `go-claims` flags before `--` and extra `go test` flags after `--`. Run `go tool go-claims help` (or `help <command>`) for the full command, flag, and exit-code reference.

Generated layout under `claims/` (everything is mechanical except hand-written `claims/CONTEXT.md`):

- `claims/README.md`: Zero-Mermaid index with lead summary from `CONTEXT.md`, status counts, modules, **Open Items**, diagram groups, and tags.
- `claims/<slug>.md` and `claims/json/<slug>.json`: Per-module behavioral specs matching [Draft 2020-12 JSON Schema v4](report/schemas/v4.json).
- `claims/diagrams/<group>.md`: Focused Mermaid diagram pages (boundaries, packages, requirements, entities, states, and sequences) linked back to claims.

See [pkg.go.dev](https://pkg.go.dev/github.com/fmind/go-claims) for the Go SDK (including programmatic `report`, `packages`, and `httpseq` subpackages) and [skills/go-claims/SKILL.md](skills/go-claims/SKILL.md) for view recipes, plain Go helper patterns, and authoring rules.

## Development

| Task               | Purpose                                                                   |
| :----------------- | :------------------------------------------------------------------------ |
| `mise run install` | Download Go modules and install Git hooks                                 |
| `mise run format`  | Format Go sources, docs, and config files                                 |
| `mise run claims`  | Regenerate dogfood living specs under `claims/`                           |
| `mise run test`    | Run offline tests (`-race -shuffle=on -cover`) and verify `claims/` drift |
| `mise run all`     | Run checks, tests with coverage and claims verification, and build        |
| `mise run secure`  | Run online security, link, and vulnerability audits                       |

## Security

Writes stay confined via `os.Root`, active Markdown renderer fences downgrade to `text`, and secrets (including unexported credential fields and URL credentials), host paths, and HTML comments are scrubbed eagerly before emission.

Report vulnerabilities via the [security policy](https://github.com/fmind/go-claims/security/policy).

## License

[MIT](LICENSE) © Médéric Hurier (Fmind)
