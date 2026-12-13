package dataset

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// The attributes of the Real World Value Mapping Macro (PS3.3 C.7.6.16.2.11,
// Table C.7.6.16-12 and C.7.6.16-12b). The tests check each against the
// generated dictionary by keyword and VR, because the first/last pairs of the
// integer and of the double float form are easy to swap.
var (
	tagRWVMSequence        = tag.New(0x0040, 0x9096) // RealWorldValueMappingSequence
	tagRWVMRefImageSeq     = tag.New(0x0040, 0x9094) // ReferencedImageRealWorldValueMappingSequence
	tagRWVMFirst           = tag.New(0x0040, 0x9216) // RealWorldValueFirstValueMapped (US or SS)
	tagRWVMLast            = tag.New(0x0040, 0x9211) // RealWorldValueLastValueMapped (US or SS)
	tagRWVMFirstDouble     = tag.New(0x0040, 0x9214) // DoubleFloatRealWorldValueFirstValueMapped (FD)
	tagRWVMLastDouble      = tag.New(0x0040, 0x9213) // DoubleFloatRealWorldValueLastValueMapped (FD)
	tagRWVMIntercept       = tag.New(0x0040, 0x9224) // RealWorldValueIntercept (FD)
	tagRWVMSlope           = tag.New(0x0040, 0x9225) // RealWorldValueSlope (FD)
	tagRWVMLUTData         = tag.New(0x0040, 0x9212) // RealWorldValueLUTData (FD)
	tagRWVMLUTLabel        = tag.New(0x0040, 0x9210) // LUTLabel (SH)
	tagRWVMLUTExplanation  = tag.New(0x0028, 0x3003) // LUTExplanation (LO)
	tagRWVMUnits           = tag.New(0x0040, 0x08EA) // MeasurementUnitsCodeSequence
	tagRWVMQuantitySeq     = tag.New(0x0040, 0x9220) // QuantityDefinitionSequence
	tagQuantityConceptName = tag.New(0x0040, 0xA043) // ConceptNameCodeSequence
	tagQuantityConceptCode = tag.New(0x0040, 0xA168) // ConceptCodeSequence
	tagQuantityValueType   = tag.New(0x0040, 0xA040) // ValueType
	tagRWVMSharedGroups    = tag.New(0x5200, 0x9229)
	tagRWVMPerFrameGroups  = tag.New(0x5200, 0x9230)
)

// QuantityCodeName is the concept name of the Quantity Definition item that
// says what quantity a mapping gives: SCT 246205007, "Quantity" (PS3.3
// C.7.6.16.2.11.1, TID 7180 and CID 7180).
var QuantityCodeName = codes.Code{Value: "246205007", SchemeDesignator: "SCT", Meaning: "Quantity"}

// QuantityDefinition is one name and value of a Quantity Definition Sequence
// (0040,9220) item.
type QuantityDefinition struct {
	Name, Value codes.Code
}

// RealWorldValueMapping is one item of a Real World Value Mapping Sequence
// (0040,9096): how stored values become the physical quantity they stand for.
// It is the one reading of that macro: the Parametric Map reader and writer
// (package pmap) and rendering use it, so the first/last pairs and the slope
// are read in one place.
type RealWorldValueMapping struct {
	// Label is LUT Label (0040,9210) and Explanation is LUT Explanation
	// (0028,3003).
	Label, Explanation string
	// Units is the Measurement Units Code Sequence (0040,08EA), UCUM for
	// most quantities.
	Units codes.Code
	// Quantity is the value of the Quantity Definition item named "Quantity"
	// (CID 7180); the zero Code when the mapping has none. Other holds the
	// other items.
	Quantity codes.Code
	Other    []QuantityDefinition
	// First and Last are the first and last stored values mapped. Stored
	// values outside them have no real world value attached. They are read
	// from the double float pair when it is present, else from the integer
	// pair.
	First, Last float64
	// Slope and Intercept give a linear mapping: value = Slope*stored +
	// Intercept. LUT, when not nil, is the real world value of each stored
	// value from First to Last, and the mapping is not linear.
	Slope, Intercept float64
	LUT              []float64
}

