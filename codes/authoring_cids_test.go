package codes

import "testing"

// TestContextGroupsOfTheAuthoringWriters: the context groups that the writers
// of SEG, SR (TID 1500, key object selection), parametric maps, RT structure
// sets and presentation states take their codes from are in the generated
// table, and each holds the codes the standard puts at its head. The table
// is generated from PS3.16 by scripts/gen/standard.sh; this fails when a
// regeneration loses one, and it is where a writer's code is checked
// against the standard instead of typed.
func TestContextGroupsOfTheAuthoringWriters(t *testing.T) {
	cases := []struct {
		cid    int
		scheme string
		value  string // a code the standard lists in the group, by value
	}{
		{7010, "DCM", "113000"},   // Of Interest
		{7010, "DCM", "113001"},   // Rejected for Quality Reasons (IHE IOCM)
		{7010, "DCM", "113037"},   // Rejected for Patient Safety Reasons
		{7010, "DCM", "113038"},   // Incorrect Modality Worklist Entry
		{7010, "DCM", "113039"},   // Data Retention Policy Expired
		{7011, "DCM", "111207"},   // Image artifact(s)
		{7012, "DCM", "113014"},   // Study
		{7021, "DCM", "126000"},   // Imaging Measurement Report
		{7150, "SCT", "85756007"}, // Tissue
		{7150, "SCT", "91723000"}, // Anatomical Structure
		{7151, "SCT", "78961009"}, // Spleen
		{7152, "", ""},
		{7153, "", ""},
		{7154, "", ""},
		{7155, "", ""},
		{7156, "", ""},
		{7157, "", ""},
		{7158, "", ""},
		{7159, "", ""},
		{7160, "", ""},
		{7161, "", ""},
		{7162, "", ""}, // the algorithm family of Table 10-19
		{7163, "", ""},
		{7164, "", ""},
		{7165, "", ""},
		{7166, "SCT", "85756007"}, // Tissue
		{7180, "DCM", "113063"},   // T1
		{7202, "DCM", "121322"},   // Source image for image processing operation
		{7203, "DCM", "113076"},   // Segmentation
		{218, "", ""},
		{244, "SCT", "24028007"},  // Right
		{4031, "SCT", "76752008"}, // Breast
		{6147, "", ""},
		{7464, "SCT", "386136009"}, // Standard Deviation
		{7469, "", ""},
		{7470, "", ""},
		{7471, "SCT", "42798000"}, // Area
		{7472, "", ""},
		{100, "", ""},
	}
	for _, c := range cases {
		g, ok := ContextGroup(c.cid)
		if !ok {
			t.Errorf("CID %d is missing from the generated table", c.cid)
			continue
		}
		if len(g.Codes) == 0 {
			t.Errorf("CID %d has no codes", c.cid)
		}
		if c.scheme != "" && !g.Contains(c.scheme, c.value) {
			t.Errorf("CID %d (%s) does not hold %s %s", c.cid, g.Name, c.scheme, c.value)
		}
	}
}
