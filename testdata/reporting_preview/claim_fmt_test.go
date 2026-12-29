package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "fmt", Title: "Formats", Description: "Format checks."}

func TestFirst(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "FMT-1", Title: "First claim"}, func(c *claims.C) {})
}

func TestSecond(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "FMT-2", Title: "Second claim"}, func(c *claims.C) {})
}
