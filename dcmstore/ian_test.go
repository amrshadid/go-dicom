package dcmstore_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/network"
)

// TestInstanceAvailabilityOfAStudy: the notification for a stored study
// lists each of its instances under its series, ONLINE at the AE given, and
// builds; a study the store lacks is an error.
func TestInstanceAvailabilityOfAStudy(t *testing.T) {
	store := openWithCorpus(t)
	n, err := store.InstanceAvailability("1.2.1", "ARCHIVE")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, s := range n.Series {
		for _, in := range s.Instances {
			counts[s.SeriesInstanceUID]++
			if in.Availability != network.AvailabilityOnline || len(in.RetrieveAETitles) != 1 || in.RetrieveAETitles[0] != "ARCHIVE" ||
				in.SOPClassUID != "1.2.840.10008.5.1.4.1.1.2" {
				t.Errorf("instance %+v", in)
			}
		}
	}
	if n.StudyInstanceUID != "1.2.1" || len(counts) != 2 || counts["1.2.1.1"] != 2 || counts["1.2.1.2"] != 1 {
		t.Errorf("study %s, series %v", n.StudyInstanceUID, counts)
	}
	if _, err := network.BuildInstanceAvailability(n); err != nil {
		t.Errorf("it does not build: %v", err)
	}
	if _, err := store.InstanceAvailability("9.9.9", "ARCHIVE"); err == nil {
		t.Error("a study the store lacks gave a notification")
	}
}
