package server_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// madridJustPastMidnight is production's clock at its most awkward: 5 October
// in Madrid, still 4 October in UTC.
func madridJustPastMidnight(t *testing.T) time.Time {
	t.Helper()
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatalf("loading Europe/Madrid: %v", err)
	}
	return time.Date(2026, 10, 5, 0, 30, 0, 0, madrid)
}

// On production's clock, a stored record dated exactly one year ago is past the
// edit window (ADR-0008): no Edit link, and a 403 that leaves its date alone. The
// day after is still editable (#114).
func TestEditWindowOnMadridClock(t *testing.T) {
	now := madridJustPastMidnight(t)
	ts, st := newTwoUserServerAt(t, now)
	javi := as(t, ts, javiPassword)
	for _, line := range []string{"10 cutoff 5/10/2025", "10 inside 6/10/2025"} { // ids 1, 2
		if resp, _ := do(t, javi, http.MethodPost, ts, "/add", url.Values{"raw": {line}}); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("POST /add %q = %d, want 303", line, resp.StatusCode)
		}
	}

	// Both records are on the last page of the list.
	_, home := getAs(t, javi, ts, "/?page=99")
	if !strings.Contains(home, "cutoff") {
		t.Error("the list should show the record exactly one year old")
	}
	if strings.Contains(home, "/edit/expense/1") {
		t.Error("the list offers to edit a record exactly one year old")
	}
	if !strings.Contains(home, "/edit/expense/2") {
		t.Error("the list should offer to edit a record just under a year old")
	}

	resp, _ := do(t, javi, http.MethodPost, ts, "/edit/expense/1", url.Values{"raw": {"12 cutoff 5/10"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST /edit of a record exactly one year old = %d, want 403", resp.StatusCode)
	}
	got, err := st.Get(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2025, 10, 5, 0, 0, 0, 0, time.UTC); !got.Date.Equal(want) {
		t.Errorf("date moved to %v, want %v", got.Date, want)
	}
}

// A Forgiveness may be dated on the user's own today, but not on their tomorrow,
// whatever day it is in UTC.
func TestForgiveDateOnMadridClock(t *testing.T) {
	ts, st := newTwoUserServerAt(t, madridJustPastMidnight(t))
	javi := as(t, ts, javiPassword)
	addShared(t, javi, ts, "100 alquiler") // Carla owes Javi 50

	for date, want := range map[string]int{
		"2026-10-05": http.StatusSeeOther,
		"2026-10-06": http.StatusUnprocessableEntity,
	} {
		resp, _ := do(t, javi, http.MethodPost, ts, "/forgive", url.Values{"amount": {"10"}, "date": {date}})
		if resp.StatusCode != want {
			t.Errorf("POST /forgive dated %s = %d, want %d", date, resp.StatusCode, want)
		}
	}
	fs, err := st.ListForgivenesses(context.Background())
	if err != nil || len(fs) != 1 || !fs[0].Date.Equal(time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("forgivenesses = %+v, %v; want one dated 2026-10-05", fs, err)
	}
}
