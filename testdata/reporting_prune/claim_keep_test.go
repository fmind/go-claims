package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var modKeep = claims.Module{Slug: "keep", Title: "Keep", Description: "Keep module."}

func TestKeep(t *testing.T) {
	claims.Test(t, claims.Spec{Module: modKeep, ID: "KP-1", Title: "Kept claim"}, func(c *claims.C) {})
}
