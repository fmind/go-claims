package two_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "two", Title: "Two", Description: "Second package."}

func TestTwo(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "TWO-1", Title: "Package two works"}, func(c *claims.C) {})
}
