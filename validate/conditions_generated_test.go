package validate

import (
	"reflect"
	"strings"
	"testing"
)

// Each sentence form scripts/gen/iod-tables.py reads is read from a real row of
// PS3.3 2026d into the Condition its words say. The rows are found by table,
// name and the start of their condition, so a new edition that rewords one
// fails here rather than reading it some other way.
func TestTheGeneratorReadsEachForm(t *testing.T) {
	cases := []struct {
		form, table, name, condition string
		want                         *Condition
	}{
		{"Shall be present if", "C.7-2b", "Clinical Trial Subject ID",
			"Shall be present if Clinical Trial Subject Reading ID (0012,0042) is absent.",
			&Condition{Test: IsAbsent, Tag: 0x00120042, Otherwise: true}},
		{"Required when", "10.34-1", "Conceptual Volume Segmentation Reference Sequence",
			"Required when Conceptual Volume Segmentation Defined Flag (3010,0010) equals YES",
			&Condition{Test: HasValue, Tag: 0x30100010, Values: []string{"YES"},
				And: []Condition{{Test: HasValue, Tag: 0x3010000E, Values: []string{"NO"}}}}},
		{"Required, if", "C.8.8.26-1", "Scan Spot Prescribed Indices",
			"Required, if Scan Spot Reordered (300A,0393) equals YES.",
			&Condition{Test: HasValue, Tag: 0x300A0393, Values: []string{"YES"}}},
		{"Required if Required if", "C.8-126b", "Energy Weighting Factor",
			"Required if Required if Frame Type (0008,9007) Value 4 of this Frame is ENERGY_PROP_WT.",
			&Condition{Test: HasValue, Tag: 0x00089007, InFrame: true, Value: 4, Values: []string{"ENERGY_PROP_WT"}, Otherwise: true}},
		{"Value 3 of Name (tag)", "C.8-38", "Reported Values Origin",
			"Required if Value 3 of Image Type (0008,0008) is SIMULATOR or PORTAL.",
			&Condition{Test: HasValue, Tag: 0x00080008, Value: 3, Values: []string{"SIMULATOR", "PORTAL"}}},
		{"The third Value of", "C.8-38", "Fluence Map Sequence",
			"Required if The third Value of Image Type (0008,0008) is FLUENCE.",
			&Condition{Test: HasValue, Tag: 0x00080008, Value: 3, Values: []string{"FLUENCE"}}},
		{"Attribute Name (tag), a term with its meaning", "C.8.30.3-1", "Pupil Centroid X-Coordinate",
			"Required if Attribute Corneal Topography Surface (0046,0201) is A (Anterior).",
			&Condition{Test: HasValue, Tag: 0x00460201, Values: []string{"A"}}},
		{"Value of Name (tag)", "C.8.24.2-1", "Apex Position",
			"Required if Value of Ultrasound Acquisition Geometry (0020,9307) is APEX.",
			&Condition{Test: HasValue, Tag: 0x00209307, Values: []string{"APEX"}}},
		{"is set to", "C.8.17.5-1", "Ophthalmic Anatomic Reference Point X-Coordinate",
			"Required if Ophthalmic Anatomic Reference Point Sequence (0022,1632) is not present and",
			&Condition{Test: IsAbsent, Tag: 0x00221632, Otherwise: true,
				And: []Condition{{Test: HasValue, Tag: 0x00221622, Values: []string{"YES"}}}}},
		{"is non-zero length", "C.8-50", "Compensator Thickness Data",
			"Required if Material ID (300A,00E1) is non-zero length.",
			&Condition{Test: IsNotEmpty, Tag: 0x300A00E1, Otherwise: true}},
		{"is non-null", "C.8-51", "Transfer Tube Length",
			"Required if Value of Transfer Tube Number (300A,02A2) is non-null.",
			&Condition{Test: IsNotEmpty, Tag: 0x300A02A2}},
		{"is not zero length", "C.8-58", "Transfer Tube Length",
			"Required if Value of Transfer Tube Number (300A,02A2) is not zero length.",
			&Condition{Test: IsNotEmpty, Tag: 0x300A02A2}},
		{"is not zero", "C.33.1-1", "Assessment Observations Sequence",
			"Required if Number of Assessment Observations (0082,0006) is not zero.",
			&Condition{Test: IsGreaterThan, Tag: 0x00820006, Values: []string{"0"}}},
		{"exists", "C.7.6.16-3", "Dimension Index Values",
			"Required if the Value of Dimension Index Sequence (0020,9222) exists.",
			&Condition{Test: IsPresent, Tag: 0x00209222}},
		{"not present", "C.36.29-1", "Position Acquisition Template Code Sequence",
			"Required if Position Acquisition Template ID (3002,0120) not present.",
			&Condition{Test: IsAbsent, Tag: 0x30020120, Otherwise: true}},
		{"is greater than one", "C.36.29-1", "Referenced Device Index",
			"Required if Number of Acquisition Devices (3002,0116) is greater than one.",
			&Condition{Test: IsGreaterThan, Tag: 0x30020116, Values: []string{"1"}}},
		{"has a Value of more than", "C.8-106", "Signal Domain Rows",
			"Required if Data Point Rows (0028,9001) has a Value of more than 1.",
			&Condition{Test: IsGreaterThan, Tag: 0x00289001, Values: []string{"1"}}},
		{"is absent or not", "C.7.6.17-1", "Dimension Index Sequence",
			"Required if Dimension Organization Type (0020,9311) is absent or not TILED_FULL.",
			&Condition{Test: IsNotValue, Tag: 0x00209311, Values: []string{"TILED_FULL"}, Otherwise: true}},
		{"Name value is, without the tag", "C.17-3b", "Person Name",
			"Required if Observer Type value is PSN.",
			&Condition{Test: HasValue, Tag: 0x0040A084, Values: []string{"PSN"}}},
		{"X or Y or Z", "10-2", "Referenced SOP Sequence",
			"Required if Value Type (0040,A040) is COMPOSITE or IMAGE or WAVEFORM.",
			&Condition{Test: HasValue, Tag: 0x0040A040, Values: []string{"COMPOSITE", "IMAGE", "WAVEFORM"}}},
		{"contains Coded Entry Value", "C.36.2.2.19-1", "Parallel RT Beam Delimiter Leaf Mounting Side",
			"Required if Device Type Code Sequence (3010,002E) contains Coded Entry Value (130333, DCM",
			&Condition{Test: ContainsCode, Tag: 0x3010002E, Values: []string{"130333", "DCM"}}},
		{"contains either (code) or (code)", "C.36.2.2.19-1", "Parallel RT Beam Delimiter Device Sequence",
			"Required if Device Type Code Sequence (3010,002E) contains either",
			&Condition{Test: ContainsCode, Tag: 0x3010002E, Values: []string{"130331", "DCM"},
				Or: []Condition{{Test: ContainsCode, Tag: 0x3010002E, Values: []string{"130333", "DCM"}}}}},
		{"one Name (tag) Item value is (code)", "C.8-3", "Energy Weighting Factor",
			"Required if one Derivation Code Sequence (0008,9215) Item value is (113097, DCM",
			&Condition{Test: ContainsCode, Tag: 0x00089215, Values: []string{"113097", "DCM"}, Otherwise: true}},
		{"contains the Tag for", "C.8-13", "Gated Information Sequence",
			"Required if the Frame Increment Pointer (0028,0009) contains the Tag for R-R Interval Vector (0054,0060).",
			&Condition{Test: IncludesValue, Tag: 0x00280009, Values: []string{"00540060"}}},
		{"is present with a Value other than", "C.7.6.23-1", "Enhanced Palette Color Lookup Table Sequence",
			"Required if Data Path Assignment (0028,1402) is present with a Value other than PRIMARY_PVALUES.",
			&Condition{Test: HasValueOtherThan, Tag: 0x00281402, Values: []string{"PRIMARY_PVALUES"}}},
		{"is not equal to", "C.8.19.2-1", "Plane Identification",
			"Required if Planes in Acquisition (0018,9410) is not equal to UNDEFINED.",
			&Condition{Test: IsNotValue, Tag: 0x00189410, Values: []string{"UNDEFINED"}}},
		{"Control Point 0 ... during beam administration", "C.8-57", "Gantry Angle",
			"Required for Control Point 0 of Control Point Delivery Sequence (3008,0040) or if Gantry Angle changes",
			&Condition{Test: IsFirstItem, Otherwise: true}},
		{"first Item ... if a clause, or if ... changes", "C.8.8.25-1", "Range Shifter Settings Sequence",
			"Required for first Item of Control Point Sequence if Number of Range Shifters (300A,0312) is non-zero",
			&Condition{Test: IsFirstItem, Otherwise: true,
				And: []Condition{{Test: IsGreaterThan, Tag: 0x300A0312, Values: []string{"0"}}}}},
		{"a definition that says present", "C.8-57", "Recorded Wedge Sequence",
			"Required if Number of Wedges (300A,00D0) is non-zero.",
			&Condition{Test: IsGreaterThan, Tag: 0x300A00D0, Values: []string{"0"}}},
		{"Two or more Items shall be present", "C.10-5", "Major Ticks Sequence",
			"Required if Compound Graphic Type (0070,0294) equals AXIS.",
			&Condition{Test: HasValue, Tag: 0x00700294, Values: []string{"AXIS"}}},
		{"and inside a name", "C.8-49", "Dose Calibration Conditions Sequence",
			"Required if Dose Calibration Conditions Verified Flag (300C,0123) is present and equals YES and Radiation",
			&Condition{Test: IsPresentWithValue, Tag: 0x300C0123, Values: []string{"YES"}, Otherwise: true,
				And: []Condition{{Test: IsAbsent, Tag: 0x300A065A}}}},
	}
	for _, c := range cases {
		row, ok := rowOf(c.table, c.name, c.condition)
		if !ok {
			t.Errorf("%s: no row %q in %s with a condition beginning %q", c.form, c.name, c.table, c.condition)
			continue
		}
		if !reflect.DeepEqual(row.When, c.want) {
			t.Errorf("%s: %s %s read as %+v; want %+v", c.form, c.table, c.name, row.When, c.want)
		}
	}
}

