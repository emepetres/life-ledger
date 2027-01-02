package trial_test

import (
	"testing"

	"github.com/emepetres/life-ledger/internal/trial"
)

func TestHello(t *testing.T) {
	if got, want := trial.Hello("Ana"), "Hello, Ana."; got != want {
		t.Errorf("Hello = %q, want %q", got, want)
	}
}
