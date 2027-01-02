package server_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/download"
	"github.com/emepetres/life-ledger/internal/server"
	"github.com/emepetres/life-ledger/internal/store"
)

const (
	testPublicURL = "https://ledger.example"
	callbackPath  = "/settings/bank/callback"
	connectPath   = "/settings/bank/connect"
)

// Made-up Bank accounts. None of their data is real.
var (
	everyday = fakeAccount{hash: "hash-everyday", iban: "ES0000000000000000001234", holder: "Jane Invented Doe", currency: "EUR"}
	savings  = fakeAccount{hash: "hash-savings", iban: "ES0000000000000000005678", holder: "Jane Invented Doe", currency: "EUR"}
	travel   = fakeAccount{hash: "hash-travel", holder: "Jane Invented Doe", currency: "USD"}
)

// bankFixture is the app with the bank features on, two banks to choose from, and
// Javi signed in.
type bankFixture struct {
	ts   *httptest.Server
	st   *store.Store
	f    *fakeProvider
	clk  *editClock
	javi *http.Client
	// downloads is the real downloader: wait for it before looking at what it stored
	// or moving the clock.
	downloads *download.Downloader
}

func newBankFixture(t *testing.T) *bankFixture {
	t.Helper()
	f := newFakeProvider(t)
	f.banks = map[string][]string{"ES": {"Made-up Savings", "Invented Bank"}}
	clk := &editClock{t: testToday.Add(10 * time.Hour)}
	st, err := store.Open(filepath.Join(t.TempDir(), "expenses.db"), store.WithClock(func() time.Time { return clk.now().UTC() }))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	b := &bankFixture{st: st, f: f, clk: clk}
	b.restart(t)
	return b
}

// restart is a new start of the app on the same database, as after a release.
func (b *bankFixture) restart(t *testing.T) {
	t.Helper()
	if b.downloads != nil {
		b.downloads.Stop()
	}
	client := b.f.client(t)
	b.downloads = download.New(b.st, client, b.clk.now)
	t.Cleanup(b.downloads.Stop)
	b.ts = newTwoUserServerOver(t, b.st, testToday, server.WithClock(b.clk.now),
		server.WithBankProvider(client, testPublicURL), server.WithDownloads(b.downloads))
	b.javi = as(t, b.ts, javiPassword)
}

