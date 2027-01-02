package server

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/enablebanking"
	"github.com/emepetres/life-ledger/internal/expense"
)

// Downloads is what the server needs to download Bank accounts in the background.
type Downloads interface {
	// Start returns at once. An account that is being downloaded is done again after.
	Start(accountIDs ...int64)
	// Running has the accounts that are being downloaded.
	Running() map[int64]bool
}

// WithDownloads downloads the history of a bank as soon as it is connected or renewed.
// It goes with WithBankProvider.
func WithDownloads(d Downloads) Option {
	return func(s *Server) { s.downloads = d }
}

// downloadAfterSignIn starts to download the Bank accounts of a session that was just
// stored: often the whole history is only open for about an hour.
func (s *Server) downloadAfterSignIn(ctx context.Context, session enablebanking.Session) {
	if s.downloads == nil {
		return
	}
	accounts, err := s.store.ListBankAccounts(ctx)
	if err != nil {
		log.Printf("starting the downloads of a bank: %v", err)
		return
	}
	came := map[string]bool{}
	for _, a := range session.Accounts {
		came[a.IdentificationHash] = true
	}
	for _, a := range accounts {
		if came[a.IdentificationHash] && a.Readable() {
			s.downloads.Start(a.ID)
		}
	}
}

// accountView is a Bank account in Settings, with how its download goes.
type accountView struct {
	ID        int64
	Label     string
	Connected bool
	// Name and Tag fill the form that gives them, the tag with its '@'. NameError is why
	// they were not saved, or "".
	Name, Tag, NameError string
	// Running and Failed are how the last download goes or ended. If neither, it ended
	// well, or there was none.
	Running, Failed bool
	// Unreadable is an account whose Bank transactions the bank does not give.
	Unreadable bool
	// DownloadedAt is when it was last downloaded correctly, or "".
	DownloadedAt string
	// Gap is whether days are missing that only renewing can bring.
	Gap bool
	// CanRetry offers to try the first download again. The next ones have their own
	// schedule.
	CanRetry bool
}

// running has the Bank accounts that are being downloaded.
func (s *Server) running() map[int64]bool {
	if s.downloads == nil {
		return nil
	}
	return s.downloads.Running()
}

// downloadedAt says when a was last downloaded correctly, in the time zone of now, or "".
func downloadedAt(a bank.Account, now time.Time) string {
	if a.DownloadedAt.IsZero() {
		return ""
	}
	return a.DownloadedAt.In(now.Location()).Format("2 Jan 2006, 15:04")
}

func (s *Server) accountView(a bank.Account, running, ended bool, now time.Time) accountView {
	v := accountView{ID: a.ID, Label: a.Label(), Connected: a.Connected, Unreadable: a.Connected && a.UID == ""}
	v.Name = a.Name
	if a.Tag != "" {
		v.Tag = "@" + a.Tag
	}
	v.Running = running
	v.Failed = !running && a.DownloadError != ""
	v.DownloadedAt = downloadedAt(a, now)
	if !a.DownloadedAt.IsZero() {
		v.Gap = a.CoveredUntil.Before(expense.CalendarDay(a.DownloadedAt.In(now.Location())))
	}
	v.CanRetry = s.downloads != nil && !running && !ended && a.Readable() && a.DownloadedAt.IsZero()
	return v
}

// handleRetryDownload starts again the first download of a Bank account, if it did not
// end well, and goes back to Settings. If there is nothing to retry, such as when the
// button was pressed twice, it only goes back.
func (s *Server) handleRetryDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	connections, err := s.connectionViews(r.Context())
	if err != nil {
		log.Printf("retrying a download: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	for _, c := range connections {
		for _, a := range c.Accounts {
			if a.ID != id {
				continue
			}
			if a.CanRetry {
				s.downloads.Start(id)
			}
			http.Redirect(w, r, settingsPath, http.StatusSeeOther)
			return
		}
	}
	http.NotFound(w, r)
}
