// Package download brings the Bank transactions of Javi's Bank accounts from the
// provider into the store, in the background (ADR-0017).
package download

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/enablebanking"
	"github.com/emepetres/life-ledger/internal/expense"
	"github.com/emepetres/life-ledger/internal/store"
)

// historyStart is the first day that is kept.
var historyStart = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

const (
	// overlapDays are read again before the covered day, as banks add movements late.
	overlapDays = 7
	// accountTimeout bounds one download, with all its pages.
	accountTimeout = 10 * time.Minute
)

// Provider is what the downloader needs from the provider. Its errors must be safe to
// log.
type Provider interface {
	Transactions(ctx context.Context, uid string, from time.Time, strategy enablebanking.Strategy) (list []bank.Transaction, undated int, err error)
}

// Store is where the downloads are kept.
type Store interface {
	ListBankAccounts(ctx context.Context) ([]bank.Account, error)
	StartBankDownload(ctx context.Context, accountID int64) error
	SaveBankDownload(ctx context.Context, d store.BankDownload) (added, doubtful int, err error)
	FailBankDownload(ctx context.Context, accountID int64, code string) error
	EndBankConnection(ctx context.Context, accountUID, code string) error
}

// Downloader downloads Bank accounts in the background, each on its own and never the
// same one twice at once. Call Stop before closing the store.
type Downloader struct {
	store    Store
	provider Provider
	now      func() time.Time
	// ctx ends when Stop is called.
	ctx    context.Context
	cancel context.CancelFunc

	mu sync.Mutex
	// idle is signalled when a download ends.
	idle *sync.Cond
	// running has the accounts being downloaded, and whether to do it again at the end.
	running map[int64]bool
}

// New builds a Downloader. now gives the time in the zone whose days count.
func New(st Store, p Provider, now func() time.Time) *Downloader {
	d := &Downloader{store: st, provider: p, now: now, running: map[int64]bool{}}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	d.idle = sync.NewCond(&d.mu)
	return d
}

// Start begins to download Bank accounts and returns at once. One that is being
// downloaded already is downloaded again after that, as its connection may have just
// been renewed. After Stop it does nothing.
func (d *Downloader) Start(accountIDs ...int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx.Err() != nil {
		return
	}
	for _, id := range accountIDs {
		if _, ok := d.running[id]; ok {
			d.running[id] = true
			continue
		}
		d.running[id] = false
		go d.run(id)
	}
}

// Running has the Bank accounts that are being downloaded.
func (d *Downloader) Running() map[int64]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := map[int64]bool{}
	for id := range d.running {
		ids[id] = true
	}
	return ids
}

// Wait returns when no download is running.
func (d *Downloader) Wait() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for len(d.running) > 0 {
		d.idle.Wait()
	}
}

// Stop cuts the downloads that are running, which store nothing, and waits for them to
// end.
func (d *Downloader) Stop() {
	// With the lock, so that no Start is halfway.
	d.mu.Lock()
	d.cancel()
	d.mu.Unlock()
	d.Wait()
}

// run downloads an account, as many times as it was asked for meanwhile.
func (d *Downloader) run(id int64) {
	for {
		d.download(id)
		d.mu.Lock()
		if !d.running[id] || d.ctx.Err() != nil {
			delete(d.running, id)
			d.idle.Broadcast()
			d.mu.Unlock()
			return
		}
		d.running[id] = false
		d.mu.Unlock()
	}
}

// download downloads an account once, and notes and logs how it went. The log names the
// account by its id in the store, and holds nothing of what the bank gives.
func (d *Downloader) download(id int64) {
	ctx, cancel := context.WithTimeout(d.ctx, accountTimeout)
	defer cancel()
	account, err := d.account(ctx, id)
	if err == nil {
		if err = d.store.StartBankDownload(ctx, id); err == nil {
			err = d.fetch(ctx, account)
		}
	}
	if err == nil {
		return
	}
	if d.ctx.Err() != nil {
		// It stays noted as interrupted.
		log.Printf("the download of Bank account %d was cut: the app is stopping", id)
		return
	}
	log.Printf("the download of Bank account %d failed: %v", id, err)

	code := bank.DownloadFailed
	var pe *enablebanking.Error
	if errors.As(err, &pe) && pe.Code != "" {
		code = pe.Code
	}
	// ctx may have run out.
	if err := d.store.FailBankDownload(d.ctx, id, code); err != nil {
		log.Printf("Bank account %d: %v", id, err)
	}
	if pe != nil && pe.SessionEnded() {
		if err := d.store.EndBankConnection(d.ctx, account.UID, code); err != nil {
			log.Printf("Bank account %d: %v", id, err)
		}
	}
}

func (d *Downloader) account(ctx context.Context, id int64) (bank.Account, error) {
	accounts, err := d.store.ListBankAccounts(ctx)
	if err != nil {
		return bank.Account{}, err
	}
	for _, a := range accounts {
		if a.ID == id {
			if !a.Readable() {
				return a, errors.New("it is not connected, or the bank does not let it be read")
			}
			return a, nil
		}
	}
	return bank.Account{}, errors.New("there is no such account")
}

// fetch reads what an account lacks and stores it.
func (d *Downloader) fetch(ctx context.Context, a bank.Account) error {
	now := d.now()
	from := historyStart
	if day := a.CoveredUntil.AddDate(0, 0, -overlapDays); day.After(from) {
		from = day
	}

	complete := true
	list, undated, err := d.provider.Transactions(ctx, a.UID, from, enablebanking.Exact)
	if refusesPeriod(err, a) {
		complete = false
		list, undated, err = d.provider.Transactions(ctx, a.UID, from, enablebanking.Longest)
	}
	if err != nil {
		return err
	}

	// What is before the covered day is stored already, or is before the history.
	lastKnown := historyStart
	if a.CoveredUntil.After(lastKnown) {
		lastKnown = a.CoveredUntil
	}
	var kept []bank.Transaction
	for _, t := range list {
		if t.BookingDate.Before(historyStart) {
			continue
		}
		kept = append(kept, t)
		// The bank gives fewer days than asked for, but they reach the known ones.
		if !t.BookingDate.After(lastKnown) {
			complete = true
		}
	}

	save := store.BankDownload{AccountID: a.ID, At: now, Transactions: kept}
	if complete {
		save.CoveredUntil = expense.CalendarDay(now)
	}
	added, doubtful, err := d.store.SaveBankDownload(ctx, save)
	if err != nil {
		return err
	}

	summary := fmt.Sprintf("downloaded Bank account %d: %d new Bank transactions", a.ID, added)
	if !complete {
		summary += "; the bank does not give the oldest days that are missing"
	}
	if doubtful > 0 {
		summary += fmt.Sprintf("; %d kept in doubt, as their reference was stored already", doubtful)
	}
	if undated > 0 {
		summary += fmt.Sprintf("; %d left out, as they have no booking date", undated)
	}
	log.Print(summary)
	return nil
}

// refusesPeriod reports whether err may mean that the bank does not give days as old as
// the ones asked for. The provider has a code for it, but an account opened after
// historyStart may get a general one, so the first download takes those too.
func refusesPeriod(err error, a bank.Account) bool {
	var pe *enablebanking.Error
	if !errors.As(err, &pe) {
		return false
	}
	switch pe.Code {
	case enablebanking.CodeWrongPeriod:
		return true
	case enablebanking.CodeBankError, enablebanking.CodeWrongParameters:
		return a.CoveredUntil.IsZero()
	}
	return false
}
