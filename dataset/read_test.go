package dataset

import (
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

func readerSet(t *testing.T, elems ...*dataelem.DataElement) *Dataset {
	t.Helper()
	ds := NewDataset()
	for _, e := range elems {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

// TestReadersTakeEveryFormOfAValue proves Text, Values and Uint give the same
// answer for a value held as bytes, as a string and as a list of strings.
func TestReadersTakeEveryFormOfAValue(t *testing.T) {
	ct := tag.New(0x0008, 0x0060)
	ps := tag.New(0x0028, 0x0030)
	for name, value := range map[string]any{
		"bytes":  []byte(`0.5\0.25 `),
		"string": `0.5\0.25`,
		"list":   []string{"0.5", "0.25"},
	} {
		ds := readerSet(t, dataelem.NewDataElement(ps, dataelem.DS, value))
		if got := ds.Values(ps); !reflect.DeepEqual(got, []string{"0.5", "0.25"}) {
			t.Errorf("%s: Values = %q", name, got)
		}
		if s, ok := ds.Text(ps); !ok || s != `0.5\0.25` {
			t.Errorf("%s: Text = %q %v", name, s, ok)
		}
	}
	for name, value := range map[string]any{"bytes": []byte("CT"), "string": "CT"} {
		ds := readerSet(t, dataelem.NewDataElement(ct, dataelem.CS, value))
		if s, ok := ds.Text(ct); !ok || s != "CT" {
			t.Errorf("%s: Text = %q %v", name, s, ok)
		}
	}
	empty := NewDataset()
	if _, ok := empty.Text(ct); ok || empty.Values(ct) != nil {
		t.Errorf("an absent element has a text or values")
	}
}

func TestUintReadsAnyVROfANumber(t *testing.T) {
	us, ul, is := tag.New(0x0028, 0x0010), tag.New(0x0020, 0x9057), tag.New(0x0020, 0x0013)
	for name, value := range map[string]any{"bytes": []byte("12 "), "string": "12", "list": []string{"12"}} {
		ds := readerSet(t, dataelem.NewDataElement(is, dataelem.IS, value))
		if n, ok := ds.Uint(is); !ok || n != 12 {
			t.Errorf("IS as %s: Uint = %d %v", name, n, ok)
		}
	}
	ds := readerSet(t,
		dataelem.NewDataElement(us, dataelem.US, []byte{0x34, 0x12}),
		dataelem.NewDataElement(ul, dataelem.UL, []byte{1, 2, 3, 4}),
		dataelem.NewDataElement(tag.New(0x0020, 0x0012), dataelem.IS, "x"))
	if n, ok := ds.Uint(us); !ok || n != 0x1234 {
		t.Errorf("US: %d %v", n, ok)
	}
	if n, ok := ds.Uint(ul); !ok || n != 0x04030201 {
		t.Errorf("UL: %d %v", n, ok)
	}
	if _, ok := ds.Uint(tag.New(0x0020, 0x0012)); ok {
		t.Errorf("a non-number is a number")
	}
	if _, ok := ds.Uint(tag.New(0x0020, 0x0099)); ok {
		t.Errorf("an absent element is a number")
	}
}

func TestItemsFirstItemAndFrameGroup(t *testing.T) {
	group := tag.New(0x0020, 0x9111)
	item := func(v string) *Dataset {
		return readerSet(t, dataelem.NewDataElement(tag.New(0x0020, 0x9157), dataelem.UL, v))
	}
	withGroup := func(items ...*Dataset) *Dataset {
		s := sequence.New()
		for _, it := range items {
			if err := s.Append(it); err != nil {
				t.Fatal(err)
			}
		}
		return readerSet(t, dataelem.NewDataElement(group, dataelem.SQ, s))
	}
	a, b := item("a"), item("b")
	frame, shared := withGroup(a), withGroup(b)
	if got := frame.Items(group); len(got) != 1 || got[0] != a {
		t.Errorf("Items = %v", got)
	}
	if NewDataset().Items(group) != nil {
		t.Errorf("an absent sequence has items")
	}
	if got := withGroup().Items(group); got == nil || len(got) != 0 {
		t.Errorf("an empty sequence is %v", got)
	}
	if frame.FirstItem(group) != a || NewDataset().FirstItem(group) != nil {
		t.Errorf("FirstItem")
	}
	if FrameGroup(frame, shared, group) != a {
		t.Errorf("a frame's own group is not preferred")
	}
	if FrameGroup(NewDataset(), shared, group) != b {
		t.Errorf("the shared group is not the fallback")
	}
	if FrameGroup(NewDataset(), nil, group) != nil {
		t.Errorf("no group is a group")
	}
}
