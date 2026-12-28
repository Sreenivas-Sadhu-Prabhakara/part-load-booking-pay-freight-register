package register

import (
	"strings"
	"testing"
)

// Misleading case 4: a typed number is read as something else (trap 25).
func TestParseRupeesAcceptsOnlyWellFormedGrouping(t *testing.T) {
	good := map[string]int64{
		"1250":         125000,
		"1250.5":       125050,
		"1,250.50":     125050,
		"10,000":       1000000,
		"1,00,000":     10000000,
		"100,000":      10000000,
		"12,34,56,789": 123456789 * 100,
		"1,234,567.89": 123456789,
		" ₹ 2,500 ":    250000,
		"0.05":         5,
		".5":           50,
	}
	for in, want := range good {
		got, err := ParseRupees(in, "freight")
		if err != nil || got != want {
			t.Errorf("%q: got %d, %v; want %d", in, got, err, want)
		}
	}
	bad := map[string]string{
		"1,5":            "a comma can only separate thousands",
		"1,00,00":        "a comma can only separate thousands",
		"80,50":          "a comma can only separate thousands",
		"10,00":          "a comma can only separate thousands",
		"1,0000":         "a comma can only separate thousands",
		"1250.505":       "more than 2 decimal places",
		"12.5,0":         "after the decimal point",
		"-100":           "without a sign",
		"":               "empty",
		"12a":            "not a number",
		"1.2.3":          "more than one decimal point",
		"5.":             "ends in a decimal point",
		"99999999999999": "too large",
	}
	for in, want := range bad {
		_, err := ParseRupees(in, "freight")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v; want an error saying %q", in, err, want)
		}
	}
}

func TestParseKgIsExactToTheGram(t *testing.T) {
	for in, want := range map[string]int64{"0.001": 1, "1,250.5": 1250500, "12": 12000} {
		if got, err := ParseKg(in, "weight"); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	if _, err := ParseKg("1.0005", "weight"); err == nil {
		t.Error("a weight finer than a gram was rounded instead of refused")
	}
}

func TestFormatting(t *testing.T) {
	cases := map[int64]string{0: "₹0.00", 5: "₹0.05", 125050: "₹1,250.50", 10000000: "₹1,00,000.00", 12345678901: "₹12,34,56,789.01", -10000: "-₹100.00"}
	for in, want := range cases {
		if got := FormatRupees(in); got != want {
			t.Errorf("%d: %s want %s", in, got, want)
		}
	}
	for in, want := range map[int64]string{1250500: "1,250.5 kg", 1000: "1 kg", 1: "0.001 kg", 123456789: "1,23,456.789 kg"} {
		if got := FormatKg(in); got != want {
			t.Errorf("%d: %s want %s", in, got, want)
		}
	}
}
