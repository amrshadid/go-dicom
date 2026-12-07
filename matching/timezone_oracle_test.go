package matching

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
)

// TestTimezoneAdjustmentAgreesWithPython compares TimezoneAdjustment with
// Python's datetime over a grid of instants: a query in +0100 for a DT range,
// stored values in -0500, +0530 and +0100, given by the candidate's zone and
// by their own offset, each placed in or out of the range by the hours
// between the zones. Run when python3 is installed.
func TestTimezoneAdjustmentAgreesWithPython(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	const queryRange = "20240310080000-20240310120000"
	type sample struct{ value, zone string }
	var samples []sample
	for hour := 0; hour < 24; hour++ {
		for _, zone := range []string{"-0500", "+0530", "+0100"} {
			samples = append(samples, sample{fmt.Sprintf("202403%02d%02d3000", 9+hour/12, hour%12*2), zone})
		}
	}
	args := []string{"-I", "-c", `
import sys
from datetime import datetime, timedelta, timezone
def parse(v):
    base, z = v[:-5], v[-5:]
    sign = 1 if z[0] == "+" else -1
    tz = timezone(sign * timedelta(hours=int(z[1:3]), minutes=int(z[3:5])))
    return datetime.strptime(base, "%Y%m%d%H%M%S").replace(tzinfo=tz)
q = timezone(timedelta(hours=1))
lo = datetime(2024, 3, 10, 8, 0, 0, tzinfo=q)
hi = datetime(2024, 3, 10, 12, 0, 0, 999999, tzinfo=q)
for v in sys.argv[1:]:
    print("1" if lo <= parse(v) <= hi else "0")
`}
	for _, s := range samples {
		args = append(args, s.value+s.zone)
	}
	out, err := exec.Command("python3", args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Fields(string(out))
	if len(want) != len(samples) {
		t.Fatalf("python gave %d answers for %d values", len(want), len(samples))
	}
	query := build(t, attr{tagAcquisitionDT, dataelem.DT, queryRange}, attr{tagTimezone, dataelem.SH, "+0100"})
	id := compiled(t, Options{TimezoneAdjustment: true}, query)
	inside := 0
	for i, s := range samples {
		byZone := build(t, attr{tagAcquisitionDT, dataelem.DT, s.value}, attr{tagTimezone, dataelem.SH, s.zone})
		byOffset := build(t, attr{tagAcquisitionDT, dataelem.DT, s.value + s.zone})
		for name, candidate := range map[string]*dataset.Dataset{"zone": byZone, "offset": byOffset} {
			if got := id.MatchDataset(candidate); got != (want[i] == "1") {
				t.Errorf("%s%s by its %s: matched %v, python says %s", s.value, s.zone, name, got, want[i])
			}
		}
		if want[i] == "1" {
			inside++
		}
	}
	if inside == 0 || inside == len(samples) {
		t.Fatalf("%d of %d samples inside: the grid tests nothing", inside, len(samples))
	}
}
