package cli

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// niftiImage is a NIfTI-1 volume as read: three dimensions, the values as
// float64 (after scl_slope and scl_inter), and the affine from voxel index to
// patient position in the DICOM convention (LPS), the NIfTI one (RAS) already
// converted.
type niftiImage struct {
	// Dim is the number of columns (the fastest index), rows and slices.
	Dim [3]int
	// Data is Dim[0]*Dim[1]*Dim[2] values, the first index running fastest.
	Data []float64
	// Affine takes (i, j, k, 1) to the patient position in millimeters, LPS.
	Affine [4][4]float64
	// Datatype is the code the file stored the values in.
	Datatype int
	// Source says where the affine came from: "sform" or "qform".
	Source string
}

// maxNiftiVoxels bounds what a header may ask for: the voxels of a file that
// claims a billion of them are not allocated. On a 32-bit platform the bound
// is lower still: what a []float64 of them can hold (math.MaxInt/8).
const maxNiftiVoxels int64 = 1 << 31

// readNifti reads a NIfTI-1 single file ("n+1"), gzipped or not, with 8, 16
// or 32-bit integer or float32 values; the others the format has (RGB,
// complex, 64-bit) are refused by name, since a label or a mask never needs
// them. The affine is
// the sform when its code is positive, the qform otherwise; a file with neither
// has no place in the patient and is refused. Both are RAS in the file and LPS in
// the result.
func readNifti(raw []byte) (*niftiImage, error) {
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("the file is gzipped and cannot be read: %v", err)
		}
		// A gzip stream of a few kilobytes can say gigabytes; the cap is
		// what the header could describe within reason.
		inflated, err := io.ReadAll(io.LimitReader(zr, 1<<32))
		if err != nil {
			return nil, fmt.Errorf("the gzipped file is damaged: %v", err)
		}
		raw = inflated
	}
	if len(raw) < niftiHeaderSize {
		return nil, fmt.Errorf("%d bytes is too short to be a NIfTI file, whose header alone is %d", len(raw), niftiHeaderSize)
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch binary.LittleEndian.Uint32(raw[0:]) {
	case niftiHeaderSize:
	default:
		if binary.BigEndian.Uint32(raw[0:]) != niftiHeaderSize {
			return nil, errors.New("sizeof_hdr is not 348: not a NIfTI-1 file (NIfTI-2 is not read)")
		}
		order = binary.BigEndian
	}
	if m := string(raw[344:347]); m != "n+1" {
		if m == "ni1" {
			return nil, errors.New("this is a NIfTI pair (.hdr and .img), which is not read; give the single file (.nii)")
		}
		return nil, fmt.Errorf("the magic %q is not n+1", m)
	}
	u16 := func(off int) int { return int(order.Uint16(raw[off:])) }
	f32 := func(off int) float64 { return float64(math.Float32frombits(order.Uint32(raw[off:]))) }

	dims := u16(40)
	if dims < 3 || dims > 4 {
		return nil, fmt.Errorf("dim[0] is %d; a mask is three-dimensional (or four with one volume)", dims)
	}
	img := &niftiImage{}
	for i := 0; i < 3; i++ {
		img.Dim[i] = u16(42 + 2*i)
		if img.Dim[i] < 1 {
			return nil, fmt.Errorf("dim[%d] is %d", i+1, img.Dim[i])
		}
	}
	if dims == 4 && u16(48) != 1 {
		return nil, fmt.Errorf("dim[4] is %d: a series of volumes is not a mask", u16(48))
	}
	voxels := int64(img.Dim[0]) * int64(img.Dim[1]) * int64(img.Dim[2])
	if voxels > maxNiftiVoxels || voxels > math.MaxInt/8 || voxels < 1 {
		return nil, fmt.Errorf("%d by %d by %d voxels is more than is read", img.Dim[0], img.Dim[1], img.Dim[2])
	}
	n := int(voxels)
	img.Datatype = u16(70)
	width := 0
	switch img.Datatype {
	case niftiUint8, niftiInt8:
		width = 1
	case niftiInt16, niftiUint16:
		width = 2
	case niftiFloat32, niftiInt32, niftiUint32:
		width = 4
	default:
		return nil, fmt.Errorf("datatype %d is not read: uint8 (2), int8 (256), int16 (4), uint16 (512), int32 (8), uint32 (768) and float32 (16) are", img.Datatype)
	}
	if bitpix := u16(72); bitpix != width*8 {
		return nil, fmt.Errorf("bitpix %d does not match datatype %d", bitpix, img.Datatype)
	}
	offset := int(f32(108))
	if offset < niftiVoxelOffset || offset > len(raw) {
		return nil, fmt.Errorf("vox_offset %d is not inside the file", offset)
	}
	if len(raw)-offset < n*width {
		return nil, fmt.Errorf("the file holds %d bytes of voxels, and %d by %d by %d of datatype %d need %d",
			len(raw)-offset, img.Dim[0], img.Dim[1], img.Dim[2], img.Datatype, n*width)
	}
	slope, inter := f32(112), f32(116)
	if slope == 0 || math.IsNaN(slope) {
		slope, inter = 1, 0
	}
	if math.IsNaN(inter) || math.IsInf(inter, 0) || math.IsInf(slope, 0) {
		return nil, errors.New("scl_slope or scl_inter is not finite")
	}
	img.Data = make([]float64, n)
	body := raw[offset:]
	for i := range img.Data {
		var v float64
		switch img.Datatype {
		case niftiUint8:
			v = float64(body[i])
		case niftiInt8:
			v = float64(int8(body[i]))
		case niftiInt16:
			v = float64(int16(order.Uint16(body[2*i:])))
		case niftiUint16:
			v = float64(order.Uint16(body[2*i:]))
		case niftiInt32:
			v = float64(int32(order.Uint32(body[4*i:])))
		case niftiUint32:
			v = float64(order.Uint32(body[4*i:]))
		case niftiFloat32:
			v = float64(math.Float32frombits(order.Uint32(body[4*i:])))
		}
		img.Data[i] = v*slope + inter
	}

	// The affine: sform when it is set, else the qform.
	var ras [4][4]float64
	ras[3][3] = 1
	switch {
	case u16(254) > 0:
		img.Source = "sform"
		for r := 0; r < 3; r++ {
			for c := 0; c < 4; c++ {
				ras[r][c] = f32(280 + 16*r + 4*c)
			}
		}
	case u16(252) > 0:
		img.Source = "qform"
		b, c, d := f32(256), f32(260), f32(264)
		a2 := 1 - b*b - c*c - d*d
		if a2 < -1e-5 {
			return nil, errors.New("the qform quaternion is not a rotation")
		}
		a := math.Sqrt(math.Max(a2, 0))
		rot := [3][3]float64{
			{a*a + b*b - c*c - d*d, 2 * (b*c - a*d), 2 * (b*d + a*c)},
			{2 * (b*c + a*d), a*a + c*c - b*b - d*d, 2 * (c*d - a*b)},
			{2 * (b*d - a*c), 2 * (c*d + a*b), a*a + d*d - c*c - b*b},
		}
		qfac := f32(76)
		if qfac != -1 {
			qfac = 1
		}
		pix := [3]float64{f32(80), f32(84), f32(88) * qfac}
		for r := 0; r < 3; r++ {
			for k := 0; k < 3; k++ {
				ras[r][k] = rot[r][k] * pix[k]
			}
			ras[r][3] = f32(268 + 4*r)
		}
	default:
		return nil, errors.New("sform_code and qform_code are both 0: the file does not say where its voxels are in the patient, and a mask on a guess is refused")
	}
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			if math.IsNaN(ras[r][c]) || math.IsInf(ras[r][c], 0) {
				return nil, errors.New("the affine has a value that is not finite")
			}
		}
	}
	// RAS to LPS: x and y change sign (the patient's left is NIfTI's negative
	// x, and posterior is its negative y).
	img.Affine = ras
	for c := 0; c < 4; c++ {
		img.Affine[0][c] = -ras[0][c]
		img.Affine[1][c] = -ras[1][c]
	}
	return img, nil
}

