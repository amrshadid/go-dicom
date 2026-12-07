package dataset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestPrivateCreatorsAndBlocks: PrivateCreators reads every creator by its
// creator element without padding, and PrivateBlock finds a creator however
// either side is padded and writes a new one padded to an even length
// (PS3.5 6.2, 7.8.1).
func TestPrivateCreatorsAndBlocks(t *testing.T) {
	ds := dataset.NewDataset()
	if got := ds.PrivateCreators(); len(got) != 0 {
		t.Errorf("no creators: %v", got)
	}
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0029, 0x0042), dataelem.LO, []byte("ACME 1 "))); err != nil {
		t.Fatal(err)
	}
	pb, err := ds.PrivateBlock(0x0029, "ACME 1 ")
	if err != nil {
		t.Fatal(err)
	}
	if err := pb.AddNew(0x01, dataelem.LO, "X"); err != nil {
		t.Fatal(err)
	}
	if !ds.Contains(tag.New(0x0029, 0x4201)) {
		t.Error("PrivateBlock did not find the padded creator in block 0x42")
	}
	if _, err := ds.PrivateBlock(0x0029, "ACME3"); err != nil {
		t.Fatal(err)
	}
	elem, ok := ds.Get(tag.New(0x0029, 0x0010))
	if !ok {
		t.Fatal("the new creator did not take block 0x10")
	}
	if raw, _ := elem.Bytes(); string(raw) != "ACME3 " {
		t.Errorf("new creator written %q, want even-length %q", raw, "ACME3 ")
	}
	got := ds.PrivateCreators()
	want := map[tag.Tag]string{tag.New(0x0029, 0x0010): "ACME3", tag.New(0x0029, 0x0042): "ACME 1"}
	if len(got) != len(want) {
		t.Fatalf("creators %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("creator %s: %q, want %q", k, got[k], v)
		}
	}
}
