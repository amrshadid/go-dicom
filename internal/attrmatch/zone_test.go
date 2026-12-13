package attrmatch

import "testing"

func TestParseOffset(t *testing.T) {
	for in, want := range map[string]int{"+0000": 0, "-0300": -180, "+0530": 330, "+1400": 840, "-1200": -720, "+0100 ": 60} {
		if got, ok := ParseOffset(in); !ok || got != want {
			t.Errorf("ParseOffset(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "0000", "+000", "+00000", "+0060", "+1401", "-1201", "+1a00", "UTC"} {
		if _, ok := ParseOffset(in); ok {
			t.Errorf("ParseOffset(%q) accepted it", in)
		}
	}
}

func TestShiftNormalized(t *testing.T) {
	for _, c := range []struct {
		in      string
		minutes int
		want    string
	}{
		{"19980128073000000000", 180, "19980128103000000000"},
		{"20060707230000000000", 120, "20060708010000000000"},     // over midnight
		{"20060301003000123456", -60, "20060228233000123456"},     // back into February
		{"20060231235960999999", 0, "20060231235960999999"},       // no shift: as it was
		{"20060231235960999999", 60, "20060301005959999999"},      // Feb 31 23:59:60 is Feb 28 23:59:59
		{"99991231235959999999", 600, "99991231235959999999"},     // held at the end
		{"00000101000000000000", -600, "00000101000000000000"},    // and at the start
		{"20240229120000000000", 24 * 60, "20240301120000000000"}, // leap year
	} {
		if got, ok := ShiftNormalized(c.in, c.minutes); !ok || got != c.want {
			t.Errorf("ShiftNormalized(%s, %d) = %s, %v; want %s", c.in, c.minutes, got, ok, c.want)
		}
	}
	for _, in := range []string{"", "2006", "2006013100000000000x", "20061301000000000000", "20060100000000000000"} {
		if _, ok := ShiftNormalized(in, 60); ok {
			t.Errorf("ShiftNormalized(%q) accepted it", in)
		}
	}
}

func TestSplitDTOffset(t *testing.T) {
	if base, m, ok := SplitDTOffset("19980128073000-0300"); !ok || base != "19980128073000" || m != -180 {
		t.Errorf("got %q %d %v", base, m, ok)
	}
	if base, _, ok := SplitDTOffset("19980128073000"); ok || base != "19980128073000" {
		t.Errorf("a DT without an offset gave %q %v", base, ok)
	}
}
