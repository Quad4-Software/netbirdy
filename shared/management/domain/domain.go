package domain

import (
	"fmt"
	"strings"

	"golang.org/x/net/idna"
)

// Domain represents a punycode-encoded domain string.
// This should only be converted from a string when the string already is in punycode, otherwise use FromString.
type Domain string

// String converts the Domain to a non-punycode string.
// For an infallible conversion, use SafeString.
func (d Domain) String() (string, error) {
	unicode, err := idna.ToUnicode(string(d))
	if err != nil {
		return "", err
	}
	return unicode, nil
}

// SafeString converts the Domain to a non-punycode string, falling back to the punycode string if conversion fails.
func (d Domain) SafeString() string {
	str, err := d.String()
	if err != nil {
		return string(d)
	}
	return str
}

// PunycodeString returns the punycode representation of the Domain.
// This should only be used if a punycode domain is expected but only a string is supported.
func (d Domain) PunycodeString() string {
	return string(d)
}

// FromString creates a Domain from a string, converting it to punycode.
func FromString(s string) (Domain, error) {
	// Lowercase before conversion, not after: the punycode prefix is case
	// sensitive, so lowercasing the output can manufacture an invalid A-label
	// out of a plain ASCII label ("Xn--abc" would become the broken "xn--abc").
	ascii, err := idna.ToASCII(strings.ToLower(s))
	if err != nil {
		return "", err
	}
	// idna.ToASCII is permissive enough to map degenerate input like "xn--"
	// to the empty string without an error. An empty domain is never a valid
	// parse of a nonempty input.
	if ascii == "" && s != "" {
		return "", fmt.Errorf("%q: empty domain after punycode conversion", s)
	}
	// The lenient profile also passes through ASCII labels that are not valid
	// punycode, so the result can fail ToUnicode and never stringify. Reject
	// input whose parsed form does not round trip.
	unicode, err := idna.ToUnicode(ascii)
	if err != nil {
		return "", fmt.Errorf("%q: %w", s, err)
	}
	if _, err := idna.ToASCII(unicode); err != nil {
		return "", fmt.Errorf("%q: %w", s, err)
	}
	return Domain(ascii), nil
}
