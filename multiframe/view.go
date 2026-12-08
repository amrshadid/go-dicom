package multiframe

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// View is the Query/Retrieve View (0008,0053) a request names (PS3.4
// C.4.1.2.2.2, C.4.2.2.2.2, C.4.3.2.2.2): the form in which an archive presents
// the CT, MR and PET images it holds.
type View int

const (
	// DefaultView is a request with no Query/Retrieve View: the instances as the
	// archive received them.
	DefaultView View = iota
	// ClassicView is "CLASSIC": Classic single-frame images, converted from any
	// enhanced multi-frame image the archive holds.
	ClassicView
	// EnhancedView is "ENHANCED": enhanced multi-frame images, converted from the
	// Classic single-frame images of each series.
	EnhancedView
)

// ParseView reads the Value of Query/Retrieve View (0008,0053): "CLASSIC",
// "ENHANCED", or empty for the default view.
func ParseView(value string) (View, error) {
	switch strings.TrimSpace(value) {
	case "":
		return DefaultView, nil
	case "CLASSIC":
		return ClassicView, nil
	case "ENHANCED":
		return EnhancedView, nil
	}
	return DefaultView, fmt.Errorf("multiframe: Query/Retrieve View (0008,0053) %q is neither CLASSIC nor ENHANCED (PS3.4 C.4.1.2.2.2)", value)
}

// String is the Value of Query/Retrieve View, "" for the default view.
func (v View) String() string {
	switch v {
	case ClassicView:
		return "CLASSIC"
	case EnhancedView:
		return "ENHANCED"
	}
	return ""
}

// Conversion records one conversion a view made: the SOP Instance UIDs of the
// instances it was made from and of those it made, which a caller needs to
// keep references between instances intact (PS3.4 C.3.5, "All instances for a
// Patient known to the SCP shall be converted as necessary to maintain
// referential integrity").
type Conversion struct {
	Sources, Results []string
}

// Unconverted is a set of instances a view could not convert, with the reason.
// They are in the view as they were received, which is what C.3.5 says of
// instances that do not need conversion.
type Unconverted struct {
	SOPInstanceUIDs []string
	Reason          error
}

// ViewResult is a stored set as one view presents it.
type ViewResult struct {
	// Instances are the instances of the view, in the order of the set: a
	// converted instance is where the first instance it replaces was.
	Instances   []*dataset.Dataset
	Conversions []Conversion
	Unconverted []Unconverted
}

// defaultEquipment is the Contributing Equipment Sequence item of a view's
// conversions when Options names none: C.3.5 requires one.
var defaultEquipment = Equipment{Manufacturer: "go-dicom", ModelName: "go-dicom"}

