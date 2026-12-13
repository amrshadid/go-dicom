package cli

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// NIfTI-1 export.
//
// What was here before wrote 348 zero bytes with the magic string at the end
// and appended the pixel data element's raw value. Every field a reader needs
// was zero — including sizeof_hdr, which is the first thing any reader checks —
// so nibabel answered "Cannot work out file type" while the command printed
// "Conversion completed successfully!".
//
// The raw value was wrong too. For a compressed instance it is a JPEG or RLE
// stream, so the file would have held a codestream described as an image even
// if the header had been right.
//
// The header below is the NIfTI-1.1 layout of nifti1.h. Its offsets are fixed
// by the format and are written explicitly rather than through a struct, since
// the format's field order and its padding are what matter, not Go's.

const (
	niftiHeaderSize = 348
	// The single file form puts the data straight after the header and a
	// four-byte extension flag, so the offset is 352 and never anything else.
	niftiVoxelOffset = 352
)

// NIfTI-1 datatype codes, nifti1.h.
const (
	niftiUint8   = 2
	niftiInt16   = 4
	niftiInt32   = 8
	niftiFloat32 = 16
	niftiRGB24   = 128
	niftiInt8    = 256
	niftiUint16  = 512
	niftiUint32  = 768
)

// convertToNifti reads a DICOM file and returns it as a NIfTI-1 single file.
//
// It takes the path rather than the flattened elements the other converters
// use, because an image is more than its pixel bytes: the geometry lives in
// attributes those elements have already turned into display strings, and the
// pixels themselves have to be decoded rather than copied.
//
// The frames are placed as volume.Assemble places them: by the image's own
// Image Position and Orientation (Patient), each frame's functional groups,
// or an RT Dose's Grid Frame Offset Vector, in stack order, the affine turned
// from DICOM's LPS into NIfTI's RAS. An image that gives no place in the
// patient is written with sform and qform codes 0, in file order, as NIfTI
// has it for an image of unknown place; one whose frames are placed but at
// unequal distances, or off one line, is refused, since one affine cannot
// place them. Values carry Rescale Slope and Intercept as scl_slope and
// scl_inter (an RT Dose's Dose Grid Scaling when it has no rescale); frames
// with different rescales are written as float32 values with it applied.
func convertToNifti(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	ds := df.GetDataset()

	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, fmt.Errorf("the instance has no image to convert: %w", err)
	}
	rows, columns, frames := info.Rows, info.Columns, max(info.NumberOfFrames, 1)
	if rows <= 0 || columns <= 0 {
		return nil, fmt.Errorf("the instance has no image dimensions (rows %d, columns %d), "+
			"so there is nothing to convert", rows, columns)
	}
	if rows > math.MaxInt16 || columns > math.MaxInt16 || frames > math.MaxInt16 {
		return nil, fmt.Errorf("%d by %d by %d voxels: NIfTI-1 holds at most %d along an axis",
			columns, rows, frames, math.MaxInt16)
	}
	samples := max(info.SamplesPerPixel, 1)
	if _, ok := ds.Get(tag.New(0x0028, 0x3000)); ok && samples == 1 {
		return nil, errors.New("the image maps its values through a Modality LUT Sequence (0028,3000), " +
			"which NIfTI's linear scl_slope and scl_inter cannot carry")
	}
	datatype, bitpix, err := niftiDatatype(uint16(info.BitsAllocated), uint16(samples), info.PixelRepresentation == 1)
	if err != nil {
		return nil, err
	}

	// Where the frames lie, and in which order they are stacked.
	order := make([]int, frames)
	for i := range order {
		order[i] = i
	}
	var affine *[4][4]float64
	size := [3]float64{1, 1, 1}
	v, err := volume.Assemble([]*dataset.Dataset{ds}, volume.Options{})
	switch {
	case err == nil && len(v.Frames) != frames:
		return nil, fmt.Errorf("the image has %d frames and its geometry places %d", frames, len(v.Frames))
	case err == nil && !v.Regular:
		return nil, fmt.Errorf("the frames lie at unequal distances (%v mm), which one NIfTI affine cannot place", v.Intervals)
	case err == nil:
		a := v.Affine()
		affine = &a
		for k, fr := range v.Frames {
			order[k] = fr.Index
		}
	case volume.IsKind(err, volume.KindMissingGeometry):
		// No place in the patient: the voxel sizes alone, as far as known.
		if sp := ds.Floats(tag.New(0x0028, 0x0030)); len(sp) == 2 && sp[0] > 0 && sp[1] > 0 {
			size[0], size[1] = sp[1], sp[0]
		}
		if t := ds.Floats(tag.New(0x0018, 0x0050)); len(t) == 1 && t[0] > 0 {
			size[2] = t[0]
		}
	default:
		return nil, fmt.Errorf("the frames cannot be placed in one volume: %w", err)
	}

	// The values: one rescale for every frame goes in the header; frames
	// that differ are written rescaled, as float32.
	slope, inter := ds.Rescale(order[0])
	uniform := true
	for _, fr := range order {
		if s, i := ds.Rescale(fr); s != slope || i != inter {
			uniform = false
		}
	}
	_, hasSlope := ds.Get(tag.New(0x0028, 0x1053))
	if g := ds.Floats(tag.New(0x3004, 0x000E)); len(g) == 1 && g[0] != 0 && !hasSlope {
		slope = g[0]
	}
	if samples != 1 {
		slope, inter, uniform = 1, 0, true
	}
	if !uniform {
		datatype, bitpix = niftiFloat32, 32
	}

	per := rows * columns * samples
	out := make([]byte, 0, niftiVoxelOffset+per*frames*max(bitpix/8/samples, 1))
	dim := [3]int{columns, rows, frames}
	header := niftiHeader(dim, affine, size, datatype, bitpix, slope, inter, niftiDescription(ds))
	out = append(out, header...)
	out = append(out, 0, 0, 0, 0) // extension flag: no extensions follow
	if whole := niftiAsDecoded(ds, info, datatype); whole != nil {
		// Each value is its decoded bytes: the frames are copied in order.
		width := info.BitsAllocated / 8 * per
		for _, fr := range order {
			if len(whole) < (fr+1)*width {
				return nil, fmt.Errorf("the pixel data holds %d bytes; frame %d needs %d", len(whole), fr+1, (fr+1)*width)
			}
			out = append(out, whole[fr*width:(fr+1)*width]...)
		}
		return out, nil
	}
	// Decoded once, so that each frame's values are read from samples.
	if err := ds.DecompressInPlace(); err != nil {
		return nil, fmt.Errorf("decoding the pixel data: %w", err)
	}
	for _, fr := range order {
		values, err := ds.StoredValues(fr)
		if err != nil {
			return nil, fmt.Errorf("decoding frame %d: %w", fr+1, err)
		}
		if len(values) != per {
			return nil, fmt.Errorf("frame %d has %d samples, %d by %d by %d expected", fr+1, len(values), columns, rows, samples)
		}
		s, i := ds.Rescale(fr)
		for _, x := range values {
			out = appendNiftiValue(out, datatype, x, s, i)
		}
	}
	return out, nil
}

