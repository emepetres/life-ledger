package trial_test

import (
	"testing"

	"github.com/emepetres/life-ledger/internal/trial"
)

func TestBye(t *testing.T) {
	if got, want := trial.Bye("Ana"), "Bye, Ana."; got != want {
		t.Errorf("Bye(%q) = %q, want %q", "Ana", got, want)
	}
}
