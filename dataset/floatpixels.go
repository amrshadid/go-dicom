package dataset

import (
	"errors"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/values"
)

// Float Pixel Data (7FE0,0008, VR OF) and Double Float Pixel Data (7FE0,0009,
// VR OD) are the pixel data of a Parametric Map and of any other image whose
// samples are IEEE 754 numbers (PS3.3 C.7.6.24 and C.7.6.25). This file is the
// one place they are set and read: the writers of the library (the pmap
// package) call SetFloatPixelData32 and 64, the readers FloatFrame,
// StoredValues and PixelArray, and rendering takes the bytes from
// floatPixelBytes, reading one sample at a time as it draws. The bytes are
// made and read by dataelem.ValueBytes and values.DecodeNumbers, the one
// conversion of numbers.
//
// PS3.5 8.2 holds them to Native format in every Standard Transfer Syntax, and
// the transfer syntaxes of encapsulated pixel data, Deflated Image Frame
// Compression among them, "shall not be used when Float Pixel Data or Double
// Float Pixel Data are present". The data set holds the samples little endian,
// whatever the file was.

var (
	tagFloatPixelData  = tag.New(0x7FE0, 0x0008)
	tagDoublePixelData = tag.New(0x7FE0, 0x0009)
)

// ErrNoFloatPixelData is returned for a data set with neither Float Pixel Data
// nor Double Float Pixel Data.
var ErrNoFloatPixelData = errors.New("dataset: no Float Pixel Data (7FE0,0008) or Double Float Pixel Data (7FE0,0009)")

// FloatPixelBits says which pixel data the data set holds in floating point:
// 32 for Float Pixel Data, 64 for Double Float Pixel Data, 0 for neither.
func (ds *Dataset) FloatPixelBits() int {
	if _, ok := ds.Get(tagFloatPixelData); ok {
		return 32
	}
	if _, ok := ds.Get(tagDoublePixelData); ok {
		return 64
	}
	return 0
}

// SetFloatPixelData32 replaces the pixel data with Float Pixel Data holding the
// frames, each Rows*Columns*Samples Per Pixel values of the data set's
// description, and sets Bits Allocated to 32. Pixel Data (7FE0,0010) and Double
// Float Pixel Data are removed: an image has one kind of pixel data. So are
// Bits Stored, High Bit and Pixel Representation, which describe the integers of
// Pixel Data and are required only when it is present (Parametric Map Image
// Module, PS3.3 C.8.32.2, Table C.8.32-2: Bits Stored and High Bit are Type 1C,
// required if Pixel Data is present). The data set must already
// say Rows and Columns.
func (ds *Dataset) SetFloatPixelData32(frames [][]float32) error {
	per, err := ds.floatFrameValues(len(frames))
	if err != nil {
		return err
	}
	all := make([]float32, 0, per*len(frames))
	for i, f := range frames {
		if len(f) != per {
			return fmt.Errorf("dataset: float frame %d has %d values; Rows*Columns*Samples Per Pixel is %d", i, len(f), per)
		}
		all = append(all, f...)
	}
	return ds.setFloatPixelData(tagFloatPixelData, dataelem.OF, 32, all, len(frames))
}

// SetFloatPixelData64 is SetFloatPixelData32 for Double Float Pixel Data, with
// Bits Allocated 64.
func (ds *Dataset) SetFloatPixelData64(frames [][]float64) error {
	per, err := ds.floatFrameValues(len(frames))
	if err != nil {
		return err
	}
	all := make([]float64, 0, per*len(frames))
	for i, f := range frames {
		if len(f) != per {
			return fmt.Errorf("dataset: float frame %d has %d values; Rows*Columns*Samples Per Pixel is %d", i, len(f), per)
		}
		all = append(all, f...)
	}
	return ds.setFloatPixelData(tagDoublePixelData, dataelem.OD, 64, all, len(frames))
}

