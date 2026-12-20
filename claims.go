// Package claims provides Deterministic, redacted Markdown and JSON living specifications for Go black-box acceptance tests.
package claims

import "errors"

// Version identifies the module build version.
const Version = "0.1.0"

// ErrEmptyName is returned when Greet receives an empty name.
var ErrEmptyName = errors.New("greet: empty name")

// Greet returns a greeting for name.
func Greet(name string) (string, error) {
	if name == "" {
		return "", ErrEmptyName
	}
	return "Hello, " + name + "!", nil
}
