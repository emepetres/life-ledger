package server

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/emepetres/life-ledger/internal/store"
)

// pageDays is the length of a page of the list: a window of calendar days
// counted back from today, so page 1 covers today to 59 days ago.
const pageDays = 60

// listFragment names the list section, where the paging links land: on mobile
// the balance and the entry form sit above it.
const listFragment = "#list"

// pagerView is the navigation below the list. Newer and Older are empty when
// they would lead nowhere; Range is empty when the whole tab fits on page 1,
// which hides the navigation altogether.
type pagerView struct {
	Range string
	Newer string
	Older string
}

// requestedPage reads ?page=, taking anything but a positive number as page 1. A
// number too big for an int is still one past the end.
func requestedPage(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 1
	}
	return max(n, 1) // Atoi clamps an out-of-range number to the nearest int
}

// calendarDay is t's calendar day at midnight UTC, so days subtract exactly.
func calendarDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// pageOf is the page holding a record dated date, as of now. The future belongs
// to page 1. It counts in seconds because a time.Duration tops out at 292 years.
func pageOf(date, now time.Time) int {
	const day = 24 * 60 * 60
	ago := (calendarDay(now).Unix() - calendarDay(date).Unix()) / day
	return int(max(ago, 0)/pageDays) + 1
}

// pageDates is the first and last day of a page, as of now.
func pageDates(page int, now time.Time) (from, to time.Time) {
	to = calendarDay(now).AddDate(0, 0, -(page-1)*pageDays)
	return to.AddDate(0, 0, -(pageDays - 1)), to
}

// pageWindow is what a page of a tab lists. Page 1 has no upper bound, so records
// dated in the future stay at its top.
func pageWindow(shared bool, page int, now time.Time) store.Window {
	from, to := pageDates(page, now)
	if page == 1 {
		to = time.Time{}
	}
	return store.Window{Shared: shared, From: from, To: to}
}

// pagePath is the URL of a page of the tab at path; page 1 has no parameter.
func pagePath(path string, page int) string {
	if page <= 1 {
		return path
	}
	return path + "?page=" + strconv.Itoa(page)
}

// lastPage is the last page of a tab that has records, and whether the tab has
// any at all.
func (s *Server) lastPage(ctx context.Context, shared bool, now time.Time) (page int, hasRecords bool, err error) {
	oldest, hasRecords, err := s.store.OldestDate(ctx, shared)
	if err != nil || !hasRecords {
		return 1, false, err
	}
	return pageOf(oldest, now), true, nil
}

// pathAfterDelete is where deleting a record dated date leaves the user: the page
// it was on, or the last one with records if that no longer exists. The record is
// already gone, so a failure here only costs the clamping, which the page itself
// does again.
func (s *Server) pathAfterDelete(ctx context.Context, shared bool, date time.Time) string {
	now := s.now()
	page := pageOf(date, now)
	last, _, err := s.lastPage(ctx, shared, now)
	if err != nil {
		log.Printf("finding the last page: %v", err)
		last = math.MaxInt
	}
	return pagePath(pathOfTab(shared), min(page, last))
}

// buildPager is the navigation of a page of the tab at path, out of last pages.
func buildPager(path string, page, last int, now time.Time) pagerView {
	if last <= 1 {
		return pagerView{}
	}
	v := pagerView{Range: rangeLabel(pageDates(page, now))}
	if page > 1 {
		v.Newer = pagePath(path, page-1) + listFragment
	}
	if page < last {
		v.Older = pagePath(path, page+1) + listFragment
	}
	return v
}

// rangeLabel words a page's days, "3 Sep – 1 Nov 2026", naming the first year
// only when it differs.
func rangeLabel(from, to time.Time) string {
	const day, dayYear = "2 Jan", "2 Jan 2006"
	first := day
	if from.Year() != to.Year() {
		first = dayYear
	}
	return from.Format(first) + " – " + to.Format(dayYear)
}