// niftiFromGrid writes a NIfTI-1 single file of a volume of values at the
// positions an LPS affine says: sform_code 1 (scanner anatomical), the affine
// converted to RAS, and a qform of the same when its axes are perpendicular,
// so that readers that prefer either agree (a sheared grid has the sform alone). data is dim[0]*dim[1]*dim[2] values, the first index fastest, and
// datatype is niftiUint8 or niftiUint16.
func niftiFromGrid(dim [3]int, affineLPS [4][4]float64, datatype int, data []uint16, description string) ([]byte, error) {
	if dim[0] < 1 || dim[1] < 1 || dim[2] < 1 || len(data) != dim[0]*dim[1]*dim[2] {
		return nil, fmt.Errorf("%d values do not fill %d by %d by %d voxels", len(data), dim[0], dim[1], dim[2])
	}
	if dim[0] > math.MaxInt16 || dim[1] > math.MaxInt16 || dim[2] > math.MaxInt16 {
		return nil, fmt.Errorf("%d by %d by %d voxels: NIfTI-1 holds at most %d along an axis", dim[0], dim[1], dim[2], math.MaxInt16)
	}
	var width int
	switch datatype {
	case niftiUint8:
		width = 1
	case niftiUint16:
		width = 2
	default:
		return nil, fmt.Errorf("datatype %d is not written", datatype)
	}
	header := niftiHeader(dim, &affineLPS, [3]float64{}, datatype, width*8, 1, 0, description)
	out := make([]byte, 0, niftiVoxelOffset+len(data)*width)
	out = append(out, header...)
	out = append(out, 0, 0, 0, 0)
	for _, v := range data {
		if width == 1 {
			out = append(out, byte(v))
		} else {
			out = binary.LittleEndian.AppendUint16(out, v)
		}
	}
	return out, nil
}

