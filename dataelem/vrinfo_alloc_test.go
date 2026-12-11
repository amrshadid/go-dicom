package dataelem_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
)

// TestGetVRInfoDoesNotAllocate proves GetVRInfo reads one table built once.
// It built its whole map of 34 VRs on every call, and a converter asking it
// once per element threw that map away tens of thousands of times turning
// a 90-image series into one enhanced instance.
func TestGetVRInfoDoesNotAllocate(t *testing.T) {
	var info *dataelem.VRInfo
	allocs := testing.AllocsPerRun(1000, func() {
		for _, vr := range standardVRs {
			info = dataelem.GetVRInfo(vr)
		}
		info = dataelem.GetVRInfo("XX")
	})
	if allocs != 0 {
		t.Errorf("GetVRInfo allocates %v times per round of %d calls, want 0", allocs, len(standardVRs)+1)
	}
	if info != nil {
		t.Errorf("GetVRInfo(XX) = %+v, want nil", info)
	}
}

// BenchmarkGetVRInfo measures one lookup.
func BenchmarkGetVRInfo(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = dataelem.GetVRInfo(standardVRs[i%len(standardVRs)])
	}
}