// floatFrameValues is the number of values of a frame, from the description.
func (ds *Dataset) floatFrameValues(frames int) (int, error) {
	if frames < 1 {
		return 0, errors.New("dataset: no frame to write as float pixel data")
	}
	info, err := ds.pixelDescription()
	if err != nil {
		return 0, err
	}
	if info.Rows < 1 || info.Columns < 1 {
		return 0, errors.New("dataset: Rows and Columns are not set; the float pixel data is described by them")
	}
	return info.Rows * info.Columns * info.SamplesPerPixel, nil
}

func (ds *Dataset) setFloatPixelData(t tag.Tag, vr dataelem.VR, bits int, values any, frames int) error {
	// The bytes are made by the one conversion every writer uses, and held as
	// bytes so that FloatFrame reads them as a file's would be read.
	raw, err := dataelem.ValueBytes(vr, values)
	if err != nil {
		return err
	}
	for _, other := range []tag.Tag{tag.New(0x7FE0, 0x0010), tagFloatPixelData, tagDoublePixelData,
		tag.New(0x0028, 0x0101), tag.New(0x0028, 0x0102), tag.New(0x0028, 0x0103)} {
		ds.Remove(other)
	}
	if err := ds.Add(dataelem.NewDataElement(t, vr, raw)); err != nil {
		return err
	}
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, uint16(bits)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, frames),
	} {
		ds.Remove(e.GetTag().(tag.Tag))
		if err := ds.Add(e); err != nil {
			return err
		}
	}
	return nil
}

// FloatFrame returns frame f, counted from 0, of Float Pixel Data or Double
// Float Pixel Data as float64 values, Rows*Columns*Samples Per Pixel of them:
// a float32 sample is widened, which is exact. It is an error for the data set
// to hold neither kind (ErrNoFloatPixelData), for the frame not to exist or for
// the value to be shorter than its frames need.
func (ds *Dataset) FloatFrame(f int) ([]float64, error) {
	bits := ds.FloatPixelBits()
	if bits == 0 {
		return nil, ErrNoFloatPixelData
	}
	info, err := ds.pixelDescription()
	if err != nil {
		return nil, err
	}
	if info.Rows < 1 || info.Columns < 1 {
		return nil, errors.New("dataset: Rows and Columns are not set")
	}
	if f < 0 || f >= info.NumberOfFrames {
		return nil, fmt.Errorf("dataset: frame %d of %d does not exist", f+1, info.NumberOfFrames)
	}
	raw, err := ds.floatPixelBytes(bits)
	if err != nil {
		return nil, err
	}
	per := info.Rows * info.Columns * info.SamplesPerPixel
	size := bits / 8
	start, end := f*per*size, (f+1)*per*size
	if end > len(raw) {
		return nil, fmt.Errorf("dataset: float pixel data holds %d bytes; frame %d needs bytes up to %d", len(raw), f+1, end)
	}
	vr := "OF"
	if bits == 64 {
		vr = "OD"
	}
	n, err := values.DecodeNumbers(vr, raw[start:end], true)
	if err != nil {
		return nil, err
	}
	return n.Float, nil
}

// floatPixelBytes is the value of Float Pixel Data (bits 32) or Double Float
// Pixel Data (bits 64), little endian.
func (ds *Dataset) floatPixelBytes(bits int) ([]byte, error) {
	elem, ok := ds.Get(map[int]tag.Tag{32: tagFloatPixelData, 64: tagDoublePixelData}[bits])
	if !ok {
		return nil, ErrNoFloatPixelData
	}
	raw, ok := elem.Bytes()
	if !ok {
		return nil, errors.New("dataset: the float pixel data is not held as bytes")
	}
	return raw, nil
}

