package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var modAlpha = claims.Module{Slug: "alpha", Title: "Alpha", Description: "Alpha behavior."}

func TestAlpha(t *testing.T) {
	claims.Test(t, claims.Spec{Module: modAlpha, ID: "ALP-1", Title: "Alpha works"}, func(c *claims.C) {
		c.Note("verified")
	})
}
