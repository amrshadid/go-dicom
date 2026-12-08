package multiframe

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/validate"
)

// Options say how a conversion names and signs what it makes.
type Options struct {
	// SOPInstanceUID and SeriesInstanceUID name the instance ToEnhanced makes,
	// and the series of the images ToClassic makes. When they are empty the
	// UIDs are derived from the UIDs of what is converted (uid.Derive), so
	// that converting the same instances again gives the same UIDs, as PS3.4
	// C.3.5 requires of an archive's converted instances.
	SOPInstanceUID    string
	SeriesInstanceUID string

	// ReuseSourceUIDs is for ToClassic: the images take the SOP Instance UIDs
	// of the Classic images an enhanced image was converted from (its Image
	// Frame Conversion Source Macro names them) and their Series Instance UID
	// (the Unassigned Converted Attributes keep it), where the instance records
	// them. Without it the images are new instances with derived UIDs.
	ReuseSourceUIDs bool

	// Equipment, when it is set, is appended to Contributing Equipment
	// Sequence (0018,A001) of what is made, as PS3.4 C.3.5 requires of an
	// instance an archive creates by conversion.
	Equipment *Equipment
	// ContributionTime is the Contribution DateTime of that item; it is left
	// out when zero, so that a conversion is repeatable.
	ContributionTime time.Time

	// MaxCopiedElements is for ToClassic: the most data elements it copies
	// into the images it makes, the elements of one image times the number of
	// images, since each image repeats the instance's attributes and a Number
	// of Frames the file declares costs that much memory whatever the file
	// holds. Zero is the default, the larger of a million and one for every 16
	// bytes of Pixel Data present; negative is no limit, for a caller that
	// knows its file is real.
	MaxCopiedElements int

	// WithoutPixelData makes everything but the pixels: Pixel Data is not
	// read, and what is made has none. A source's Pixel Data may then be
	// absent, empty, or a dataelem.ValueInFile (a file read with
	// filereader.ReadOptions.SkipBulkData), whose Length counts as the Pixel
	// Data present for the MaxCopiedElements default. Everything else made,
	// the UIDs included, is what the same sources with their pixels make, so
	// a caller can make a view from headers and the pixels of an instance
	// only when it sends that instance. Native Pixel Data left in the file
	// too short for the frames is refused as it would be read; encapsulated
	// Pixel Data is checked only when it is decoded.
	WithoutPixelData bool
}

// pixelDataInFile is the length of an instance's Pixel Data left in its
// file (Options.WithoutPixelData), and whether it was.
func pixelDataInFile(ds *dataset.Dataset) (int64, bool) {
	elem, ok := ds.Get(tagPixelData)
	if !ok {
		return 0, false
	}
	ref, inFile := elem.GetValue().(dataelem.ValueInFile)
	return ref.Length, inFile
}

// checkPixelsInFile refuses native Pixel Data left in the file that is
// shorter than frames of size bytes, as decoding it would.
func checkPixelsInFile(ds *dataset.Dataset, frames, size int) error {
	length, inFile := pixelDataInFile(ds)
	if !inFile || compress.IsEncapsulated(ds.TransferSyntaxUID()) {
		return nil
	}
	if size <= 0 || length/int64(size) < int64(frames) {
		return fmt.Errorf("multiframe: pixel data is %d bytes, fewer than %d frames of %d", length, frames, size)
	}
	return nil
}

// Equipment describes the converting equipment for Contributing Equipment
// Sequence.
type Equipment struct {
	Manufacturer     string
	ModelName        string
	SoftwareVersions string
}

// topLevelOwn are the attributes the conversion writes at the top level of the
// enhanced image itself, so that a Classic image's own value is not copied
// there: it is kept, where it differs, in the Unassigned Converted Attributes
// (PS3.3 C.7.6.16.2.25 "or have their Values changed during conversion", whose
// examples are Series Number and Instance Number).
var topLevelOwn = map[tag.Tag]bool{
	tagSOPClassUID:       true,
	tagSOPInstanceUID:    true,
	tagSeriesInstanceUID: true,
	tagImageType:         true,
	tagInstanceNumber:    true,
	tagContentDate:       true,
	tagContentTime:       true,
	tagNumberOfFrames:    true,
	tagPixelData:         true,
	tagPhotometric:       true,
	tagSmallestPixel:     true,
	tagLargestPixel:      true,
}

// notKept are the Classic attributes the enhanced image does not keep at all:
// the File Meta group, group lengths, what the Image Frame Conversion Source
// Macro carries instead (the SOP Class and Instance UID), and what the new
// pixel data replaces.
func notKept(t tag.Tag) bool {
	switch {
	case t.Group() == 0x0002, t.IsGroupLength():
		return true
	}
	switch t {
	case tagSOPClassUID, tagSOPInstanceUID, tagNumberOfFrames, tagPixelData, tagPhotometric:
		return true
	}
	return false
}

