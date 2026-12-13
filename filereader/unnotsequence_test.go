package filereader_test

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// TestAUNWhoseBytesAreNotItemsStaysUN: a defined-length UN that the
// dictionary calls a sequence is read as one (PS3.5 6.2.2 Note 2), but a
// writer that did not know may have put bytes there that are no items. The
// file is sound; the element is kept as the UN it was written as, and the
// elements after it are read.
func TestAUNWhoseBytesAreNotItemsStaysUN(t *testing.T) {
	ds := append(unElement(0x0008, 0x1140, []byte("not items")[:8]),
		explicitElement(0x0010, 0x0010, "PN", []byte("Doe^John"))...)
	df := readFile(t, buildFile("1.2.840.10008.1.2.1", ds, false))
	if len(df.DataElements) != 2 {
		t.Fatalf("%d elements read, want 2", len(df.DataElements))
	}
	un := df.DataElements[0]
	if un.Tag != tag.New(0x0008, 0x1140) || un.VR != "UN" || len(un.Items) != 0 || string(un.Value) != "not item" {
		t.Errorf("(0008,1140): VR %q, %d items, value %q; want UN holding its bytes", un.VR, len(un.Items), un.Value)
	}
	warned := false
	for _, w := range df.Warnings {
		warned = warned || strings.Contains(w, "kept as UN")
	}
	if !warned {
		t.Errorf("no warning that (0008,1140) was kept as UN: %q", df.Warnings)
	}
	if pn := df.DataElements[1]; pn.Tag != tag.New(0x0010, 0x0010) || string(pn.Value) != "Doe^John" {
		t.Errorf("the element after it: %s %q", pn.Tag, pn.Value)
	}
}