// ApplyView presents a set of instances in a view (PS3.4 C.3.5). For Classic,
// each enhanced or Legacy Converted CT, MR or PET image becomes one Classic
// image for each frame (ToClassic); for Enhanced, the Classic CT, MR and PET
// images of each series become one Legacy Converted Enhanced image (ToEnhanced),
// in the order of their Instance Number. Other instances are in the view as they
// are, and so is any set that cannot be converted, named in Unconverted. The
// instances given are not changed.
//
// The conversion is deterministic: the same instances give the same UIDs and
// the same attributes, as C.3.5 requires, so a C-FIND and the C-MOVE after it
// agree on what each instance is. Every converted instance has a Contributing
// Equipment Sequence item for the conversion (Options.Equipment, or this
// package's), and a new Contribution DateTime only if Options gives a time.
//
// An instance of the set that refers to a converted one (a presentation
// state, a structured report, a key object selection), or to one so updated,
// is in the view as a new instance of its SOP class, its references changed to
// what replaced their targets, as C.3.5 requires to keep referential
// integrity: a reference to an enhanced image made Classic images becomes one
// to the image of each frame it names (Referenced Frame Number), or of every
// frame; one to a Classic image made a frame becomes one to the enhanced image
// naming the frame; Referenced SOP Class UID follows; a Series Instance UID
// all of whose instances were replaced by one series becomes that series. The
// new instance has a derived SOP Instance UID and Series Instance UID, a
// Conversion Source Attributes Sequence (0020,9172) naming the instance, and
// a Contributing Equipment item "Updated UID references during Legacy
// Enhanced Classic conversion". Conversions lists these too. References are
// changed only within the set given, which should hold every instance of the
// Patient (C.3.5: "within the scope of the same Patient").
func ApplyView(instances []*dataset.Dataset, view View, opts Options) (*ViewResult, error) {
	res := &ViewResult{}
	if opts.Equipment == nil {
		eq := defaultEquipment
		opts.Equipment = &eq
	}
	switch view {
	case DefaultView:
		res.Instances = append(res.Instances, instances...)
	case ClassicView:
		for _, ds := range instances {
			if ds == nil {
				return nil, fmt.Errorf("multiframe: a nil instance in the set")
			}
			if _, ok := EnhancedKind(ds.TextOrEmpty(tagSOPClassUID)); !ok {
				res.Instances = append(res.Instances, ds)
				continue
			}
			c, err := ToClassic(ds, opts)
			if err != nil {
				res.Instances = append(res.Instances, ds)
				res.Unconverted = append(res.Unconverted, Unconverted{[]string{ds.TextOrEmpty(tagSOPInstanceUID)}, err})
				continue
			}
			res.Instances = append(res.Instances, c.Instances...)
			conv := Conversion{Sources: []string{ds.TextOrEmpty(tagSOPInstanceUID)}}
			for _, r := range c.Instances {
				conv.Results = append(conv.Results, r.TextOrEmpty(tagSOPInstanceUID))
			}
			res.Conversions = append(res.Conversions, conv)
		}
	case EnhancedView:
		enhanced, err := applyEnhanced(instances, opts)
		if err != nil {
			return nil, err
		}
		res = enhanced
	default:
		return nil, fmt.Errorf("multiframe: unknown view %d", int(view))
	}
	if err := updateReferences(instances, res, view, opts); err != nil {
		return nil, err
	}
	return res, nil
}

// applyEnhanced is ApplyView for Enhanced.
func applyEnhanced(instances []*dataset.Dataset, opts Options) (*ViewResult, error) {
	type key struct{ class, series string }
	groups := map[key][]int{}
	var order []key
	for i, ds := range instances {
		if ds == nil {
			return nil, fmt.Errorf("multiframe: a nil instance in the set")
		}
		class := ds.TextOrEmpty(tagSOPClassUID)
		if _, ok := ClassicKind(class); !ok {
			continue
		}
		k := key{class, ds.TextOrEmpty(tagSeriesInstanceUID)}
		if _, seen := groups[k]; !seen {
			order = append(order, k)
		}
		groups[k] = append(groups[k], i)
	}
	replaced := map[int]*dataset.Dataset{} // first member's index -> its conversion
	removed := map[int]bool{}
	res := &ViewResult{}
	for _, k := range order {
		members := groups[k]
		sort.SliceStable(members, func(a, b int) bool {
			ia, ib := instanceNumber(instances[members[a]]), instanceNumber(instances[members[b]])
			if ia != ib {
				return ia < ib
			}
			return instances[members[a]].TextOrEmpty(tagSOPInstanceUID) < instances[members[b]].TextOrEmpty(tagSOPInstanceUID)
		})
		set := make([]*dataset.Dataset, len(members))
		uids := make([]string, len(members))
		for j, i := range members {
			set[j], uids[j] = instances[i], instances[i].TextOrEmpty(tagSOPInstanceUID)
		}
		out, err := ToEnhanced(set, opts)
		if err != nil {
			res.Unconverted = append(res.Unconverted, Unconverted{uids, err})
			continue
		}
		first := members[0]
		for _, i := range members {
			if i < first {
				first = i
			}
			removed[i] = true
		}
		replaced[first] = out
		res.Conversions = append(res.Conversions, Conversion{Sources: uids, Results: []string{out.TextOrEmpty(tagSOPInstanceUID)}})
	}
	for i, ds := range instances {
		if out, ok := replaced[i]; ok {
			res.Instances = append(res.Instances, out)
		}
		if !removed[i] {
			res.Instances = append(res.Instances, ds)
		}
	}
	return res, nil
}

// instanceNumber is an image's Instance Number, as a number; an image without
// one sorts first.
func instanceNumber(ds *dataset.Dataset) int {
	n, err := strconv.Atoi(strings.TrimSpace(ds.TextOrEmpty(tagInstanceNumber)))
	if err != nil {
		return -1 << 31
	}
	return n
}
