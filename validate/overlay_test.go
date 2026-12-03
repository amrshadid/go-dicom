package validate_test

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// us is a US value.
func us(n uint16) []byte { return binary.LittleEndian.AppendUint16(nil, n) }

// overlayGroup adds a whole overlay group, as the Overlay Plane module
// requires it, at group g.
func overlayGroup(t *testing.T, ds *dataset.Dataset, g uint16) {
	t.Helper()
	put(t, ds, tag.New(g, 0x0010), dataelem.US, us(4))
	put(t, ds, tag.New(g, 0x0011), dataelem.US, us(4))
	put(t, ds, tag.New(g, 0x0040), dataelem.CS, []byte("G "))
	put(t, ds, tag.New(g, 0x0050), dataelem.SS, append(us(1), us(1)...))
	put(t, ds, tag.New(g, 0x0100), dataelem.US, us(1))
	put(t, ds, tag.New(g, 0x0102), dataelem.US, us(0))
	put(t, ds, tag.New(g, 0x3000), dataelem.OW, make([]byte, 2))
}

// repeatingNotChecked reports whether the report still says repeating
// groups were not checked.
func repeatingNotChecked(r *validate.Report) bool {
	for _, f := range r.Findings {
		if f.Rule == "Repeating group" {
			return true
		}
	}
	return false
}

// An overlay group is checked against the Overlay Plane module attribute by
// attribute, and what it lacks is reported against the group, by the tag it
// would have there.
func TestAnOverlayGroupIsCheckedAttributeByAttribute(t *testing.T) {
	r := check(t, corpusFile(t, "examples_overlay.dcm"))
	if repeatingNotChecked(r) {
		t.Error("repeating groups are still reported as not checked")
	}
	for _, f := range r.Findings {
		if strings.HasPrefix(f.Path, "(6000,") {
			t.Errorf("a complete overlay group has a finding: %+v", f)
		}
	}

	ds := corpusFile(t, "examples_overlay.dcm")
	ds.Remove(tag.New(0x6000, 0x0010))
	ds.Remove(tag.New(0x6000, 0x3000))
	r = check(t, ds)
	expect(t, r, "(6000,0010)", "error Type 1 absent; a Type 1 attribute is required", "no Overlay Rows")
	expect(t, r, "(6000,3000)", "error Type 1 absent; a Type 1 attribute is required", "no Overlay Data")
	for _, f := range r.Findings {
		if f.Tag == "(6000,0010)" && (f.Name != "Overlay Rows" || f.Module != "Overlay Plane" ||
			f.Path != "(6000,0010)" || f.Reference != "PS3.3 C.9.2 (Overlay Plane Module Attributes)") {
			t.Errorf("the finding does not name the group's attribute: %+v", f)
		}
	}
}

// Each overlay group present is checked on its own: a second group of
// Overlay Data alone lacks what the module requires, and the first, which
// has it, is not reported for it.
func TestEachOverlayGroupIsCheckedOnItsOwn(t *testing.T) {
	ds := corpusFile(t, "examples_overlay.dcm")
	put(t, ds, tag.New(0x6002, 0x3000), dataelem.OW, make([]byte, 2))
	r := check(t, ds)
	for _, e := range []uint16{0x0010, 0x0011, 0x0040, 0x0050, 0x0100, 0x0102} {
		expect(t, r, tag.New(0x6002, e).String(), "error Type 1 absent", "Overlay Data alone")
		expect(t, r, tag.New(0x6000, e).String(), "", "the complete group")
	}
	expect(t, r, "(6002,3000)", "", "Overlay Data alone")
}

// The values of an overlay group are held to the rules of any other
// attribute: the Enumerated Values of Overlay Type, the multiplicity of
// Overlay Origin, an Overlay Rows present and empty.
func TestTheValuesOfAnOverlayGroupAreChecked(t *testing.T) {
	ds := corpusFile(t, "examples_overlay.dcm")
	put(t, ds, tag.New(0x6000, 0x0040), dataelem.CS, []byte("X "))
	put(t, ds, tag.New(0x6000, 0x0050), dataelem.SS, us(1))
	put(t, ds, tag.New(0x6000, 0x0011), dataelem.US, []byte{})
	got := strings.Join(errorsAndWarnings(check(t, ds)), "\n")
	for _, want := range []string{
		"error (6000,0040) Enumerated Values",
		"error (6000,0050) Value Multiplicity",
		"error (6000,0011) Type 1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q among:\n%s", want, got)
		}
	}
}

// An odd group is private (PS3.5 7.8), not an overlay, though its tags fit
// the pattern (60xx,eeee); and only the even groups up to 601E repeat.
func TestOnlyTheOverlayGroupsAreChecked(t *testing.T) {
	ds := corpusFile(t, "examples_overlay.dcm")
	put(t, ds, tag.New(0x6001, 0x0010), dataelem.LO, []byte("VENDOR"))
	put(t, ds, tag.New(0x6001, 0x1000), dataelem.LO, []byte("PRIVATE "))
	put(t, ds, tag.New(0x6020, 0x3000), dataelem.OW, make([]byte, 2))
	for _, f := range check(t, ds).Findings {
		if strings.HasPrefix(f.Path, "(6001,") || strings.HasPrefix(f.Path, "(6020,") {
			t.Errorf("not an overlay group, but checked as one: %+v", f)
		}
	}

	// A file with no overlay group but a private group 6001 does not have
	// the Overlay Plane module.
	ds = corpusFile(t, "MR_small.dcm")
	put(t, ds, tag.New(0x6001, 0x0010), dataelem.LO, []byte("VENDOR"))
	for _, f := range check(t, ds).Findings {
		if f.Module == "Overlay Plane" {
			t.Errorf("a private group taken for an overlay: %+v", f)
		}
	}
}

// The Multi-frame Overlay module applies to the groups that are multi-frame
// overlays, those holding one of its attributes; a single-frame overlay
// beside one is not reported for lacking Number of Frames in Overlay.
func TestTheMultiFrameOverlayModuleAppliesToTheGroupsThatUseIt(t *testing.T) {
	ds := corpusFile(t, "examples_ybr_color.dcm") // Ultrasound Multi-frame Image, A.7
	overlayGroup(t, ds, 0x6000)
	put(t, ds, tag.New(0x6000, 0x0051), dataelem.US, us(2)) // Image Frame Origin, without the count
	overlayGroup(t, ds, 0x6002)
	r := check(t, ds)
	expect(t, r, "(6000,0015)", "error Type 1 absent; a Type 1 attribute is required", "a multi-frame overlay")
	expect(t, r, "(6002,0015)", "", "a single-frame overlay")
	if repeatingNotChecked(r) {
		t.Error("repeating groups are still reported as not checked")
	}
	// Overlay Subtype is Type 1C in the US Image module, on a condition in
	// prose: not checked, for each group.
	expect(t, r, "(6000,0045)", "not checked Type 1C absent; whether it is required was not checked",
		"a US overlay without its subtype")
	expect(t, r, "(6002,0045)", "not checked Type 1C absent; whether it is required was not checked",
		"a US overlay without its subtype")
}

// An image with no overlay group has nothing in a repeating group to check,
// and no longer says it did not check them.
func TestAnImageWithoutOverlaysHasNoRepeatingGroupFinding(t *testing.T) {
	if r := check(t, corpusFile(t, "examples_ybr_color.dcm")); repeatingNotChecked(r) {
		t.Error("repeating groups are reported as not checked in an image that has none")
	}
}
