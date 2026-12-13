package multiframe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// Frame extraction: the new instance a FRAME level Composite Instance Root
// Retrieve makes (PS3.4 Y.3.3), holding some of the frames of a multi-frame
// instance.

var (
	tagSimpleFrameList       = tag.New(0x0008, 0x1161)
	tagCalculatedFrameList   = tag.New(0x0008, 0x1162)
	tagTimeRange             = tag.New(0x0008, 0x1163)
	tagFrameExtractionSeq    = tag.New(0x0008, 0x1164)
	tagMultiFrameSourceUID   = tag.New(0x0008, 0x1167)
	tagFrameIncrementPointer = tag.New(0x0028, 0x0009)
	tagFrameTime             = tag.New(0x0018, 0x1063)
	tagFrameTimeVector       = tag.New(0x0018, 0x1065)
	tagFrameDelay            = tag.New(0x0018, 0x1066)
	tagFloatPixelData        = tag.New(0x7FE0, 0x0008)
	tagDoubleFloatPixelData  = tag.New(0x7FE0, 0x0009)
	tagExtendedOffsetTable   = tag.New(0x7FE0, 0x0001)
	tagExtendedOffsetLengths = tag.New(0x7FE0, 0x0002)
	tagPixelDataProviderURL  = tag.New(0x0028, 0x7FE0)
)

// concatenationTags are the attributes of a Concatenation, which an
// extracted instance is never part of (PS3.4 Y.3.3; PS3.3 C.7.6.16.2.2.4).
var concatenationTags = []tag.Tag{
	tag.New(0x0020, 0x9161), // Concatenation UID
	tag.New(0x0020, 0x9162), // In-concatenation Number
	tag.New(0x0020, 0x9163), // In-concatenation Total Number
	tag.New(0x0020, 0x9228), // Concatenation Frame Offset Number
	tag.New(0x0020, 0x0242), // SOP Instance UID of Concatenation Source
}

// FrameRange is the Frame Range Key of a FRAME level retrieval, which says
// which frames the new instance holds (PS3.4 Y.3.2.1). Exactly one of its
// fields is set.
type FrameRange struct {
	// Simple is Simple Frame List (0008,1161): frame numbers, from 1,
	// increasing and without duplicates.
	Simple []uint32
	// Calculated is Calculated Frame List (0008,1162): triples of first
	// frame, last frame and increment.
	Calculated []uint32
	// Time is Time Range (0008,1163): the start and end, in seconds from
	// Content Time.
	Time []float64
}

// FrameRangeError is a Frame Range Key that names no frames of the instance
// it is applied to, or is malformed; an SCP fails the retrieval with it
// (PS3.4 Y.4.1.3.1).
type FrameRangeError struct{ Reason string }

func (e *FrameRangeError) Error() string { return "multiframe: frame range: " + e.Reason }

func rangeError(format string, args ...any) error {
	return &FrameRangeError{Reason: fmt.Sprintf(format, args...)}
}

// FrameRangeOf reads the Frame Range Key of an Identifier. It is an error
// when there is none, or more than one (PS3.4 Table Y.6-2).
func FrameRangeOf(identifier *dataset.Dataset) (FrameRange, error) {
	var r FrameRange
	if identifier == nil {
		return r, rangeError("no Identifier")
	}
	n := 0
	if e, ok := identifier.Get(tagSimpleFrameList); ok {
		n++
		v, err := uint32s(e)
		if err != nil {
			return r, err
		}
		r.Simple = v
	}
	if e, ok := identifier.Get(tagCalculatedFrameList); ok {
		n++
		v, err := uint32s(e)
		if err != nil {
			return r, err
		}
		r.Calculated = v
	}
	if e, ok := identifier.Get(tagTimeRange); ok {
		n++
		v, err := float64s(e)
		if err != nil {
			return r, err
		}
		r.Time = v
	}
	if n != 1 {
		return r, rangeError("the Identifier holds %d of Simple Frame List, Calculated Frame List and Time Range; one is required", n)
	}
	return r, nil
}

