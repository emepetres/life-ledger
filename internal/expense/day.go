package expense

import "time"

// CalendarDay is the app's one notion of "a calendar day": the date t shows on
// its own clock, as UTC midnight — the form the store reads dates back in. The
// result no longer depends on t's zone, so two CalendarDays compare correctly
// (Equal, Before, After) even when "now" is on the Europe/Madrid clock and the
// other date came from the store. Send every date comparison through it.
//
// It keeps the day the user sees: 00:30 on 5 October in Madrid is 5 October,
// although it is still the 4th in UTC.
func CalendarDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
