package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// privateKeys is what of an element the three additive keys are about.
type privateKeys struct {
	Tag            string        `json:"tag"`
	VR             string        `json:"vr"`
	PrivateCreator string        `json:"privateCreator"`
	PrivateName    string        `json:"privateName"`
	VRSource       string        `json:"vrSource"`
	Items          []privateItem `json:"items"`
}

type privateItem struct {
	Elements []privateKeys `json:"elements"`
}

// showKeys runs show --json on path and returns its data set elements.
func showKeys(t *testing.T, path string) []privateKeys {
	t.Helper()
	var out bytes.Buffer
	if err := writeShowJSON(&out, path); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		DataSet []privateKeys `json:"dataSet"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.DataSet
}

// find is the element at tag, at any depth.
func find(elements []privateKeys, tag string) (privateKeys, bool) {
	for _, e := range elements {
		if e.Tag == tag {
			return e, true
		}
		for _, item := range e.Items {
			if found, ok := find(item.Elements, tag); ok {
				return found, true
			}
		}
	}
	return privateKeys{}, false
}

// TestShowJSONNamesThePrivateCreator: show --json gives a private data
// element the creator of its block, as dcmdump prints it beside the
// element, and the private dictionary's name where it has one; and an
// element of an implicit file whose VR nobody knows says why its vr is
// empty. The keys are additive: nothing else of the document changes.
func TestShowJSONNamesThePrivateCreator(t *testing.T) {
	dir := outsidetools.PydicomDataDir()
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	// dcmdump on priv_SQ.dcm: (3f03,1001) is in the block of creator
	// "aaabbbccc MEDICAL SYSTEMS", and the file, Implicit VR, states no VR
	// for it, nor does any dictionary.
	priv := showKeys(t, filepath.Join(dir, "priv_SQ.dcm"))
	if e, ok := find(priv, "(3F03,1001)"); !ok || e.PrivateCreator != "aaabbbccc MEDICAL SYSTEMS" || e.VR != "" || e.VRSource != "implicit-unknown" {
		t.Errorf("(3F03,1001) = %+v; want the creator dcmdump names, no VR, vrSource implicit-unknown", e)
	}
	if e, ok := find(priv, "(3F03,0010)"); !ok || e.PrivateCreator != "" {
		t.Errorf("the creator element itself has privateCreator %q", e.PrivateCreator)
	}
	// Group 0001 is not a private group (PS3.5 7.8.1): nested_priv_SQ.dcm's
	// elements there have no creator to name.
	if e, ok := find(showKeys(t, filepath.Join(dir, "nested_priv_SQ.dcm")), "(0001,0001)"); !ok || e.PrivateCreator != "" {
		t.Errorf("(0001,0001) privateCreator = %q", e.PrivateCreator)
	}

	// CT_small.dcm has GEMS blocks the built-in private dictionary knows.
	ct := showKeys(t, filepath.Join(dir, "CT_small.dcm"))
	e, ok := find(ct, "(0009,1001)")
	if !ok || e.PrivateCreator != "GEMS_IDEN_01" || e.PrivateName == "" {
		t.Errorf("(0009,1001) privateCreator %q privateName %q; want GEMS_IDEN_01 and the dictionary's name", e.PrivateCreator, e.PrivateName)
	}

	for _, e := range ct {
		if e.VRSource != "" {
			t.Errorf("%s in an explicit file has vrSource %q", e.Tag, e.VRSource)
		}
	}
}
