package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "md", Title: "MD", Description: "Safety."}

func TestMD(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module:      mod,
		ID:          "MD-1",
		Title:       "Safe rendering",
		Description: "<script>alert(1)</script> [bad](javascript:alert(1)) [ok](https://example.com) ![img](https://evil.example/x.png)",
	}, func(c *claims.C) {
		c.Record("type_hint", "map[string]int")
	})
}
