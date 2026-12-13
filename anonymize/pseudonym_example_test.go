package anonymize_test

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// A site's own rule for one attribute: a Patient's Age of 90 years or more is
// written as 090Y, a cap some sites choose. It is an example of
// SetReplaceFunc, not a requirement of PS3.15.
func ExampleAnonymizer_SetReplaceFunc() {
	a, err := anonymize.New(anonymize.Config{})
	if err != nil {
		panic(err)
	}
	patientAge := tag.New(0x0010, 0x1010)
	a.SetReplaceFunc(patientAge, func(original []byte, _ *dataset.Dataset) ([]byte, error) {
		s := strings.TrimRight(string(original), " ")
		if len(s) == 4 && s[3] == 'Y' {
			if years, err := strconv.Atoi(s[:3]); err == nil && years >= 90 {
				return []byte("090Y"), nil
			}
		}
		return []byte(s), nil
	})
	for _, age := range []string{"034Y", "093Y"} {
		ds := dataset.NewDataset()
		_ = ds.Add(dataelem.NewDataElement(patientAge, dataelem.AS, age))
		if err := a.Anonymize(ds); err != nil {
			panic(err)
		}
		elem, _ := ds.Get(patientAge)
		raw, _ := elem.Bytes()
		fmt.Println(string(raw))
	}
	// Output:
	// 034Y
	// 090Y
}
