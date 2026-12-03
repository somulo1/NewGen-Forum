// Package phone turns what people type into E.164 numbers and says what kind of number each is, so outbound rules can
// allow mobiles and landlines while blocking international or premium destinations by default.
package phone

import (
	"errors"
	"strings"
)

type Kind string

const (
	Mobile        Kind = "mobile"
	Landline      Kind = "landline"
	TollFree      Kind = "tollfree"
	Premium       Kind = "premium"
	International Kind = "international"
	Emergency     Kind = "emergency"
)

type country struct {
	code      string // calling code without +
	trunk     string // national prefix dialled before the number at home
	nsn       []int  // allowed national significant number lengths
	emergency []string
	kinds     []prefixKind // first match wins; anything else with a valid length is a landline
}

type prefixKind struct {
	prefix string
	kind   Kind
}

var countries = map[string]country{
	"KE": {code: "254", trunk: "0", nsn: []int{9}, emergency: []string{"999", "112", "911"},
		kinds: []prefixKind{{"7", Mobile}, {"1", Mobile}, {"800", TollFree}, {"900", Premium}}},
	"UG": {code: "256", trunk: "0", nsn: []int{9}, emergency: []string{"999", "112"},
		kinds: []prefixKind{{"7", Mobile}, {"800", TollFree}, {"900", Premium}}},
	"TZ": {code: "255", trunk: "0", nsn: []int{9}, emergency: []string{"112"},
		kinds: []prefixKind{{"6", Mobile}, {"7", Mobile}, {"800", TollFree}, {"900", Premium}}},
	"RW": {code: "250", trunk: "0", nsn: []int{9}, emergency: []string{"112"}, kinds: []prefixKind{{"7", Mobile}}},
	"NG": {code: "234", trunk: "0", nsn: []int{10}, emergency: []string{"112", "199"},
		kinds: []prefixKind{{"7", Mobile}, {"8", Mobile}, {"9", Mobile}, {"800", TollFree}}},
	"ZA": {code: "27", trunk: "0", nsn: []int{9}, emergency: []string{"10111", "112"},
		kinds: []prefixKind{{"6", Mobile}, {"7", Mobile}, {"8", Mobile}, {"80", TollFree}, {"86", Premium}, {"90", Premium}}},
	"GB": {code: "44", trunk: "0", nsn: []int{10, 9}, emergency: []string{"999", "112"},
		kinds: []prefixKind{{"7", Mobile}, {"800", TollFree}, {"808", TollFree}, {"9", Premium}}},
	"US": {code: "1", trunk: "1", nsn: []int{10}, emergency: []string{"911"},
		kinds: []prefixKind{{"800", TollFree}, {"888", TollFree}, {"877", TollFree}, {"866", TollFree}, {"900", Premium}}},
}

var ErrInvalid = errors.New("phone: not a valid number")

// Supported says whether home is a country this package knows.
func Supported(home string) bool { _, ok := countries[home]; return ok }

// Parse reads a number typed in country home (ISO code). It returns the E.164 form (or the short emergency number as
// dialled) and its kind as seen from home.
func Parse(raw, home string) (string, Kind, error) {
	c, ok := countries[home]
	if !ok {
		return "", "", ErrInvalid
	}
	s := clean(raw)
	if s == "" {
		return "", "", ErrInvalid
	}
	for _, e := range c.emergency {
		if s == e {
			return e, Emergency, nil
		}
	}
	var digits string
	switch {
	case strings.HasPrefix(s, "+"):
		digits = s[1:]
	case strings.HasPrefix(s, "00"):
		digits = s[2:]
	case strings.HasPrefix(s, c.trunk) && c.trunk != "" && validLen(c, len(s)-len(c.trunk)):
		digits = c.code + s[len(c.trunk):]
	case validLen(c, len(s)) && !strings.HasPrefix(s, c.code):
		digits = c.code + s
	case strings.HasPrefix(s, c.code) && validLen(c, len(s)-len(c.code)):
		digits = s
	default:
		return "", "", ErrInvalid
	}
	if len(digits) < 7 || len(digits) > 15 || digits[0] == '0' {
		return "", "", ErrInvalid
	}
	if !strings.HasPrefix(digits, c.code) {
		return "+" + digits, International, nil
	}
	nsn := digits[len(c.code):]
	if !validLen(c, len(nsn)) || nsn[0] == '0' {
		return "", "", ErrInvalid
	}
	return "+" + digits, kindOf(c, nsn), nil
}

func kindOf(c country, nsn string) Kind {
	best, kind := -1, Landline
	for _, k := range c.kinds {
		if strings.HasPrefix(nsn, k.prefix) && len(k.prefix) > best {
			best, kind = len(k.prefix), k.kind
		}
	}
	return kind
}

func validLen(c country, n int) bool {
	for _, l := range c.nsn {
		if l == n {
			return true
		}
	}
	return false
}

// clean drops spaces, dashes, dots and brackets; anything else that is not a digit (or a leading +) makes it invalid.
func clean(raw string) string {
	var b strings.Builder
	for i, r := range strings.TrimSpace(raw) {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' && i == 0:
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '.' || r == '(' || r == ')':
		default:
			return ""
		}
	}
	if b.Len() > 17 {
		return ""
	}
	return b.String()
}
