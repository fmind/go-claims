// Package claims turns ordinary Go black-box acceptance tests into
// deterministic, redacted Markdown and JSON living specifications with zero
// external dependencies.
//
// Author behavioral specs in claim_<domain>_test.go using [Module.Test] or
// [Section.Test], record structured evidence with [C], and scrub sensitive
// values eagerly via [Mask] or [C.Redact]. Mark planned specs with [Todo] so
// they stay green while failing and fail loudly the moment they unexpectedly
// pass.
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
//			c.Step("Grant editor role", func() {
//				c.Record("role", "editor")
//				c.Record("session_token", claims.Mask("synth-token-1234"))
//			})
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
//	go tool go-claims preview -run TestAdminAssignsRole ./...
//
// [Version] reports the normalized module version from Go build info.
package claims
