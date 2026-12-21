package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "par", Title: "Parallel", Description: "Parallel tests."}

func TestParOne(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "PAR-1", Title: "First parallel"}, func(c *claims.C) {
		c.Parallel()
		c.Record("owner", "one")
	})
}

func TestParTwo(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "PAR-2", Title: "Second parallel"}, func(c *claims.C) {
		c.Parallel()
		c.Record("owner", "two")
	})
}
