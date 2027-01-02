package bank

import "time"

// sameReference is what two Bank transactions share when one repeats the other and
// the bank kept its reference.
type sameReference struct {
	reference string
	dayAndAmount
}

// sameText is what they share when the bank did not keep it.
type sameText struct {
	text string
	dayAndAmount
}

// dayAndAmount is what every repeat of a Bank transaction shares.
type dayAndAmount struct {
	date      time.Time
	amount    int64
	currency  string
	direction Direction
}

func (t Transaction) dayAndAmount() dayAndAmount {
	return dayAndAmount{t.BookingDate.UTC(), t.Amount, t.Currency, t.Direction}
}

// NewTransactions returns the downloaded Bank transactions of one Bank account that are
// not among its stored ones (ADR-0017), in the same order. They are matched by
// reference, date, amount and direction, and then the rest by date, amount, direction
// and text. Each stored one matches only one downloaded, so two identical payments both
// stay. Stored ones of other days do no harm.
//
// doubtful counts the new ones whose reference was already taken: they may be a
// correction or another Bank transaction, so they are kept.
func NewTransactions(downloaded, stored []Transaction) (fresh []Transaction, doubtful int) {
	// The stored ones still to match, as indexes.
	byReference := map[sameReference][]int{}
	byText := map[sameText][]int{}
	references := map[string]bool{}
	for i, t := range stored {
		if t.Reference != "" {
			k := sameReference{t.Reference, t.dayAndAmount()}
			byReference[k] = append(byReference[k], i)
			references[t.Reference] = true
		}
		k := sameText{t.Text, t.dayAndAmount()}
		byText[k] = append(byText[k], i)
	}

	matched := make([]bool, len(stored))
	// take matches one of candidates, if any is left.
	take := func(candidates []int) bool {
		for _, i := range candidates {
			if !matched[i] {
				matched[i] = true
				return true
			}
		}
		return false
	}

	// Every match by reference goes first, so that none by text takes its place.
	repeated := make([]bool, len(downloaded))
	for i, t := range downloaded {
		repeated[i] = t.Reference != "" && take(byReference[sameReference{t.Reference, t.dayAndAmount()}])
	}
	for i, t := range downloaded {
		if repeated[i] || take(byText[sameText{t.Text, t.dayAndAmount()}]) {
			continue
		}
		if t.Reference != "" {
			if references[t.Reference] {
				doubtful++
			}
			references[t.Reference] = true
		}
		fresh = append(fresh, t)
	}
	return fresh, doubtful
}
