package codes_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
)

// Body Part Examined KNEE is (72696002, SCT, "Knee") (PS3.16 Table
// L-1), which is a paired structure, and ABDOMEN is not (Table L-5).
func TestBodyPartsAndWhetherTheyArePaired(t *testing.T) {
	knee, ok := codes.BodyPart("KNEE")
	if !ok || knee.Value != "72696002" || knee.SchemeDesignator != "SCT" || knee.Meaning != "Knee" {
		t.Fatalf("KNEE: %+v, %v", knee, ok)
	}
	if paired, known := codes.Paired(knee); !paired || !known {
		t.Errorf("knee: paired %v, known %v", paired, known)
	}
	abdomen, _ := codes.BodyPart("ABDOMEN")
	if paired, known := codes.Paired(abdomen); paired || !known {
		t.Errorf("abdomen: paired %v, known %v", paired, known)
	}
	if _, ok := codes.BodyPart("NOSUCHPART"); ok {
		t.Error("an unknown term has a code")
	}
	if _, known := codes.Paired(codes.Code{Value: "T-15750", SchemeDesignator: "SRT"}); known {
		t.Error("a code of another scheme is known")
	}
}
