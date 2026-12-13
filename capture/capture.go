package capture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
)

// The Secondary Capture SOP classes (PS3.4 B.5).
const (
	SecondaryCaptureImage      = "1.2.840.10008.5.1.4.1.1.7"
	MultiFrameSingleBitSC      = "1.2.840.10008.5.1.4.1.1.7.1"
	MultiFrameGrayscaleByteSC  = "1.2.840.10008.5.1.4.1.1.7.2"
	MultiFrameGrayscaleWordSC  = "1.2.840.10008.5.1.4.1.1.7.3"
	MultiFrameTrueColorSC      = "1.2.840.10008.5.1.4.1.1.7.4"
	jpegBaselineTransferSyntax = compress.JPEGBaseline
)

// IODName is the name of a Secondary Capture SOP class, and whether the
// class is one of them.
func IODName(sopClass string) (string, bool) {
	name, ok := iodNames[sopClass]
	return name, ok
}

var iodNames = map[string]string{
	SecondaryCaptureImage:     "Secondary Capture Image",
	MultiFrameSingleBitSC:     "Multi-frame Single Bit Secondary Capture Image",
	MultiFrameGrayscaleByteSC: "Multi-frame Grayscale Byte Secondary Capture Image",
	MultiFrameGrayscaleWordSC: "Multi-frame Grayscale Word Secondary Capture Image",
	MultiFrameTrueColorSC:     "Multi-frame True Color Secondary Capture Image",
}

// Options say what a writer makes.
type Options struct {
	// Options is what New (or NewStandalone, with no sources) is given: the
	// series, the equipment, the UID root and the clock. Its SOPClassUID is
	// ignored, the SOP class is picked from the samples; Modality is OT when
	// empty. Equipment is required when there are sources, and optional
	// without them.
	derive.Options

	// Patient holds the Patient and General Study attributes of an object
	// that has no source data set; see derive.NewStandalone. It is not used
	// when there are sources.
	Patient *dataset.Dataset

	// BurnedInAnnotation is Burned In Annotation (0028,0301), "YES" or "NO":
	// whether the pixels carry the patient's name or other identifying text.
	// It is Type 1 in the multi-frame SC modules (PS3.3 C.8.6.3) and the
	// writer refuses a multi-frame object without it; for one frame it is
	// Type 3 and left out when empty. There is no default: a screenshot of a
	// report is not free of the patient's name because nobody looked.
	BurnedInAnnotation string

	// ConversionType is Conversion Type (0008,0064): "WSD" (a workstation
	// made it), "DV" (a digitized video), "DI", "DF", "SD" or "SI" (PS3.3
	// C.8.6.1). Empty is "WSD".
	ConversionType string

	// FrameTime is the time between frames in milliseconds. It makes Frame
	// Time (0018,1063) the Frame Increment Pointer of a multi-frame object.
	FrameTime float64
	// FrameTimes are the times of the frames, in milliseconds after the first,
	// one for each frame and the first 0: Frame Time Vector (0018,1065). When
	// neither this nor FrameTime is given the frames are numbered 1 to n in
	// Page Number Vector (0018,2001), the vector of frames that are not
	// moments of time. Giving both is an error.
	FrameTimes []float64

	// BodyPartExamined is Body Part Examined (0018,0015), a term of PS3.16
	// Table L-1 such as "KNEE". Empty leaves it out (or as the Patient data
	// set gives it).
	BodyPartExamined string
	// Laterality is Laterality (0020,0060), "R" or "L". General Series makes
	// it Type 2C: required only when the body part examined is a paired
	// structure and no Image Laterality is given, and not to be included
	// otherwise (PS3.5 7.4). So it is written, empty when this is empty, only
	// when the data set holds a paired Body Part Examined and no Image
	// Laterality; giving a value when that does not hold is an error.
	Laterality string

	// MultiFrame makes a multi-frame class of one frame, rather than a
	// Secondary Capture Image (which holds one).
	MultiFrame bool
}

// Samples are the pixels of the frames of an object, as stored: the caller
// has already decided what they are, and the writer checks they fit one SC
// IOD.
type Samples struct {
	Rows, Columns   int
	SamplesPerPixel int // 1 or 3
	BitsAllocated   int // 1, 8 or 16
	// Photometric is Photometric Interpretation: MONOCHROME2 or MONOCHROME1
	// for one sample, RGB for three (and, of a JPEG, YBR_FULL or
	// YBR_FULL_422).
	Photometric string
	// Frames are the frames, each Rows x Columns x SamplesPerPixel samples:
	// a byte for a pixel of 1 or 8 bits (a 1-bit sample is a 0 or a 1 in its
	// own byte, and is packed here), a little-endian word for 16 bits, color
	// by pixel (R, G, B of a pixel together).
	Frames [][]byte
}

