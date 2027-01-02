package trial_test

import (
	"testing"

	"github.com/emepetres/life-ledger/internal/trial"
)

func TestTalk(t *testing.T) {
	got := trial.Talk("Ana")
	want := "Hello, Ana. Bye, Ana."
	if got != want {
		t.Errorf("Talk(%q) = %q, want %q", "Ana", got, want)
	}
}
