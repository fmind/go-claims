---
name: release
description: "Prepare, tag, publish, and verify a go-claims release via GitHub Releases and the Go module proxy."
---

# Release

Repo-specific checklist for explicitly authorized `go-claims` releases.

The `cd.yml` workflow gates every version tag on `ci.yml`, publishes a GitHub Release from the signed tag, and warms `proxy.golang.org`.

## Workflow

### 1. Qualify locally

- Run the full offline gate and online vulnerability scan before committing.

```bash
mise run all
mise run vuln
```

### 2. Commit, push, and tag

- Commit `chore(release): vX.Y.Z` with Lefthook enabled, push `origin main`, and wait for exact-HEAD CI to pass.
- Create a signed annotated tag and push it to trigger `cd.yml`.

```bash
git tag -s "vX.Y.Z" -m "vX.Y.Z" "$(git rev-parse HEAD)"
git push origin "refs/tags/vX.Y.Z"
```

### 3. Verify publication

- Confirm the GitHub Release is published and `proxy.golang.org` serves the module version.

```bash
gh release view "vX.Y.Z"
GOPROXY=https://proxy.golang.org go list -m "github.com/fmind/go-claims@vX.Y.Z"
```

## Gotchas

### Release boundaries

- **Never bypass hooks or CI**: Leave Lefthook checks enabled and wait for exact-HEAD CI before pushing tags.
- **Keep tags immutable**: Never move or delete a published release tag once pushed.

## Documentation

- [CD workflow](../../../.github/workflows/cd.yml)
- [CI workflow](../../../.github/workflows/ci.yml)