// ErrNoRealWorldValueMapping is returned by RealWorldValueMappings when the
// data set holds none for the frame.
var ErrNoRealWorldValueMapping = errors.New("dataset: no Real World Value Mapping Sequence (0040,9096)")

// Apply gives the real world value of a stored value, and false when the
// stored value is outside First to Last (no real world value is attached to it,
// PS3.3 C.7.6.16.2.11.1) or, for a lookup table, when it holds no entry for it.
// A NaN stored value has none.
func (m RealWorldValueMapping) Apply(stored float64) (float64, bool) {
	if math.IsNaN(stored) || stored < m.First || stored > m.Last {
		return 0, false
	}
	if m.LUT != nil {
		i := int(math.Round(stored - m.First))
		if i < 0 || i >= len(m.LUT) {
			return 0, false
		}
		return m.LUT[i], true
	}
	return m.Slope*stored + m.Intercept, true
}

// RealWorldValueMappings returns the Real World Value Mapping items that apply
// to frame f, counted from 0: the Real World Value Mapping Sequence of the
// frame's item of the Per-Frame Functional Groups Sequence, else of the Shared
// Functional Groups Sequence, else, for a data set that is no multi-frame image
// (or a frame below 0), the sequence at the top level. The error is
// ErrNoRealWorldValueMapping when there is none.
func (ds *Dataset) RealWorldValueMappings(f int) ([]RealWorldValueMapping, error) {
	var holder *Dataset
	if f >= 0 {
		var shared *Dataset
		if s := ds.FirstItem(tagRWVMSharedGroups); s != nil {
			shared = s
		}
		var frame *Dataset
		if items := ds.Items(tagRWVMPerFrameGroups); f < len(items) {
			frame = items[f]
		}
		if frame != nil && len(frame.Items(tagRWVMSequence)) > 0 {
			holder = frame
		} else if shared != nil && len(shared.Items(tagRWVMSequence)) > 0 {
			holder = shared
		}
	}
	if holder == nil && len(ds.Items(tagRWVMSequence)) > 0 {
		holder = ds
	}
	if holder == nil {
		return nil, ErrNoRealWorldValueMapping
	}
	return holder.RealWorldValueMappingItems()
}

// ReferencedRealWorldValueMappings reads the Referenced Image Real World Value
// Mapping Sequence (0040,9094) of a Real World Value Mapping instance (PS3.3
// A.46): for each item, the images it refers to and the mappings that apply to
// them.
func (ds *Dataset) ReferencedRealWorldValueMappings() ([]ReferencedMappings, error) {
	var out []ReferencedMappings
	for _, item := range ds.Items(tagRWVMRefImageSeq) {
		var r ReferencedMappings
		for _, ref := range item.Items(tag.New(0x0008, 0x1140)) {
			var one ReferencedImage
			one.SOPClassUID = ref.TextOrEmpty(tag.New(0x0008, 0x1150))
			one.SOPInstanceUID = ref.TextOrEmpty(tag.New(0x0008, 0x1155))
			one.Frames = append(one.Frames, ref.Ints(tag.New(0x0008, 0x1160))...)
			r.Images = append(r.Images, one)
		}
		m, err := item.RealWorldValueMappingItems()
		if err != nil && !errors.Is(err, ErrNoRealWorldValueMapping) {
			return nil, err
		}
		r.Mappings = m
		out = append(out, r)
	}
	return out, nil
}

// ReferencedImage is a Referenced Image Sequence item: the instance, and the
// frames of it (counted from 1) when it names some.
type ReferencedImage struct {
	SOPClassUID, SOPInstanceUID string
	Frames                      []int
}

// ReferencedMappings are the images of one item of a Real World Value Mapping
// instance's Referenced Image Real World Value Mapping Sequence and the
// mappings that apply to them.
type ReferencedMappings struct {
	Images   []ReferencedImage
	Mappings []RealWorldValueMapping
}

