package multiframe

import (
	"fmt"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// Classic is what ToClassic made.
type Classic struct {
	// Instances are the Classic images, one for each frame, in frame order.
	Instances []*dataset.Dataset
	// Dropped are the attributes of the enhanced instance that have no Classic
	// form and were left out: those of the Functional Group Macros and
	// modules that the Classic IOD does not hold (PS3.3 C.7.6.16.2.25 puts a
	// Classic image's own attributes in the Unassigned Converted Attributes
	// of a Legacy Converted instance, so only a true Enhanced instance loses
	// any).
	Dropped []tag.Tag
}

// synthesizedTop are the top-level attributes of a Legacy Converted Enhanced
// image that ToEnhanced writes for the enhanced form and a Classic image has no
// attribute for: Presentation LUT Shape, and the Pixel Presentation, Volumetric
// Properties and Volume Based Calculation Technique of the Enhanced Image
// Modules (PS3.3 C.8.15.2, C.8.16.2), and Content Qualification (C.8.16.2.1).
var synthesizedTop = map[tag.Tag]bool{
	tag.New(0x2050, 0x0020): true,
	tag.New(0x0008, 0x9205): true,
	tag.New(0x0008, 0x9206): true,
	tag.New(0x0008, 0x9207): true,
	tag.New(0x0018, 0x9004): true,
}

// frameTypeMacros are the macros that describe the type of a frame, which a
// Classic image states as its Image Type.
var frameTypeMacros = map[string]bool{"CT Image Frame Type": true, "MR Image Frame Type": true, "PET Frame Type": true}

// ToClassic converts an enhanced multi-frame CT, MR or PET image, Legacy
// Converted or true Enhanced, into one Classic single-frame image for each
// frame (PS3.4 C.3.5; what dcm4che does with emf2sf).
//
// Each image has the top-level attributes of the instance, the attributes of
// every Functional Group Macro in the Shared and the frame's own Per-Frame
// Functional Groups Sequence, and the attributes of the Unassigned Converted
// Attributes, which a Legacy Converted instance holds because they are the
// Classic image's own: those last come after the others and win over them. A
// macro attribute that differs from the Classic tag (Frame Acquisition Number,
// Frame Type, Frame Laterality) goes back to the Classic attribute.
//
// The images are new instances: their SOP Instance UIDs are derived from the
// instance's and the frame's number, and their series' from the instance's
// series, unless Options says to reuse the UIDs of the images an instance was
// converted from, or names the series. A true Enhanced instance holds
// attributes that have no Classic equivalent (the CT acquisition macros'
// Exposure Time in ms, for one); they are left out and named in Dropped.
func ToClassic(src *dataset.Dataset, opts Options) (*Classic, error) {
	c, err := newClassicConverter(src, opts)
	if err != nil {
		return nil, err
	}
	return c.convert()
}

type classicConverter struct {
	src     *dataset.Dataset
	opts    Options
	kind    Kind
	legacy  bool
	rt      *routing // the enhanced IOD
	cr      *routing // the Classic IOD
	n       int
	shared  *dataset.Dataset
	per     []*dataset.Dataset
	frames  [][]byte
	dropped map[tag.Tag]bool
}

func newClassicConverter(src *dataset.Dataset, opts Options) (*classicConverter, error) {
	if src == nil {
		return nil, fmt.Errorf("multiframe: no instance to convert")
	}
	class := src.TextOrEmpty(tagSOPClassUID)
	kind, ok := EnhancedKind(class)
	if !ok {
		return nil, fmt.Errorf("multiframe: SOP Class %q is not an Enhanced or Legacy Converted Enhanced CT, MR or PET image", class)
	}
	rt, err := routingFor(class)
	if err != nil {
		return nil, err
	}
	cr, err := routingFor(kind.ClassicSOPClass())
	if err != nil {
		return nil, err
	}
	c := &classicConverter{src: src, opts: opts, kind: kind, legacy: class == kind.LegacyConvertedSOPClass(), rt: rt, cr: cr,
		dropped: map[tag.Tag]bool{}}
	n, ok := src.Uint(tagNumberOfFrames)
	if !ok || n == 0 {
		n = 1
	}
	// A count beyond what an int holds (on a 32-bit build) is kept as the
	// largest, which checkWork refuses as more than the data holds.
	c.n = int(min(uint64(n), uint64(math.MaxInt)))
	if g := src.Items(tagSharedGroups); len(g) > 0 {
		c.shared = g[0]
	}
	if per := src.Items(tagPerFrameGroups); len(per) > 0 { // an empty sequence holds no frame's groups
		c.per = per
	}
	if len(c.per) != 0 && len(c.per) != c.n {
		return nil, fmt.Errorf("multiframe: Per-Frame Functional Groups Sequence has %d items for %d frames", len(c.per), c.n)
	}
	if err := c.checkWork(); err != nil {
		return nil, err
	}
	return c, nil
}

// minCopiedElements is the fewest data elements ToClassic is to be stopped at
// (Options.MaxCopiedElements), counted as the elements each image holds times
// the number of images. Every image repeats the instance's top-level
// attributes and the Functional Group Macros, so what the conversion costs
// grows with Number of Frames, not with the size of the file: a 200 kB file of
// one-sample frames declaring a hundred thousand of them took 3.4 GB, some 750
// bytes for each attribute copied. A million is under a gigabyte.
const minCopiedElements = 1_000_000

// pixelBytesPerCopiedElement is how much Pixel Data an instance must hold for
// each attribute it may have copied above minCopiedElements. A real instance
// has frames of at least a few kilobytes against the attributes of one image,
// so one element for 16 bytes (8 kB of frame against some 400 attributes is 20) allows a real file and
// stays proportionate to the file for a hostile one.
const pixelBytesPerCopiedElement = 16

// copiedLimit is the most attributes the conversion copies: the option when it
// is set, else the larger of minCopiedElements and the Pixel Data present over
// pixelBytesPerCopiedElement. Negative is no limit.
func (c *classicConverter) copiedLimit() int64 {
	if c.opts.MaxCopiedElements != 0 {
		return int64(c.opts.MaxCopiedElements)
	}
	limit := int64(minCopiedElements)
	if length, inFile := pixelDataInFile(c.src); inFile {
		limit = max(limit, length/pixelBytesPerCopiedElement)
	} else if pixel, err := c.src.RawPixelData(); err == nil {
		limit = max(limit, int64(len(pixel))/pixelBytesPerCopiedElement)
	}
	return limit
}

// checkWork refuses an instance whose images would repeat more attributes than
// copiedLimit. The frames the Pixel Data cannot hold are refused by
// splitPixels.
func (c *classicConverter) checkWork() error {
	limit := c.copiedLimit()
	if limit < 0 {
		return nil
	}
	perImage := c.src.Length()
	if c.shared != nil {
		perImage += c.shared.Length()
	}
	if len(c.per) > 0 {
		perImage += c.per[0].Length()
	}
	if copied := int64(c.n) * int64(perImage); copied > limit {
		return fmt.Errorf("multiframe: Number of Frames is %d, and %d attributes for each image is %d attributes to copy, more than the %d allowed for the Pixel Data it holds; set Options.MaxCopiedElements to a larger number, or a negative one for no limit, if the instance is real",
			c.n, perImage, copied, limit)
	}
	return nil
}

func (c *classicConverter) convert() (*Classic, error) {
	if err := c.splitPixels(); err != nil {
		return nil, err
	}
	out := &Classic{}
	for f := 0; f < c.n; f++ {
		ds, err := c.frame(f)
		if err != nil {
			return nil, err
		}
		out.Instances = append(out.Instances, ds)
	}
	for t := range c.dropped {
		out.Dropped = append(out.Dropped, t)
	}
	sortTags(out.Dropped)
	return out, nil
}

// splitPixels cuts the pixel data into frames.
func (c *classicConverter) splitPixels() error {
	info, err := c.src.GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("multiframe: %w", err)
	}
	if c.opts.WithoutPixelData {
		return checkPixelsInFile(c.src, c.n, info.BytesPerFrame)
	}
	b, err := c.src.DecodedPixelData()
	if err != nil {
		return fmt.Errorf("multiframe: %w", err)
	}
	size := info.BytesPerFrame
	if size <= 0 || len(b)/size < c.n {
		return fmt.Errorf("multiframe: pixel data is %d bytes, fewer than %d frames of %d", len(b), c.n, size)
	}
	for f := 0; f < c.n; f++ {
		c.frames = append(c.frames, b[f*size:(f+1)*size])
	}
	return nil
}

