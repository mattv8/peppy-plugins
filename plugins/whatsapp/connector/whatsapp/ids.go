// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"strings"

	"go.mau.fi/whatsmeow/types"
)

const (
	minPhoneDigits = 7
	maxPhoneDigits = 15
)

// accountIDOf names an account by its non-AD JID, for example "15551234567@s.whatsapp.net".
func accountIDOf(jid types.JID) string {
	return jid.ToNonAD().String()
}

// normalizePhone reduces a typed phone number to the digits whatsmeow expects (E.164 without
// the leading "+"). Spaces, dashes, brackets and dots are dropped; anything else is rejected.
func normalizePhone(raw string) (string, error) {
	var digits strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case strings.ContainsRune("+ -()./", r):
		default:
			return "", ErrBadInput
		}
	}
	if n := digits.Len(); n < minPhoneDigits || n > maxPhoneDigits {
		return "", ErrBadInput
	}
	return digits.String(), nil
}
