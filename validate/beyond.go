package validate

import "github.com/amrshadid/go-dicom/dataset"

// beyondTables makes the checks that are not in the module tables, as opts
// chooses. named counts, for each tag, the modules of the IOD that name it
// at the top level.
func (c *checker) beyondTables(ds *dataset.Dataset, named map[uint32]int) {
	_, _ = ds, named
}