// start chooses bank in Settings and returns the state that the app sent with Javi.
func (b *bankFixture) start(t *testing.T, bank string) string {
	t.Helper()
	resp, body := do(t, b.javi, http.MethodPost, b.ts, connectPath, url.Values{"bank": {bank}, "country": {"ES"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != b.f.URL+"/signin" {
		t.Fatalf("connecting %s: status %d to %q, want 303 to the bank; got:\n%s", bank, resp.StatusCode, resp.Header.Get("Location"), body)
	}
	return b.f.lastAuth(t).State
}

// comeBack opens the return address with query, as Javi's browser does, checks that it goes on
// to an address without the query, and returns the page there.
func (b *bankFixture) comeBack(t *testing.T, query url.Values) string {
	t.Helper()
	resp, _ := getAs(t, b.javi, b.ts, callbackPath+"?"+query.Encode())
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, "/settings") {
		t.Fatalf("coming back: status %d to %q, want 303 to Settings", resp.StatusCode, loc)
	}
	for _, values := range query {
		for _, v := range values {
			if v != "" {
				wantOut(t, loc, url.QueryEscape(v))
			}
		}
	}
	resp, body := getAs(t, b.javi, b.ts, loc)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d, want 200", loc, resp.StatusCode)
	}
	return body
}

// connect goes through the whole flow and returns the page where it ends.
func (b *bankFixture) connect(t *testing.T, bank string, accounts ...fakeAccount) string {
	t.Helper()
	state := b.start(t, bank)
	b.f.allow("code-of-"+state, accounts...)
	return b.comeBack(t, url.Values{"code": {"code-of-" + state}, "state": {state}})
}

// wantNothingStored checks that Settings has no Bank connection or Bank account.
func (b *bankFixture) wantNothingStored(t *testing.T) {
	t.Helper()
	conns, err := b.st.ListBankConnections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := b.st.ListBankAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(conns) != 0 || len(accounts) != 0 {
		t.Errorf("something was stored: %+v, %+v", conns, accounts)
	}
}

const (
	msgConnected  = "The bank is connected"
	msgRefused    = "That sign-in is no longer valid"
	msgCancelled  = "You cancelled at the bank"
	msgBankError  = "The bank reported a problem"
	msgRejected   = "The bank provider didn&#39;t accept the sign-in"
	msgNoAccounts = "control panel"
)

func TestConnectingABankShowsItInSettingsWithItsAccounts(t *testing.T) {
	b := newBankFixture(t)
	page := b.connect(t, "Invented Bank", everyday, travel)
	wantIn(t, page, msgConnected, "Invented Bank ··1234", "Invented Bank (USD, no IBAN)",
		"Connected until 17 Jan 2027", "Renew")
	wantOut(t, page, everyday.iban, everyday.holder, "Not connected")

	// It is there without the message on the next visit.
	_, page = getAs(t, b.javi, b.ts, "/settings")
	wantIn(t, page, "Invented Bank ··1234")
	wantOut(t, page, msgConnected)
}

// The app asks for the longest permission of each bank, which the provider refuses
// if it goes past the limit.
func TestConnectingAsksForTheLongestPermissionOfTheBank(t *testing.T) {
	b := newBankFixture(t)
	const day = 24 * time.Hour
	b.f.validity = map[string]int64{"Made-up Savings": int64(90 * day / time.Second)}
	for name, longest := range map[string]time.Duration{"Made-up Savings": 90 * day, "Invented Bank": 180 * day} {
		b.start(t, name)
		a := b.f.lastAuth(t)
		limit := b.clk.now().Add(longest)
		if a.Access.ValidUntil.After(limit.Add(-time.Minute)) || a.Access.ValidUntil.Before(limit.Add(-time.Hour)) {
			t.Errorf("%s: asked until %v, want just before %v", name, a.Access.ValidUntil, limit)
		}
		if a.ASPSP.Name != name || a.ASPSP.Country != "ES" || a.RedirectURL != testPublicURL+callbackPath {
			t.Errorf("%s: asked for %+v", name, a)
		}
	}
}

func TestAStateThatTheAppDoesNotKnowIsRefused(t *testing.T) {
	t.Run("unknown", func(t *testing.T) {
		b := newBankFixture(t)
		b.start(t, "Invented Bank")
		b.f.allow("a-code", everyday)
		for _, state := range []string{"made-up-state", ""} {
			wantIn(t, b.comeBack(t, url.Values{"code": {"a-code"}, "state": {state}}), msgRefused)
		}
		b.wantNothingStored(t)
	})
	t.Run("too old", func(t *testing.T) {
		b := newBankFixture(t)
		state := b.start(t, "Invented Bank")
		b.f.allow("a-code", everyday)
		b.clk.t = b.clk.t.Add(time.Hour)
		wantIn(t, b.comeBack(t, url.Values{"code": {"a-code"}, "state": {state}}), msgRefused)
		b.wantNothingStored(t)
	})
	t.Run("already used", func(t *testing.T) {
		b := newBankFixture(t)
		state := b.start(t, "Invented Bank")
		wantIn(t, b.comeBack(t, url.Values{"error": {"access_denied"}, "state": {state}}), msgCancelled)
		b.f.allow("a-code", everyday)
		wantIn(t, b.comeBack(t, url.Values{"code": {"a-code"}, "state": {state}}), msgRefused)
		b.wantNothingStored(t)
	})
}

// A return without Javi's session stores nothing, and does not use up his state.
func TestOnlyJavisSessionCanComeBackFromTheBank(t *testing.T) {
	b := newBankFixture(t)
	state := b.start(t, "Invented Bank")
	b.f.allow("a-code", everyday)
	back := callbackPath + "?" + url.Values{"code": {"a-code"}, "state": {state}}.Encode()

	resp, _ := getAs(t, noRedirectClient(), b.ts, back)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("without a session: status %d to %q, want 303 to /login", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := getAs(t, as(t, b.ts, carlaPassword), b.ts, back); resp.StatusCode != http.StatusNotFound {
		t.Errorf("as Carla: status %d, want 404", resp.StatusCode)
	}
	b.wantNothingStored(t)

	wantIn(t, b.comeBack(t, url.Values{"code": {"a-code"}, "state": {state}}), msgConnected)
}

func TestComingBackWithoutConnectingSaysWhyAndStoresNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		query url.Values
		want  string
	}{
		"cancelled":              {url.Values{"error": {"access_denied"}, "error_description": {"Cancelled by user"}}, msgCancelled},
		"error at the bank":      {url.Values{"error": {"server_error"}, "error_description": {"Words of the bank"}}, msgBankError},
		"neither code nor error": {url.Values{}, msgBankError},
		"rejected code":          {url.Values{"code": {"never-given"}}, msgRejected},
		"no account":             {url.Values{"code": {"empty"}}, msgNoAccounts},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBankFixture(t)
			b.f.allow("empty")
			tc.query.Set("state", b.start(t, "Invented Bank"))
			page := b.comeBack(t, tc.query)
			wantIn(t, page, tc.want)
			wantOut(t, page, msgConnected, "Words of the bank", "Connected until")
			b.wantNothingStored(t)
		})
	}
}

