package valuerep_test

import (
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/valuerep"
)

// PS3.5 Table 6.2-1 gives the maximum length of LO, SH, ST, LT and PN in
// characters, and of the others (AE, CS, UI and the rest) in bytes.
// ValidateVRLength counted the bytes of all of them, so a 64-character LO of
// multibyte text was refused as 128 bytes long.
func TestValidateVRLengthCountsCharactersWhereTheStandardDoes(t *testing.T) {
	multibyte := func(n int) string { return strings.Repeat("é", n) } // two bytes each in UTF-8
	cases := []struct {
		name  string
		vr    string
		value any
		ok    bool
	}{
		{"LO of 64 characters", "LO", multibyte(64), true},
		{"LO of 65 characters", "LO", multibyte(65), false},
		{"LO of 64 characters as bytes", "LO", []byte(multibyte(64)), true},
		{"SH of 16 characters", "SH", multibyte(16), true},
		{"SH of 17 characters", "SH", multibyte(17), false},
		{"ST of 1024 characters", "ST", multibyte(1024), true},
		{"ST of 1025 characters", "ST", multibyte(1025), false},
		{"LT of 10240 characters", "LT", multibyte(10240), true},
		{"PN with each group of 64 characters", "PN", multibyte(64) + "=" + multibyte(64) + "=" + multibyte(64), true},
		{"PN with a group of 65 characters", "PN", multibyte(65), false},
		// Bytes, where the standard says bytes.
		{"AE of 16 bytes", "AE", strings.Repeat("A", 16), true},
		{"AE of 17 bytes", "AE", strings.Repeat("A", 17), false},
		{"UI of 64 bytes", "UI", strings.Repeat("1", 64), true},
		{"UI of 65 bytes", "UI", strings.Repeat("1", 65), false},
		{"CS of 17 bytes", "CS", strings.Repeat("A", 17), false},
		// Each value of a multi-valued element has the limit, not the whole.
		{"two LO of 40 characters", "LO", strings.Repeat("a", 40) + `\` + strings.Repeat("b", 40), true},
		{"two CS of 16 bytes", "CS", strings.Repeat("A", 16) + `\` + strings.Repeat("B", 16), true},
		// A backslash is text in an LT, not a delimiter.
		{"LT with a backslash", "LT", strings.Repeat(`a\`, 5000), true},
	}
	for _, c := range cases {
		if ok, msg := valuerep.ValidateVRLength(c.vr, c.value); ok != c.ok {
			t.Errorf("%s: ok = %v (%s), want %v", c.name, ok, msg, c.ok)
		}
	}
}

// PS3.5 Table 6.2-1: a TM is HH[MM[SS[.F]]] with a fraction of one to six
// digits, and a DT adds the date in front and an offset from UTC after.
// ParseTime took a fraction only of exactly six digits after six more.
func TestParseTimeTakesAFractionOfOneToSixDigits(t *testing.T) {
	for _, c := range []struct {
		in   string
		want time.Duration
	}{
		{"10", 10 * time.Hour},
		{"1030", 10*time.Hour + 30*time.Minute},
		{"103045", 10*time.Hour + 30*time.Minute + 45*time.Second},
		{"103045.5", 10*time.Hour + 30*time.Minute + 45*time.Second + 500*time.Millisecond},
		{"103045.12345", 10*time.Hour + 30*time.Minute + 45*time.Second + 123450*time.Microsecond},
		{"103045.123456", 10*time.Hour + 30*time.Minute + 45*time.Second + 123456*time.Microsecond},
		{"103045 ", 10*time.Hour + 30*time.Minute + 45*time.Second},
	} {
		got, err := valuerep.ParseTime(c.in)
		if err != nil {
			t.Errorf("ParseTime(%q): %v", c.in, err)
			continue
		}
		if d := got.Value.Sub(time.Date(got.Value.Year(), got.Value.Month(), got.Value.Day(), 0, 0, 0, 0, time.UTC)); d != c.want {
			t.Errorf("ParseTime(%q) = %v after midnight, want %v", c.in, d, c.want)
		}
	}
	for _, bad := range []string{"", "1", "103", "10304", "103045.", "103045.1234567", "1030.5", "246000", "106000", "103045.x"} {
		if _, err := valuerep.ParseTime(bad); err == nil {
			t.Errorf("ParseTime(%q) was accepted", bad)
		}
	}
}

// The forms of a TM and a DT the validator and the parser must agree on.
func TestTimeAndDateTimeFormsAreValidated(t *testing.T) {
	for _, in := range []string{"10", "1030", "103045", "103045.5", "103045.123456", "235960"} {
		if err := valuerep.ValidateValue("TM", in); err != nil {
			t.Errorf("TM %q: %v", in, err)
		}
	}
	for _, in := range []string{"2020", "202001", "20200102", "2020010203", "202001020304", "20200102030405",
		"20200102030405.5", "20200102030405.123456", "20200102030405+0100", "2020-0500", "20200102030405.5-0130"} {
		if err := valuerep.ValidateValue("DT", in); err != nil {
			t.Errorf("DT %q: %v", in, err)
		}
	}
	for _, in := range []string{"20200102030405.1234567", "2020010", "202013", "20200102240000", "2020.5"} {
		if err := valuerep.ValidateValue("DT", in); err == nil {
			t.Errorf("DT %q was accepted", in)
		}
	}
}

// A US, SS, UL, SL, FL, FD, AT, SV or UV value is a whole number of fixed-size
// values, and an element may hold several (PS3.5 Table 6.2-1, 6.4). A length of
// 4 or 6 for a US is two or three values, and a length of 3 is not a US at all.
func TestBinaryNumericVRLengthIsWholeValues(t *testing.T) {
	for _, c := range []struct {
		vr   string
		size int
	}{{"US", 2}, {"SS", 2}, {"UL", 4}, {"SL", 4}, {"FL", 4}, {"AT", 4}, {"FD", 8}, {"SV", 8}, {"UV", 8}} {
		for n := 0; n <= 3*c.size; n++ {
			want := n%c.size == 0
			if ok, msg := valuerep.ValidateVRLength(c.vr, make([]byte, n)); ok != want {
				t.Errorf("%s of %d bytes: valid %v, want %v (%s)", c.vr, n, ok, want, msg)
			}
		}
	}
	// A VR with no fixed size has no such rule.
	if ok, msg := valuerep.ValidateVRLength("OB", make([]byte, 3)); !ok {
		t.Errorf("OB of 3 bytes: %s", msg)
	}
}

// PS3.5 Table 6.2-1: a DA is a valid date, so month 00 and 13 to 99 and day 00
// are not one, and neither is the 31st of a month with 30 days. The same holds
// for the date part of a DT, and an offset from UTC is -1200 to +1400.
func TestDateAndDateTimeAreValidDates(t *testing.T) {
	for _, in := range []string{"20200101", "20201231", "20200229", "19000101", "20240430"} {
		if err := valuerep.ValidateValue("DA", in); err != nil {
			t.Errorf("DA %q: %v", in, err)
		}
	}
	for _, in := range []string{"20200100", "20200001", "20201301", "20209901", "20200132", "20200230", "20190229", "20240431", "20200431"} {
		if err := valuerep.ValidateValue("DA", in); err == nil {
			t.Errorf("DA %q was accepted", in)
		}
	}
	for _, in := range []string{"202002", "20200229", "20200229120000", "20200101+1400", "20200101-1200", "20200101+1359", "20200101-1159", "20200101120000.5+0000"} {
		if err := valuerep.ValidateValue("DT", in); err != nil {
			t.Errorf("DT %q: %v", in, err)
		}
	}
	for _, in := range []string{"20200100", "202000", "20200230", "20190229120000", "20200431", "20200101+1500", "20200101+0160", "20200101-1300", "20200101+1459", "20200101+1401", "20200101-1259", "20200101-1201"} {
		if err := valuerep.ValidateValue("DT", in); err == nil {
			t.Errorf("DT %q was accepted", in)
		}
	}
}