// floatSamples is FloatPixelBits for a data set whose pixels are read as
// floating point: 0 when it holds Pixel Data (7FE0,0010). An image has one
// kind of pixel data; one that holds both is read by its Pixel Data, as it
// was before floating point pixels were read.
func (ds *Dataset) floatSamples() int {
	if _, ok := ds.Get(tag.New(0x7FE0, 0x0010)); ok {
		return 0
	}
	return ds.FloatPixelBits()
}

// floatPixelArray is PixelArray, or with bySample PixelArrayBySample, for
// Float Pixel Data, as float32, and Double Float Pixel Data, as float64:
// every value as stored, NaN and the infinities among them.
func (ds *Dataset) floatPixelArray(info *PixelDataInfo, bits int, bySample bool) (interface{}, error) {
	raw, err := ds.floatPixelBytes(bits)
	if err != nil {
		return nil, err
	}
	need := info.Rows * info.Columns * info.SamplesPerPixel * info.NumberOfFrames * bits / 8
	if len(raw) < need {
		return nil, fmt.Errorf("dataset: float pixel data holds %d bytes and %d frames need %d",
			len(raw), info.NumberOfFrames, need)
	}
	vr := "OF"
	if bits == 64 {
		vr = "OD"
	}
	n, err := values.DecodeNumbers(vr, raw[:need], true)
	if err != nil {
		return nil, err
	}
	if bits == 64 {
		return shapeFloats(n.Float, info, bySample), nil
	}
	// Each was widened from a float32, so narrowing gives it back exactly.
	narrow := make([]float32, len(n.Float))
	for i, v := range n.Float {
		narrow[i] = float32(v)
	}
	return shapeFloats(narrow, info, bySample), nil
}

// shapeFloats cuts the values of every frame into PixelArray's shape,
// [frame][row][column*sample], or PixelArrayBySample's,
// [frame][row][column][sample]. The rows share the memory of v.
func shapeFloats[T float32 | float64](v []T, info *PixelDataInfo, bySample bool) interface{} {
	rows, columns, samples := info.Rows, info.Columns, info.SamplesPerPixel
	row := columns * samples
	if !bySample {
		out := make([][][]T, info.NumberOfFrames)
		for f := range out {
			out[f] = make([][]T, rows)
			for y := range out[f] {
				start := (f*rows + y) * row
				out[f][y] = v[start : start+row : start+row]
			}
		}
		return out
	}
	out := make([][][][]T, info.NumberOfFrames)
	for f := range out {
		out[f] = make([][][]T, rows)
		for y := range out[f] {
			out[f][y] = make([][]T, columns)
			for x := range out[f][y] {
				start := ((f*rows+y)*columns + x) * samples
				out[f][y][x] = v[start : start+samples : start+samples]
			}
		}
	}
	return out
}

// The padding values of floating point pixels (PS3.3 C.7.6.24, C.7.6.25):
// Float Pixel Padding Value and its Range Limit for Float Pixel Data, the
// Double Float pair for Double Float Pixel Data.
var (
	tagFloatPaddingValue  = tag.New(0x0028, 0x0122)
	tagDoublePaddingValue = tag.New(0x0028, 0x0123)
	tagFloatPaddingLimit  = tag.New(0x0028, 0x0124)
	tagDoublePaddingLimit = tag.New(0x0028, 0x0125)
)

// floatPadding is the padding values of the data set's floating point
// pixels, as a range: the Padding Value alone, or with a Range Limit, every
// value from the one to the other, inclusive, whichever is the lower. Nil
// when it gives none.
func (ds *Dataset) floatPadding(bits int) *[2]float64 {
	value, limit := tagFloatPaddingValue, tagFloatPaddingLimit
	if bits == 64 {
		value, limit = tagDoublePaddingValue, tagDoublePaddingLimit
	}
	v, ok := numberOf(ds, value)
	if !ok || math.IsNaN(v) {
		return nil
	}
	l, ok := numberOf(ds, limit)
	if !ok || math.IsNaN(l) {
		l = v
	}
	return &[2]float64{math.Min(v, l), math.Max(v, l)}
}
