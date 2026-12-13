package dataset

import (
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
)

// ClearPixelBits sets the given bits of every sample of native Pixel Data to
// zero, in every frame, and leaves the other bits as they are. Bit 0 is the
// least significant bit of a sample, so with 16 bits allocated the bits are
// 0 to 15. It is for the bits a data set declares are not image: an overlay
// embedded in the unused high bits (PS3.5 8.1.2, retired; Overlay Bits
// Allocated and Overlay Bit Position of PS3.3 C.9.2).
//
// Pixel Data in memory is cleared on a copy and replaces the element. Pixel
// Data left in the file the data set was read from is not read here: as for
// RedactPixelRegions, the element becomes a value that clears the bits as a
// writer copies it from the file, a chunk at a time, so no more than a chunk
// of the image is ever held. Bits asked for after a redaction, or after
// others, are added to it.
//
// The Pixel Data has to be native: encapsulated frames are refused, as
// RedactPixelRegions refuses them. A bit outside the samples, or no bit, is
// an error, and the data set is as it was; so is a Bits Allocated that is not
// a multiple of 8, whose samples do not start on a byte.
func (ds *Dataset) ClearPixelBits(bits ...int) error {
	if len(bits) == 0 {
		return fmt.Errorf("clear bits: no bit given")
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return fmt.Errorf("clear bits: %w", err)
	}
	// The bits are cleared through a mask of one byte per byte of a sample.
	// A sample that is not a whole number of bytes (Bits Allocated 1, or a
	// packed 12) has no such mask, and a bit in it would index past one.
	if info.BitsAllocated <= 0 || info.BitsAllocated%8 != 0 {
		return fmt.Errorf("clear bits: Bits Allocated %d is not a whole number of bytes", info.BitsAllocated)
	}
	width := info.BitsAllocated / 8
	mask := make([]byte, width)
	for _, bit := range bits {
		if bit < 0 || bit >= info.BitsAllocated {
			return fmt.Errorf("clear bits: bit %d is not in a sample of %d bits", bit, info.BitsAllocated)
		}
		mask[bit/8] |= 1 << (bit % 8)
	}
	elem, ok := ds.Get(pixelDataTag)
	if !ok {
		return fmt.Errorf("clear bits: the data set has no Pixel Data (7FE0,0010)")
	}
	if p := pendingOf(elem); p != nil {
		elem.SetValue(p.withClearedBits(mask).stream())
		return nil
	}
	if ref, inFile := elem.GetValue().(dataelem.ValueInFile); inFile {
		if err := ds.refuseEncapsulatedInFile(); err != nil {
			return fmt.Errorf("clear bits: %w", err)
		}
		p := ds.pendingInFile(elem, ref, info).withClearedBits(mask)
		elem.SetValue(p.stream())
		return nil
	}
	stored, err := extractBytesValue(elem)
	if err != nil {
		return fmt.Errorf("clear bits: %w", err)
	}
	if compression, encapsulated := ds.pixelCompression(stored, info); encapsulated {
		if compression == "" {
			return fmt.Errorf("clear bits: %w", ds.undecodedSyntax())
		}
		return fmt.Errorf("clear bits: the pixel data is compressed (%s)", compression)
	}
	// A copy: the caller may still hold the slice the element was built from.
	out := append([]byte(nil), stored...)
	clearBits(out, 0, mask)
	elem.SetValue(out)
	return nil
}

// pendingInFile is the redaction of Pixel Data that is left in the file at
// ref, with nothing asked of it yet, and gives the element the VR it is
// written with.
func (ds *Dataset) pendingInFile(elem *dataelem.DataElement, ref dataelem.ValueInFile, info *PixelDataInfo) *pendingRedaction {
	vr := ds.ResolveVR(pixelDataTag, elem)
	as := ds.cloneWithoutPixelData()
	elem.SetVR(vr)
	return &pendingRedaction{ref: ref, vr: vr, before: as, view: as, infoBefore: info, infoAfter: info}
}

// clearBits zeroes in buf, which holds Pixel Data from byte start on, the
// bits mask has for each byte of a sample (little endian, and the sample as
// wide as mask is long). A nil mask clears nothing.
func clearBits(buf []byte, start int64, mask []byte) {
	if len(mask) == 0 {
		return
	}
	width := int64(len(mask))
	for i := range buf {
		buf[i] &^= mask[(start+int64(i))%width]
	}
}

// orBytes is the bits of both masks, which may be nil, as a new slice.
func orBytes(a, b []byte) []byte {
	out := append([]byte(nil), a...)
	if len(out) < len(b) {
		out = append(out, make([]byte, len(b)-len(out))...)
	}
	for i := range b {
		out[i] |= b[i]
	}
	return out
}
