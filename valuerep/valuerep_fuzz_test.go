package valuerep_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/valuerep"
)

// FuzzParseValues fuzzes the value parsers (PS3.5 6.2) on text from a file or a
// query: DA, TM, DS, IS and PN have a Parse function, and DT and AS, which have
// none, go through ValidateValue with the other VRs. They may refuse anything;
// they must never panic.
//
//	go test ./valuerep/ -run='^$' -fuzz='^FuzzParseValues$' -fuzztime=60s
func FuzzParseValues(f *testing.F) {
	for _, s := range []string{
		"", "20201231", "19000101", "20201332", "101530", "101530.123456", "2400",
		"20201231101530.123456+0100", "20201231101530-1200", "012Y", "018M", "003W", "999D",
		"1.5", "-1.5E+10", "1e999", "   12   ", "+0", "9223372036854775808", "-9223372036854775809",
		"Doe^Jane^^Dr^Jr=\xe7\x8e\x8b^\xe5\xb0\x8f=", "^^^^", "=", "a=b=c=d",
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1<<20 {
			return
		}
		_, _ = valuerep.ParseDate(s)
		_, _ = valuerep.ParseTime(s)
		_, _ = valuerep.ParseDecimalString(s)
		_, _ = valuerep.ParseIntegerString(s)
		_ = valuerep.ParsePersonName(s)
		for _, vr := range []string{"DA", "TM", "DT", "DS", "IS", "AS", "PN"} {
			_ = valuerep.ValidateValue(vr, s)
		}
	})
}
