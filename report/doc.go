// Package report runs Go test suites (or parses go test -json streams) and
// generates, verifies, or previews deterministic Schema v2 JSON and Markdown
// living specifications.
//
// Separating report execution from the root [github.com/fmind/go-claims]
// package keeps test-authoring binaries free of os/exec and go/parser
// capabilities while exposing [Generate], [Check], [Preview], [Schema], and
// [Version] to programmatic callers and the go-claims CLI.
package report
