package dataelem_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
)

// TestGetVRInfoAllocatesAtMostOnce proves GetVRInfo reads one table built
// once. It built its whole map of 34 VRs on every call, 37 allocations each,
// and a converter asking it once per element threw that map away tens of
// thousands of times turning a 90-image series into one enhanced instance.
// What is left is the copy it returns (TestGetVRInfoReturnsACopy): at most
// one allocation per call, and none for a VR it does not know.
func TestGetVRInfoAllocatesAtMostOnce(t *testing.T) {
	var info *dataelem.VRInfo
	calls := len(standardVRs) + 1
	allocs := testing.AllocsPerRun(1000, func() {
		for _, vr := range standardVRs {
			info = dataelem.GetVRInfo(vr)
		}
		info = dataelem.GetVRInfo("XX")
	})
	if allocs > float64(len(standardVRs)) {
		t.Errorf("GetVRInfo allocates %v times per round of %d calls, want at most one per known VR (%d)", allocs, calls, len(standardVRs))
	}
	if info != nil {
		t.Errorf("GetVRInfo(XX) = %+v, want nil", info)
	}
}

// TestGetVRInfoReturnsACopy proves a caller that changes what GetVRInfo
// returned does not change what the next caller gets. The table is the
// package's own; handing out pointers into it would let one caller's write
// change the padding every writer uses.
func TestGetVRInfoReturnsACopy(t *testing.T) {
	first := dataelem.GetVRInfo(dataelem.UI)
	first.PadValue = 'X'
	first.Name = "changed"
	first.IsText = false
	next := dataelem.GetVRInfo(dataelem.UI)
	if next == first || next.PadValue != 0 || next.Name != "Unique Identifier" || !next.IsText {
		t.Errorf("after a caller changed its VRInfo, GetVRInfo(UI) = %+v", next)
	}
	if got := dataelem.PadToEven(dataelem.UI, []byte("1")); string(got) != "1\x00" {
		t.Errorf("PadToEven(UI) = %q, want a NUL pad", got)
	}
}

// BenchmarkGetVRInfo measures one lookup.
func BenchmarkGetVRInfo(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = dataelem.GetVRInfo(standardVRs[i%len(standardVRs)])
	}
}