// consistentAttributes must be the same in every image converted: they are
// the ones the Enhanced image states once, for all its frames.
var consistentAttributes = []tag.Tag{
	tagSOPClassUID, tagStudyInstanceUID, tagSeriesInstanceUID, tagFrameOfReference, tagModality,
	tagRows, tagColumns, tagBitsAllocated, tagBitsStored, tagHighBit, tagPixelRepresent,
	tagPhotometric, tagSamplesPerPixel, tagSpecificCharset, tagPatientID, tagPatientName,
	tagPixelPadding,
}

// ToEnhanced converts Classic single-frame CT, MR or PET images of one series
// into one Legacy Converted Enhanced image of the modality (PS3.3 A.70, A.71 and
// A.72), a frame for each image in the order given.
//
// What every frame shares is stated once, in the Shared Functional Groups
// Sequence or at the top level, and what differs is stated per frame (PS3.3
// C.7.6.16). Each Classic attribute goes where the IOD's tables put it: to a
// module of the IOD, to the Functional Group Macro whose table holds it, or, if
// neither does, to the Unassigned Converted Attributes (C.7.6.16.2.25). Image
// Frame Conversion Source names each source image, and the new SOP Instance UID
// is derived from theirs unless Options names one.
//
// MONOCHROME1 images are converted to MONOCHROME2 by inverting the samples, as
// PS3.3 A.70.3.1 requires; an image with a Rescale Slope or Intercept that is
// not the identity cannot be, and is refused. Compressed pixel data is decoded,
// and the result is native (Explicit VR Little Endian). The images are not
// changed.
func ToEnhanced(frames []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	c, err := newEnhancer(frames, opts)
	if err != nil {
		return nil, err
	}
	return c.convert()
}

// enhancer is the state of one ToEnhanced.
type enhancer struct {
	opts   Options
	kind   Kind
	rt     *routing
	n      int
	src    []*dataset.Dataset // the images, as given
	res    []*dataset.Dataset // what of each image is not placed yet
	out    *dataset.Dataset
	shared *dataset.Dataset
	per    []*dataset.Dataset

	invert   bool // MONOCHROME1 source
	signed   bool
	bits     int
	frameFmt [][]string // Frame Type of each frame
}

func newEnhancer(frames []*dataset.Dataset, opts Options) (*enhancer, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("multiframe: no images to convert")
	}
	for i, f := range frames {
		if f == nil {
			return nil, fmt.Errorf("multiframe: image %d is nil", i+1)
		}
	}
	class := frames[0].TextOrEmpty(tagSOPClassUID)
	kind, ok := ClassicKind(class)
	if !ok {
		return nil, fmt.Errorf("multiframe: SOP Class %q is not a Classic CT, MR or PET image", class)
	}
	rt, err := routingFor(kind.LegacyConvertedSOPClass())
	if err != nil {
		return nil, err
	}
	c := &enhancer{opts: opts, kind: kind, rt: rt, n: len(frames), src: frames}
	for i, f := range frames {
		if v, ok := f.Uint(tagNumberOfFrames); ok && v != 1 {
			return nil, fmt.Errorf("multiframe: image %d has %d frames; only single-frame images are converted", i+1, v)
		}
		for _, t := range consistentAttributes {
			if !sameValue(frames[0], f, t) {
				return nil, fmt.Errorf("multiframe: image %d differs from the first in %s %s, which the converted frames share", i+1, t, t.GetName())
			}
		}
		clone := f.Clone()
		c.res = append(c.res, clone)
	}
	if frames[0].TextOrEmpty(tagFrameOfReference) == "" {
		return nil, fmt.Errorf("multiframe: the images have no Frame of Reference UID (0020,0052), which the Legacy Converted Enhanced IODs require (PS3.3 A.70.3)")
	}
	if v, _ := frames[0].Uint(tagSamplesPerPixel); v != 1 {
		return nil, fmt.Errorf("multiframe: Samples per Pixel is %d; the images are not monochrome", v)
	}
	switch strings.TrimSpace(frames[0].TextOrEmpty(tagPhotometric)) {
	case "MONOCHROME2":
	case "MONOCHROME1":
		c.invert = true
	default:
		return nil, fmt.Errorf("multiframe: Photometric Interpretation %q is not monochrome", frames[0].TextOrEmpty(tagPhotometric))
	}
	b, _ := frames[0].Uint(tagBitsStored)
	c.bits = int(b)
	rep, _ := frames[0].Uint(tagPixelRepresent)
	c.signed = rep == 1
	if c.invert {
		for i, r := range c.res {
			if err := c.invertPadding(r); err != nil {
				return nil, fmt.Errorf("multiframe: image %d: %w", i+1, err)
			}
		}
	}
	return c, nil
}

