package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "steps", Title: "Steps", Description: "Nested steps."}

func TestNested(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "STEP-1",
		Title:  "Nested steps render clearly",
	}, func(c *claims.C) {
		c.Step("Outer step", func() {
			c.Step("Inner step", func() {
				c.Note("inner completed")
				c.Record("exit_code", 0)
			})
		})
	})
}
