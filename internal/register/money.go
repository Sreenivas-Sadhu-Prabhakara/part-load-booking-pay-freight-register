package register

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Money is held in integer paise and weight in integer grams. Nothing in this
// package ever does arithmetic on a binary float.

var (
	// Indian grouping: 1,000 · 10,000 · 1,00,000 · 12,34,56,789.
	indianGroups = regexp.MustCompile(`^\d{1,2}(,\d{2})*,\d{3}$`)
	// International grouping: 1,000 · 100,000 · 1,000,000.
	intlGroups = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)
	digitsOnly = regexp.MustCompile(`^\d+$`)
)

// parseFixed reads a non-negative decimal typed by a person into an integer
// count of 10^-decimals units. A comma is accepted only as a well-formed
// thousands separator, in Indian or international grouping; anything else —
// a decimal comma, a misplaced group — is refused with what was typed, never
// guessed at. More decimal places than the unit holds are refused rather than
// rounded away.
func parseFixed(raw string, decimals int, what string) (int64, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "₹")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("%s is empty", what)
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("%s %q: type the amount without a sign", what, raw)
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if hasPoint && strings.Contains(frac, ".") {
		return 0, fmt.Errorf("%s %q has more than one decimal point", what, raw)
	}
	if strings.Contains(frac, ",") {
		return 0, fmt.Errorf("%s %q: a comma after the decimal point is not a number", what, raw)
	}
	if strings.Contains(whole, ",") {
		if !indianGroups.MatchString(whole) && !intlGroups.MatchString(whole) {
			return 0, fmt.Errorf("%s %q: a comma can only separate thousands (1,00,000 or 100,000); for a decimal use a point", what, raw)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	if whole == "" {
		whole = "0"
	}
	if !digitsOnly.MatchString(whole) || (hasPoint && frac != "" && !digitsOnly.MatchString(frac)) {
		return 0, fmt.Errorf("%s %q is not a number", what, raw)
	}
	if hasPoint && frac == "" {
		return 0, fmt.Errorf("%s %q ends in a decimal point", what, raw)
	}
	if len(frac) > decimals {
		return 0, fmt.Errorf("%s %q has more than %d decimal places", what, raw, decimals)
	}
	if len(strings.TrimLeft(whole, "0")) > 13 {
		return 0, fmt.Errorf("%s %q is too large for this register", what, raw)
	}
	frac += strings.Repeat("0", decimals-len(frac))
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a number", what, raw)
	}
	return n, nil
}

// ParseRupees reads an amount in rupees ("1,250.50", "₹ 12,000") into paise.
func ParseRupees(raw, what string) (int64, error) { return parseFixed(raw, 2, what) }

// ParseKg reads a weight in kilograms, to the gram, into grams.
func ParseKg(raw, what string) (int64, error) { return parseFixed(raw, 3, what) }

// groupIndian puts Indian thousands separators into a string of digits.
func groupIndian(d string) string {
	if len(d) <= 3 {
		return d
	}
	head, tail := d[:len(d)-3], d[len(d)-3:]
	var parts []string
	for len(head) > 2 {
		parts = append([]string{head[len(head)-2:]}, parts...)
		head = head[:len(head)-2]
	}
	if head != "" {
		parts = append([]string{head}, parts...)
	}
	return strings.Join(parts, ",") + "," + tail
}

// FormatRupees prints paise as "₹1,23,456.50"; a negative amount gets a minus
// in front of the symbol.
func FormatRupees(paise int64) string {
	sign := ""
	if paise < 0 {
		sign, paise = "-", -paise
	}
	return fmt.Sprintf("%s₹%s.%02d", sign, groupIndian(strconv.FormatInt(paise/100, 10)), paise%100)
}

// FormatKg prints grams as kilograms with Indian grouping and only the decimal
// places the weight actually has: 1250500 g is "1,250.5 kg".
func FormatKg(grams int64) string {
	whole := groupIndian(strconv.FormatInt(grams/1000, 10))
	frac := strings.TrimRight(fmt.Sprintf("%03d", grams%1000), "0")
	if frac == "" {
		return whole + " kg"
	}
	return whole + "." + frac + " kg"
}