// FromImages makes a Secondary Capture from images, one frame each, which
// must be the same size and kind. A *image.Gray is 8-bit gray, a *image.Gray16
// 16-bit gray, an *image.RGBA64 or *image.NRGBA64 16-bit color (which no
// multi-frame class holds), and any other image 8-bit RGB, with a palette or a
// YCbCr converted to the colors it stands for. An image with a transparent
// pixel is refused: DICOM has no transparency, and flattening it against
// black would change the picture.
func FromImages(images []image.Image, sources []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	spec, err := SamplesOfImages(images)
	if err != nil {
		return nil, err
	}
	return FromSamples(spec, sources, opts)
}

// SamplesOfImages reads the pixels of images, one frame each, as FromImages
// does: they must be the same size and kind, and none may have a
// transparent pixel.
func SamplesOfImages(images []image.Image) (Samples, error) {
	if len(images) == 0 {
		return Samples{}, errors.New("capture: no image")
	}
	var spec Samples
	for i, img := range images {
		if img == nil {
			return Samples{}, fmt.Errorf("capture: image %d is nil", i+1)
		}
		frame, err := samplesOfImage(img)
		if err != nil {
			if len(images) == 1 {
				return Samples{}, err
			}
			return Samples{}, fmt.Errorf("capture: image %d: %w", i+1, err)
		}
		if i == 0 {
			spec = Samples{Rows: frame.Rows, Columns: frame.Columns, SamplesPerPixel: frame.SamplesPerPixel,
				BitsAllocated: frame.BitsAllocated, Photometric: frame.Photometric}
		} else if frame.Rows != spec.Rows || frame.Columns != spec.Columns || frame.SamplesPerPixel != spec.SamplesPerPixel ||
			frame.BitsAllocated != spec.BitsAllocated {
			return Samples{}, fmt.Errorf("capture: image %d is %dx%d with %d sample(s) of %d bits, the first is %dx%d with %d of %d; a frame of an object is of one size and kind",
				i+1, frame.Columns, frame.Rows, frame.SamplesPerPixel, frame.BitsAllocated,
				spec.Columns, spec.Rows, spec.SamplesPerPixel, spec.BitsAllocated)
		}
		spec.Frames = append(spec.Frames, frame.Frames[0])
	}
	return spec, nil
}

// samplesOfImage reads the pixels of one image.
func samplesOfImage(img image.Image) (Samples, error) {
	if opaque, ok := img.(interface{ Opaque() bool }); ok && !opaque.Opaque() {
		return Samples{}, errors.New("it has transparent pixels, and DICOM has no transparency; flatten it first")
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width < 1 || height < 1 || width > 0xFFFF || height > 0xFFFF {
		return Samples{}, fmt.Errorf("a picture of %dx%d does not fit Rows and Columns", width, height)
	}
	samples, bits := 3, 8
	switch img.(type) {
	case *image.Gray:
		samples = 1
	case *image.Gray16:
		samples, bits = 1, 16
	case *image.RGBA64, *image.NRGBA64:
		bits = 16
	}
	pixels := make([]byte, 0, width*height*samples*bits/8)
	put := func(v uint32) { // v is 16-bit, as color.Color gives it
		if bits == 8 {
			pixels = append(pixels, byte(v>>8))
		} else {
			pixels = binary.LittleEndian.AppendUint16(pixels, uint16(v))
		}
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if samples == 1 {
				g := color.Gray16Model.Convert(img.At(x, y)).(color.Gray16)
				put(uint32(g.Y))
				continue
			}
			// Opaque, so premultiplied and straight are the same.
			r, g, b, _ := img.At(x, y).RGBA()
			put(r)
			put(g)
			put(b)
		}
	}
	photometric := "MONOCHROME2"
	if samples == 3 {
		photometric = "RGB"
	}
	return Samples{Rows: height, Columns: width, SamplesPerPixel: samples, BitsAllocated: bits,
		Photometric: photometric, Frames: [][]byte{pixels}}, nil
}

// FromPNG decodes a PNG and makes a Secondary Capture Image of it, as
// FromImages does.
func FromPNG(data []byte, sources []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return FromImages([]image.Image{img}, sources, opts)
}