// What the forms do not say stays prose: a condition on the attribute's own
// value, as Rescale Type's in the CT Image module, says what the value is
// when present, not when the attribute is required; one whose name and tag
// disagree with the tables names an attribute the tables do not know by it.
func TestTheGeneratorLeavesWhatItCannotReadAsProse(t *testing.T) {
	for _, c := range []struct{ table, name, condition string }{
		{"C.8-3", "Rescale Type", "Required if the Rescale Type is not HU (Hounsfield Units)"},
		{"C.11.26-1", "MPR View Width", "Required if Multi Planar Reconstruction Style (0070,1501) is PLANAR."},
		{"C.8.8.26-1", "Range Shifter Settings Sequence", "Required for Control Point 0 of Ion Control Point Delivery"},
	} {
		row, ok := rowOf(c.table, c.name, c.condition)
		if !ok {
			t.Errorf("no row %q in %s with a condition beginning %q", c.name, c.table, c.condition)
			continue
		}
		if row.When != nil {
			t.Errorf("%s %s: read as %+v from %q; it is prose", c.table, c.name, *row.When, row.Condition)
		}
	}
}

// rowOf finds the row of a table with a name and a condition that begins so.
func rowOf(table, name, condition string) (Row, bool) {
	t, ok := tables[table]
	if !ok {
		return Row{}, false
	}
	for _, r := range t.Rows {
		if r.Name == name && strings.HasPrefix(r.Condition, condition) {
			return r, true
		}
	}
	return Row{}, false
}
