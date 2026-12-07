package vr

import "testing"

// TestBinaryUnitIsTheOldTable pins BinaryUnit to the table valuerep.CheckValue
// held before the widths were one fact.
func TestBinaryUnitIsTheOldTable(t *testing.T) {
	old := map[string]int{
		"US": 2, "SS": 2, "UL": 4, "SL": 4, "FL": 4, "FD": 8, "AT": 4, "SV": 8, "UV": 8,
		"OW": 2, "OF": 4, "OL": 4, "OD": 8, "OV": 8,
	}
	for vr := range all {
		if got := BinaryUnit(vr); got != old[vr] {
			t.Errorf("BinaryUnit(%s) = %d, want %d", vr, got, old[vr])
		}
	}
}