// FromSamples makes a Secondary Capture of the frames of s, uncompressed
// (Explicit VR Little Endian). One frame is a Secondary Capture Image, unless
// opts.MultiFrame; several are the multi-frame class their samples fit:
// 1-bit gray the Single Bit class (A.8.2), 8-bit gray the Grayscale Byte
// class, 16-bit gray the Grayscale Word class, 8-bit RGB the True Color class.
// Any other samples are refused with the reason, as is an object with more
// than 2^31 frames or pixels no element could hold.
func FromSamples(s Samples, sources []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	if err := checkSamples(s); err != nil {
		return nil, err
	}
	n := len(s.Frames)
	pixels := make([]byte, 0, n*len(s.Frames[0]))
	for _, f := range s.Frames {
		pixels = append(pixels, f...)
	}
	if s.BitsAllocated == 1 {
		pixels = packBits(pixels)
	}
	class, err := classFor(s, n, opts.MultiFrame)
	if err != nil {
		return nil, err
	}
	ds, err := base(class, sources, opts)
	if err != nil {
		return nil, err
	}
	describe(ds, s)
	if n > 1 || opts.MultiFrame {
		if err := multiFrame(ds, s, n, class, opts); err != nil {
			return nil, err
		}
	} else if opts.BurnedInAnnotation != "" {
		if err := burnedIn(ds, opts.BurnedInAnnotation); err != nil {
			return nil, err
		}
	}
	vr := dataelem.OB
	if s.BitsAllocated > 8 {
		vr = dataelem.OW
	}
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), vr, compress.PadToEven(pixels)))
	ds.SetTransferSyntaxUID(compress.ExplicitVRLittleEndian)
	return ds, nil
}

func checkSamples(s Samples) error {
	if s.Rows < 1 || s.Columns < 1 || s.Rows > 0xFFFF || s.Columns > 0xFFFF {
		return fmt.Errorf("capture: %dx%d does not fit Rows and Columns", s.Columns, s.Rows)
	}
	if s.SamplesPerPixel != 1 && s.SamplesPerPixel != 3 {
		return fmt.Errorf("capture: %d samples per pixel; a picture is gray (1) or color (3)", s.SamplesPerPixel)
	}
	switch s.BitsAllocated {
	case 1, 8, 16:
	default:
		return fmt.Errorf("capture: %d bits allocated; 1, 8 or 16", s.BitsAllocated)
	}
	if s.BitsAllocated == 1 && s.SamplesPerPixel != 1 {
		return errors.New("capture: a 1-bit sample is gray")
	}
	switch {
	case s.SamplesPerPixel == 1 && s.Photometric != "MONOCHROME2" && s.Photometric != "MONOCHROME1":
		return fmt.Errorf("capture: Photometric Interpretation %q of one sample; MONOCHROME2 or MONOCHROME1", s.Photometric)
	case s.SamplesPerPixel == 3 && s.Photometric != "RGB":
		return fmt.Errorf("capture: Photometric Interpretation %q of three samples is held as it is only compressed; RGB", s.Photometric)
	}
	if len(s.Frames) == 0 {
		return errors.New("capture: no frame")
	}
	if len(s.Frames) > 0x7FFFFFFF {
		return errors.New("capture: too many frames")
	}
	want := s.Rows * s.Columns * s.SamplesPerPixel
	if s.BitsAllocated == 16 {
		want *= 2
	}
	for i, f := range s.Frames {
		if len(f) != want {
			return fmt.Errorf("capture: frame %d holds %d bytes, %dx%d with %d sample(s) of %d bits is %d", i+1, len(f), s.Columns, s.Rows, s.SamplesPerPixel, s.BitsAllocated, want)
		}
		if s.BitsAllocated == 1 {
			for _, b := range f {
				if b > 1 {
					return fmt.Errorf("capture: frame %d has a 1-bit sample of %d; 0 or 1", i+1, b)
				}
			}
		}
	}
	total := uint64(len(s.Frames)) * uint64(want)
	if s.BitsAllocated == 1 {
		total = (total + 7) / 8
	}
	if total >= 0xFFFFFFFE {
		return fmt.Errorf("capture: %d bytes of pixels are more than one element holds", total)
	}
	return nil
}

// packBits packs samples of one bit each into bytes, the first sample the
// least significant bit (PS3.5 8.1.1).
func packBits(samples []byte) []byte {
	out := make([]byte, (len(samples)+7)/8)
	for i, b := range samples {
		out[i/8] |= b << (i % 8)
	}
	return out
}

