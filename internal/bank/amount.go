package bank

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// minorDigits is how many decimals each currency has (ISO 4217), for those that do
// not have two.
var minorDigits = map[string]int{
	"BIF": 0, "CLP": 0, "DJF": 0, "GNF": 0, "ISK": 0, "JPY": 0, "KMF": 0, "KRW": 0, "PYG": 0,
	"RWF": 0, "UGX": 0, "UYI": 0, "VND": 0, "VUV": 0, "XAF": 0, "XOF": 0, "XPF": 0,
	"BHD": 3, "IQD": 3, "JOD": 3, "KWD": 3, "LYD": 3, "OMR": 3, "TND": 3,
}

func digitsOf(currency string) int {
	if digits, ok := minorDigits[currency]; ok {
		return digits
	}
	return 2
}

// errAmount does not quote the amount, as it may be logged.
var errAmount = errors.New("unreadable amount")

// ParseAmount reads a decimal number without a sign, such as "12.30", as minor units of
// currency. It never rounds: an amount that does not fit is an error.
func ParseAmount(text, currency string) (int64, error) {
	digits := digitsOf(currency)
	whole, decimals, _ := strings.Cut(text, ".")
	if extra := len(decimals) - digits; extra > 0 {
		if strings.Trim(decimals[digits:], "0") != "" {
			return 0, errAmount
		}
		decimals = decimals[:digits]
	} else {
		decimals += strings.Repeat("0", -extra)
	}
	// ParseUint takes no sign.
	n, err := strconv.ParseUint(whole+decimals, 10, 63)
	if whole == "" || err != nil {
		return 0, errAmount
	}
	return int64(n), nil
}

// FormatAmount writes an amount that is not negative, in minor units of currency, as the
// decimal number that ParseAmount reads.
func FormatAmount(amount int64, currency string) string {
	digits := digitsOf(currency)
	text := fmt.Sprintf("%0*d", digits+1, amount)
	if digits == 0 {
		return text
	}
	point := len(text) - digits
	return text[:point] + "." + text[point:]
}
