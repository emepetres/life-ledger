package server_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
)

// at moves the clock. No download may be running.
func (b *bankFixture) at(t *testing.T, when string) {
	t.Helper()
	at, err := time.Parse(time.RFC3339, when)
	if err != nil {
		t.Fatal(err)
	}
	b.clk.t = at
}

// wantDaily does the downloads that are due and checks which Bank accounts were read.
func (b *bankFixture) wantDaily(t *testing.T, want ...fakeAccount) {
	t.Helper()
	b.f.takeReads()
	b.downloads.RunDue(t.Context())
	var got, hashes []string
	for _, r := range b.f.takeReads() {
		got = append(got, r.hash)
	}
	for _, a := range want {
		hashes = append(hashes, a.hash)
	}
	slices.Sort(got)
	slices.Sort(hashes)
	if !slices.Equal(got, hashes) {
		t.Errorf("at %s the daily download read %q, want %q", b.clk.t.Format(time.RFC3339), got, hashes)
	}
}

// refusing answers every read of the accounts with an error.
func refusing(code string, accounts ...fakeAccount) func(http.ResponseWriter, *http.Request, string, int) bool {
	return func(w http.ResponseWriter, _ *http.Request, hash string, _ int) bool {
		if !slices.ContainsFunc(accounts, func(a fakeAccount) bool { return a.hash == hash }) {
			return false
		}
		fakeError(w, http.StatusBadGateway, code)
		return true
	}
}

func TestTheDailyDownloadIsAtSixInMadridWhateverTheZoneOfTheMachine(t *testing.T) {
	for _, zone := range []string{"UTC", "Europe/Madrid", "America/Los_Angeles", "Asia/Tokyo"} {
		for season, six := range map[string]string{
			"summer": "2026-08-10T04:00:00Z", "winter": "2026-12-10T05:00:00Z",
			// The days when the clocks change.
			"to winter": "2026-10-25T05:00:00Z", "to summer": "2027-03-28T04:00:00Z",
		} {
			t.Run(zone+" "+season, func(t *testing.T) {
				loc, err := time.LoadLocation(zone)
				if err != nil {
					t.Fatal(err)
				}
				b := newBankFixture(t)
				b.f.validity = map[string]int64{"Invented Bank": 2 * 365 * 24 * 60 * 60}
				b.download(t, everyday)
				b.at(t, six)
				due := b.clk.t.In(loc)
				b.clk.t = due.Add(-22 * time.Hour) // the day before, after 06:00
				b.wantDaily(t, everyday)
				b.clk.t = due.Add(-time.Second)
				b.wantDaily(t)
				b.clk.t = due
				b.wantDaily(t, everyday)
				b.clk.t = due.Add(time.Hour)
				b.wantDaily(t)
			})
		}
	}
}

func TestStartingTheAppDownloadsOnlyWhatThatDayLacks(t *testing.T) {
	b := newBankFixture(t)
	// Connected at 12:00 in Madrid: that day has its download.
	b.download(t, everyday)
	b.restart(t)
	b.wantDaily(t)

	// Before 06:00 there is nothing to make up for yet.
	b.at(t, "2026-07-22T03:30:00Z")
	b.restart(t)
	b.wantDaily(t)
	b.at(t, "2026-07-22T15:00:00Z")
	b.restart(t)
	b.wantDaily(t, everyday)
	for range 5 {
		b.restart(t)
		b.wantDaily(t)
	}
}

func TestTheDaysWithoutTheAppAreFilledInWithoutRepeating(t *testing.T) {
	b := newBankFixture(t)
	old := payment("r1", "2026-07-20", "1.00", "coffee")
	b.f.transactions = map[string][]string{everyday.hash: {old}}
	b.download(t, everyday)

	b.at(t, "2026-08-02T09:00:00Z")
	b.f.set(func() {
		b.f.transactions[everyday.hash] = []string{old, payment("late", "2026-07-16", "4.00", "late"),
			payment("r2", "2026-07-25", "2.00", "rent"), payment("r3", "2026-08-01", "3.00", "bread")}
	})
	b.restart(t)
	b.downloads.RunDue(t.Context())
	if reads := b.f.takeReads(); len(reads) != 2 || reads[1] != (fakeRead{everyday.hash, "2026-07-14", "default"}) {
		t.Errorf("asked for %+v, want the second from 14 July", reads)
	}
	b.wantReferences(t, everyday, "late", "r1", "r2", "r3")
	b.wantCovered(t, everyday, "2026-08-02")
	b.at(t, "2026-08-03T04:00:00Z")
	b.wantDaily(t, everyday)
	b.wantReferences(t, everyday, "late", "r1", "r2", "r3")
}

