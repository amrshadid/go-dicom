package multiframe_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// presentationState is a Grayscale Softcopy Presentation State that refers,
// in Referenced Series Sequence, to the images given, each item naming the
// frames given for it.
func presentationState(t testing.TB, uidOf string, series string, refs map[string]string, frames map[string]string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	add := func(to *dataset.Dataset, g, e uint16, vr dataelem.VR, v any) {
		if err := to.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)); err != nil {
			t.Fatal(err)
		}
	}
	add(ds, 0x0008, 0x0016, dataelem.UI, "1.2.840.10008.5.1.4.1.1.11.1")
	add(ds, 0x0008, 0x0018, dataelem.UI, uidOf)
	add(ds, 0x0020, 0x000D, dataelem.UI, "1.2.826.0.1.3680043.10.511.2")
	add(ds, 0x0020, 0x000E, dataelem.UI, "1.2.826.0.1.3680043.10.511.3.9")
	add(ds, 0x0010, 0x0020, dataelem.LO, "P1")
	images := sequence.New()
	for sop, class := range refs {
		item := dataset.NewDataset()
		add(item, 0x0008, 0x1150, dataelem.UI, class)
		add(item, 0x0008, 0x1155, dataelem.UI, sop)
		if f := frames[sop]; f != "" {
			add(item, 0x0008, 0x1160, dataelem.IS, f)
		}
		_ = images.Append(item)
	}
	seriesItem := dataset.NewDataset()
	add(seriesItem, 0x0020, 0x000E, dataelem.UI, series)
	add(seriesItem, 0x0008, 0x1140, dataelem.SQ, images)
	add(ds, 0x0008, 0x1115, dataelem.SQ, sequence.NewFromItems(seriesItem))
	return ds
}