// invertPadding inverts Pixel Padding Value (0028,0120) and Pixel Padding
// Range Limit (0028,0121) of an image whose samples are inverted from
// MONOCHROME1: they are values of the stored samples (PS3.3 C.7.5.1.1.2), and
// left as they were they would mark other samples than the padded ones.
// Inverting both keeps each in its role, the Value the greater of the two for
// MONOCHROME1 and the lesser for MONOCHROME2, as that section asks.
func (c *enhancer) invertPadding(image *dataset.Dataset) error {
	mask := uint32(1)<<uint(c.bits) - 1
	for _, t := range []tag.Tag{tagPixelPadding, tagPixelPaddingLimit} {
		e, ok := image.Get(t)
		if !ok {
			continue
		}
		b, ok := e.Bytes()
		if !ok || len(b) != 2 {
			return fmt.Errorf("%s %s holds %d bytes, not one 16-bit value", t, t.GetName(), len(b))
		}
		v := invertValue(uint32(b[0])|uint32(b[1])<<8, mask, c.signed)
		if err := add(image, dataelem.NewDataElement(t, e.GetVR(), []byte{byte(v), byte(v >> 8)})); err != nil {
			return err
		}
	}
	return nil
}

func (c *enhancer) convert() (*dataset.Dataset, error) {
	c.out = dataset.NewDataset()
	c.shared = dataset.NewDataset()
	c.per = make([]*dataset.Dataset, c.n)
	for i := range c.per {
		c.per[i] = dataset.NewDataset()
	}
	c.frameFmt = make([][]string, c.n)
	for i := range c.frameFmt {
		c.frameFmt[i] = c.frameType(i)
	}
	if err := c.macros(); err != nil {
		return nil, err
	}
	if err := c.topLevel(); err != nil {
		return nil, err
	}
	if err := c.unassigned(); err != nil {
		return nil, err
	}
	if err := c.conversionSource(); err != nil {
		return nil, err
	}
	if err := c.groups(); err != nil {
		return nil, err
	}
	if c.opts.WithoutPixelData {
		if err := c.checkPixels(); err != nil {
			return nil, err
		}
	} else if err := c.pixels(); err != nil {
		return nil, err
	}
	if err := appendEquipment(c.out, c.opts, madeEnhanced); err != nil {
		return nil, err
	}
	c.out.SetTransferSyntaxUID(uid.ExplicitVRLittleEndian().String())
	return c.out, nil
}

// frameType is Frame Type (0008,9007) of frame i, from the image's Image Type
// (0008,0008): its Values 1 and 3, a Value 2 of PRIMARY and a Value 4 of NONE
// for an ORIGINAL image (PS3.3 C.8.16.1).
func (c *enhancer) frameType(i int) []string {
	it := c.src[i].Values(tagImageType)
	v1, v3 := "ORIGINAL", frameTypeFlavorDefault
	if len(it) > 0 && it[0] != "" {
		v1 = it[0]
	}
	if len(it) > 2 && it[2] != "" {
		v3 = it[2]
	}
	v4 := ""
	switch {
	case v1 == "ORIGINAL":
		v4 = frameTypeDerivedContrastNone
	case len(it) > 3:
		v4 = it[3]
	}
	return []string{v1, frameTypePrimary, v3, v4}
}

// volumetric returns the Pixel Presentation, Volumetric Properties and Volume
// Based Calculation Technique of frame i (PS3.3 C.8.16.2).
func (c *enhancer) volumetric(i int) (presentation, properties, calculation string) {
	ft := c.frameFmt[i]
	properties = volumetricVolume
	if localizerFlavors[ft[2]] {
		properties = volumetricSampled
	}
	calculation = volumeCalculationMixed
	if ft[0] == "ORIGINAL" {
		calculation = volumeCalculationNone
	}
	return pixelPresentationMonochrome, properties, calculation
}

// macros builds each Functional Group Macro of the IOD for each frame and
// decides, macro by macro, whether it is shared or per frame.
func (c *enhancer) macros() error {
	for i := range c.rt.macros {
		m := &c.rt.macros[i]
		switch m.wrapper {
		case tagUnassignedShared, tagUnassignedPerFrame, tagConversionSource:
			continue // built last, from what is left over
		}
		parts := make([]*dataset.Dataset, c.n)
		consumed := make([][]tag.Tag, c.n)
		for f := 0; f < c.n; f++ {
			part, used, err := c.macroPart(m, f)
			if err != nil {
				return err
			}
			parts[f], consumed[f] = part, used
		}
		if err := c.place(m, parts, consumed); err != nil {
			return err
		}
	}
	return nil
}