// RealWorldValueMappingItems reads the Real World Value Mapping Sequence
// (0040,9096) that is in ds itself: ds is the data set that holds it, such as
// an item of the Per-Frame or Shared Functional Groups Sequence, or the item of
// a Referenced Image Real World Value Mapping Sequence. RealWorldValueMappings
// finds the right item for a frame and calls this.
func (ds *Dataset) RealWorldValueMappingItems() ([]RealWorldValueMapping, error) {
	items := ds.Items(tagRWVMSequence)
	if len(items) == 0 {
		return nil, ErrNoRealWorldValueMapping
	}
	out := make([]RealWorldValueMapping, 0, len(items))
	for i, item := range items {
		m, err := mappingOf(item)
		if err != nil {
			return nil, fmt.Errorf("dataset: Real World Value Mapping item %d: %w", i+1, err)
		}
		out = append(out, m)
	}
	return out, nil
}

func mappingOf(item *Dataset) (RealWorldValueMapping, error) {
	m := RealWorldValueMapping{
		Label:       item.TextOrEmpty(tagRWVMLUTLabel),
		Explanation: item.TextOrEmpty(tagRWVMLUTExplanation),
		Units:       CodeOf(item.FirstItem(tagRWVMUnits)),
		Slope:       1,
	}
	first, hasFirst := numberOf(item, tagRWVMFirstDouble)
	if !hasFirst {
		first, hasFirst = numberOf(item, tagRWVMFirst)
	}
	last, hasLast := numberOf(item, tagRWVMLastDouble)
	if !hasLast {
		last, hasLast = numberOf(item, tagRWVMLast)
	}
	if !hasFirst || !hasLast {
		return m, errors.New("no First and Last Value Mapped (0040,9216 and 0040,9211, or the double float pair 0040,9214 and 0040,9213)")
	}
	m.First, m.Last = first, last
	if lut := item.Floats(tagRWVMLUTData); len(lut) > 0 {
		m.LUT = lut
		m.Slope, m.Intercept = 0, 0
	} else {
		slope, hasSlope := numberOf(item, tagRWVMSlope)
		intercept, hasIntercept := numberOf(item, tagRWVMIntercept)
		if !hasSlope || !hasIntercept {
			return m, errors.New("neither Real World Value LUT Data (0040,9212) nor Slope and Intercept (0040,9225 and 0040,9224)")
		}
		m.Slope, m.Intercept = slope, intercept
	}
	for _, q := range item.Items(tagRWVMQuantitySeq) {
		name := CodeOf(q.FirstItem(tagQuantityConceptName))
		value := CodeOf(q.FirstItem(tagQuantityConceptCode))
		if name.Value == QuantityCodeName.Value && name.SchemeDesignator == QuantityCodeName.SchemeDesignator && m.Quantity == (codes.Code{}) {
			m.Quantity = value
			continue
		}
		m.Other = append(m.Other, QuantityDefinition{Name: name, Value: value})
	}
	return m, nil
}