// niftiCopyDecoded lets a test write every value through the loop, to hold
// the copy to what the loop writes.
var niftiCopyDecoded = true

// niftiAsDecoded is the decoded pixel data when each value the loop over
// StoredValues would write is a sample's own bytes, and nil otherwise: an
// integer datatype written as stored, of 8, 16 or 32 bits allocated, whose
// stored bits fill the sample (Bits Stored equal to Bits Allocated, High Bit
// the top one), so the value of a sample, signed or not, is its little
// endian bytes. Copying them is what the loop writes, without a float64 for
// each sample.
func niftiAsDecoded(ds *dataset.Dataset, info *dataset.PixelDataInfo, datatype int) []byte {
	switch {
	case !niftiCopyDecoded, datatype == niftiFloat32,
		info.BitsAllocated != 8 && info.BitsAllocated != 16 && info.BitsAllocated != 32,
		info.BitsStored != info.BitsAllocated, info.HighBit != info.BitsAllocated-1:
		return nil
	}
	if _, ok := ds.Get(tag.New(0x7FE0, 0x0010)); !ok {
		// Float or Double Float Pixel Data: StoredValues gives floats.
		return nil
	}
	whole, err := ds.DecodedPixelData()
	if err != nil {
		return nil
	}
	return whole
}

// appendNiftiValue appends one stored value x in datatype, little endian:
// rescaled by s and i for float32, as stored otherwise.
func appendNiftiValue(out []byte, datatype int, x, s, i float64) []byte {
	switch datatype {
	case niftiUint8, niftiInt8, niftiRGB24:
		return append(out, byte(int64(x)))
	case niftiUint16, niftiInt16:
		return binary.LittleEndian.AppendUint16(out, uint16(int64(x)))
	case niftiUint32, niftiInt32:
		return binary.LittleEndian.AppendUint32(out, uint32(int64(x)))
	}
	return binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(x*s+i)))
}

// niftiDatatype maps the DICOM description of a sample to a NIfTI code.
func niftiDatatype(bitsAllocated, samplesPerPixel uint16, signed bool) (int, int, error) {
	if samplesPerPixel == 3 {
		if bitsAllocated != 8 {
			return 0, 0, fmt.Errorf("color images are convertible at 8 bits per sample, "+
				"and this one has %d", bitsAllocated)
		}
		return niftiRGB24, 24, nil
	}
	if samplesPerPixel != 1 {
		return 0, 0, fmt.Errorf("an image with %d samples per pixel has no NIfTI datatype",
			samplesPerPixel)
	}

	switch {
	case bitsAllocated == 8 && !signed:
		return niftiUint8, 8, nil
	case bitsAllocated == 8:
		return niftiInt8, 8, nil
	case bitsAllocated == 16 && !signed:
		return niftiUint16, 16, nil
	case bitsAllocated == 16:
		return niftiInt16, 16, nil
	case bitsAllocated == 32 && !signed:
		return niftiUint32, 32, nil
	case bitsAllocated == 32:
		return niftiInt32, 32, nil
	}
	return 0, 0, fmt.Errorf("%d bits per sample has no NIfTI datatype", bitsAllocated)
}

// niftiDescription fills the 80-byte descrip field with something identifying.
func niftiDescription(ds *dataset.Dataset) string {
	modality := niftiString(ds, tag.New(0x0008, 0x0060))
	series := niftiString(ds, tag.New(0x0008, 0x103E))
	out := strings.TrimSpace(modality + " " + series)
	if len(out) > 79 {
		out = out[:79]
	}
	return out
}

// niftiString reads a text value without its padding.
func niftiString(ds *dataset.Dataset, t tag.Tag) string {
	elem, ok := ds.Get(t)
	if !ok {
		return ""
	}
	raw, ok := elem.Bytes()
	if !ok {
		return ""
	}
	return strings.TrimRight(string(raw), " \x00")
}

// niftiUint16Value reads a two-byte unsigned value.
func niftiUint16Value(ds *dataset.Dataset, t tag.Tag) uint16 {
	elem, ok := ds.Get(t)
	if !ok {
		return 0
	}
	raw, ok := elem.Bytes()
	if !ok || len(raw) < 2 {
		return 0
	}
	return binary.LittleEndian.Uint16(raw)
}
