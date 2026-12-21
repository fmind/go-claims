package a_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "a", Title: "A", Description: "A."}

func TestA(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "A-1", Title: "A works"}, func(c *claims.C) {})
}