// The provider can also say with an error that no account is linked, before the bank
// or after it.
func TestNoLinkedAccountsReportedAsAnError(t *testing.T) {
	noAccounts := func(w http.ResponseWriter, _ *http.Request) {
		fakeError(w, http.StatusForbidden, "NO_ACCOUNTS_ADDED")
	}
	b := newBankFixture(t)
	state := b.start(t, "Invented Bank")
	b.f.fail = func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			b.f.listBanks(w, r)
			return
		}
		noAccounts(w, r)
	}
	wantIn(t, b.comeBack(t, url.Values{"code": {"a-code"}, "state": {state}}), msgNoAccounts)

	resp, page := do(t, b.javi, http.MethodPost, b.ts, connectPath, url.Values{"bank": {"Invented Bank"}, "country": {"ES"}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("connecting: status %d, want 422", resp.StatusCode)
	}
	wantIn(t, page, msgNoAccounts)
}

func TestConnectingSaysWhenItCannotStart(t *testing.T) {
	b := newBankFixture(t)
	connect := func(bank, country, want string) {
		t.Helper()
		resp, page := do(t, b.javi, http.MethodPost, b.ts, connectPath, url.Values{"bank": {bank}, "country": {country}})
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("connecting %q: status %d, want 422", bank, resp.StatusCode)
		}
		wantIn(t, page, want)
	}
	connect("No Such Bank", "ES", "Choose a bank from the list")
	connect("", "", "Choose a bank from the list")
	b.f.fail = func(w http.ResponseWriter, _ *http.Request) {
		fakeError(w, http.StatusInternalServerError, "ASPSP_ERROR")
	}
	connect("Invented Bank", "ES", "The sign-in couldn&#39;t start")
}

// Without the provider, neither end of the flow does anything.
func TestSettingsWithoutTheProviderCannotConnect(t *testing.T) {
	ts, _ := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	resp, page := do(t, javi, http.MethodPost, ts, connectPath, url.Values{"bank": {"Invented Bank"}, "country": {"ES"}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("connecting: status %d, want 422", resp.StatusCode)
	}
	wantIn(t, page, "Connecting banks is off")
	resp, _ = getAs(t, javi, ts, callbackPath+"?code=x&state=y")
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("coming back: status %d, want 303", resp.StatusCode)
	}
}

