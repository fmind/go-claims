package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var modDrop = claims.Module{Slug: "drop", Title: "Drop", Description: "Drop module."}

func TestDrop(t *testing.T) {
	claims.Test(t, claims.Spec{Module: modDrop, ID: "DR-1", Title: "Dropped claim"}, func(c *claims.C) {})
}
