package multiframe

import (
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// Referential integrity in a view (PS3.4 C.3.5): "If the new Composite
// Instance contains references to another entity for the same Patient ...
// and the target of those references is also converted, then the
// references shall be changed to refer to the converted entity", and an
// instance that is not an image but refers to a converted one is itself
// converted: "The new Composite Instance shall be an instance of the same
// SOP Class as the source Composite Instance. The new Composite Instance
// shall contain references to the source Instances from which it was
// converted, encoded in the Conversion Source Attributes Sequence
// (0020,9172) in the SOP Common Module."

var tagRefFrameNumber = tag.New(0x0008, 0x1160)

// target is what a reference to a converted instance becomes.
type target struct {
	// uids are the instances it becomes: one for a Classic image made part
	// of an enhanced one, or for an instance whose references were
	// updated; one per frame for an enhanced image made Classic images.
	uids   []string
	class  string
	series string
	// frame is the frame of uids[0] the source became, for a Classic image
	// made a frame of an enhanced image; 0 otherwise.
	frame int
}

// referenceUpdater rewrites references to converted instances.
type referenceUpdater struct {
	view      View
	instances map[string]target
	series    map[string]string
}

// updateReferences gives res the instances that refer to an instance res
// converted, or to one updated so, each as a new instance whose references
// are to what replaced their targets, until no instance refers to one (C.3.5:
// "Instances that contain references to the SOP Instance UIDs or Series
// Instance UIDs corresponding to either the converted single frame images,
// or other instances with such references"). The UIDs are derived, so the
// same set gives the same instances.
func updateReferences(originals []*dataset.Dataset, res *ViewResult, view View, opts Options) error {
	if len(res.Conversions) == 0 {
		return nil
	}
	byUID := map[string]*dataset.Dataset{}
	for _, ds := range res.Instances {
		byUID[ds.TextOrEmpty(tagSOPInstanceUID)] = ds
	}
	u := &referenceUpdater{view: view, instances: map[string]target{}, series: map[string]string{}}
	made := map[string]bool{}
	for _, c := range res.Conversions {
		for _, r := range c.Results {
			made[r] = true
		}
		first := byUID[c.Results[0]]
		if first == nil {
			continue
		}
		class, series := first.TextOrEmpty(tagSOPClassUID), first.TextOrEmpty(tagSeriesInstanceUID)
		if len(c.Sources) == 1 {
			u.instances[c.Sources[0]] = target{uids: c.Results, class: class, series: series}
		} else {
			for f, s := range c.Sources {
				u.instances[s] = target{uids: c.Results, class: class, series: series, frame: f + 1}
			}
		}
	}
	// A series is replaced where everything of it in the set was converted.
	u.mapSeries(originals)

	for range res.Instances {
		changed := false
		for i, ds := range res.Instances {
			sop := ds.TextOrEmpty(tagSOPInstanceUID)
			if made[sop] || !u.refersIn(ds, true) {
				continue
			}
			out, err := u.update(ds, opts)
			if err != nil {
				res.Unconverted = append(res.Unconverted, Unconverted{[]string{sop}, err})
				continue
			}
			newUID := out.TextOrEmpty(tagSOPInstanceUID)
			res.Instances[i] = out
			made[newUID] = true
			res.Conversions = append(res.Conversions, Conversion{Sources: []string{sop}, Results: []string{newUID}})
			u.instances[sop] = target{uids: []string{newUID}, class: out.TextOrEmpty(tagSOPClassUID),
				series: out.TextOrEmpty(tagSeriesInstanceUID)}
			changed = true
		}
		if !changed {
			break
		}
		u.mapSeries(originals)
	}
	return nil
}

// mapSeries maps each series of the set given every one of whose instances
// was replaced to the series of what replaced them, when that is one series.
func (u *referenceUpdater) mapSeries(originals []*dataset.Dataset) {
	type replaced struct {
		by    string
		whole bool
	}
	series := map[string]*replaced{}
	var order []string
	for _, ds := range originals {
		s := ds.TextOrEmpty(tagSeriesInstanceUID)
		r := series[s]
		if r == nil {
			r = &replaced{whole: true}
			series[s] = r
			order = append(order, s)
		}
		t, ok := u.instances[ds.TextOrEmpty(tagSOPInstanceUID)]
		switch {
		case !ok:
			r.whole = false
		case r.by == "":
			r.by = t.series
		case r.by != t.series:
			r.whole = false
		}
	}
	for _, s := range order {
		if r := series[s]; r.whole && r.by != "" && r.by != s {
			u.series[s] = r.by
		}
	}
}

// refersIn reports whether ds refers to an instance or series that was
// replaced. At the top level its own identity is not a reference.
func (u *referenceUpdater) refersIn(ds *dataset.Dataset, top bool) bool {
	for _, e := range ds.GetAll() {
		t, ok := e.Tag()
		if !ok || t == tagConversionSource || (top && ownIdentity(t)) {
			continue
		}
		switch e.GetVR() {
		case dataelem.SQ:
			for _, item := range items(e) {
				if u.refersIn(item, false) {
					return true
				}
			}
		case dataelem.UI:
			for _, v := range uidValues(e) {
				if _, ok := u.instances[v]; ok {
					return true
				}
				if _, ok := u.series[v]; ok {
					return true
				}
			}
		}
	}
	return false
}

// ownIdentity are the top-level attributes that say what an instance is,
// not what it refers to.
func ownIdentity(t tag.Tag) bool {
	switch t {
	case tagSOPClassUID, tagSOPInstanceUID, tagSeriesInstanceUID, tagStudyInstanceUID, tagFrameOfReference:
		return true
	}
	return t.Group() == 0x0002
}

// update is the new instance of ds with its references rewritten.
func (u *referenceUpdater) update(ds *dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	out := ds.Clone()
	if err := u.rewrite(out, true); err != nil {
		return nil, err
	}
	sop, class := ds.TextOrEmpty(tagSOPInstanceUID), ds.TextOrEmpty(tagSOPClassUID)
	newUID := uid.Derive("go-dicom updated references instance", sop, u.view.String())
	newSeries := uid.Derive("go-dicom updated references series", ds.TextOrEmpty(tagSeriesInstanceUID), u.view.String())
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, uidValue(newUID)),
		dataelem.NewDataElement(tagSeriesInstanceUID, dataelem.UI, uidValue(newSeries)),
	} {
		out.Remove(e.MustTag())
		if err := add(out, e); err != nil {
			return nil, err
		}
	}
	item := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, uidValue(class)),
		dataelem.NewDataElement(tagRefSOPInstance, dataelem.UI, uidValue(sop)),
	} {
		if err := add(item, e); err != nil {
			return nil, err
		}
	}
	source, err := seq(tagConversionSource, item)
	if err != nil {
		return nil, err
	}
	out.Remove(tagConversionSource)
	if err := add(out, source); err != nil {
		return nil, err
	}
	if err := appendEquipment(out, opts, updatedReferences); err != nil {
		return nil, err
	}
	return out, nil
}

