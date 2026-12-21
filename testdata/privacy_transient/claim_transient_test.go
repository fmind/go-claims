package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "trans", Title: "Transient", Description: "Transient secret scrubbing."}

func TestScrubError(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "TR-1",
		Title:  "Scrub todo error message and sibling params",
	}, func(c *claims.C) {
		sec := "__PARAM_SECRET__"
		late := "__LATE_SECRET__"
		c.Case(claims.Case{
			Name:   "masked-case",
			Status: claims.Todo,
			Params: claims.Params{
				"api_key": sec,
				"context": "echo " + sec,
			},
		}, func(sub *claims.C) {
			sub.Step("touching "+late, func() {
				for range 55 {
					sub.Note("filler")
				}
				sub.Record("late_secret", claims.Mask(late))
				sub.Fatal("boom with " + late)
			})
		})
	})
}