// droppedTop reports whether an attribute at the top level of the enhanced
// instance has no place in a Classic image.
func (c *classicConverter) droppedTop(t tag.Tag) bool {
	switch t {
	case tagSharedGroups, tagPerFrameGroups, tagNumberOfFrames, tagPixelData, tagSOPClassUID, tagSOPInstanceUID,
		tagImageType, tagInstanceNumber:
		return true // replaced for each image below
	}
	if t.Group() == 0x0002 || t.IsGroupLength() {
		return true
	}
	if c.legacy {
		return synthesizedTop[t]
	}
	if c.cr.inModule(t) {
		return false
	}
	known := c.rt.inModule(t) || c.rt.notCarried[t] || c.rt.byTag[t] != nil
	if known {
		c.dropped[t] = true
	}
	return known
}

// frame builds the Classic image of frame f.
func (c *classicConverter) frame(f int) (*dataset.Dataset, error) {
	out := dataset.NewDataset()
	for _, e := range frameElements(c.src) {
		if t := e.MustTag(); !c.droppedTop(t) {
			if err := put(out, e); err != nil {
				return nil, err
			}
		}
	}
	items := []*dataset.Dataset{c.shared}
	if c.per != nil {
		items = append(items, c.per[f])
	}
	var unassigned []*dataset.Dataset
	frameType := ""
	var source *dataset.Dataset
	for _, item := range items {
		if item == nil {
			continue
		}
		for _, e := range frameElements(item) {
			t := e.MustTag()
			m := c.rt.macroByWrapper(t)
			switch {
			case t == tagUnassignedShared || t == tagUnassignedPerFrame:
				unassigned = append(unassigned, item.Items(t)...)
			case t == tagConversionSource:
				if it := item.Items(t); len(it) > 0 {
					source = it[0]
				}
			case m == nil || m.passThrough:
				if err := put(out, e); err != nil {
					return nil, err
				}
			default:
				for _, inner := range item.Items(t) {
					ft, err := c.flatten(out, m, inner)
					if err != nil {
						return nil, err
					}
					if ft != "" {
						frameType = ft
					}
				}
			}
		}
	}
	// What a Legacy Converted instance kept of the Classic image, over the rest.
	for _, it := range unassigned {
		for _, e := range frameElements(it) {
			if err := put(out, e); err != nil {
				return nil, err
			}
		}
	}
	if !out.Contains(tagImageType) && frameType != "" {
		if err := add(out, text(tagImageType, dataelem.CS, imageTypeOf(frameType)...)); err != nil {
			return nil, err
		}
	}
	if err := c.identify(out, f, source); err != nil {
		return nil, err
	}
	c.derived(out)
	if !c.opts.WithoutPixelData {
		vr := dataelem.OW
		if info, err := c.src.GetPixelDataInfo(); err == nil && info.BitsAllocated <= 8 {
			vr = dataelem.OB
		}
		pixel := c.frames[f]
		if len(pixel)%2 == 1 {
			pixel = append(append([]byte(nil), pixel...), 0)
		}
		if err := add(out, dataelem.NewDataElement(tagPixelData, vr, pixel)); err != nil {
			return nil, err
		}
	}
	if err := appendEquipment(out, c.opts, madeClassic); err != nil {
		return nil, err
	}
	out.SetTransferSyntaxUID(uid.ExplicitVRLittleEndian().String())
	return out, nil
}

