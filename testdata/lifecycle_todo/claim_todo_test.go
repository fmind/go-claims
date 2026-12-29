package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "plan", Title: "Plan", Description: "Planned work."}

func TestPlanned(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "PLAN-1",
		Title:  "Future behavior",
		Status: claims.Todo,
		Reason: "waiting on API",
	}, func(c *claims.C) {
		c.Fatal("not implemented yet")
	})
}
