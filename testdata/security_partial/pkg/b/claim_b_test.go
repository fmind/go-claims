package b_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "b", Title: "B", Description: "B."}

func TestB(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "B-1", Title: "B works"}, func(c *claims.C) {})
}