// flatten puts the attributes of a macro's item into a Classic image, under
// their Classic tags, and returns Frame Type (0008,9007) as text when the macro
// has it.
func (c *classicConverter) flatten(out *dataset.Dataset, m *macro, inner *dataset.Dataset) (string, error) {
	frameType := ""
	for _, e := range frameElements(inner) {
		t := e.MustTag()
		switch {
		case t == tagFrameType:
			frameType = inner.TextOrEmpty(t)
			continue
		case t == tag.New(0x0020, 0x9072): // Frame Laterality
			if v := strings.TrimSpace(inner.TextOrEmpty(t)); v == "R" || v == "L" {
				if err := add(out, text(tagLaterality, dataelem.CS, v)); err != nil {
					return "", err
				}
			}
			continue
		}
		renamed := false
		for _, r := range renames {
			if r.enhanced == t && r.macro == m.Macro {
				moved, err := carry(e, r.classic)
				if err != nil {
					return "", err
				}
				if err := add(out, moved); err != nil {
					return "", err
				}
				renamed = true
				break
			}
		}
		if renamed {
			continue
		}
		keep := c.legacy && !frameTypeMacros[m.Macro] && m.Macro != "Frame Content" || c.cr.inModule(t)
		if t == tagAnatomicRegionSeq && c.fromBodyPart(out, e) {
			continue // made from Body Part Examined, not the Classic image's
		}
		if !keep {
			if !c.legacy || !synthesizedTop[t] {
				c.dropped[t] = true
			}
			continue
		}
		if err := put(out, e); err != nil {
			return "", err
		}
	}
	return frameType, nil
}

