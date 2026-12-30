package expense

import "time"

// AgeInDays returns how many calendar days ago date was, seen from now.
func AgeInDays(date, now time.Time) int {
	d := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	n := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return int(n.Sub(d).Hours()/24) + 1
}
