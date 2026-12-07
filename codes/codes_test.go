package codes_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
)

// ContextGroup returns a group of the caller's own: changing its fields or
// its Codes does not change what the next caller is given. It returned the
// one group it had cached, so one caller's edit was every caller's.
func TestContextGroupIsTheCallersOwn(t *testing.T) {
	g, _ := codes.ContextGroup(7050)
	g.Codes[0].Meaning = "changed"
	g.Codes = g.Codes[:1]
	g.Name = "changed"
	again, _ := codes.ContextGroup(7050)
	if again.Name != "De-identification Method" || len(again.Codes) != 13 ||
		again.Codes[0].Meaning != "Basic Application Confidentiality Profile" {
		t.Fatalf("a caller's edit reached the next caller: %s, %d codes, first %q",
			again.Name, len(again.Codes), again.Codes[0].Meaning)
	}
}

// CID 7050 as PS3.16 2026d gives it: extensible, thirteen DCM codes, the
// first the Basic Application Confidentiality Profile.
func TestContextGroup7050(t *testing.T) {
	g, ok := codes.ContextGroup(7050)
	if !ok {
		t.Fatal("no CID 7050")
	}
	if g.Name != "De-identification Method" || g.Keyword != "DeidentificationMethod" ||
		g.UID != "1.2.840.10008.6.1.925" || !g.Extensible || len(g.Codes) != 13 {
		t.Fatalf("CID 7050 = %s %s %s extensible %v, %d codes", g.Name, g.Keyword, g.UID, g.Extensible, len(g.Codes))
	}
	want := codes.Code{Value: "113100", SchemeDesignator: "DCM", Meaning: "Basic Application Confidentiality Profile"}
	if g.Codes[0] != want {
		t.Errorf("first code %v; want %v", g.Codes[0], want)
	}
	if !g.Contains("DCM", "113112") || g.Contains("DCM", "113113") || g.Contains("SCT", "113100") {
		t.Error("Contains does not answer by scheme and value")
	}
}

// A group that includes others holds their codes: CID 4031 (Common Anatomic
// Regions) is a list of its own, and
// CID 4009 (DX Anatomy Imaged) includes CID 4031. A non-extensible group says so.
func TestIncludedGroupsAreResolved(t *testing.T) {
	g, ok := codes.ContextGroup(4009)
	if !ok {
		t.Fatal("no CID 4009")
	}
	inner, _ := codes.ContextGroup(4031)
	for _, c := range inner.Codes {
		if !g.Contains(c.SchemeDesignator, c.Value) {
			t.Fatalf("CID 4009 lacks %v of the CID 4031 it includes", c)
		}
	}
	n, _ := codes.ContextGroup(50)
	if n == nil || n.Extensible {
		t.Errorf("CID 50 (Instance Availability Status) is non-extensible in PS3.16; got %+v", n)
	}
}

// An instance written with the deprecated SRT designator holds the
// SNOMED-RT ID; it is the same concept as the group's SCT code.
func TestALegacySNOMEDCodeIsInItsGroup(t *testing.T) {
	g, _ := codes.ContextGroup(4031) // Common Anatomic Regions
	if !g.Contains("SCT", "70258002") || !g.Contains("SRT", "T-15750") {
		t.Error("CID 4031 does not hold Ankle joint as SCT 70258002 and as SRT T-15750")
	}
	s, ok := codes.Scheme("SRT")
	if !ok || !s.Deprecated || !s.Listed {
		t.Errorf("SRT: %+v; want listed and deprecated", s)
	}
	if s, ok := codes.Scheme("SCT"); !ok || s.Deprecated {
		t.Errorf("SCT: %+v", s)
	}
}

// Every group is reachable by its number, and the numbers are in order.
func TestEveryGroupIsFound(t *testing.T) {
	numbers := codes.ContextGroupNumbers()
	if len(numbers) < 1400 {
		t.Fatalf("%d context groups; PS3.16 has more than 1400", len(numbers))
	}
	for i, n := range numbers {
		if i > 0 && n <= numbers[i-1] {
			t.Fatalf("numbers out of order at %d", n)
		}
		if _, ok := codes.ContextGroup(n); !ok {
			t.Fatalf("CID %d is listed and not found", n)
		}
	}
	if codes.Edition() != "2026d" {
		t.Errorf("Edition() = %s", codes.Edition())
	}
}
