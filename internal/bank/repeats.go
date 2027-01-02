package bank

import "time"

// sameReference is what two Bank transactions share when one repeats the other and
// the bank kept its reference.
type sameReference struct {
	reference string
	movement
}

// sameText is what they share when the bank did not keep it.
type sameText struct {
	text string
	movement
}

type movement struct {
	date      time.Time
	amount    int64
	currency  string
	direction Direction
}

func (t Transaction) movement() movement {
	return movement{t.BookingDate.UTC(), t.Amount, t.Currency, t.Direction}
}

// NewTransactions returns the downloaded Bank transactions of one Bank account that are
// not among its stored ones (ADR-0017), in the same order. They are matched by
// reference, date, amount and direction, and then the rest by date, amount, direction
// and text. Each stored one matches only one downloaded, so two identical payments both
// stay. Stored ones of other days do no harm.
//
// doubtful counts the new ones whose reference was already taken: they may be a
// correction or another movement, so they are kept.
func NewTransactions(downloaded, stored []Transaction) (fresh []Transaction, doubtful int) {
	// The stored ones still to match, as indexes.
	byReference := map[sameReference][]int{}
	byText := map[sameText][]int{}
	references := map[string]bool{}
	for i, t := range stored {
		if t.Reference != "" {
			k := sameReference{t.Reference, t.movement()}
			byReference[k] = append(byReference[k], i)
			references[t.Reference] = true
		}
		k := sameText{t.Text, t.movement()}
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
		repeated[i] = t.Reference != "" && take(byReference[sameReference{t.Reference, t.movement()}])
	}
	for i, t := range downloaded {
		if repeated[i] || take(byText[sameText{t.Text, t.movement()}]) {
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
