package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/emepetres/life-ledger/internal/server"
)

// warningsIn are the banners of a page about banks that need Javi, one by one.
func warningsIn(page string) []string {
	parts := strings.Split(page, `<div class="bank-warning"`)[1:]
	for i, p := range parts {
		parts[i], _, _ = strings.Cut(p, "</div>")
	}
	return parts
}

// wantWarnings checks that the page at path has these banners and no other.
func (b *bankFixture) wantWarnings(t *testing.T, path string, want ...string) {
	t.Helper()
	_, page := getAs(t, b.javi, b.ts, path)
	wantWarningsIn(t, page, want...)
}

func wantWarningsIn(t *testing.T, page string, want ...string) {
	t.Helper()
	got := warningsIn(page)
	if len(got) != len(want) {
		t.Errorf("%d banners, want %d %q; got:\n%q", len(got), len(want), want, got)
		return
	}
	for i := range want {
		wantIn(t, got[i], want[i])
	}
}

func TestABannerWarnsFrom15DaysBeforeABankConnectionEnds(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday) // until 17 January 2027, 09:55
	for _, tc := range []struct {
		when string
		want []string
	}{
		{"2027-01-01T23:59:00Z", nil},
		{"2027-01-02T00:00:00Z", []string{"The connection to Invented Bank ends on 17 Jan 2027."}},
		{"2027-01-16T23:59:00Z", []string{"The connection to Invented Bank ends on 17 Jan 2027."}},
		{"2027-01-17T05:00:00Z", []string{"The connection to Invented Bank ends today, 17 Jan 2027."}},
		{"2027-01-17T12:00:00Z", []string{"The connection to Invented Bank ended on 17 Jan 2027."}},
		{"2027-03-01T12:00:00Z", []string{"The connection to Invented Bank ended on 17 Jan 2027."}},
	} {
		t.Run(tc.when, func(t *testing.T) {
			b.at(t, tc.when)
			// Up to date, so that the end is the only problem. Once ended, it does nothing.
			b.downloads.Start(b.account(t, everyday).ID)
			b.downloads.Wait()
			b.wantWarnings(t, "/", tc.want...)
		})
	}
}

func TestABannerWarnsOfAConnectionThatEndedBeforeItsTime(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	b.f.set(func() { b.f.onPage = refusing("EXPIRED_SESSION", everyday) })
	b.at(t, "2026-07-22T04:00:00Z")
	b.wantDaily(t, everyday)
	b.wantWarnings(t, "/", "The connection to Invented Bank has ended.")
}

func TestABannerWarnsAfterThreeDaysInARowWithoutACorrectDownload(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday, savings) // on 21 July
	b.f.set(func() { b.f.onPage = refusing("ASPSP_TIMEOUT", everyday) })
	for _, when := range []string{"2026-07-22T04:00:00Z", "2026-07-23T04:00:00Z"} {
		b.at(t, when)
		b.wantDaily(t, everyday, savings)
		b.wantWarnings(t, "/")
	}
	// The third day counts once its download was due.
	b.at(t, "2026-07-24T03:59:00Z")
	b.wantWarnings(t, "/")
	b.at(t, "2026-07-24T04:00:00Z")
	b.wantDaily(t, everyday, savings)
	b.wantWarnings(t, "/", "Invented Bank has had no complete download since 21 Jul 2026.")

	b.f.set(func() { b.f.onPage = nil })
	b.at(t, "2026-07-24T06:00:00Z")
	b.wantDaily(t, everyday)
	b.wantWarnings(t, "/")
}

func TestThereIsOneBannerForEachBank(t *testing.T) {
	b := newBankFixture(t)
	b.f.validity = map[string]int64{"Invented Bank": 10 * 24 * 60 * 60}
	b.download(t, everyday, travel)
	wantIn(t, b.connect(t, "Made-up Savings", savings), msgConnected)
	b.downloads.Wait()
	b.wantWarnings(t, "/", "Invented Bank")
	b.at(t, "2026-07-25T10:00:00Z")
	b.wantWarnings(t, "/",
		"The connection to Invented Bank ends on 31 Jul 2026. It has had no complete download since 21 Jul 2026.",
		"Made-up Savings has had no complete download since 21 Jul 2026.")
	b.at(t, "2026-08-25T10:00:00Z")
	b.wantWarnings(t, "/", "The connection to Invented Bank ended on 31 Jul 2026.", "Made-up Savings")
}