// fromBodyPart reports whether an Anatomic Region Sequence item is the one
// PS3.16 Table L-1 gives for the Body Part Examined of the image, which
// ToEnhanced writes when a Classic image has the Body Part Examined and no
// Anatomic Region.
func (c *classicConverter) fromBodyPart(out *dataset.Dataset, e *dataelem.DataElement) bool {
	code, ok := codes.BodyPart(out.TextOrEmpty(tagBodyPartExamined))
	if !ok {
		return false
	}
	tmp := dataset.NewDataset()
	if err := tmp.Add(e); err != nil {
		return false
	}
	items := tmp.Items(tagAnatomicRegionSeq)
	if len(items) != 1 {
		return false
	}
	return strings.TrimSpace(items[0].TextOrEmpty(tag.New(0x0008, 0x0100))) == code.Value &&
		strings.TrimSpace(items[0].TextOrEmpty(tag.New(0x0008, 0x0102))) == code.SchemeDesignator
}

// imageTypeOf is Image Type of a Classic image from Frame Type: its first three
// Values, and the fourth when it says something.
func imageTypeOf(frameType string) []string {
	v := strings.Split(frameType, `\`)
	for i := range v {
		v[i] = strings.TrimSpace(v[i])
	}
	if len(v) > 3 && v[3] != "" && v[3] != frameTypeDerivedContrastNone {
		return v[:4]
	}
	if len(v) > 3 {
		return v[:3]
	}
	return v
}

// identify gives the Classic image its SOP Class and Instance UID, its Series
// Instance UID and its Instance Number.
func (c *classicConverter) identify(out *dataset.Dataset, f int, source *dataset.Dataset) error {
	sop := uid.Derive("go-dicom converted classic instance", c.src.TextOrEmpty(tagSOPInstanceUID), fmt.Sprint(f+1))
	if c.opts.ReuseSourceUIDs && source != nil {
		if u := strings.TrimSpace(source.TextOrEmpty(tagRefSOPInstance)); u != "" {
			sop = u
		}
	}
	series := c.opts.SeriesInstanceUID
	if series == "" {
		if c.opts.ReuseSourceUIDs && out.Contains(tagSeriesInstanceUID) && out.TextOrEmpty(tagSeriesInstanceUID) != c.src.TextOrEmpty(tagSeriesInstanceUID) {
			series = out.TextOrEmpty(tagSeriesInstanceUID)
		} else {
			series = uid.Derive("go-dicom converted classic series", c.src.TextOrEmpty(tagSeriesInstanceUID))
		}
	}
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagSOPClassUID, dataelem.UI, uidValue(c.kind.ClassicSOPClass())),
		dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, uidValue(sop)),
		dataelem.NewDataElement(tagSeriesInstanceUID, dataelem.UI, uidValue(series)),
	} {
		if err := add(out, e); err != nil {
			return err
		}
	}
	if !out.Contains(tagInstanceNumber) {
		return add(out, text(tagInstanceNumber, dataelem.IS, fmt.Sprint(f+1)))
	}
	return nil
}

// derived removes what only the enhanced form has at the top level: an empty
// Acquisition Context Sequence, which ToEnhanced adds as Type 2.
func (c *classicConverter) derived(out *dataset.Dataset) {
	acq := tag.New(0x0040, 0x0555)
	if e, ok := out.Get(acq); ok && isEmpty(e) && !c.cr.inModule(acq) {
		out.Remove(acq)
	}
}

// sortTags orders tags.
func sortTags(t []tag.Tag) {
	for i := 1; i < len(t); i++ {
		for j := i; j > 0 && t[j] < t[j-1]; j-- {
			t[j], t[j-1] = t[j-1], t[j]
		}
	}
}
