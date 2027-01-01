package trialgreet_test

import (
	"testing"

	"github.com/emepetres/life-ledger/internal/trialgreet"
)

func TestGreet(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "name", input: "Ada", want: "Hello, Ada."},
		{name: "empty", input: "", wantErr: true},
		{name: "only whitespace", input: " \t\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := trialgreet.Greet(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Greet(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("Greet(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestGreetEveryone(t *testing.T) {
	tests := []struct {
		name    string
		input   []string
		want    string
		wantErr bool
	}{
		{name: "two names", input: []string{"Ada", "Bob"}, want: "Hello, Ada.\nHello, Bob."},
		{name: "empty list", input: []string{}, want: ""},
		{name: "blank name after a good one", input: []string{"Ada", " "}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := trialgreet.GreetEveryone(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("GreetEveryone(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("GreetEveryone(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
