package video

import "testing"

// TestIsSyntaxIsTheOldList pins IsSyntax to the 16 UIDs the package listed
// before the list was the uid facts' Video fact (PS3.6 Table A-1).
func TestIsSyntaxIsTheOldList(t *testing.T) {
	old := []string{
		"1.2.840.10008.1.2.4.100", "1.2.840.10008.1.2.4.100.1", "1.2.840.10008.1.2.4.101", "1.2.840.10008.1.2.4.101.1",
		"1.2.840.10008.1.2.4.102", "1.2.840.10008.1.2.4.102.1", "1.2.840.10008.1.2.4.103", "1.2.840.10008.1.2.4.103.1",
		"1.2.840.10008.1.2.4.104", "1.2.840.10008.1.2.4.104.1", "1.2.840.10008.1.2.4.105", "1.2.840.10008.1.2.4.105.1",
		"1.2.840.10008.1.2.4.106", "1.2.840.10008.1.2.4.106.1", "1.2.840.10008.1.2.4.107", "1.2.840.10008.1.2.4.108",
	}
	for _, u := range old {
		if !IsSyntax(u) {
			t.Errorf("%s is no longer a video syntax", u)
		}
	}
	for _, u := range []string{"1.2.840.10008.1.2.4.50", "1.2.840.10008.1.2.4.109", "1.2.840.10008.1.2.1", "", "1.2.3"} {
		if IsSyntax(u) {
			t.Errorf("%s is a video syntax", u)
		}
	}
}
