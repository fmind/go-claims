package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "states", Title: "States", Description: "Mixed states."}

func TestImplemented(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "ST-OK",
		Title:  "Active behavior",
	}, func(c *claims.C) {
		c.Note("active claim passes")
	})
}

func TestSkipped(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "ST-SKIP",
		Title:  "Deferred behavior",
		Status: claims.Skipped,
		Reason: "deferred to v2",
	}, func(c *claims.C) {
		c.Fatal("must not execute skipped claim")
	})
}

func TestModes(t *testing.T) {
	claims.Test(t, claims.Spec{
		Module: mod,
		ID:     "ST-MODE",
		Title:  "Modes support direct now and delegated later",
	}, func(c *claims.C) {
		c.Case(claims.Case{Name: "direct", Params: claims.Params{"mode": "direct"}}, func(sub *claims.C) {
			sub.Note("direct mode works")
		})
		c.Case(claims.Case{Name: "delegated", Params: claims.Params{"mode": "delegated"}, Status: claims.Todo, Reason: "delegation pending"}, func(sub *claims.C) {
			sub.Fatal("not implemented")
		})
	})
}
