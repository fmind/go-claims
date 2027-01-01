// Package report runs Go test suites (or parses go test -json streams) and
// generates, verifies, diffs, or previews deterministic Schema v4 JSON and
// Markdown living specifications.
//
// Separating report execution from the root [github.com/fmind/go-claims]
// package keeps test-authoring binaries free of os/exec and go/parser while
// keeping the entire module Go stdlib-only and exposing [Generate], [Check],
// [Diff], [DiffDirs], [Preview], [Schema], and [Version] to programmatic
// callers and the CLI.
package report
