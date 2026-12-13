package codes

import "strings"

// BodyPart is the code of a Body Part Examined (0018,0015) term: the SNOMED
// CT concept PS3.16 Table L-1 gives it, with the table's Code Meaning, the
// Anatomic Region Sequence (0008,2218) item of the same region. ok is false
// for a term the table does not list.
func BodyPart(term string) (code Code, ok bool) {
	v, ok := bodyPartCodes[strings.TrimSpace(term)]
	if !ok {
		return Code{}, false
	}
	return Code{Value: v[0], SchemeDesignator: "SCT", Meaning: v[1]}, true
}

// Paired reports whether the anatomic concept of a SNOMED CT code is a
// paired structure, one of a left and a right, as PS3.16 Table L-5 says.
// known is false for a code of another scheme or one the table does not
// list.
func Paired(code Code) (paired, known bool) {
	if code.SchemeDesignator != "SCT" {
		return false, false
	}
	paired, known = pairedStructures[strings.TrimSpace(code.Value)]
	return paired, known
}
