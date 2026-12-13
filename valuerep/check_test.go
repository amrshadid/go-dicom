package valuerep_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/valuerep"
)

// A multi-valued element holds its values separated by backslashes (PS3.5
// 6.4), and a value field is padded to even length, with a space or, for a
// UI, a NUL (PS3.5 6.2). ValidateRegex matched the whole field against the
// pattern of one value, so Image Type ORIGINAL\PRIMARY, a DS of two numbers
// and every NUL-padded UID read from a file were refused.
func TestValidateRegexTakesEachValueOfAnElement(t *testing.T) {
	for _, c := range []struct {
		vr, value string
		valid     bool
	}{
		{"CS", `ORIGINAL\PRIMARY\AXIAL`, true},
		{"DS", `1.5\-2\3e4 `, true},
		{"IS", `1\2\3`, true},
		{"DA", `20260101\20261231`, true},
		{"UI", "1.2.840.10008.1.2\x00", true},
		{"AS", `030Y`, true},
		{"CS", `ORIGINAL\primary`, false},
		{"DS", `1.5\abc`, false},
		{"DA", `20260101\2026-12-31`, false},
		{"UI", "1.2.3 ", false},
		{"UI", `1.02.3`, false},
	} {
		if ok, msg := valuerep.ValidateRegex(c.vr, c.value); ok != c.valid {
			t.Errorf("ValidateRegex(%s, %q) = %v (%s); want %v", c.vr, c.value, ok, msg, c.valid)
		}
	}
}

// CheckValue reports each way a value read from a file breaks its VR (PS3.5
// Table 6.2-1), and which value of the element it is in.
func TestCheckValueReportsEachViolation(t *testing.T) {
	for _, c := range []struct {
		name  string
		vr    string
		raw   string
		value int    // the value reported, counted from 1; 0 for the element
		want  string // part of the message; "" for no violation
	}{
		{"a valid CS", "CS", `ORIGINAL\PRIMARY`, 0, ""},
		{"lower case CS", "CS", `ORIGINAL\primary`, 2, "format"},
		{"a CS over 16", "CS", strings.Repeat("A", 18), 1, "exceeds"},
		{"a DA with dashes", "DA", "2026-12-06", 1, "format"},
		{"a DA of February 30", "DA", "20260230", 1, "format"},
		{"a TM with colons", "TM", "10:20:30", 1, "format"},
		{"a valid TM padded", "TM", "102030 ", 0, ""},
		{"a UI with a letter", "UI", "1.2.3a\x00", 1, "format"},
		{"a UI padded with a space", "UI", "1.2.3 ", 0, "padded"},
		{"a UI over 64", "UI", "1." + strings.Repeat("2", 64), 1, "exceeds"},
		{"a UI under a root that is not an arc", "UI", "9.8.7.6", 1, "root"},
		{"a UI under a second arc above 39", "UI", "1.40.3", 1, "root"},
		{"a UI under joint-iso-itu-t", "UI", "2.999.1", 0, ""},
		{"a UI under iso arc 9, which does not exist", "UI", "1.9.999.999.99.9.9999.9999.20030818153516", 1, "root"},
		{"a UI under iso arc 22, which does not exist", "UI", "1.22.333.4.555555.6.7777", 1, "root"},
		{"a UI under iso member-body", "UI", "1.2.840.10008.1.2", 0, ""},
		{"a UI under iso identified-organization", "UI", "1.3.6.1.4.1.1", 0, ""},
		{"a UI under iso arc 4, which does not exist", "UI", "1.4.1", 1, "root"},
		{"a UI under itu-t data", "UI", "0.9.2342.19200300", 0, ""},
		{"a UI under itu-t r-recommendation", "UI", "0.5.1", 0, ""},
		{"a UI under itu-t arc 6, which does not exist", "UI", "0.6.1", 1, "root"},
		{"a UI under itu-t arc 10, which does not exist", "UI", "0.10.1", 1, "root"},
		{"an LO over 64", "LO", strings.Repeat("x", 65), 1, "exceeds"},
		{"an LO of 64 two-byte characters", "LO", strings.Repeat("é", 64), 0, ""},
		{"an LO with a line feed", "LO", "a\nb", 1, "control"},
		{"an LT with a line feed", "LT", "a\r\nb", 0, ""},
		{"an LT with a backslash", "LT", `a\b`, 0, ""},
		{"a text padded with NUL", "SH", "ABC\x00", 0, "padded"},
		{"an AS of 30 years", "AS", "030Y", 0, ""},
		{"an AS without a unit", "AS", "030 ", 1, "format"},
		{"an IS too large", "IS", "4294967296", 1, "range"},
		{"a DS of 17 characters", "DS", "1.23456789012345678", 1, "exceeds"},
		{"a PN of six components", "PN", "a^b^c^d^e^f", 1, "components"},
		{"a PN of four groups", "PN", "a=b=c=d", 1, "groups"},
		{"a PN of three groups", "PN", "Yamada^Tarou=山田^太郎=やまだ^たろう", 0, ""},
		{"an AE with a backslash value", "AE", `STORE\SCP`, 0, ""},
		{"an AE with a control", "AE", "STORE\x01", 1, "control"},
		{"a US of three bytes", "US", "\x01\x00\x02", 0, "multiple"},
		{"an OW of three bytes", "OW", "\x01\x00\x02", 0, "multiple"},
		{"an FD of eight bytes", "FD", "\x00\x00\x00\x00\x00\x00\xf0\x3f", 0, ""},
		{"an empty value", "DA", "", 0, ""},
		{"an empty value among others", "DS", `1\\3`, 0, ""},
	} {
		got := valuerep.CheckValue(c.vr, []byte(c.raw))
		if c.want == "" {
			if len(got) != 0 {
				t.Errorf("%s: %v; want no violation", c.name, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Value != c.value || !strings.Contains(got[0].Message, c.want) {
			t.Errorf("%s: %v; want one violation of value %d saying %q", c.name, got, c.value, c.want)
		}
	}
}