func TestSeveralBanksAreConnectedEachOnItsOwn(t *testing.T) {
	b := newBankFixture(t)
	// Both sign-ins can be open at once, and end in any order.
	first, second := b.start(t, "Invented Bank"), b.start(t, "Made-up Savings")
	b.f.allow("code-2", savings)
	b.f.allow("code-1", everyday)
	b.comeBack(t, url.Values{"code": {"code-2"}, "state": {second}})
	page := b.comeBack(t, url.Values{"code": {"code-1"}, "state": {first}})
	wantIn(t, page, "Invented Bank ··1234", "Made-up Savings ··5678")
	if n := strings.Count(page, "Connected until"); n != 2 {
		t.Errorf("Settings shows %d connected banks, want 2", n)
	}
}

func TestRenewingGoesOnWithTheSameBankAccounts(t *testing.T) {
	b := newBankFixture(t)
	b.connect(t, "Made-up Savings", travel)
	b.connect(t, "Invented Bank", everyday, savings)
	b.downloads.Wait()

	b.clk.t = b.clk.t.AddDate(0, 0, 200)
	_, page := getAs(t, b.javi, b.ts, "/settings")
	wantIn(t, page, "Ended on 17 Jan 2027")
	wantOut(t, page, "Connected until")

	added := fakeAccount{hash: "hash-new", iban: "ES0000000000000000009999", currency: "EUR"}
	page = b.connect(t, "Invented Bank", everyday, added)
	wantIn(t, page, "Invented Bank ··9999", "Connected until 5 Aug 2027")
	for text, want := range map[string]int{
		"<span>Invented Bank ··1234</span>": 1, "<span>Invented Bank ··5678</span>": 1, "Connected until": 1, "Ended on": 1, "Not connected": 1,
	} {
		if n := strings.Count(page, text); n != want {
			t.Errorf("Settings shows %q %d times, want %d; got:\n%s", text, n, want, page)
		}
	}
	gone := page[strings.Index(page, "Invented Bank ··5678"):]
	wantIn(t, gone[:strings.Index(gone, "</li>")], "Not connected")
}

// What the bank sends is never logged, whatever fails.
func TestTheLogsHoldNoBankData(t *testing.T) {
	const code = "secret-code-123"
	secrets := []string{code, everyday.iban, "Jane", "Invented", "secret"}
	for name, breakIt := range map[string]func(b *bankFixture){
		"all goes well": func(*bankFixture) {},
		"the provider quotes them in an error": func(b *bankFixture) {
			b.f.fail = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"WRONG_AUTHORIZATION_CODE","message":"` + strings.Join(secrets, " ") + `","detail":"` + code + `"}`))
			}
		},
		"the provider quotes them in no known format": func(b *bankFixture) {
			b.f.fail = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(strings.Join(secrets, " ")))
			}
		},
		"the provider hangs up": func(b *bankFixture) {
			b.f.fail = func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
		},
		"the database fails": func(b *bankFixture) { _ = b.st.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			b := newBankFixture(t)
			logged := captureLog(t)
			state := b.start(t, "Invented Bank")
			b.f.allow(code, everyday, travel)
			breakIt(b)
			resp, _ := getAs(t, b.javi, b.ts, callbackPath+"?"+url.Values{"code": {code}, "state": {state}}.Encode())
			if resp.StatusCode != http.StatusSeeOther {
				t.Errorf("coming back: status %d, want 303", resp.StatusCode)
			}
			b.downloads.Wait()
			getAs(t, b.javi, b.ts, "/settings")
			wantOut(t, logged.String(), append(secrets, state)...)
			if name != "all goes well" && logged.Len() == 0 {
				t.Error("the failure left nothing in the log")
			}
		})
	}
	t.Run("the bank sends them in an error", func(t *testing.T) {
		b := newBankFixture(t)
		logged := captureLog(t)
		b.comeBack(t, url.Values{"state": {b.start(t, "Invented Bank")}, "error": {code}, "error_description": {everyday.iban}})
		wantOut(t, logged.String(), secrets...)
	})
}
