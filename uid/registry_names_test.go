package uid_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/uid"
)

// TestEveryRegisteredUIDHasAName: Table A-1 keeps a few retired UIDs with no
// name, whose row says only "(Retired)". They have nothing to be found by and
// are not registered.
func TestEveryRegisteredUIDHasAName(t *testing.T) {
	for _, info := range uid.AllUIDInfos() {
		if info.Name == "" || info.Name == "(Retired)" || info.Keyword == "" {
			t.Errorf("%s is registered as %q (%q)", info.UID, info.Name, info.Keyword)
		}
	}
	for _, nameless := range []string{"1.2.840.10008.5.1.4.1.1.12.77", "1.2.840.10008.5.1.4.1.1.40"} {
		if uid.GetUIDInfo(nameless) != nil {
			t.Errorf("%s, a row with no name, is registered", nameless)
		}
	}
}
