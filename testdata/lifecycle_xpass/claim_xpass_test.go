package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "plan", Title: "Plan", Description: "Planned work."}

func TestNowPassing(t *testing.T) {
	mod.Test(t, claims.Spec{
		ID:     "PLAN-2",
		Title:  "Already implemented",
		Status: claims.Todo,
	}, func(c *claims.C) {
		// passes unexpectedly
	})
}
