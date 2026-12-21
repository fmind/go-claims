package one_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "one", Title: "One", Description: "First package."}

func TestOne(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "ONE-1", Title: "Package one works"}, func(c *claims.C) {})
}
