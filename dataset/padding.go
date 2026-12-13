package dataset

import "github.com/amrshadid/go-dicom/tag"

var (
	tagPixelPaddingValue      = tag.New(0x0028, 0x0120)
	tagPixelPaddingRangeLimit = tag.New(0x0028, 0x0121)
)

// PixelPadding reads Pixel Padding Value (0028,0120) and, when the data set
// has one, Pixel Padding Range Limit (0028,0121): stored values that mark
// pixels outside the image, every value from one to the other when both are
// given (PS3.3 C.7.5.1.1.2). Both are US or SS, read as signed when Pixel
// Representation is 1, whatever VR the element was read with: an Implicit VR
// file cannot say which. ok is false when there is no Pixel Padding Value of
// one 16-bit value.
func (ds *Dataset) PixelPadding() (value int64, limit *int64, ok bool) {
	signed := false
	if r, found := ds.Uint(tag.New(0x0028, 0x0103)); found {
		signed = r == 1
	}
	read := func(t tag.Tag) (int64, bool) {
		e, found := ds.Get(t)
		if !found {
			return 0, false
		}
		b, found := e.Bytes()
		if !found || len(b) < 2 {
			return 0, false
		}
		u := uint16(b[0]) | uint16(b[1])<<8
		if signed {
			return int64(int16(u)), true
		}
		return int64(u), true
	}
	if value, ok = read(tagPixelPaddingValue); !ok {
		return 0, nil, false
	}
	if l, found := read(tagPixelPaddingRangeLimit); found {
		limit = &l
	}
	return value, limit, true
}
