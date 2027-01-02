package download

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/expense"
)

const (
	// dailyHour is when the daily download is due, in madrid.
	dailyHour = 6
	// maxDailyReads is how many reads of an account in a day stop the daily download from
	// trying again: one and two retries. Many banks allow 4 reads a day without Javi
	// present, and a try takes two if the bank refuses the period, so 4 are never passed.
	maxDailyReads = 3
	// retryAfter is how long a daily download that failed waits for the next try.
	retryAfter = 2 * time.Hour
	// checkEvery is how often Run looks for what is due. It looks at the clock instead of
	// waiting for 06:00, so that a clock that changes does no harm.
	checkEvery = time.Minute
)

// madrid is the zone of the schedule, whatever the one of the machine.
var madrid = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		panic(err) // the zones are in the binary
	}
	return loc
}()

// Run does the daily downloads until ctx ends or Stop is called: at 06:00 in Madrid, or
// now if today's was missed.
func (d *Downloader) Run(ctx context.Context) {
	ctx, cancel := d.untilStop(ctx)
	defer cancel()
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		d.RunDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// RunDue does the daily downloads that are due now and returns when they end. Banks go
// at once, so that one does not hold the others, and the accounts of a bank one by one,
// so that an ended Bank connection is not read again. An account that is being
// downloaded already is left alone.
func (d *Downloader) RunDue(ctx context.Context) {
	ctx, cancel := d.untilStop(ctx)
	defer cancel()
	accounts, err := d.store.ListBankAccounts(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("looking for the daily downloads: %v", err)
		}
		return
	}
	ended, err := d.ended(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("looking for the daily downloads: %v", err)
		}
		return
	}
	now := d.now()
	due := map[int64][]int64{} // by Bank connection
	for _, a := range accounts {
		if a.Readable() && !ended[a.ConnectionID] && isDue(a, now) {
			due[a.ConnectionID] = append(due[a.ConnectionID], a.ID)
		}
	}
	var banks sync.WaitGroup
	for _, ids := range due {
		banks.Go(func() {
			for _, id := range ids {
				if d.claim(ctx, id) {
					d.run(ctx, id, true)
				}
			}
		})
	}
	banks.Wait()
}

// claim marks an account as being downloaded, unless it is already or ctx has ended.
func (d *Downloader) claim(ctx context.Context, id int64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.running[id]; ok || ctx.Err() != nil || d.ctx.Err() != nil {
		return false
	}
	d.running[id] = false
	return true
}

// untilStop is ctx, which also ends when Stop is called.
func (d *Downloader) untilStop(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(d.ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

// isDue reports whether an account lacks its daily download at now, and may try it: it is
// past 06:00, and there was no correct download since, or the last one failed, such as
// one after renewing. Before 06:00 nothing is due, as the day before is filled in then.
func isDue(a bank.Account, now time.Time) bool {
	y, m, day := now.In(madrid).Date()
	start := time.Date(y, m, day, dailyHour, 0, 0, 0, madrid)
	switch {
	case now.Before(start):
		return false
	case !a.DownloadedAt.Before(start) && a.DownloadError == "":
		return false
	case readsToday(a, now) >= maxDailyReads:
		return false
	}
	return a.ReadAt.Before(start) || !now.Before(a.ReadAt.Add(retryAfter))
}

// MissedDays is how many days in a row, up to now, have no correct download, if the last
// one was at since. Days are those of Madrid, and today counts from 06:00, when its
// download is due.
func MissedDays(since, now time.Time) int {
	now = now.In(madrid)
	days := int(expense.CalendarDay(now).Sub(expense.CalendarDay(since.In(madrid))).Hours() / 24)
	if now.Hour() < dailyHour {
		days--
	}
	return max(0, days)
}

// readsToday is how many times an account was read on the day of now, in Madrid.
func readsToday(a bank.Account, now time.Time) int {
	y, m, d := now.In(madrid).Date()
	if ry, rm, rd := a.ReadAt.In(madrid).Date(); ry != y || rm != m || rd != d {
		return 0
	}
	return a.Reads
}
