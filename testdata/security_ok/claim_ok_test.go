package demo_test

import (
	"testing"

	"github.com/fmind/go-claims"
)

var mod = claims.Module{Slug: "ok", Title: "Ok", Description: "Ok."}

func TestOk(t *testing.T) {
	claims.Test(t, claims.Spec{Module: mod, ID: "OK-1", Title: "Ok"}, func(c *claims.C) {})
}