func TestAFailedDailyDownloadIsRetriedTwiceThatDayAlsoAcrossARestart(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday, savings)
	b.f.set(func() { b.f.onPage = refusing("ASPSP_TIMEOUT", everyday) })

	b.at(t, "2026-07-22T04:00:00Z")
	b.wantDaily(t, everyday, savings)
	wantIn(t, b.accountRow(t, everyday), "Download failed", "Last downloaded 21 Jul 2026")
	b.wantDaily(t)
	b.restart(t)
	b.wantDaily(t) // not at once
	b.at(t, "2026-07-22T06:00:00Z")
	b.wantDaily(t, everyday)
	b.restart(t)
	b.wantDaily(t)
	b.at(t, "2026-07-22T08:00:00Z")
	b.wantDaily(t, everyday)
	for _, when := range []string{"2026-07-22T10:00:00Z", "2026-07-22T21:59:00Z", "2026-07-22T22:30:00Z"} {
		b.at(t, when)
		b.restart(t)
		b.wantDaily(t)
	}

	// The next day starts again, and a retry that goes well is the last.
	b.at(t, "2026-07-23T04:00:00Z")
	b.wantDaily(t, everyday, savings)
	b.f.set(func() { b.f.onPage = nil })
	b.at(t, "2026-07-23T06:00:00Z")
	b.wantDaily(t, everyday)
	b.at(t, "2026-07-23T08:00:00Z")
	b.wantDaily(t)
}

// The bank was already read that day, but the download after renewing is the one that can
// fill in a gap.
func TestAFailedDownloadAfterRenewingIsRetriedThatDay(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	b.at(t, "2026-07-22T04:00:00Z")
	b.wantDaily(t, everyday)

	b.at(t, "2026-07-22T07:00:00Z")
	b.f.set(func() { b.f.onPage = refusing("ASPSP_TIMEOUT", everyday) })
	b.download(t, everyday)
	b.f.set(func() { b.f.onPage = nil })
	b.wantDaily(t) // not at once
	b.at(t, "2026-07-22T09:00:00Z")
	b.wantDaily(t, everyday)
	wantOut(t, b.accountRow(t, everyday), "Download failed")
	b.at(t, "2026-07-22T11:00:00Z")
	b.wantDaily(t)
}

// A bank that refuses the period is asked twice each time. Many allow 4 reads a day.
func TestTheDailyDownloadNeverReadsAnAccountMoreThanFourTimes(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	b.f.takeReads()
	b.f.set(func() {
		b.f.onPage = func(w http.ResponseWriter, r *http.Request, _ string, _ int) bool {
			code := "WRONG_TRANSACTIONS_PERIOD"
			if r.URL.Query().Get("strategy") == "longest" {
				code = "ASPSP_TIMEOUT"
			}
			fakeError(w, http.StatusBadGateway, code)
			return true
		}
	})
	b.at(t, "2026-07-22T04:00:00Z")
	for range 15 {
		b.restart(t)
		b.downloads.RunDue(t.Context())
		b.clk.t = b.clk.t.Add(time.Hour)
	}
	if reads := b.f.takeReads(); len(reads) != 4 {
		t.Errorf("the bank was read %d times in a day, want 4: %+v", len(reads), reads)
	}
}