// MappingItem returns the Real World Value Mapping Sequence item that holds
// the mapping, for a writer: the First and Last Value Mapped in the integer form
// when integer is true (a mapping of stored integers, Real World Value First
// and Last Value Mapped, US or SS by signed) and in the double float form
// otherwise, and the slope and intercept or the lookup table. A lookup table
// is written only for an integer mapping (PS3.3 C.7.6.16.2.11.1: for floating
// point pixels only the equation is defined).
func (m RealWorldValueMapping) MappingItem(integer, signed bool) (*Dataset, error) {
	item := NewDataset()
	add := func(t tag.Tag, vr dataelem.VR, v any) error { return item.Add(dataelem.NewDataElement(t, vr, v)) }
	if integer {
		first, last := int64(m.First), int64(m.Last)
		if float64(first) != m.First || float64(last) != m.Last {
			return nil, fmt.Errorf("the First and Last Value Mapped %v and %v are not whole numbers; they map stored integers", m.First, m.Last)
		}
		if signed {
			if first < math.MinInt16 || last > math.MaxInt16 {
				return nil, fmt.Errorf("the First and Last Value Mapped %d and %d do not fit a signed 16-bit value", first, last)
			}
			if err := add(tagRWVMFirst, dataelem.SS, int16(first)); err != nil {
				return nil, err
			}
			if err := add(tagRWVMLast, dataelem.SS, int16(last)); err != nil {
				return nil, err
			}
		} else {
			if first < 0 || last > math.MaxUint16 {
				return nil, fmt.Errorf("the First and Last Value Mapped %d and %d do not fit an unsigned 16-bit value", first, last)
			}
			if err := add(tagRWVMFirst, dataelem.US, uint16(first)); err != nil {
				return nil, err
			}
			if err := add(tagRWVMLast, dataelem.US, uint16(last)); err != nil {
				return nil, err
			}
		}
	} else {
		if err := add(tagRWVMFirstDouble, dataelem.FD, m.First); err != nil {
			return nil, err
		}
		if err := add(tagRWVMLastDouble, dataelem.FD, m.Last); err != nil {
			return nil, err
		}
	}
	if m.LUT != nil {
		if !integer {
			return nil, errors.New("a lookup table cannot map floating point pixels; give a slope and intercept")
		}
		if want := int(m.Last-m.First) + 1; len(m.LUT) != want {
			return nil, fmt.Errorf("the lookup table has %d entries; First to Last Value Mapped needs %d", len(m.LUT), want)
		}
		if err := add(tagRWVMLUTData, dataelem.FD, m.LUT); err != nil {
			return nil, err
		}
	} else {
		if err := add(tagRWVMIntercept, dataelem.FD, m.Intercept); err != nil {
			return nil, err
		}
		if err := add(tagRWVMSlope, dataelem.FD, m.Slope); err != nil {
			return nil, err
		}
	}
	if err := add(tagRWVMLUTExplanation, dataelem.LO, m.Explanation); err != nil {
		return nil, err
	}
	if err := add(tagRWVMLUTLabel, dataelem.SH, m.Label); err != nil {
		return nil, err
	}
	if err := item.SetSequence(tagRWVMUnits, CodeItem(m.Units)); err != nil {
		return nil, err
	}
	var quantities []*Dataset
	pair := func(name, value codes.Code) error {
		q := NewDataset()
		// The item is a Content Item Macro (PS3.3 C.18.9.1): a Value Type of
		// CODE, the name and the code that is its value.
		if err := q.Add(dataelem.NewDataElement(tagQuantityValueType, dataelem.CS, "CODE")); err != nil {
			return err
		}
		if err := q.SetSequence(tagQuantityConceptName, CodeItem(name)); err != nil {
			return err
		}
		if err := q.SetSequence(tagQuantityConceptCode, CodeItem(value)); err != nil {
			return err
		}
		quantities = append(quantities, q)
		return nil
	}
	if m.Quantity != (codes.Code{}) {
		if err := pair(QuantityCodeName, m.Quantity); err != nil {
			return nil, err
		}
	}
	for _, o := range m.Other {
		if err := pair(o.Name, o.Value); err != nil {
			return nil, err
		}
	}
	if len(quantities) > 0 {
		if err := item.SetSequence(tagRWVMQuantitySeq, quantities...); err != nil {
			return nil, err
		}
	}
	return item, nil
}

// StoredValues returns the stored values of frame f, counted from 0, as
// numbers: Rows*Columns*Samples per Pixel of them, pixel after pixel. Float
// and Double Float Pixel Data give their values as they are, a float32
// widened, which is exact (FloatFrame). Integer pixels give the Bits Stored
// bits below High Bit, with their sign when Pixel Representation says so,
// as rendering reads them, decoded first when they are compressed. No
// Modality LUT, rescale or VOI is applied: these are the values a Real
// World Value Mapping maps.
func (ds *Dataset) StoredValues(f int) ([]float64, error) {
	if ds.floatSamples() != 0 {
		return ds.FloatFrame(f)
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}
	if f < 0 || f >= info.NumberOfFrames {
		return nil, fmt.Errorf("dataset: frame %d does not exist; the image has %d, counted from 0", f, info.NumberOfFrames)
	}
	switch info.BitsAllocated {
	case 1, 8, 16, 32:
	default:
		return nil, fmt.Errorf("dataset: stored values of %d bits allocated are not read", info.BitsAllocated)
	}
	px, err := ds.pixelBytesForDecoding(info)
	if err != nil {
		return nil, err
	}
	per := info.Rows * info.Columns * info.SamplesPerPixel
	// In bits, since a 1-bit image packs eight samples to a byte.
	if need := ((f+1)*per*info.BitsAllocated + 7) / 8; len(px) < need {
		return nil, fmt.Errorf("dataset: the pixel data holds %d bytes; frame %d needs %d", len(px), f, need)
	}
	return storedFrame(px, f, per, info), nil
}