// uint32s reads the values of a UL element.
func uint32s(e *dataelem.DataElement) ([]uint32, error) {
	b, ok := e.Bytes()
	if !ok || len(b)%4 != 0 || len(b) == 0 {
		return nil, rangeError("%s holds no list of 32-bit values", e.MustTag())
	}
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return out, nil
}

// float64s reads the values of an FD element.
func float64s(e *dataelem.DataElement) ([]float64, error) {
	b, ok := e.Bytes()
	if !ok || len(b)%8 != 0 || len(b) == 0 {
		return nil, rangeError("%s holds no list of 64-bit floating point values", e.MustTag())
	}
	out := make([]float64, len(b)/8)
	for i := range out {
		out[i] = math.Float64frombits(binary.LittleEndian.Uint64(b[8*i:]))
	}
	return out, nil
}

// Frames is the Frame List the range names in src: frame numbers from 1, in
// the order of the source, as PS3.4 Y.3.2.1 defines it for each key. A Time
// Range needs Frame Time (0018,1063) or Frame Time Vector (0018,1065).
func (r FrameRange) Frames(src *dataset.Dataset) ([]int, error) {
	n := numberOfFrames(src)
	switch {
	case r.Simple != nil:
		return simpleFrames(r.Simple, n)
	case r.Calculated != nil:
		return calculatedFrames(r.Calculated, n)
	case r.Time != nil:
		return timeFrames(r.Time, src, n)
	}
	return nil, rangeError("no Frame Range Key")
}

func numberOfFrames(src *dataset.Dataset) int {
	n, ok := src.Uint(tagNumberOfFrames)
	if !ok || n == 0 {
		return 1
	}
	return int(min(uint64(n), uint64(math.MaxInt32)))
}

// simpleFrames checks a Simple Frame List (Y.3.2.1.1): increasing, without
// duplicates, each a frame the instance has.
func simpleFrames(list []uint32, n int) ([]int, error) {
	out := make([]int, 0, len(list))
	for i, f := range list {
		if f < 1 || int64(f) > int64(n) {
			return nil, rangeError("Simple Frame List names frame %d of an instance of %d frames", f, n)
		}
		if i > 0 && f <= list[i-1] {
			return nil, rangeError("Simple Frame List does not increase at frame %d", f)
		}
		out = append(out, int(f))
	}
	return out, nil
}

// calculatedFrames expands a Calculated Frame List (Y.3.2.1.2). A sub-range
// starting past the last frame is ignored; a last value of FFFFFFFFH, or any
// past the last frame, is the last frame and may only be in the last
// triple.
func calculatedFrames(list []uint32, n int) ([]int, error) {
	if len(list)%3 != 0 {
		return nil, rangeError("Calculated Frame List has %d values, not triples", len(list))
	}
	var out []int
	for i := 0; i < len(list); i += 3 {
		first, last, step := int64(list[i]), int64(list[i+1]), int64(list[i+2])
		if first < 1 || last < first || step < 1 {
			return nil, rangeError("Calculated Frame List sub-range %d\\%d\\%d is not first, last and an increment above zero", first, last, step)
		}
		if last > int64(n) {
			if i+3 != len(list) {
				return nil, rangeError("Calculated Frame List ends a sub-range past the last frame before its last triple")
			}
			last = int64(n)
		}
		if first > int64(n) {
			continue
		}
		for f := first; f <= last; f += step {
			if len(out) > 0 && int64(out[len(out)-1]) >= f {
				return nil, rangeError("Calculated Frame List sub-ranges overlap at frame %d", f)
			}
			out = append(out, int(f))
		}
	}
	if len(out) == 0 {
		return nil, rangeError("Calculated Frame List names no frame of an instance of %d frames", n)
	}
	return out, nil
}

