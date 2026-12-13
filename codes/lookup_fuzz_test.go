package codes_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
)

// FuzzCodeLookup fuzzes the lookups a validator makes with the code of a file
// (PS3.16 Annex B): a context group by number, the membership of a code in it,
// a coding scheme by designator and a body part by term. A code that is in no
// group, a number that names none and a value of any length are all asked;
// the answer may be no, and the lookups must never panic.
//
//	go test ./codes/ -run='^$' -fuzz='^FuzzCodeLookup$' -fuzztime=60s
func FuzzCodeLookup(f *testing.F) {
	f.Add(int32(7050), "DCM", "113100", "Chest")
	f.Add(int32(4), "SCT", "T-D4000", "")
	f.Add(int32(-1), "SRT", "", "left kidney")
	f.Add(int32(1<<30), "", "\x00", "\xff\xfe")

	f.Fuzz(func(t *testing.T, number int32, scheme, value, term string) {
		if len(scheme) > 1<<16 || len(value) > 1<<16 || len(term) > 1<<16 {
			return
		}
		if group, ok := codes.ContextGroup(int(number)); ok {
			_ = group.Contains(scheme, value)
		}
		_, _ = codes.Scheme(scheme)
		if code, ok := codes.BodyPart(term); ok {
			_, _ = codes.Paired(code)
			_ = code.String()
		}
		_, _ = codes.Paired(codes.Code{Value: value, SchemeDesignator: scheme, Meaning: term})
	})
}
