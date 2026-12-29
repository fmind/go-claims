package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "ok", Title: "Ok", Description: "Ok."}

func TestOk(t *testing.T) {
	mod.Test(t, claims.Spec{ID: "OK-1", Title: "Ok"}, func(c *claims.C) {})
}
