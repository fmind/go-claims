package demo_test

import (
	"os"
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "priv", Title: "Priv", Description: "Privacy <!-- hidden --> check."}

func TestRedact(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "P-1", Title: "Redact inputs"}, func(c *claims.C) {
		wd, _ := os.Getwd()
		secret := "__SECRET__"
		c.Note("leaked " + secret + " from " + wd + "/secret.txt \x1b[31mred\x1b[0m\u202e")
		c.Record("api_key", secret)
		c.Record("custom_masked", claims.Mask(secret))
		c.Record("prompt_tokens", 128)
		c.Record("token_count", 42)
		c.Record("cookie_name", "session_id")
		c.Record("auth_header", "X-API-Key")
	})
}
