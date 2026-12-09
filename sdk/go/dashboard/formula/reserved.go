// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"slices"
	"strings"
)

// IsReservedName reports whether name is reserved for a future formula
// function or keyword and so may not be used as a query or formula name.
// Reservation is case-insensitive: the grammar is case-sensitive today, but
// reserving only the exact spelling would leave a board that declares "Min"
// broken the day min() is added.
func IsReservedName(name string) bool {
	_, reserved := reservedNames[strings.ToLower(name)]
	return reserved
}

// ReservedNames returns the reserved names in sorted order, for diagnostics
// that list them.
func ReservedNames() []string {
	names := make([]string, 0, len(reservedNames))
	for name := range reservedNames {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// reservedNames holds the identifiers the grammar may claim later. The grammar
// already refuses call syntax, which reserves the shape of a function call but
// not the names themselves; without this a board could declare a query called
// "rate" today and stop parsing the day rate() exists.
var reservedNames = map[string]struct{}{
	"abs":        {},
	"and":        {},
	"avg":        {},
	"ceil":       {},
	"clamp":      {},
	"coalesce":   {},
	"count":      {},
	"delta":      {},
	"deriv":      {},
	"exp":        {},
	"false":      {},
	"floor":      {},
	"if":         {},
	"increase":   {},
	"irate":      {},
	"last":       {},
	"ln":         {},
	"log":        {},
	"log10":      {},
	"log2":       {},
	"max":        {},
	"min":        {},
	"not":        {},
	"null":       {},
	"offset":     {},
	"or":         {},
	"pow":        {},
	"quantile":   {},
	"rate":       {},
	"round":      {},
	"sqrt":       {},
	"sum":        {},
	"time_shift": {},
	"true":       {},
}
