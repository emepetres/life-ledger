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

// GreetEveryone returns the greetings for names in order, one per line, with no
// newline at the end. If any name is blank it returns an error and no greetings.
func GreetEveryone(names []string) (string, error) {
	greetings := make([]string, 0, len(names))
	for _, name := range names {
		greeting, err := Greet(name)
		if err != nil {
			return "", err
		}
		greetings = append(greetings, greeting)
	}
	return strings.Join(greetings, "\n"), nil
}
