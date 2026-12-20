package claims_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/fmind/go-claims"
)

func TestGreet(t *testing.T) {
	t.Parallel()

	got, err := claims.Greet("Ada")
	if err != nil {
		t.Fatalf("Greet(\"Ada\") unexpected error: %v", err)
	}
	if diff := cmp.Diff("Hello, Ada!", got); diff != "" {
		t.Errorf("Greet(\"Ada\") mismatch (-want +got):\n%s", diff)
	}
}

func TestGreetEmptyName(t *testing.T) {
	t.Parallel()

	if _, err := claims.Greet(""); !errors.Is(err, claims.ErrEmptyName) {
		t.Fatalf("Greet(\"\") error = %v, want %v", err, claims.ErrEmptyName)
	}
}