// frameTimes are the times of the frames, in seconds from Content Time:
// Frame Delay (0018,1066), then Frame Time (0018,1063) between each frame,
// or the increments of Frame Time Vector (0018,1065) (PS3.3 C.7.6.5.1).
func frameTimes(src *dataset.Dataset, n int) ([]float64, error) {
	delay := 0.0
	if v := src.Values(tagFrameDelay); len(v) > 0 {
		if d, err := strconv.ParseFloat(v[0], 64); err == nil {
			delay = d
		}
	}
	times := make([]float64, n)
	if v := src.Values(tagFrameTimeVector); len(v) == n {
		sum := delay
		for i, s := range v {
			d, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, rangeError("Frame Time Vector value %q is not a number", s)
			}
			sum += d
			times[i] = sum / 1000
		}
		return times, nil
	}
	if v := src.Values(tagFrameTime); len(v) > 0 {
		ft, err := strconv.ParseFloat(v[0], 64)
		if err != nil {
			return nil, rangeError("Frame Time %q is not a number", v[0])
		}
		for i := range times {
			times[i] = (delay + float64(i)*ft) / 1000
		}
		return times, nil
	}
	return nil, rangeError("Time Range needs Frame Time (0018,1063) or Frame Time Vector (0018,1065), and the instance has neither")
}

// timeFrames is the frames a Time Range covers, those at its ends included
// (Y.3.2.1.3).
func timeFrames(r []float64, src *dataset.Dataset, n int) ([]int, error) {
	if len(r) != 2 || r[1] < r[0] {
		return nil, rangeError("Time Range is not a start and an end no earlier than it")
	}
	times, err := frameTimes(src, n)
	if err != nil {
		return nil, err
	}
	var out []int
	for i, t := range times {
		if t >= r[0] && t <= r[1] {
			out = append(out, i+1)
		}
	}
	if len(out) == 0 {
		return nil, rangeError("Time Range %g to %g s covers no frame", r[0], r[1])
	}
	return out, nil
}

// ExtractFrames makes the new instance of a FRAME level retrieval (PS3.4
// Y.3.3): the same SOP class, patient, study and series, holding the frames
// of src that r names, in their order.
//
//   - It has a new SOP Instance UID: Options.SOPInstanceUID, or one
//     generated.
//   - Pixel Data (or Float or Double Float Pixel Data) holds those frames,
//     and Number of Frames their number. Encapsulated frames are copied as
//     they are, without decoding, one fragment each, with a Basic Offset
//     Table; the Extended Offset Table and Pixel Data Provider URL are left
//     out.
//   - The Per-Frame Functional Groups Sequence keeps the items of those
//     frames. Each attribute Frame Increment Pointer (0028,0009) names that
//     has a value for every frame keeps the values of those frames; Frame
//     Time Vector keeps the times between them. Frame Time, when the frames
//     are not evenly spaced, becomes a Frame Time Vector, and the Frame
//     Increment Pointer names it instead.
//   - A Frame Extraction Sequence item names src and the range, after any
//     items src already had, and a Contributing Equipment Sequence item
//     describes the extracting equipment (109105, DCM, "Frame Extracting
//     Equipment"): Options.Equipment, or this library.
//   - The attributes of a Concatenation and private attributes are left
//     out.
//
// Other attributes are copied: one that refers to frames by number
// elsewhere (Referenced Frame Number in a reference to another instance, a
// Segmentation's per-frame references outside the functional groups) is
// kept as it was. A video transfer syntax is refused, since its frames are
// not stored apart. A *FrameRangeError is a range that names no frames of
// src.
func ExtractFrames(src *dataset.Dataset, r FrameRange, opts Options) (*dataset.Dataset, error) {
	if src == nil {
		return nil, errors.New("multiframe: no instance to extract frames from")
	}
	if facts, ok := uid.GetTransferSyntaxFacts(src.TransferSyntaxUID()); ok && facts.Video {
		return nil, fmt.Errorf("multiframe: frame extraction from video (%s) is not supported: its frames are one bitstream", facts.Keyword)
	}
	n := numberOfFrames(src)
	pixels, err := framesOf(src, n)
	if err != nil {
		return nil, err
	}
	frames, err := r.Frames(src)
	if err != nil {
		return nil, err
	}
	out := src.Clone()
	for _, e := range out.GetAll() {
		// Any odd group: private, or one PS3.5 7.1.1 reserves.
		if t, ok := e.Tag(); ok && t.Group()&1 == 1 {
			out.Remove(t)
		}
	}
	out.RemoveElements(append([]tag.Tag{tagPixelDataProviderURL, tagExtendedOffsetTable, tagExtendedOffsetLengths},
		concatenationTags...)...)

	if err := pixels.write(out, frames); err != nil {
		return nil, err
	}
	if err := setNumber(out, tagNumberOfFrames, len(frames)); err != nil {
		return nil, err
	}
	if per := src.Items(tagPerFrameGroups); len(per) == n {
		items := make([]*dataset.Dataset, 0, len(frames))
		for _, f := range frames {
			items = append(items, per[f-1].Clone())
		}
		s, err := seq(tagPerFrameGroups, items...)
		if err != nil {
			return nil, err
		}
		if err := add(out, s); err != nil {
			return nil, err
		}
	}
	if err := extractVectors(src, out, frames, n); err != nil {
		return nil, err
	}

	newUID := opts.SOPInstanceUID
	if newUID == "" {
		newUID = uid.Generate()
	}
	if err := add(out, dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, newUID)); err != nil {
		return nil, err
	}
	if err := appendExtraction(out, src.TextOrEmpty(tagSOPInstanceUID), r); err != nil {
		return nil, err
	}
	eq := opts
	if eq.Equipment == nil {
		eq.Equipment = &Equipment{Manufacturer: uid.ImplementationVersionName}
	}
	if err := appendEquipmentFor(out, eq, "109105", "Frame Extracting Equipment", "Frame extraction"); err != nil {
		return nil, err
	}
	return out, nil
}