// Restarting in the middle of a download, again and again, counts as trying.
func TestDailyDownloadsCutByRestartsAreCounted(t *testing.T) {
	b := newBankFixture(t)
	b.f.transactions = map[string][]string{everyday.hash: {payment("r1", "2026-07-22", "1.00", "coffee")}}
	b.download(t, everyday)
	b.f.takeReads()
	entered := make(chan struct{})
	b.f.set(func() {
		b.f.onPage = func(_ http.ResponseWriter, r *http.Request, _ string, _ int) bool {
			entered <- struct{}{}
			<-r.Context().Done()
			return true
		}
	})
	b.at(t, "2026-07-22T04:00:00Z")
	for range 3 {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { b.downloads.Run(ctx); close(done) }()
		<-entered
		// The app answers meanwhile.
		if resp, _ := getAs(t, b.javi, b.ts, "/health"); resp.StatusCode != http.StatusOK {
			t.Errorf("GET /health: status %d, want 200", resp.StatusCode)
		}
		wantIn(t, b.accountRow(t, everyday), "Downloading…")
		cancel()
		<-done
		b.clk.t = b.clk.t.Add(2 * time.Hour)
		b.restart(t)
	}
	b.wantDaily(t)
	b.wantReferences(t, everyday, "r1")
	b.wantCovered(t, everyday, "2026-07-21")
}

// Stopping the downloader ends the schedule too.
func TestStoppingEndsTheSchedule(t *testing.T) {
	b := newBankFixture(t)
	done := make(chan struct{})
	go func() { b.downloads.Run(context.Background()); close(done) }()
	b.downloads.Stop()
	<-done
}

