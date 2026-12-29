package a_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "a", Title: "A", Description: "A."}

func TestA(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "A-1", Title: "A works"}, func(c *claims.C) {})
}