// setNumber writes an IS value.
func setNumber(ds *dataset.Dataset, t tag.Tag, v int) error {
	return add(ds, text(t, dataelem.IS, strconv.Itoa(v)))
}

// pixelFrames is the pixel data of an instance, cut into its frames.
type pixelFrames struct {
	tag tag.Tag
	vr  dataelem.VR
	// encoded holds each frame's compressed codestream, for encapsulated
	// pixel data.
	encoded [][]byte
	// native is the native pixel data, of frameBits bits for each frame.
	native    []byte
	frameBits uint64
}

// framesOf reads the pixel data of src, which must hold n frames. It is
// checked before anything is made for n, since Number of Frames is the
// file's and need not be what the pixel data holds.
func framesOf(src *dataset.Dataset, n int) (*pixelFrames, error) {
	p := &pixelFrames{tag: tagPixelData}
	var elem *dataelem.DataElement
	for _, t := range []tag.Tag{tagPixelData, tagFloatPixelData, tagDoubleFloatPixelData} {
		if e, ok := src.Get(t); ok {
			p.tag, elem = t, e
			break
		}
	}
	if elem == nil {
		return nil, errors.New("multiframe: the instance has no pixel data to extract frames from")
	}
	p.vr = elem.GetVR()
	if p.tag == tagPixelData && compress.IsEncapsulated(src.TransferSyntaxUID()) {
		enc, err := src.ExtractEncapsulatedFrames()
		if err != nil {
			return nil, fmt.Errorf("multiframe: %w", err)
		}
		if len(enc.Fragments) < n {
			return nil, fmt.Errorf("multiframe: the pixel data holds %d fragments, fewer than Number of Frames %d", len(enc.Fragments), n)
		}
		all, err := encaps.Frames(enc, n)
		if err != nil {
			return nil, fmt.Errorf("multiframe: %w", err)
		}
		if len(all) < n {
			return nil, fmt.Errorf("multiframe: the pixel data holds %d frames, fewer than Number of Frames %d", len(all), n)
		}
		p.encoded = all
		return p, nil
	}
	b, ok := elem.Bytes()
	if !ok {
		return nil, errors.New("multiframe: the pixel data has no bytes")
	}
	rows, _ := src.Uint(tagRows)
	cols, _ := src.Uint(tagColumns)
	spp, ok := src.Uint(tagSamplesPerPixel)
	if !ok || spp == 0 {
		spp = 1
	}
	bits, _ := src.Uint(tagBitsAllocated)
	switch p.tag {
	case tagFloatPixelData:
		bits = 32
	case tagDoubleFloatPixelData:
		bits = 64
	}
	p.frameBits = uint64(rows) * uint64(cols) * uint64(spp) * uint64(bits)
	if p.frameBits == 0 || p.frameBits > uint64(len(b))*8 || uint64(len(b))*8/p.frameBits < uint64(n) {
		return nil, fmt.Errorf("multiframe: the pixel data is %d bytes, fewer than %d frames of %d by %d at %d bits", len(b), n, rows, cols, bits)
	}
	p.native = b
	return p, nil
}

