package dataset

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// Float Pixel Data (7FE0,0008, VR OF) and Double Float Pixel Data (7FE0,0009,
// VR OD) are the pixel data of a Parametric Map and of any other image whose
// samples are IEEE 754 numbers (PS3.3 C.7.6.24 and C.7.6.25). This file is the
// one place they are encoded and decoded: the writers of the library (the pmap
// package) and the readers (Dataset.FloatFrame) call it, and rendering extends
// it rather than reading the bytes a second time.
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

// EncodeFloat32s returns the values as the bytes of a Float Pixel Data value:
// 4 bytes each, little endian.
func EncodeFloat32s(values []float32) []byte {
	out := make([]byte, 4*len(values))
	for i, v := range values {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(v))
	}
	return out
}

// EncodeFloat64s returns the values as the bytes of a Double Float Pixel Data
// value: 8 bytes each, little endian.
func EncodeFloat64s(values []float64) []byte {
	out := make([]byte, 8*len(values))
	for i, v := range values {
		binary.LittleEndian.PutUint64(out[8*i:], math.Float64bits(v))
	}
	return out
}

// DecodeFloat32s reads the values of a Float Pixel Data value. A length that
// is not a whole number of values is an error.
func DecodeFloat32s(b []byte) ([]float32, error) {
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("dataset: Float Pixel Data is %d bytes, not a whole number of 4-byte values", len(b))
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out, nil
}

// DecodeFloat64s reads the values of a Double Float Pixel Data value.
func DecodeFloat64s(b []byte) ([]float64, error) {
	if len(b)%8 != 0 {
		return nil, fmt.Errorf("dataset: Double Float Pixel Data is %d bytes, not a whole number of 8-byte values", len(b))
	}
	out := make([]float64, len(b)/8)
	for i := range out {
		out[i] = math.Float64frombits(binary.LittleEndian.Uint64(b[8*i:]))
	}
	return out, nil
}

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
// Float Pixel Data are removed: an image has one kind of pixel data. The data
// set must already say Rows and Columns.
func (ds *Dataset) SetFloatPixelData32(frames [][]float32) error {
	per, err := ds.floatFrameValues(len(frames))
	if err != nil {
		return err
	}
	all := make([]byte, 0, 4*per*len(frames))
	for i, f := range frames {
		if len(f) != per {
			return fmt.Errorf("dataset: float frame %d has %d values; Rows*Columns*Samples Per Pixel is %d", i, len(f), per)
		}
		all = append(all, EncodeFloat32s(f)...)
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
	all := make([]byte, 0, 8*per*len(frames))
	for i, f := range frames {
		if len(f) != per {
			return fmt.Errorf("dataset: float frame %d has %d values; Rows*Columns*Samples Per Pixel is %d", i, len(f), per)
		}
		all = append(all, EncodeFloat64s(f)...)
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

func (ds *Dataset) setFloatPixelData(t tag.Tag, vr dataelem.VR, bits int, data []byte, frames int) error {
	for _, other := range []tag.Tag{tag.New(0x7FE0, 0x0010), tagFloatPixelData, tagDoublePixelData} {
		ds.Remove(other)
	}
	if err := ds.Add(dataelem.NewDataElement(t, vr, data)); err != nil {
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
	elem, _ := ds.Get(map[int]tag.Tag{32: tagFloatPixelData, 64: tagDoublePixelData}[bits])
	raw, ok := elem.Bytes()
	if !ok {
		return nil, errors.New("dataset: the float pixel data is not held as bytes")
	}
	per := info.Rows * info.Columns * info.SamplesPerPixel
	size := bits / 8
	start, end := f*per*size, (f+1)*per*size
	if end > len(raw) {
		return nil, fmt.Errorf("dataset: float pixel data holds %d bytes; frame %d needs bytes up to %d", len(raw), f+1, end)
	}
	if bits == 32 {
		v, err := DecodeFloat32s(raw[start:end])
		if err != nil {
			return nil, err
		}
		out := make([]float64, len(v))
		for i, x := range v {
			out[i] = float64(x)
		}
		return out, nil
	}
	return DecodeFloat64s(raw[start:end])
}