func TestTheBannerIsOnEveryPageThatJaviOpensAndNoneOfCarlas(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	b.at(t, "2027-02-01T10:00:00Z")
	id := itoa(seedExpense(t, b.st, 0, "cena", true))
	edit := "/edit/expense/" + id

	for _, path := range []string{"/", "/shared", "/bank", "/settings", "/?page=2", edit, "/payback/" + id} {
		t.Run("GET "+path, func(t *testing.T) { b.wantWarnings(t, path, "Invented Bank") })
	}
	for path, form := range map[string]url.Values{
		"/add":      {"raw": {"no amount"}},
		edit:        {"raw": {"no amount"}},
		"/forgive":  {"amount": {"wrong"}},
		connectPath: {"bank": {"No Such Bank"}, "country": {"ES"}},
		"/settings/bank/accounts/" + itoa(b.account(t, everyday).ID): {"tag": {"two words"}},
	} {
		t.Run("POST "+path, func(t *testing.T) {
			resp, page := do(t, b.javi, http.MethodPost, b.ts, path, form)
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Errorf("status %d, want 422", resp.StatusCode)
			}
			wantWarningsIn(t, page, "Invented Bank")
		})
	}

	carla := as(t, b.ts, carlaPassword)
	for _, path := range []string{"/shared", edit, "/payback/" + id} {
		_, page := getAs(t, carla, b.ts, path)
		wantIn(t, page, `action="/logout"`)
		wantOut(t, page, "bank-warning", "Invented Bank")
	}
	_, page := do(t, carla, http.MethodPost, b.ts, "/add", url.Values{"raw": {"no amount"}})
	wantOut(t, page, "bank-warning", "Invented Bank")
}

func TestThereIsNoBannerWithoutTheProvidersConfiguration(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	b.at(t, "2027-02-01T10:00:00Z")
	ts := newTwoUserServerOver(t, b.st, testToday, server.WithClock(b.clk.now))
	_, page := getAs(t, as(t, ts, javiPassword), ts, "/settings")
	wantIn(t, page, "Invented Bank", "Ended on")
	wantWarningsIn(t, page)
}

func TestTheBannerTakesJaviToRenewItsBank(t *testing.T) {
	b := newBankFixture(t)
	b.f.transactions = map[string][]string{everyday.hash: {payment("r1", "2026-07-20", "1.00", "coffee")}}
	b.download(t, everyday)
	b.at(t, "2027-02-01T10:00:00Z")
	_, page := getAs(t, b.javi, b.ts, "/")
	banners := warningsIn(page)
	if len(banners) != 1 {
		t.Fatalf("%d banners, want 1", len(banners))
	}
	// A plain form that sends what connecting needs.
	wantIn(t, banners[0], `<form method="post" action="`+connectPath+`">`,
		`name="bank" value="Invented Bank"`, `name="country" value="ES"`, `type="submit"`, "Renew")

	// While the missing days come, there is nothing more for Javi to do.
	entered, release := make(chan struct{}), make(chan struct{})
	b.f.set(func() {
		b.f.transactions[everyday.hash] = append(b.f.transactions[everyday.hash], payment("r2", "2027-01-25", "2.00", "rent"))
		b.f.onPage = func(_ http.ResponseWriter, _ *http.Request, _ string, page int) bool {
			if page == 1 {
				entered <- struct{}{}
				<-release
			}
			return false
		}
	})
	after := b.connect(t, "Invented Bank", everyday)
	<-entered
	wantIn(t, after, msgConnected)
	wantWarningsIn(t, after)
	close(release)
	b.downloads.Wait()
	b.wantWarnings(t, "/")
	b.wantReferences(t, everyday, "r1", "r2")
}
