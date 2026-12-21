package b_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "b", Title: "B", Description: "B."}

func TestB(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "B-1", Title: "B works"}, func(c *claims.C) {})
}
