// Package trialgreet builds greetings. Nothing in the app uses it.
package trialgreet

import (
	"errors"
	"strings"
)

// Greet returns a greeting for name, or an error if name is blank.
func Greet(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("trialgreet: name is required")
	}
	return "Hello, " + name + ".", nil
}