// classFor picks the SOP class of the samples.
func classFor(s Samples, frames int, multi bool) (string, error) {
	if frames == 1 && !multi {
		return SecondaryCaptureImage, nil
	}
	switch {
	case s.BitsAllocated == 1:
		return MultiFrameSingleBitSC, nil
	case s.SamplesPerPixel == 1 && s.BitsAllocated == 8:
		return MultiFrameGrayscaleByteSC, nil
	case s.SamplesPerPixel == 1 && s.BitsAllocated == 16:
		return MultiFrameGrayscaleWordSC, nil
	case s.SamplesPerPixel == 3 && s.BitsAllocated == 8:
		return MultiFrameTrueColorSC, nil
	}
	return "", fmt.Errorf("capture: no multi-frame Secondary Capture class holds %d sample(s) of %d bits: the classes are 1-bit gray, 8-bit gray, 16-bit gray and 8-bit color (PS3.3 A.8.2 to A.8.5)", s.SamplesPerPixel, s.BitsAllocated)
}

// base makes the identity of the object, from sources or from nothing, and
// the Secondary Capture modules that do not depend on the pixels.
func base(class string, sources []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	o := opts.Options
	o.SOPClassUID = class
	if o.Modality == "" {
		o.Modality = "OT"
	}
	var ds *dataset.Dataset
	var err error
	if len(sources) > 0 {
		ds, err = derive.New(sources, o)
	} else {
		ds, err = derive.NewStandalone(opts.Patient, o)
		if err == nil {
			setText(ds, tag.New(0x0020, 0x0011), dataelem.IS, "1") // Series Number
		}
	}
	if err != nil {
		return nil, err
	}
	if opts.Series.Number != 0 {
		setText(ds, tag.New(0x0020, 0x0011), dataelem.IS, strconv.Itoa(opts.Series.Number))
	}
	setText(ds, tag.New(0x0008, 0x0008), dataelem.CS, `DERIVED\SECONDARY`)
	setText(ds, tag.New(0x0020, 0x0013), dataelem.IS, "1") // Instance Number
	// General Image, Patient Orientation, Type 2C: a picture has none to
	// give, and an empty value says so (PS3.3 C.7.6.1).
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0020, 0x0020), dataelem.CS, []byte{}))
	if opts.BodyPartExamined != "" {
		setText(ds, tag.New(0x0018, 0x0015), dataelem.CS, opts.BodyPartExamined)
	}
	if err := laterality(ds, opts.Laterality); err != nil {
		return nil, err
	}
	conversion := opts.ConversionType
	if conversion == "" {
		conversion = "WSD"
	}
	switch conversion {
	case "WSD", "DV", "DI", "DF", "SD", "SI":
	default:
		return nil, fmt.Errorf("capture: ConversionType %q; WSD, DV, DI, DF, SD or SI", conversion)
	}
	// SC Equipment, Conversion Type (0008,0064), Type 1 in every SC IOD.
	setText(ds, tag.New(0x0008, 0x0064), dataelem.CS, conversion)
	return ds, nil
}

// laterality writes Laterality (0020,0060) where General Series requires it
// (PS3.3 C.7.3.1): the body part examined is a paired structure and there is
// no Image Laterality. Where that does not hold the element is not included
// (PS3.5 7.4), and a value that was asked for is an error.
func laterality(ds *dataset.Dataset, value string) error {
	if value != "" && value != "R" && value != "L" {
		return fmt.Errorf("capture: Laterality %q; R or L", value)
	}
	required := false
	if _, has := ds.Get(tag.New(0x0020, 0x0062)); !has {
		if elem, ok := ds.Get(tag.New(0x0018, 0x0015)); ok {
			raw, _ := elem.Bytes()
			part := strings.TrimSpace(strings.TrimRight(string(raw), "\x00 "))
			if code, ok := codes.BodyPart(part); ok {
				required, _ = codes.Paired(code)
			}
		}
	}
	if !required {
		if value != "" {
			return errors.New("capture: Laterality is given but Body Part Examined is not a paired structure, or Image Laterality is present")
		}
		return nil
	}
	setText(ds, tag.New(0x0020, 0x0060), dataelem.CS, value)
	return nil
}

// describe writes the Image Pixel module (PS3.3 C.7.6.3).
func describe(ds *dataset.Dataset, s Samples) {
	describeImage(ds, s.Columns, s.Rows, s.SamplesPerPixel, s.BitsAllocated, s.Photometric)
}

func describeImage(ds *dataset.Dataset, width, height, samples, bits int, photometric string) {
	us := func(element uint16, v int) {
		b := make([]byte, 2)
		binary.LittleEndian.PutUint16(b, uint16(v))
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, element), dataelem.US, b))
	}
	us(0x0002, samples)
	setText(ds, tag.New(0x0028, 0x0004), dataelem.CS, photometric)
	if samples > 1 {
		us(0x0006, 0) // Planar Configuration: by pixel
	}
	us(0x0010, height)
	us(0x0011, width)
	us(0x0100, bits)
	us(0x0101, bits)
	us(0x0102, bits-1)
	us(0x0103, 0)
}