// niftiHeader is the NIfTI-1 header of dim voxels (columns, rows, slices) of
// datatype and bitpix, with scl_slope and scl_inter, placed by affineLPS, the
// affine from voxel index to the patient in DICOM's LPS, turned into RAS. A
// nil affine is no place in the patient: sform and qform codes 0, and size
// the voxel sizes. The qform, a rotation, is written only when the affine's
// axes are perpendicular: a sheared grid, a gantry-tilted CT's, has none,
// and its sform alone places it.
func niftiHeader(dim [3]int, affineLPS *[4][4]float64, size [3]float64, datatype, bitpix int,
	slope, inter float64, description string) []byte {
	header := make([]byte, niftiHeaderSize)
	put32 := func(off int, v uint32) { binary.LittleEndian.PutUint32(header[off:], v) }
	put16 := func(off int, v uint16) { binary.LittleEndian.PutUint16(header[off:], v) }
	putf := func(off int, v float64) { put32(off, math.Float32bits(float32(v))) }
	put32(0, niftiHeaderSize)
	put16(40, 3)
	for i := 0; i < 3; i++ {
		put16(42+2*i, uint16(dim[i]))
	}
	for i := 4; i < 8; i++ {
		put16(40+2*i, 1)
	}
	put16(70, uint16(datatype))
	put16(72, uint16(bitpix))
	putf(108, niftiVoxelOffset)
	putf(112, slope)
	putf(116, inter)
	header[123] = 2 | 8 // millimeters and seconds
	copy(header[148:228], description)
	copy(header[344:348], "n+1\x00")
	if affineLPS == nil {
		putf(76, 1)
		for i := 0; i < 3; i++ {
			putf(80+4*i, size[i])
		}
		return header
	}
	ras := *affineLPS
	for c := 0; c < 4; c++ {
		ras[0][c] = -affineLPS[0][c]
		ras[1][c] = -affineLPS[1][c]
	}
	// The voxel sizes are the lengths of the affine's columns, and the qform
	// is the rotation that is left of them.
	var rot [3][3]float64
	for c := 0; c < 3; c++ {
		l := math.Sqrt(ras[0][c]*ras[0][c] + ras[1][c]*ras[1][c] + ras[2][c]*ras[2][c])
		size[c] = l
		for r := 0; r < 3; r++ {
			if l > 0 {
				rot[r][c] = ras[r][c] / l
			}
		}
	}
	det := rot[0][0]*(rot[1][1]*rot[2][2]-rot[1][2]*rot[2][1]) - rot[0][1]*(rot[1][0]*rot[2][2]-rot[1][2]*rot[2][0]) + rot[0][2]*(rot[1][0]*rot[2][1]-rot[1][1]*rot[2][0])
	qfac := 1.0
	if det < 0 {
		qfac = -1
		for r := 0; r < 3; r++ {
			rot[r][2] = -rot[r][2]
		}
	}
	putf(76, qfac)
	for i := 0; i < 3; i++ {
		putf(80+4*i, size[i])
	}
	put16(254, 1) // sform_code: scanner anatomical
	for r := 0; r < 3; r++ {
		for k := 0; k < 4; k++ {
			putf(280+16*r+4*k, ras[r][k])
		}
	}
	// A qform is a rotation: axes that are not perpendicular have none, and
	// a qform made of them would place the slices where they are not.
	for i := 0; i < 3; i++ {
		for j := i + 1; j < 3; j++ {
			if math.Abs(rot[0][i]*rot[0][j]+rot[1][i]*rot[1][j]+rot[2][i]*rot[2][j]) > 1e-4 {
				return header
			}
		}
	}
	// The quaternion of the rotation (nifti1.h, nifti_mat44_to_quatern).
	a := 0.5 * math.Sqrt(math.Max(1+rot[0][0]+rot[1][1]+rot[2][2], 0))
	var b, c, d float64
	if a > 0.5 {
		b = 0.25 * (rot[2][1] - rot[1][2]) / a
		c = 0.25 * (rot[0][2] - rot[2][0]) / a
		d = 0.25 * (rot[1][0] - rot[0][1]) / a
	} else {
		xd, yd, zd := 1+rot[0][0]-(rot[1][1]+rot[2][2]), 1+rot[1][1]-(rot[0][0]+rot[2][2]), 1+rot[2][2]-(rot[0][0]+rot[1][1])
		switch {
		case xd > 1:
			b = 0.5 * math.Sqrt(xd)
			c = 0.25 * (rot[0][1] + rot[1][0]) / b
			d = 0.25 * (rot[0][2] + rot[2][0]) / b
			a = 0.25 * (rot[2][1] - rot[1][2]) / b
		case yd > 1:
			c = 0.5 * math.Sqrt(yd)
			b = 0.25 * (rot[0][1] + rot[1][0]) / c
			d = 0.25 * (rot[1][2] + rot[2][1]) / c
			a = 0.25 * (rot[0][2] - rot[2][0]) / c
		default:
			d = 0.5 * math.Sqrt(zd)
			b = 0.25 * (rot[0][2] + rot[2][0]) / d
			c = 0.25 * (rot[1][2] + rot[2][1]) / d
			a = 0.25 * (rot[1][0] - rot[0][1]) / d
		}
		if a < 0 {
			b, c, d = -b, -c, -d
		}
	}
	put16(252, 1) // qform_code: scanner anatomical
	putf(256, b)
	putf(260, c)
	putf(264, d)
	for r := 0; r < 3; r++ {
		putf(268+4*r, ras[r][3])
	}
	return header
}
