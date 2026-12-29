package dialysis

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Every number the user types arrives here as text and is read by this one
// parser, so the interface, an edit form and an import can never disagree on
// what "1,500" means.
//
// A comma is accepted only as a well-formed thousands separator, in Indian
// (1,00,000) or international (100,000) grouping. Anything else — a decimal
// comma ("72,4"), a misplaced group ("1,00,00") — is refused with the text
// that was typed, never silently stripped.
var (
	plainDigits   = regexp.MustCompile(`^\d+$`)
	international = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)
	indian        = regexp.MustCompile(`^\d{1,2}(,\d{2})*,\d{3}$`)
)

// ParseFixed reads a non-negative decimal into an integer count of
// 10^-places units: ParseFixed("72.45", 3) is 72450 (grams from kilograms).
// More decimal places than the unit holds are refused rather than rounded, so a
// typed figure is never quietly changed.
func ParseFixed(raw string, places int) (int64, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "₹")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "Rs."), "Rs")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("nothing was typed")
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%q is negative; only amounts of zero or more are accepted here", raw)
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if hasPoint && strings.Contains(frac, ".") {
		return 0, fmt.Errorf("%q has more than one decimal point", raw)
	}
	if strings.Contains(frac, ",") {
		return 0, fmt.Errorf("%q has a comma after the decimal point", raw)
	}
	if strings.Contains(whole, ",") {
		if !international.MatchString(whole) && !indian.MatchString(whole) {
			return 0, fmt.Errorf("%q is not a number this tool can read: a comma may only separate thousands (1,500 or 1,00,000); use a point for decimals", raw)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	if whole == "" {
		whole = "0"
	}
	if !plainDigits.MatchString(whole) || (hasPoint && frac != "" && !plainDigits.MatchString(frac)) {
		return 0, fmt.Errorf("%q is not a number", raw)
	}
	if len(frac) > places {
		return 0, fmt.Errorf("%q has more than %d decimal places", raw, places)
	}
	frac += strings.Repeat("0", places-len(frac))
	if len(whole) > 15 {
		return 0, fmt.Errorf("%q is too large", raw)
	}
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", raw)
	}
	return n, nil
}

// ParseOptionalFixed is ParseFixed where an empty field means "not recorded"
// (returned as ok=false), which is different from a recorded zero.
func ParseOptionalFixed(raw string, places int) (n int64, ok bool, err error) {
	if strings.TrimSpace(raw) == "" {
		return 0, false, nil
	}
	n, err = ParseFixed(raw, places)
	return n, err == nil, err
}

// FormatFixed writes n units of 10^-places back as text that ParseFixed reads
// back to n — the round trip every pre-filled form depends on.
func FormatFixed(n int64, places int) string {
	if places == 0 {
		return strconv.FormatInt(n, 10)
	}
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	s := strconv.FormatInt(n, 10)
	for len(s) <= places {
		s = "0" + s
	}
	return sign + s[:len(s)-places] + "." + s[len(s)-places:]
}

// Rupees formats paise as "₹1,23,456.78" in Indian grouping for display only.
func Rupees(paise int64) string {
	sign := ""
	if paise < 0 {
		sign, paise = "-", -paise
	}
	whole := strconv.FormatInt(paise/100, 10)
	if len(whole) > 3 {
		head, tail := whole[:len(whole)-3], whole[len(whole)-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		groups = append([]string{head}, groups...)
		whole = strings.Join(groups, ",") + "," + tail
	}
	return fmt.Sprintf("%s₹%s.%02d", sign, whole, paise%100)
}

// Date is a calendar day written YYYY-MM-DD. ISO order sorts as text.
type Date string

// ParseDate checks a typed day.
func ParseDate(raw string) (Date, error) {
	s := strings.TrimSpace(raw)
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return "", fmt.Errorf("%q is not a date written YYYY-MM-DD", raw)
	}
	return Date(t.Format("2006-01-02")), nil
}

// Today is the local calendar day at the moment it is asked, never cached.
func Today() Date { return Date(time.Now().Format("2006-01-02")) }

// Month is the YYYY-MM the day falls in.
func (d Date) Month() string {
	if len(d) < 7 {
		return ""
	}
	return string(d[:7])
}

// Key normalises a name for matching: case, spaces and punctuation removed,
// so "Asha  Rao", "asha rao" and "Asha-Rao" are the same person to the tool.
func Key(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// LookAlike reports names a person could mean as the same one: equal after
// Key, or the same last word with the same first initial ("A. Rao" and
// "Asha Rao").
func LookAlike(a, b string) bool {
	if Key(a) == "" || Key(b) == "" {
		return false
	}
	if Key(a) == Key(b) {
		return true
	}
	wa, wb := words(a), words(b)
	if len(wa) < 2 || len(wb) < 2 {
		return false
	}
	return wa[len(wa)-1] == wb[len(wb)-1] && wa[0][:1] == wb[0][:1]
}

func words(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == '.' || r == ',' || r == '-' }) {
		if k := Key(f); k != "" {
			out = append(out, k)
		}
	}
	return out
}