func burnedIn(ds *dataset.Dataset, v string) error {
	v = strings.ToUpper(strings.TrimSpace(v))
	if v != "YES" && v != "NO" {
		return fmt.Errorf("capture: BurnedInAnnotation %q: YES or NO", v)
	}
	setText(ds, tag.New(0x0028, 0x0301), dataelem.CS, v)
	return nil
}

// multiFrame writes the Multi-frame and SC Multi-frame Image modules (PS3.3
// C.7.6.6, C.8.6.3).
func multiFrame(ds *dataset.Dataset, s Samples, n int, class string, opts Options) error {
	if opts.BurnedInAnnotation == "" {
		return errors.New("capture: BurnedInAnnotation is required for a multi-frame object (PS3.3 C.8.6.3) and has no default: say YES when the pixels carry the patient's name, NO when they do not")
	}
	if err := burnedIn(ds, opts.BurnedInAnnotation); err != nil {
		return err
	}
	if opts.FrameTime != 0 && len(opts.FrameTimes) != 0 {
		return errors.New("capture: FrameTime and FrameTimes both given; one of them says when the frames are")
	}
	setText(ds, tag.New(0x0028, 0x0008), dataelem.IS, strconv.Itoa(n)) // Number of Frames
	var pointer tag.Tag
	switch {
	case opts.FrameTime != 0:
		if opts.FrameTime < 0 {
			return fmt.Errorf("capture: FrameTime %g is negative", opts.FrameTime)
		}
		frameTime, err := dataelem.FormatDS(opts.FrameTime)
		if err != nil {
			return fmt.Errorf("capture: FrameTime: %v", err)
		}
		setText(ds, tag.New(0x0018, 0x1063), dataelem.DS, frameTime)
		pointer = tag.New(0x0018, 0x1063)
	case len(opts.FrameTimes) != 0:
		if len(opts.FrameTimes) != n {
			return fmt.Errorf("capture: %d FrameTimes for %d frames; one for each, the first 0", len(opts.FrameTimes), n)
		}
		parts := make([]string, n)
		for i, t := range opts.FrameTimes {
			if t < 0 || (i > 0 && t < opts.FrameTimes[i-1]) {
				return fmt.Errorf("capture: FrameTimes[%d] = %g, which is before the frame before it", i, t)
			}
			var err error
			if parts[i], err = dataelem.FormatDS(t); err != nil {
				return fmt.Errorf("capture: FrameTimes[%d]: %v", i, err)
			}
		}
		setText(ds, tag.New(0x0018, 0x1065), dataelem.DS, strings.Join(parts, `\`))
		pointer = tag.New(0x0018, 0x1065)
	default:
		parts := make([]string, n)
		for i := range parts {
			parts[i] = strconv.Itoa(i + 1)
		}
		setText(ds, tag.New(0x0018, 0x2001), dataelem.IS, strings.Join(parts, `\`))
		pointer = tag.New(0x0018, 0x2001)
	}
	at := make([]byte, 4)
	binary.LittleEndian.PutUint16(at, pointer.Group())
	binary.LittleEndian.PutUint16(at[2:], pointer.Element())
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0009), dataelem.AT, at))
	// Presentation LUT Shape (2050,0020) and, for gray, the Rescale of the
	// SC Multi-frame Image module: nothing is transformed.
	if s.SamplesPerPixel == 1 && class != MultiFrameSingleBitSC {
		shape := "IDENTITY"
		if s.Photometric == "MONOCHROME1" {
			shape = "INVERSE"
		}
		setText(ds, tag.New(0x2050, 0x0020), dataelem.CS, shape)
		setText(ds, tag.New(0x0028, 0x1052), dataelem.DS, "0") // Rescale Intercept
		setText(ds, tag.New(0x0028, 0x1053), dataelem.DS, "1") // Rescale Slope
		setText(ds, tag.New(0x0028, 0x1054), dataelem.LO, "US")
	}
	return nil
}

// setText sets a text attribute padded to an even length, a UID with a NUL
// and anything else with a space (PS3.5 7.1.1).
func setText(ds *dataset.Dataset, t tag.Tag, vr dataelem.VR, value string) {
	b := []byte(value)
	if len(b)%2 == 1 {
		if vr == dataelem.UI {
			b = append(b, 0)
		} else {
			b = append(b, ' ')
		}
	}
	ds.Remove(t)
	_ = ds.Add(dataelem.NewDataElement(t, vr, b))
}