// write puts the frames' pixel data in out.
func (p *pixelFrames) write(out *dataset.Dataset, frames []int) error {
	if p.encoded != nil {
		picked := make([][]byte, 0, len(frames))
		for _, f := range frames {
			picked = append(picked, p.encoded[f-1])
		}
		b, err := compress.EncapsulateFrames(picked, 1, true)
		if err != nil {
			return fmt.Errorf("multiframe: %w", err)
		}
		return add(out, dataelem.NewDataElement(tagPixelData, dataelem.OB, b))
	}
	b, frameBits := p.native, p.frameBits
	var picked []byte
	if frameBits%8 == 0 {
		size := int(frameBits / 8)
		picked = make([]byte, 0, size*len(frames))
		for _, f := range frames {
			picked = append(picked, b[(f-1)*size:f*size]...)
		}
	} else {
		// Bit-packed frames (Bits Allocated 1) need not start on a byte
		// (PS3.5 8.1.1): each bit is copied, least significant first.
		picked = make([]byte, (frameBits*uint64(len(frames))+7)/8)
		var dst uint64
		for _, f := range frames {
			start := frameBits * uint64(f-1)
			for i := uint64(0); i < frameBits; i++ {
				if b[(start+i)/8]>>((start+i)%8)&1 == 1 {
					picked[dst/8] |= 1 << (dst % 8)
				}
				dst++
			}
		}
	}
	if len(picked)%2 == 1 {
		picked = append(picked, 0)
	}
	return add(out, dataelem.NewDataElement(p.tag, p.vr, picked))
}

// incrementPointers are the tags Frame Increment Pointer (0028,0009) names.
func incrementPointers(src *dataset.Dataset) []tag.Tag {
	e, ok := src.Get(tagFrameIncrementPointer)
	if !ok {
		return nil
	}
	b, ok := e.Bytes()
	if !ok {
		return nil
	}
	var out []tag.Tag
	for i := 0; i+4 <= len(b); i += 4 {
		out = append(out, tag.New(binary.LittleEndian.Uint16(b[i:]), binary.LittleEndian.Uint16(b[i+2:])))
	}
	return out
}

// extractVectors keeps, of each attribute Frame Increment Pointer names
// with one value for every frame, the values of the frames kept; and keeps
// the timing right.
func extractVectors(src, out *dataset.Dataset, frames []int, n int) error {
	pointers := incrementPointers(src)
	for _, t := range pointers {
		if t == tagFrameTime || t == tagFrameTimeVector {
			continue
		}
		e, ok := src.Get(t)
		if !ok {
			continue
		}
		kept, ok := pickValues(e, frames, n)
		if !ok {
			continue
		}
		if err := add(out, kept); err != nil {
			return err
		}
	}
	return extractTiming(src, out, frames, n, pointers)
}

