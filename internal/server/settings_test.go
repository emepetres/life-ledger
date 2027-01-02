package server_test

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/server"
)

// settingsLink is how the header's icon is found: by where it goes and its
// accessible name.
const settingsLink = `href="/settings" aria-label="Settings"`

// newBankServer is newTwoUserServer with the bank features on, over the fake.
func newBankServer(t *testing.T, f *fakeProvider) *httptest.Server {
	t.Helper()
	ts, _ := newTwoUserServerAt(t, testToday, server.WithBankProvider(f.client(t), testPublicURL))
	return ts
}

func TestJaviReachesSettingsFromEveryPageWithTheHeader(t *testing.T) {
	ts, st := newTwoUserServer(t)
	id := itoa(seedExpense(t, st, 0, "cena", true))
	javi, carla := as(t, ts, javiPassword), as(t, ts, carlaPassword)

	for _, path := range []string{"/", "/shared", "/edit/expense/" + id, "/payback/" + id, "/settings"} {
		resp, body := getAs(t, javi, ts, path)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s as Javi: status %d, want 200", path, resp.StatusCode)
		}
		wantIn(t, body, settingsLink, `href="/shared"`, `action="/logout"`)
	}
	for _, path := range []string{"/shared", "/edit/expense/" + id} {
		_, body := getAs(t, carla, ts, path)
		wantIn(t, body, `action="/logout"`)
		wantOut(t, body, "/settings", "Settings")
	}
}

func TestSettingsListsTheProvidersBanksByName(t *testing.T) {
	f := newFakeProvider(t)
	f.banks = map[string][]string{
		"ES": {"Made-up Savings", "Another Invented Bank", "banco Inventado"},
		"FI": {"Faraway Pankki"},
	}
	ts := newBankServer(t, f)

	resp, body := getAs(t, as(t, ts, javiPassword), ts, "/settings")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /settings: status %d, want 200", resp.StatusCode)
	}
	wantIn(t, body, "Another Invented Bank", "banco Inventado", "Made-up Savings")
	wantOut(t, body, "Faraway Pankki", "Connecting banks is off")
	if a, b, c := strings.Index(body, "Another"), strings.Index(body, "banco"), strings.Index(body, "Made-up"); a > b || b > c {
		t.Errorf("banks out of alphabetical order: %d, %d, %d", a, b, c)
	}
}

func TestSettingsSaysConnectingIsOffWithoutTheConfiguration(t *testing.T) {
	ts, _ := newTwoUserServer(t)
	resp, body := getAs(t, as(t, ts, javiPassword), ts, "/settings")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /settings: status %d, want 200", resp.StatusCode)
	}
	wantIn(t, body, "Connecting banks is off")
	wantOut(t, body, "<select")
}

const banksUnavailable = "The list of banks isn't available"

// The provider's own words may hold data, so only the status and the code of its
// error reach the log.
func TestSettingsOpensWhenTheProviderFails(t *testing.T) {
	const secret = "ES00 0000 Jane Doe"
	for name, tc := range map[string]struct {
		fail    http.HandlerFunc
		wantLog string
	}{
		"error": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"ACCESS_DENIED","message":"` + secret + `","detail":"` + secret + `"}`))
		}, "403 ACCESS_DENIED"},
		"error that is not a code": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"` + secret + `"}`))
		}, "502"},
		"not JSON": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(secret))
		}, "unreadable"},
		"hangs up": {func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}, "EOF"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeProvider(t)
			f.fail = tc.fail
			ts := newBankServer(t, f)
			javi := as(t, ts, javiPassword)

			logged := captureLog(t)
			resp, body := getAs(t, javi, ts, "/settings")
			if resp.StatusCode != http.StatusOK {
				t.Errorf("GET /settings: status %d, want 200", resp.StatusCode)
			}
			wantIn(t, body, banksUnavailable)
			wantIn(t, logged.String(), tc.wantLog)
			wantOut(t, body+logged.String(), secret)
			wantOut(t, logged.String(), f.URL)
		})
	}
}

// A web request is cut at 15 seconds, so Settings must give up on the provider
// well before.
func TestSettingsOpensWhenTheProviderIsSlow(t *testing.T) {
	t.Parallel()
	f := newFakeProvider(t)
	f.fail = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	ts := newBankServer(t, f)
	javi := as(t, ts, javiPassword)

	start := time.Now()
	resp, body := getAs(t, javi, ts, "/settings")
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("GET /settings took %v", took)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /settings: status %d, want 200", resp.StatusCode)
	}
	wantIn(t, body, banksUnavailable)
}

// captureLog collects what the app logs until the test ends. Not for parallel
// tests: the logger is global.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}
