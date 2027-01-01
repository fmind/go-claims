// Package claims turns ordinary Go black-box acceptance tests into
// deterministic, redacted Markdown and JSON living specifications.
//
// Author behavioral specs in claim_<domain>_test.go using [Module.Test] or
// [Section.Test], compose reusable proofs with [Accept], [AcceptErr], [Reject],
// and [RejectErr] via [C.Rules], record structured evidence with [C], and scrub
// sensitive values eagerly via [Mask] or [C.Redact]. Mark planned specs with
// [Todo] so they stay green while failing and fail loudly the moment they
// unexpectedly pass.
//
// Emit execution-grounded system context, entity-relationship, state, and
// single-branch sequence diagrams under claims/diagrams/<group>.md using
// reusable [System]/[Boundary], [Entity], and [StateMachine] descriptors plus
// [C.Sequence], and link claim prerequisites via [Spec.Requires] to compile a
// suite-wide module dependency flowchart in claims/diagrams/requirements.md
// plus per-module zoom diagrams under claims/<module>.md.
// Verify Go package dependency DAGs with package
// [github.com/fmind/go-claims/packages] and wrap net/http flows with package
// [github.com/fmind/go-claims/httpseq]. Execution diagrams include only passing
// implemented claims, while the requirements diagram maps every claim and
// rejects implemented claims depending on unfinished prerequisites.
//
// # Quick Start
//
//	var modAuth = claims.Module{
//		Title:       "Auth",
//		Description: "Access control rules for admins and editors.",
//	}
//
//	func TestAdminAssignsRole(t *testing.T) {
//		t.Parallel()
//
//		modAuth.Test(t, claims.Spec{
//			ID:    "AUTH-ADMIN",
//			Title: "Admin can assign roles",
//		}, func(c *claims.C) {
//			c.Rules(
//				claims.Accept("admin grants editor role", func() {
//					c.Record("role", "editor")
//					c.Record("session_token", claims.Mask("synth-token-1234"))
//				}),
//			)
//		})
//	}
//
// # Generation and Verification
//
// Use package [github.com/fmind/go-claims/report] programmatically, or run the
// bundled CLI via `go tool go-claims`:
//
//	go tool go-claims generate ./...
//	go tool go-claims check ./...
//	go tool go-claims diff ./...
//	go tool go-claims preview -run TestAdminAssignsRole ./...
//
// [Version] reports the normalized module version from Go build info.
package claims