// pickValues is e with the values of frames, when it has n values.
func pickValues(e *dataelem.DataElement, frames []int, n int) (*dataelem.DataElement, bool) {
	b, ok := e.Bytes()
	if !ok {
		return nil, false
	}
	t := e.MustTag()
	size := map[dataelem.VR]int{dataelem.US: 2, dataelem.SS: 2, dataelem.UL: 4, dataelem.SL: 4,
		dataelem.FL: 4, dataelem.FD: 8, dataelem.AT: 4, dataelem.UV: 8, dataelem.SV: 8}[e.GetVR()]
	if size > 0 {
		if len(b) != size*n {
			return nil, false
		}
		var picked []byte
		for _, f := range frames {
			picked = append(picked, b[(f-1)*size:f*size]...)
		}
		return dataelem.NewDataElement(t, e.GetVR(), picked), true
	}
	values := strings.Split(strings.TrimRight(string(b), " \x00"), `\`)
	if len(values) != n {
		return nil, false
	}
	picked := make([]string, 0, len(frames))
	for _, f := range frames {
		picked = append(picked, strings.TrimSpace(values[f-1]))
	}
	return text(t, e.GetVR(), picked...), true
}

// extractTiming keeps Frame Time Vector as the times between the frames
// kept, and Frame Time when they are evenly spaced; when they are not, a
// Frame Time becomes a Frame Time Vector, and Frame Increment Pointer is
// changed to name it.
func extractTiming(src, out *dataset.Dataset, frames []int, n int, pointers []tag.Tag) error {
	_, hasVector := src.Get(tagFrameTimeVector)
	_, hasTime := src.Get(tagFrameTime)
	if !hasVector && !hasTime {
		return nil
	}
	times, err := frameTimes(src, n)
	if err != nil {
		return nil //nolint:nilerr // timing that cannot be read is copied as it was
	}
	if hasVector {
		vector := make([]float64, len(frames))
		for i := 1; i < len(frames); i++ {
			vector[i] = (times[frames[i]-1] - times[frames[i-1]-1]) * 1000
		}
		e, err := decimal(tagFrameTimeVector, vector...)
		if err != nil {
			return err
		}
		return add(out, e)
	}
	if len(frames) < 2 {
		return nil
	}
	step := frames[1] - frames[0]
	even := true
	for i := 2; i < len(frames); i++ {
		if frames[i]-frames[i-1] != step {
			even = false
			break
		}
	}
	ft, _ := strconv.ParseFloat(src.Values(tagFrameTime)[0], 64)
	if even {
		e, err := decimal(tagFrameTime, ft*float64(step))
		if err != nil {
			return err
		}
		return add(out, e)
	}
	vector := make([]float64, len(frames))
	for i := 1; i < len(frames); i++ {
		vector[i] = ft * float64(frames[i]-frames[i-1])
	}
	e, err := decimal(tagFrameTimeVector, vector...)
	if err != nil {
		return err
	}
	if err := add(out, e); err != nil {
		return err
	}
	out.Remove(tagFrameTime)
	var b bytes.Buffer
	for _, t := range pointers {
		if t == tagFrameTime {
			t = tagFrameTimeVector
		}
		_ = binary.Write(&b, binary.LittleEndian, [2]uint16{t.Group(), t.Element()})
	}
	if len(pointers) > 0 {
		return add(out, dataelem.NewDataElement(tagFrameIncrementPointer, dataelem.AT, b.Bytes()))
	}
	return nil
}

// appendExtraction appends the Frame Extraction Sequence item (PS3.3
// C.12.3): the source instance and the Frame Range Key.
func appendExtraction(out *dataset.Dataset, source string, r FrameRange) error {
	item := dataset.NewDataset()
	if err := add(item, dataelem.NewDataElement(tagMultiFrameSourceUID, dataelem.UI, source)); err != nil {
		return err
	}
	var b bytes.Buffer
	switch {
	case r.Simple != nil:
		_ = binary.Write(&b, binary.LittleEndian, r.Simple)
		if err := add(item, dataelem.NewDataElement(tagSimpleFrameList, dataelem.UL, b.Bytes())); err != nil {
			return err
		}
	case r.Calculated != nil:
		_ = binary.Write(&b, binary.LittleEndian, r.Calculated)
		if err := add(item, dataelem.NewDataElement(tagCalculatedFrameList, dataelem.UL, b.Bytes())); err != nil {
			return err
		}
	case r.Time != nil:
		_ = binary.Write(&b, binary.LittleEndian, r.Time)
		if err := add(item, dataelem.NewDataElement(tagTimeRange, dataelem.FD, b.Bytes())); err != nil {
			return err
		}
	}
	if e, ok := out.Get(tagFrameExtractionSeq); ok {
		if s, ok := e.GetValue().(*sequence.Sequence); ok {
			return s.Append(item)
		}
	}
	s, err := seq(tagFrameExtractionSeq, item)
	if err != nil {
		return err
	}
	return add(out, s)
}