// storedFrame is the stored value of each of the per samples of frame f
// of px, as storedSample gives them one at a time.
func storedFrame(px []byte, f, per int, info *PixelDataInfo) []float64 {
	out := make([]float64, per)
	if info.BitsAllocated == 1 {
		for i := range out {
			out[i] = storedSample(px, f*per+i, info)
		}
		return out
	}
	frame := px[f*per*info.BitsAllocated/8:]
	// storedSample's work, with what it reads of info worked out once.
	v := newStoredBits(info)
	switch info.BitsAllocated {
	case 8:
		for i := range out {
			out[i] = v.value(uint64(frame[i]))
		}
	case 16:
		for i := range out {
			out[i] = v.value(uint64(binary.LittleEndian.Uint16(frame[i*2:])))
		}
	default:
		for i := range out {
			out[i] = v.value(uint64(binary.LittleEndian.Uint32(frame[i*4:])))
		}
	}
	return out
}

// storedBits is how storedSample takes an integer sample of more than one
// bit to its value: the Bits Stored bits below High Bit, with their sign.
type storedBits struct {
	shift  uint
	mask   uint64
	sign   uint64 // the stored value's top bit when it is signed, else 0
	offset int64  // what a value with the sign bit set has taken from it
}

func newStoredBits(info *PixelDataInfo) storedBits {
	stored := info.BitsStored
	if stored <= 0 || stored > info.BitsAllocated {
		stored = info.BitsAllocated
	}
	var b storedBits
	if shift := info.HighBit + 1 - stored; shift > 0 && info.HighBit < info.BitsAllocated {
		b.shift = uint(shift)
	}
	b.mask = uint64(1)<<uint(stored) - 1
	if info.PixelRepresentation == 1 {
		b.sign = uint64(1) << uint(stored-1)
		b.offset = int64(1) << uint(stored)
	}
	return b
}

func (b storedBits) value(raw uint64) float64 {
	raw = raw >> b.shift & b.mask
	if raw&b.sign != 0 {
		return float64(int64(raw) - b.offset)
	}
	return float64(raw)
}

// RealWorldValues returns the real world values of frame f, counted from
// 0, by item of the mappings RealWorldValueMappings gives for it, counted
// from 0: each of StoredValues put through RealWorldValueMapping.Apply, and
// NaN where a stored value has none (outside First to Last Value Mapped, or
// NaN already). It reads integer and floating point pixels alike: an MR
// image with a T1 map has one as a Parametric Map does. Rendering does not
// apply it, since it is for measurement and is no step of the display
// pipeline of PS3.4 N.2.
func (ds *Dataset) RealWorldValues(f, item int) ([]float64, error) {
	mappings, err := ds.RealWorldValueMappings(f)
	if err != nil {
		return nil, err
	}
	if item < 0 || item >= len(mappings) {
		return nil, fmt.Errorf("dataset: Real World Value Mapping item %d of frame %d does not exist; it has %d, counted from 0",
			item, f, len(mappings))
	}
	stored, err := ds.StoredValues(f)
	if err != nil {
		return nil, err
	}
	m := mappings[item]
	out := make([]float64, len(stored))
	for i, v := range stored {
		r, ok := m.Apply(v)
		if !ok {
			r = math.NaN()
		}
		out[i] = r
	}
	return out, nil
}

// numberOf is the first value of a numeric attribute of any numeric VR.
func numberOf(item *Dataset, t tag.Tag) (float64, bool) {
	if v := item.Floats(t); len(v) > 0 {
		return v[0], true
	}
	return 0, false
}
