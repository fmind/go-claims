package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "det", Title: "Determinism", Description: "Deterministic ordering."}

func TestZ(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "DET-Z", Title: "Z claim", Tags: []string{"b", "a"}}, func(c *claims.C) {
		c.Parallel()
		c.Record("val", 1)
	})
}

func TestA(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "DET-A", Title: "A claim", Tags: []string{"a"}}, func(c *claims.C) {
		c.Parallel()
		c.Record("val", 2)
	})
}
