// Package address checks e-mail addresses.
package address

import (
	"net/mail"
	"unicode"
)

// Valid reports whether s is exactly one plain address, such as "ann@example.ch": no display
// name, no list, no comment, no quoted local part. send_to patterns are matched against the
// whole string, so "evil@evil.test,me@example.ch" must not count as an address at example.ch.
func Valid(s string) bool {
	for _, r := range s {
		// net/mail accepts any non-ASCII character. Letters are fine (jörg@bücher.ch); spaces,
		// invisible characters and look-alikes of "," ";" and "@" are not.
		if r > unicode.MaxASCII && !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}
