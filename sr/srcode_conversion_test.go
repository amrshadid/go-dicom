package sr

import "testing"

// TestSRCodeConvertsToAndFromCode holds SRCode to the one Code: the four
// attributes survive both ways, and the constructors are SRCodeFrom's.
func TestSRCodeConvertsToAndFromCode(t *testing.T) {
	c := Code{Value: "121071", SchemeDesignator: "DCM", SchemeVersion: "01", Meaning: "Finding"}
	sc := SRCodeFrom(c)
	if sc.Value != c.Value || sc.SchemeDesignator != c.SchemeDesignator || sc.SchemeVersion != c.SchemeVersion || sc.Meaning != c.Meaning || sc.PrivateScheme {
		t.Errorf("SRCodeFrom(%v) = %+v", c, *sc)
	}
	if back := sc.Code(); back != c {
		t.Errorf("Code() = %v, want %v", back, c)
	}
	sc.PrivateScheme = true
	if back := sc.Code(); back != c {
		t.Errorf("PrivateScheme changed the Code: %v", back)
	}
	if got := *NewSRCode("a", "B", "c"); got != *SRCodeFrom(Code{Value: "a", SchemeDesignator: "B", Meaning: "c"}) {
		t.Errorf("NewSRCode = %+v", got)
	}
	if got := *NewSRCodeWithVersion("a", "B", "c", "v"); got != *SRCodeFrom(Code{Value: "a", SchemeDesignator: "B", SchemeVersion: "v", Meaning: "c"}) {
		t.Errorf("NewSRCodeWithVersion = %+v", got)
	}
}