// place puts the parts of a macro into the shared item when they are the same
// for every frame and the IOD lets the macro be shared, and into each frame's
// item otherwise, and takes what they hold out of the attributes not yet placed.
func (c *enhancer) place(m *macro, parts []*dataset.Dataset, consumed [][]tag.Tag) error {
	all := true
	for _, p := range parts {
		all = all && p != nil
	}
	shareable := all && m.Placement != validate.PerFrameOnly
	if shareable {
		for _, p := range parts[1:] {
			if !sameItem(parts[0], p) {
				shareable = false
				break
			}
		}
	}
	for f, p := range parts {
		if p == nil {
			continue
		}
		for _, t := range consumed[f] {
			c.res[f].Remove(t)
		}
		switch {
		case shareable && f == 0:
			if err := copyInto(c.shared, p); err != nil {
				return err
			}
		case shareable:
		default:
			if err := copyInto(c.per[f], p); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyInto adds copies of the elements of src to dst.
func copyInto(dst, src *dataset.Dataset) error {
	for _, e := range frameElements(src) {
		if err := put(dst, e); err != nil {
			return err
		}
	}
	return nil
}

// macroPart is the content of macro m for frame f, as the elements of the
// functional group item: the macro's sequence, holding one item of its
// attributes (or, for a pass-through macro, the sequence itself). It is nil
// when the frame has nothing for the macro, or lacks an attribute the macro
// requires. The second result is the attributes of the Classic image it
// carries.
func (c *enhancer) macroPart(m *macro, f int) (*dataset.Dataset, []tag.Tag, error) {
	res := c.res[f]
	inner := dataset.NewDataset()
	var used []tag.Tag
	take := func(t tag.Tag) error {
		if e, ok := res.Get(t); ok && (m.passThrough || !isEmpty(e)) {
			used = append(used, t)
			return put(inner, e)
		}
		return nil
	}
	mandatory := m.Usage == validate.Mandatory
	if m.passThrough {
		if err := take(m.wrapper); err != nil {
			return nil, nil, err
		}
		if len(used) == 0 {
			return nil, nil, nil
		}
		part := dataset.NewDataset()
		return part, used, copyInto(part, inner)
	}
	for _, t := range m.attributes {
		if c.rt.byTag[t] != m || topLevelOwn[t] {
			continue
		}
		if err := take(t); err != nil {
			return nil, nil, err
		}
	}
	// The macros that need more than the attributes of the same tag.
	handled, err := c.construct(m, f, inner)
	if err != nil {
		return nil, nil, err
	}
	used = append(used, handled...)
	if inner.Length() == 0 && !mandatory {
		return nil, nil, nil
	}
	for _, t := range m.required {
		if !inner.Contains(t) {
			if mandatory {
				return nil, nil, fmt.Errorf("multiframe: image %d has no value for %s %s, which the %s macro requires of every frame (PS3.3 %s)",
					f+1, t, t.GetName(), m.Macro, m.Table)
			}
			return nil, nil, nil
		}
	}
	wrapped, err := seq(m.wrapper, inner)
	if err != nil {
		return nil, nil, err
	}
	part := dataset.NewDataset()
	return part, used, add(part, wrapped)
}

// construct adds to a macro's item the attributes that do not come from an
// attribute of the same tag, and returns the Classic attributes it used.
func (c *enhancer) construct(m *macro, f int, inner *dataset.Dataset) ([]tag.Tag, error) {
	res := c.res[f]
	var used []tag.Tag
	switch m.Macro {
	case "Frame Content":
		for _, r := range renames {
			if r.macro != m.Macro || c.sameForAll(r.classic) {
				continue // the Enhanced image's own module holds it, once
			}
			if e, ok := res.Get(r.classic); ok && !isEmpty(e) {
				used = append(used, r.classic)
				moved, err := carry(e, r.enhanced)
				if err != nil {
					return nil, err
				}
				if err := add(inner, moved); err != nil {
					return nil, err
				}
			}
		}
	case "CT Image Frame Type", "MR Image Frame Type", "PET Frame Type":
		ft := c.frameFmt[f]
		pres, prop, calc := c.volumetric(f)
		for _, e := range []*dataelem.DataElement{
			text(tagFrameType, dataelem.CS, ft...), text(tag.New(0x0008, 0x9205), dataelem.CS, pres),
			text(tag.New(0x0008, 0x9206), dataelem.CS, prop), text(tag.New(0x0008, 0x9207), dataelem.CS, calc),
		} {
			if err := add(inner, e); err != nil {
				return nil, err
			}
		}
	case "Frame VOI LUT":
		if !inner.Contains(tagWindowCenter) && m.Usage == validate.Mandatory {
			// No window: the whole range of the stored values, as the least
			// presumptuous one (a Frame VOI LUT is Type 1 of the CT and PET
			// IODs, PS3.3 A.70.4 and A.72.4).
			width := float64(uint64(1) << uint(c.bits))
			center := width / 2
			if c.signed {
				center = 0
			}
			for _, w := range []struct {
				t tag.Tag
				v float64
			}{{tagWindowCenter, center}, {tagWindowWidth, width}} {
				e, err := decimal(w.t, w.v)
				if err != nil {
					return nil, err
				}
				if err := add(inner, e); err != nil {
					return nil, err
				}
			}
		} else if c.invert {
			if err := c.invertWindow(inner); err != nil {
				return nil, err
			}
		}
	case "Pixel Value Transformation", "CT Pixel Value Transformation":
		haveRescale := inner.Contains(tagRescaleIntercept) || inner.Contains(tagRescaleSlope)
		if !haveRescale && m.Usage != validate.Mandatory {
			break
		}
		if c.invert && (!valueIs(inner, tagRescaleIntercept, 0) || !valueIs(inner, tagRescaleSlope, 1)) {
			return nil, fmt.Errorf("multiframe: image %d is MONOCHROME1 with a Rescale Intercept or Slope that is not 0 and 1; "+
				"it cannot be converted to the MONOCHROME2 the Legacy Converted Enhanced IODs require (PS3.3 A.70.3.1)", f+1)
		}
		defaults := []struct {
			t tag.Tag
			e *dataelem.DataElement
		}{
			{tagRescaleIntercept, text(tagRescaleIntercept, dataelem.DS, "0")},
			{tagRescaleSlope, text(tagRescaleSlope, dataelem.DS, "1")},
			{tagRescaleType, text(tagRescaleType, dataelem.LO, c.rescaleType(f))},
		}
		for _, d := range defaults {
			if !inner.Contains(d.t) {
				if err := add(inner, d.e); err != nil {
					return nil, err
				}
			}
		}
	case "Frame Anatomy":
		region := inner.Contains(tagAnatomicRegionSeq)
		if !region {
			code, ok := codes.BodyPart(res.TextOrEmpty(tagBodyPartExamined))
			if !ok {
				break
			}
			item := dataset.NewDataset()
			for _, e := range []*dataelem.DataElement{
				text(tag.New(0x0008, 0x0100), dataelem.SH, code.Value), text(tag.New(0x0008, 0x0102), dataelem.SH, code.SchemeDesignator),
				text(tag.New(0x0008, 0x0104), dataelem.LO, code.Meaning),
			} {
				if err := add(item, e); err != nil {
					return nil, err
				}
			}
			s, err := seq(tagAnatomicRegionSeq, item)
			if err != nil {
				return nil, err
			}
			if err := add(inner, s); err != nil {
				return nil, err
			}
		}
		lat := strings.TrimSpace(res.TextOrEmpty(tagLaterality))
		if lat != "R" && lat != "L" {
			lat = lateralityUnpaired
		}
		if err := add(inner, text(tag.New(0x0020, 0x9072), dataelem.CS, lat)); err != nil {
			return nil, err
		}
	}
	return used, nil
}

// sameForAll reports whether every image has the same value at t.
func (c *enhancer) sameForAll(t tag.Tag) bool {
	for _, s := range c.src[1:] {
		if !sameValue(c.src[0], s, t) {
			return false
		}
	}
	return true
}

// rescaleType is Rescale Type for frame f when the image gives none.
func (c *enhancer) rescaleType(f int) string {
	if c.kind == CT && c.frameFmt[f][2] != "LOCALIZER" {
		return rescaleTypeHU
	}
	return rescaleTypeUnspecified
}

// valueIs reports whether the number at t of the data set is v (or absent and
// v is the default the attribute would take).
func valueIs(ds *dataset.Dataset, t tag.Tag, v float64) bool {
	s := strings.TrimSpace(ds.TextOrEmpty(t))
	if s == "" {
		return true
	}
	f, err := strconv.ParseFloat(strings.Split(s, `\`)[0], 64)
	return err == nil && f == v
}

// invertWindow changes the window of an item for samples inverted from
// MONOCHROME1 to MONOCHROME2: the center moves to the other side of the range,
// and one more because the linear window is not symmetric about its center
// (PS3.3 C.11.2.1.2).
func (c *enhancer) invertWindow(item *dataset.Dataset) error {
	offset := float64(uint64(1)<<uint(c.bits)) - 1
	if c.signed {
		offset = -1
	}
	vals := item.Values(tagWindowCenter)
	if len(vals) == 0 {
		return nil
	}
	linear := true
	if fn := strings.TrimSpace(item.TextOrEmpty(tagVOILUTFunction)); fn != "" && fn != "LINEAR" {
		linear = false
	}
	out := make([]float64, len(vals))
	for i, v := range vals {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("multiframe: Window Center %q is not a number", v)
		}
		f = offset - f
		if linear {
			f++
		}
		out[i] = f
	}
	e, err := decimal(tagWindowCenter, out...)
	if err != nil {
		return err
	}
	return add(item, e)
}

// topLevel writes the attributes at the top level of the enhanced image: its
// identity, the summary of the frames' types, the attributes of the IOD's
// modules that are the same in every image, and the values the modules
// require that the images do not carry.
func (c *enhancer) topLevel() error {
	first := c.src[0]
	sop := c.opts.SOPInstanceUID
	if sop == "" {
		parts := []string{kindName(c.kind)}
		for _, s := range c.src {
			parts = append(parts, s.TextOrEmpty(tagSOPInstanceUID))
		}
		sop = uid.Derive("go-dicom converted enhanced instance", parts...)
	}
	series := c.opts.SeriesInstanceUID
	if series == "" {
		series = uid.Derive("go-dicom converted enhanced series", first.TextOrEmpty(tagSeriesInstanceUID), kindName(c.kind))
	}
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagSOPClassUID, dataelem.UI, uidValue(c.kind.LegacyConvertedSOPClass())),
		dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, uidValue(sop)),
		dataelem.NewDataElement(tagSeriesInstanceUID, dataelem.UI, uidValue(series)),
		text(tagInstanceNumber, dataelem.IS, "1"),
		text(tagNumberOfFrames, dataelem.IS, strconv.Itoa(c.n)),
		text(tagPhotometric, dataelem.CS, "MONOCHROME2"),
		text(tag.New(0x2050, 0x0020), dataelem.CS, presentationLUTShape),
	} {
		if err := add(c.out, e); err != nil {
			return err
		}
	}
	if err := c.summaries(); err != nil {
		return err
	}
	if err := c.contentDateTime(); err != nil {
		return err
	}
	// The attributes of the IOD's modules that are the same in every image.
	for _, t := range c.moduleAttributes() {
		if topLevelOwn[t] || notKept(t) || c.out.Contains(t) {
			continue
		}
		if !c.presentInAll(t) || !c.sameForAll(t) {
			continue
		}
		if e, ok := c.res[0].Get(t); ok {
			if err := put(c.out, e); err != nil {
				return err
			}
		}
		for _, r := range c.res {
			r.Remove(t)
		}
	}
	// Type 2 of the Acquisition Context Module (PS3.3 C.7.6.14): a Classic
	// image has none.
	if !c.out.Contains(tag.New(0x0040, 0x0555)) {
		s, err := seq(tag.New(0x0040, 0x0555))
		if err != nil {
			return err
		}
		if err := add(c.out, s); err != nil {
			return err
		}
	}
	return nil
}

// moduleAttributes lists, in tag order, the attributes the images have that a
// module of the IOD holds at the top level.
func (c *enhancer) moduleAttributes() []tag.Tag {
	seen := map[tag.Tag]bool{}
	var out []tag.Tag
	for _, r := range c.res {
		for _, e := range frameElements(r) {
			t := e.MustTag()
			if !seen[t] && c.rt.inModule(t) {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (c *enhancer) presentInAll(t tag.Tag) bool {
	for _, r := range c.res {
		if !r.Contains(t) {
			return false
		}
	}
	return true
}

// summaries writes Image Type (0008,0008) and the Pixel Presentation, Volumetric
// Properties and Volume Based Calculation Technique of the Enhanced Image
// Modules: a Value of Frame Type that is the same for every frame is the Value
// of Image Type, and one that is not is MIXED, except Values 2 and 3, which are
// never MIXED and are the most common frame's (PS3.3 C.8.16.1).
func (c *enhancer) summaries() error {
	var types [4][]string
	var pres, prop, calc []string
	for f := 0; f < c.n; f++ {
		for v := 0; v < 4; v++ {
			types[v] = append(types[v], c.frameFmt[f][v])
		}
		p, q, r := c.volumetric(f)
		pres, prop, calc = append(pres, p), append(prop, q), append(calc, r)
	}
	summary := func(values []string, mixedAllowed bool) string {
		if s, ok := unanimous(values); ok {
			return s
		}
		if mixedAllowed {
			return "MIXED"
		}
		return mostCommon(values)
	}
	it := []string{summary(types[0], true), frameTypePrimary, summary(types[2], false), summary(types[3], true)}
	// Content Qualification (0018,9004) is Type 1 of the Enhanced PET and MR Image
	// Modules: the converted content was not produced by the approved hardware and
	// software of an enhanced device, which C.8.16.2.1 says RESEARCH or SERVICE
	// states.
	if c.rt.inModule(tag.New(0x0018, 0x9004)) && !c.out.Contains(tag.New(0x0018, 0x9004)) {
		if err := add(c.out, text(tag.New(0x0018, 0x9004), dataelem.CS, "RESEARCH")); err != nil {
			return err
		}
	}
	for _, e := range []*dataelem.DataElement{
		text(tagImageType, dataelem.CS, it...),
		text(tag.New(0x0008, 0x9205), dataelem.CS, summary(pres, true)),
		text(tag.New(0x0008, 0x9206), dataelem.CS, summary(prop, true)),
		text(tag.New(0x0008, 0x9207), dataelem.CS, summary(calc, true)),
	} {
		if err := add(c.out, e); err != nil {
			return err
		}
	}
	return nil
}

func unanimous(values []string) (string, bool) {
	for _, v := range values[1:] {
		if v != values[0] {
			return "", false
		}
	}
	return values[0], true
}

func mostCommon(values []string) string {
	count := map[string]int{}
	best := values[0]
	for _, v := range values {
		count[v]++
		if count[v] > count[best] {
			best = v
		}
	}
	return best
}

// contentDateTime writes Content Date and Time (0008,0023), (0008,0033), Type 1
// of the Multi-frame Functional Groups Module (PS3.3 C.7.6.16, Table
// C.7.6.16-1): the earliest of the images', or the study's when the images
// have none. The images' own, where one differs from it, are kept in the
// Unassigned Converted Attributes.
//
// A Type 1 attribute is never written empty. The earliest image with a
// Content Date but no Content Time gives its Acquisition Time (0008,0032),
// then its Series Time (0008,0031), then its Study Time (0008,0030); the
// study's date gives the Study Time, then the Series Time, then the
// Acquisition Time, so the time stays as near to the date as the images say.
// With no time at all the conversion is refused.
func (c *enhancer) contentDateTime() error {
	best, bestDate, bestTime, from := "", "", "", c.src[0]
	for _, s := range c.src {
		d, tm := strings.TrimSpace(s.TextOrEmpty(tagContentDate)), strings.TrimSpace(s.TextOrEmpty(tagContentTime))
		if d == "" {
			continue
		}
		if key := d + tm; best == "" || key < best {
			best, bestDate, bestTime, from = key, d, tm, s
		}
	}
	times := []tag.Tag{tagAcquisitionTime, tagSeriesTime, tagStudyTime}
	if best == "" {
		bestDate = strings.TrimSpace(from.TextOrEmpty(tagStudyDate))
		times = []tag.Tag{tagStudyTime, tagSeriesTime, tagAcquisitionTime}
	}
	if bestDate == "" {
		return fmt.Errorf("multiframe: the images have no Content Date (0008,0023) or Study Date (0008,0020), which Content Date of the Multi-frame Functional Groups Module requires")
	}
	for _, t := range times {
		if bestTime != "" {
			break
		}
		bestTime = strings.TrimSpace(from.TextOrEmpty(t))
	}
	if bestTime == "" {
		return fmt.Errorf("multiframe: the images have no Content Time (0008,0033), Acquisition Time (0008,0032), Series Time (0008,0031) or Study Time (0008,0030), which Content Time of the Multi-frame Functional Groups Module requires")
	}
	if err := add(c.out, text(tagContentDate, dataelem.DA, bestDate)); err != nil {
		return err
	}
	if err := add(c.out, text(tagContentTime, dataelem.TM, bestTime)); err != nil {
		return err
	}
	// Where every image's own is what the instance has, nothing is lost by
	// leaving it out of the Unassigned Converted Attributes.
	for _, t := range []tag.Tag{tagContentDate, tagContentTime} {
		own := c.out.Contains(t) && c.sameForAll(t) && c.presentInAll(t)
		if !own {
			continue
		}
		same := true
		want := strings.TrimSpace(c.out.TextOrEmpty(t))
		for _, r := range c.res {
			same = same && strings.TrimSpace(r.TextOrEmpty(t)) == want
		}
		if same {
			for _, r := range c.res {
				r.Remove(t)
			}
		}
	}
	return nil
}

// unassigned moves what is left of the Classic images into the Unassigned
// Converted Attributes (PS3.3 C.7.6.16.2.25): an attribute that every image has
// with the same value into the shared item, and any other attribute into the
// item of each frame that has it.
func (c *enhancer) unassigned() error {
	seen := map[tag.Tag]bool{}
	var tags []tag.Tag
	for _, r := range c.res {
		for _, e := range frameElements(r) {
			if t := e.MustTag(); !seen[t] && !notKept(t) {
				seen[t] = true
				tags = append(tags, t)
			}
		}
	}
	sort.Slice(tags, func(i, j int) bool { return tags[i] < tags[j] })
	shared := dataset.NewDataset()
	per := make([]*dataset.Dataset, c.n)
	for i := range per {
		per[i] = dataset.NewDataset()
	}
	for _, t := range tags {
		if c.invertedAway(t) {
			continue
		}
		if c.presentInAll(t) && c.sameForAll(t) {
			if e, ok := c.res[0].Get(t); ok {
				if err := put(shared, e); err != nil {
					return err
				}
			}
			continue
		}
		for f, r := range c.res {
			if e, ok := r.Get(t); ok {
				if err := put(per[f], e); err != nil {
					return err
				}
				if err := withCreator(per[f], r, t); err != nil {
					return err
				}
			}
		}
	}
	if shared.Length() > 0 {
		s, err := seq(tagUnassignedShared, shared)
		if err != nil {
			return err
		}
		if err := add(c.shared, s); err != nil {
			return err
		}
	}
	for f := range per {
		if per[f].Length() == 0 {
			continue
		}
		s, err := seq(tagUnassignedPerFrame, per[f])
		if err != nil {
			return err
		}
		if err := add(c.per[f], s); err != nil {
			return err
		}
	}
	return nil
}

// withCreator puts the Private Creator of the private attribute t, as image
// has it, into item, if t is a private attribute and the item lacks it: a private
// attribute is only meaningful beside its creator in the same data set (PS3.5
// 7.8.1), and an item that holds a frame's private value while the creator sits
// in the shared item does not have it.
func withCreator(item, image *dataset.Dataset, t tag.Tag) error {
	if t.Group()%2 == 0 || t.Element() < 0x1000 {
		return nil
	}
	creator := tag.New(t.Group(), t.Element()>>8)
	if item.Contains(creator) {
		return nil
	}
	if e, ok := image.Get(creator); ok {
		return put(item, e)
	}
	return nil
}

// invertedAway reports whether an attribute holds values of the samples as they
// were before they were inverted, which are no longer true of the pixels.
func (c *enhancer) invertedAway(t tag.Tag) bool {
	return c.invert && (t == tagSmallestPixel || t == tagLargestPixel)
}

// conversionSource gives each frame its Image Frame Conversion Source: the SOP
// Class and Instance of the Classic image it was converted from (PS3.3
// C.7.6.16.2.25.3).
func (c *enhancer) conversionSource() error {
	for f, s := range c.src {
		item := dataset.NewDataset()
		for _, e := range []*dataelem.DataElement{
			dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, uidValue(s.TextOrEmpty(tagSOPClassUID))),
			dataelem.NewDataElement(tagRefSOPInstance, dataelem.UI, uidValue(s.TextOrEmpty(tagSOPInstanceUID))),
		} {
			if err := add(item, e); err != nil {
				return err
			}
		}
		q, err := seq(tagConversionSource, item)
		if err != nil {
			return err
		}
		if err := add(c.per[f], q); err != nil {
			return err
		}
	}
	return nil
}

// groups writes the Shared and Per-Frame Functional Groups Sequences.
func (c *enhancer) groups() error {
	s, err := seq(tagSharedGroups, c.shared)
	if err != nil {
		return err
	}
	if err := add(c.out, s); err != nil {
		return err
	}
	p, err := seq(tagPerFrameGroups, c.per...)
	if err != nil {
		return err
	}
	return add(c.out, p)
}

// checkPixels is what pixels checks of the images, for
// Options.WithoutPixelData.
func (c *enhancer) checkPixels() error {
	info, err := c.src[0].GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("multiframe: image 1: %w", err)
	}
	for i, s := range c.src {
		if err := checkPixelsInFile(s, 1, info.BytesPerFrame); err != nil {
			return fmt.Errorf("multiframe: image %d: %w", i+1, err)
		}
	}
	return nil
}

// pixels joins the frames' samples, inverted if the images were MONOCHROME1.
func (c *enhancer) pixels() error {
	info, err := c.src[0].GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("multiframe: image 1: %w", err)
	}
	var all []byte
	for i, s := range c.src {
		b, err := s.DecodedPixelData()
		if err != nil {
			return fmt.Errorf("multiframe: image %d: %w", i+1, err)
		}
		if len(b) < info.BytesPerFrame {
			return fmt.Errorf("multiframe: image %d has %d bytes of pixel data, fewer than its %d by %d at %d bits",
				i+1, len(b), info.Rows, info.Columns, info.BitsAllocated)
		}
		b = b[:info.BytesPerFrame]
		if c.invert {
			if b, err = invertSamples(b, info.BitsAllocated, c.bits, c.signed); err != nil {
				return fmt.Errorf("multiframe: image %d: %w", i+1, err)
			}
		}
		all = append(all, b...)
	}
	vr := dataelem.OW
	if info.BitsAllocated <= 8 {
		vr = dataelem.OB
	}
	if len(all)%2 == 1 {
		all = append(all, 0)
	}
	return add(c.out, dataelem.NewDataElement(tagPixelData, vr, all))
}

// invertSamples turns MONOCHROME1 samples into MONOCHROME2 ones: the stored
// value v becomes (2^bitsStored - 1) - v, or -1 - v for two's complement samples,
// as lossless as PS3.3 A.70.3.1 asks. A sample is one, two or four bytes, as
// Bits Allocated says; any other allocation is refused rather than inverted
// in pieces that are not samples.
func invertSamples(b []byte, allocated, stored int, signed bool) ([]byte, error) {
	out := make([]byte, len(b))
	mask := uint32(1)<<uint(stored) - 1
	switch allocated {
	case 8:
		for i, v := range b {
			out[i] = byte(invertValue(uint32(v), mask, signed))
		}
	case 16:
		for i := 0; i+1 < len(b); i += 2 {
			v := binary.LittleEndian.Uint16(b[i:])
			binary.LittleEndian.PutUint16(out[i:], uint16(invertValue(uint32(v), mask, signed)))
		}
	case 32:
		for i := 0; i+3 < len(b); i += 4 {
			binary.LittleEndian.PutUint32(out[i:], invertValue(binary.LittleEndian.Uint32(b[i:]), mask, signed))
		}
	default:
		return nil, fmt.Errorf("MONOCHROME1 samples of %d bits allocated cannot be inverted; 8, 16 and 32 can", allocated)
	}
	return out, nil
}

func invertValue(v, mask uint32, signed bool) uint32 {
	if signed {
		return ^v // -1 - v in two's complement
	}
	return (mask - v&mask) & mask
}

// uidValue pads a UID to even length with a NUL (PS3.5 9.1).
func uidValue(u string) []byte {
	b := []byte(u)
	if len(b)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// kindName is the modality's name, used to tell the UIDs derived for it apart.
func kindName(k Kind) string { return k.String() }