func TestABankThatFailsDoesNotStopTheOthers(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	wantIn(t, b.connect(t, "Made-up Savings", savings, travel), msgConnected)
	b.downloads.Wait()
	b.at(t, "2026-07-22T04:00:00Z")

	// The first bank does not answer until the other one has ended.
	release := make(chan struct{})
	b.f.set(func() {
		b.f.onPage = func(w http.ResponseWriter, _ *http.Request, hash string, _ int) bool {
			if hash != everyday.hash {
				return false
			}
			<-release
			fakeError(w, http.StatusBadGateway, "ASPSP_ERROR")
			return true
		}
	})
	done := make(chan struct{})
	go func() { b.downloads.RunDue(t.Context()); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for b.account(t, savings).DownloadedAt.Day() != 22 || b.account(t, travel).DownloadedAt.Day() != 22 {
		if time.Now().After(deadline) {
			t.Fatal("a bank that does not answer stops the others")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	<-done
	wantIn(t, b.accountRow(t, everyday), "Download failed")
}

func TestAnEndedConnectionIsNotReadUntilItIsRenewed(t *testing.T) {
	t.Run("by its date", func(t *testing.T) {
		b := newBankFixture(t)
		b.f.validity = map[string]int64{"Invented Bank": 10 * 24 * 60 * 60}
		b.download(t, everyday)
		b.at(t, "2026-07-31T04:00:00Z")
		b.wantDaily(t, everyday)
		b.at(t, "2026-08-01T04:00:00Z")
		b.wantDaily(t)
		_, page := getAs(t, b.javi, b.ts, "/settings")
		wantIn(t, page, "Ended on 31 Jul 2026")

		b.download(t, everyday)
		b.at(t, "2026-08-02T04:00:00Z")
		b.wantDaily(t, everyday)
	})
	t.Run("because the provider says so", func(t *testing.T) {
		b := newBankFixture(t)
		b.download(t, everyday, savings)
		b.f.set(func() { b.f.onPage = refusing("EXPIRED_SESSION", everyday, savings) })
		b.at(t, "2026-07-22T04:00:00Z")
		// The first account says it for the whole bank.
		b.wantDaily(t, everyday)
		_, page := getAs(t, b.javi, b.ts, "/settings")
		wantIn(t, page, "Ended")
		wantOut(t, page, "Connected until")
		b.f.set(func() { b.f.onPage = nil })
		for _, when := range []string{"2026-07-22T10:00:00Z", "2026-07-23T04:00:00Z"} {
			b.at(t, when)
			b.restart(t)
			b.wantDaily(t)
		}

		b.download(t, everyday, savings)
		b.at(t, "2026-07-24T04:00:00Z")
		b.wantDaily(t, everyday, savings)
	})
}

func TestTheDailyDownloadLeavesAloneAnAccountBeingDownloaded(t *testing.T) {
	b := newBankFixture(t)
	var total atomic.Int32
	entered, release := make(chan struct{}, 10), make(chan struct{})
	b.f.onPage = func(http.ResponseWriter, *http.Request, string, int) bool {
		total.Add(1)
		entered <- struct{}{}
		<-release
		return false
	}
	b.connect(t, "Invented Bank", everyday)
	<-entered
	b.downloads.RunDue(t.Context())
	close(release)
	b.downloads.Wait()
	b.downloads.RunDue(t.Context())
	if total.Load() != 1 {
		t.Errorf("the account was read %d times, want once", total.Load())
	}
}

// Renewing during the daily download reads the account again after, with the new session.
func TestRenewingDuringTheDailyDownloadReadsAgainAfterIt(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	b.at(t, "2026-07-22T04:00:00Z")
	var now, most, total atomic.Int32
	entered, release := make(chan struct{}, 10), make(chan struct{})
	b.f.set(func() {
		b.f.oneSession = true
		b.f.onPage = func(http.ResponseWriter, *http.Request, string, int) bool {
			most.Store(max(most.Load(), now.Add(1)))
			total.Add(1)
			entered <- struct{}{}
			<-release
			now.Add(-1)
			return false
		}
	})
	done := make(chan struct{})
	go func() { b.downloads.RunDue(t.Context()); close(done) }()
	<-entered
	b.connect(t, "Invented Bank", everyday)
	close(release)
	<-done
	if most.Load() != 1 || total.Load() != 2 {
		t.Errorf("%d downloads at once and %d in all, want 1 and 2", most.Load(), total.Load())
	}
	b.wantCovered(t, everyday, "2026-07-22")
}

// What the renewal banners need, by bank.
func TestEachBankKnowsSinceWhenItHasNoCorrectDownload(t *testing.T) {
	b := newBankFixture(t)
	connection := func() bank.Connection {
		t.Helper()
		list, err := b.st.ListBankConnections(t.Context())
		if err != nil || len(list) != 1 {
			t.Fatalf("ListBankConnections = %+v, %v; want one", list, err)
		}
		return list[0]
	}
	want := func(when string) {
		t.Helper()
		if got := connection().NotDownloadedSince.Format(time.RFC3339); got != when {
			t.Errorf("no correct download since %s, want %s", got, when)
		}
	}
	// Since it was connected, if there was none.
	b.f.onPage = refusing("ASPSP_TIMEOUT", everyday)
	b.download(t, everyday, savings)
	want("2026-07-21T10:00:00Z")
	// One account that fails is enough.
	b.at(t, "2026-07-22T04:00:00Z")
	b.wantDaily(t, everyday, savings)
	want("2026-07-21T10:00:00Z")
	b.f.set(func() { b.f.onPage = nil })
	b.at(t, "2026-07-23T04:00:00Z")
	b.wantDaily(t, everyday, savings)
	want("2026-07-23T04:00:00Z")
	// An account that no longer comes does not count.
	b.at(t, "2026-07-24T10:00:00Z")
	b.download(t, savings)
	want("2026-07-24T10:00:00Z")
}

func TestTheDailyDownloadLogsNoBankData(t *testing.T) {
	b := newBankFixture(t)
	b.f.transactions = map[string][]string{everyday.hash: {fullTransaction}}
	b.download(t, everyday)
	secrets := []string{"ref-1", "Jane", "Invented", "Acme", "First line", "0000000000001234", "FI00", "RF00", "9007199254740", "777.77",
		everyday.hash, "uid-", "session-", "code-of-", "key/"}
	logged := captureLog(t)
	b.at(t, "2026-07-22T04:00:00Z")
	b.wantDaily(t, everyday)
	b.f.set(func() {
		b.f.onPage = func(w http.ResponseWriter, _ *http.Request, _ string, _ int) bool {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":"EXPIRED_SESSION","message":%q}`, strings.Join(secrets, " "))
			return true
		}
	})
	b.at(t, "2026-07-23T04:00:00Z")
	b.wantDaily(t, everyday)
	wantIn(t, logged.String(), "0 new", "EXPIRED_SESSION")
	wantOut(t, logged.String(), secrets...)
}