// TestViewKeepsReferences: PS3.4 C.3.5 requires an instance that refers to
// a converted image to be in the view as a new instance of its class whose
// references are to the converted image, naming the frame, with a
// Conversion Source Attributes Sequence and the converter in Contributing
// Equipment Sequence; and the way back to Classic to refer to each frame's
// image.
func TestViewKeepsReferences(t *testing.T) {
	var set []*dataset.Dataset
	refs := map[string]string{}
	for i := 0; i < 3; i++ {
		ct := ctImage(t, i+1, float64(i)*2.5)
		set = append(set, ct)
		if i > 0 {
			refs[get(ct, 0x0008, 0x0018)] = get(ct, 0x0008, 0x0016)
		}
	}
	ps := presentationState(t, "1.2.826.0.1.3680043.10.511.9.1", get(set[0], 0x0020, 0x000E), refs, nil)
	set = append(set, ps)
	untouched := presentationState(t, "1.2.826.0.1.3680043.10.511.9.2", "1.2.3.4", map[string]string{"1.2.3.5": "1.2.3.6"}, nil)
	set = append(set, untouched)

	enh, err := multiframe.ApplyView(set, multiframe.EnhancedView, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(enh.Instances) != 3 || len(enh.Conversions) != 2 {
		t.Fatalf("the enhanced view has %d instances and %d conversions", len(enh.Instances), len(enh.Conversions))
	}
	image, updated := enh.Instances[0], enh.Instances[1]
	if enh.Instances[2] != untouched {
		t.Errorf("an instance that refers to nothing converted was changed")
	}
	if get(updated, 0x0008, 0x0018) == get(ps, 0x0008, 0x0018) || get(updated, 0x0020, 0x000E) == get(ps, 0x0020, 0x000E) ||
		get(updated, 0x0008, 0x0016) != get(ps, 0x0008, 0x0016) {
		t.Errorf("the updated presentation state is not a new instance of its class in a new series")
	}
	if c := enh.Conversions[1]; len(c.Sources) != 1 || c.Sources[0] != get(ps, 0x0008, 0x0018) || c.Results[0] != get(updated, 0x0008, 0x0018) {
		t.Errorf("conversion %+v", c)
	}
	source := items(t, updated, 0x0020, 0x9172)
	if len(source) != 1 || get(source[0], 0x0008, 0x1155) != get(ps, 0x0008, 0x0018) {
		t.Errorf("Conversion Source Attributes Sequence %v", source)
	}
	equipment := items(t, updated, 0x0018, 0xA001)
	if len(equipment) != 1 || get(equipment[0], 0x0018, 0xA003) != "Updated UID references during Legacy Enhanced Classic conversion" ||
		get(items(t, equipment[0], 0x0040, 0xA170)[0], 0x0008, 0x0100) != "109106" {
		t.Errorf("Contributing Equipment Sequence %v", equipment)
	}
	seriesItem := items(t, updated, 0x0008, 0x1115)[0]
	if get(seriesItem, 0x0020, 0x000E) != get(image, 0x0020, 0x000E) {
		t.Errorf("Referenced Series Sequence names %s, not the enhanced image's series", get(seriesItem, 0x0020, 0x000E))
	}
	frames := map[string]bool{}
	for _, item := range items(t, seriesItem, 0x0008, 0x1140) {
		if get(item, 0x0008, 0x1155) != get(image, 0x0008, 0x0018) || get(item, 0x0008, 0x1150) != get(image, 0x0008, 0x0016) {
			t.Errorf("a reference is to %s %s, not the enhanced image", get(item, 0x0008, 0x1150), get(item, 0x0008, 0x1155))
		}
		frames[get(item, 0x0008, 0x1160)] = true
	}
	if len(frames) != 2 || !frames["2"] || !frames["3"] {
		t.Errorf("the references name frames %v, want 2 and 3", frames)
	}
	if ce := items(t, image, 0x0018, 0xA001); get(ce[0], 0x0018, 0xA003) != "Legacy Enhanced Image created from Classic Images" {
		t.Errorf("the enhanced image's Contribution Description is %q", get(ce[0], 0x0018, 0xA003))
	}
	again, err := multiframe.ApplyView(set, multiframe.EnhancedView, multiframe.Options{})
	if err != nil || get(again.Instances[1], 0x0008, 0x0018) != get(updated, 0x0008, 0x0018) {
		t.Errorf("the updated instance's UID is not repeatable")
	}

	// Back to Classic: a reference naming frames 2 and 3 of the enhanced
	// image is one to each of those frames' images, and one naming no
	// frame is one to every frame's.
	back := presentationState(t, "1.2.826.0.1.3680043.10.511.9.3", get(image, 0x0020, 0x000E),
		map[string]string{get(image, 0x0008, 0x0018): get(image, 0x0008, 0x0016)}, nil)
	classic, err := multiframe.ApplyView([]*dataset.Dataset{image, updated, back}, multiframe.ClassicView, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(classic.Instances) != 5 {
		t.Fatalf("the classic view has %d instances", len(classic.Instances))
	}
	images := map[string]bool{}
	for _, ds := range classic.Instances[:3] {
		images[get(ds, 0x0008, 0x0018)] = true
	}
	for i, want := range []int{2, 3} {
		ps := classic.Instances[i+3]
		var named []*dataset.Dataset
		for _, s := range items(t, ps, 0x0008, 0x1115) {
			named = append(named, items(t, s, 0x0008, 0x1140)...)
		}
		if len(named) != want {
			t.Errorf("presentation state %d refers to %d images, want %d", i+1, len(named), want)
		}
		for _, item := range named {
			if !images[get(item, 0x0008, 0x1155)] || get(item, 0x0008, 0x1160) != "" ||
				get(item, 0x0008, 0x1150) != multiframe.CT.ClassicSOPClass() {
				t.Errorf("presentation state %d: a reference to %s frame %q", i+1, get(item, 0x0008, 0x1155), get(item, 0x0008, 0x1160))
			}
		}
	}
	if ce := items(t, classic.Instances[0], 0x0018, 0xA001); get(ce[len(ce)-1], 0x0018, 0xA003) != "Classic Image created from Enhanced Image" {
		t.Errorf("the classic image's Contribution Description is %q", get(ce[len(ce)-1], 0x0018, 0xA003))
	}
}
