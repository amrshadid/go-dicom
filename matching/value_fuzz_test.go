package matching_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/matching"
)

// fuzzVRs are the VRs whose query values have a matching rule of their own in
// PS3.4 C.2.2.2: wildcards in text, ranges in dates and times, lists of UIDs.
var fuzzVRs = []dataelem.VR{
	dataelem.DA, dataelem.TM, dataelem.DT, dataelem.UI, dataelem.PN, dataelem.LO,
	dataelem.CS, dataelem.SH, dataelem.AE, dataelem.IS, dataelem.DS, dataelem.AS,
	dataelem.US, dataelem.SQ,
}

// FuzzMatchValue fuzzes single value, wildcard, range and list of UID matching
// with a query and a stored value from outside. It may say no to anything; it
// must never panic.
//
//	go test ./matching/ -run='^$' -fuzz='^FuzzMatchValue$' -fuzztime=60s
func FuzzMatchValue(f *testing.F) {
	f.Add(uint8(0), "20200101-20201231", "20200615")
	f.Add(uint8(0), "-20201231", "")
	f.Add(uint8(1), "1015-1030", "102000.123")
	f.Add(uint8(2), "20200101120000.000+0100-", "20210101")
	f.Add(uint8(3), "1.2.3\\1.2.4\\1.2.5", "1.2.4")
	f.Add(uint8(4), "Doe^J*", "Doe^Jane=Doe^J")
	f.Add(uint8(5), "*a?b*", "xaxb")
	f.Add(uint8(5), "\\*", "*")
	f.Add(uint8(6), "", "CT")

	f.Fuzz(func(t *testing.T, vr uint8, query, stored string) {
		if len(query) > 1<<20 || len(stored) > 1<<20 {
			return
		}
		_ = matching.MatchValue(fuzzVRs[int(vr)%len(fuzzVRs)], query, stored)
	})
}

// TestWildcardMatchingIsNotQuadratic: a long pattern of wildcards against a
// long value is the shape that makes a backtracking matcher take minutes, and
// a query comes from the network. The answer has to be right; that it is
// reached in a number of steps in proportion to the value is asserted by
// attrmatch's TestWildcardMatchingIsBoundedBySteps, which counts steps and so
// does not depend on the speed of the machine it runs on.
func TestWildcardMatchingIsNotQuadratic(t *testing.T) {
	pattern := strings.Repeat("*a", 5<<10) // 10 KB
	value := strings.Repeat("a", 64<<10)
	if !matching.MatchValue(dataelem.LO, pattern, value) {
		t.Error("a pattern of \"*a\" did not match a value of \"a\"")
	}
	if matching.MatchValue(dataelem.LO, pattern+"b", value) {
		t.Error("a pattern ending in \"b\" matched a value of \"a\"")
	}
}
