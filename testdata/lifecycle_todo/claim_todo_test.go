package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "plan", Title: "Plan", Description: "Planned work."}

func TestPlanned(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "PLAN-1",
		Title:  "Future behavior",
		Status: claims.Todo,
		Reason: "waiting on API",
	}, func(c *claims.C) {
		c.Fatal("not implemented yet")
	})
}