// rewrite changes the references of ds in place.
func (u *referenceUpdater) rewrite(ds *dataset.Dataset, top bool) error {
	for _, e := range ds.GetAll() {
		t, ok := e.Tag()
		if !ok || t == tagConversionSource || (top && ownIdentity(t)) {
			continue
		}
		switch e.GetVR() {
		case dataelem.SQ:
			var rewritten []*dataset.Dataset
			for _, item := range items(e) {
				replaced, err := u.item(item)
				if err != nil {
					return err
				}
				rewritten = append(rewritten, replaced...)
			}
			s, err := seq(t, rewritten...)
			if err != nil {
				return err
			}
			ds.Remove(t)
			if err := add(ds, s); err != nil {
				return err
			}
		case dataelem.UI:
			values := uidValues(e)
			changed := false
			for i, v := range values {
				if r, ok := u.instances[v]; ok {
					values[i], changed = r.uids[0], true
				} else if r, ok := u.series[v]; ok {
					values[i], changed = r, true
				}
			}
			if changed {
				ds.Remove(t)
				if err := add(ds, dataelem.NewDataElement(t, dataelem.UI, uidValue(strings.Join(values, `\`)))); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// item is what a sequence item becomes. One that refers by Referenced SOP
// Instance UID to an enhanced image made Classic images becomes an item for
// each frame it names (Referenced Frame Number), or for every frame when it
// names none, each referring to that frame's image; one that refers to a
// Classic image made a frame refers to the enhanced image and names the
// frame. Referenced SOP Class UID follows the instance (C.3.5: "as will the
// SOP Class UID of the referenced instance, if that has changed").
func (u *referenceUpdater) item(item *dataset.Dataset) ([]*dataset.Dataset, error) {
	r, ok := u.instances[item.TextOrEmpty(tagRefSOPInstance)]
	if !ok {
		return []*dataset.Dataset{item}, u.rewrite(item, false)
	}
	var out []*dataset.Dataset
	switch {
	case len(r.uids) > 1:
		frames := frameNumbers(item)
		if len(frames) == 0 {
			for f := range r.uids {
				frames = append(frames, f+1)
			}
		}
		for _, f := range frames {
			if f < 1 || f > len(r.uids) {
				continue
			}
			c := item.Clone()
			c.Remove(tagRefFrameNumber)
			if err := u.refer(c, r.uids[f-1], r.class); err != nil {
				return nil, err
			}
			out = append(out, c)
		}
	default:
		c := item.Clone()
		if r.frame > 0 {
			c.Remove(tagRefFrameNumber)
			if err := add(c, text(tagRefFrameNumber, dataelem.IS, strconv.Itoa(r.frame))); err != nil {
				return nil, err
			}
		}
		if err := u.refer(c, r.uids[0], r.class); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// refer points an item at an instance, and rewrites the rest of it.
func (u *referenceUpdater) refer(item *dataset.Dataset, sop, class string) error {
	item.Remove(tagRefSOPInstance)
	if err := add(item, dataelem.NewDataElement(tagRefSOPInstance, dataelem.UI, uidValue(sop))); err != nil {
		return err
	}
	if item.Contains(tagRefSOPClass) {
		item.Remove(tagRefSOPClass)
		if err := add(item, dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, uidValue(class))); err != nil {
			return err
		}
	}
	return u.rewrite(item, false)
}

// items are the data set items of a sequence element.
func items(e *dataelem.DataElement) []*dataset.Dataset {
	s, ok := e.GetValue().(*sequence.Sequence)
	if !ok || s == nil {
		return nil
	}
	var out []*dataset.Dataset
	for _, it := range s.Items() {
		if ds, ok := it.(*dataset.Dataset); ok {
			out = append(out, ds)
		}
	}
	return out
}

// uidValues are the values of a UI element, padding removed.
func uidValues(e *dataelem.DataElement) []string {
	var raw string
	switch v := e.GetValue().(type) {
	case string:
		raw = v
	case []byte:
		raw = string(v)
	default:
		return nil
	}
	raw = strings.TrimRight(raw, "\x00 ")
	if raw == "" {
		return nil
	}
	values := strings.Split(raw, `\`)
	for i, v := range values {
		values[i] = strings.TrimSpace(strings.TrimRight(v, "\x00"))
	}
	return values
}

// frameNumbers are an item's Referenced Frame Numbers.
func frameNumbers(item *dataset.Dataset) []int {
	var out []int
	for _, v := range strings.Split(item.TextOrEmpty(tagRefFrameNumber), `\`) {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			out = append(out, n)
		}
	}
	return out
}
