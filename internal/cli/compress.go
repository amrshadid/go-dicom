package cli

import (
	"flag"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpegxl"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/valuerep"
)

// CompressCommand writes a file's pixel data in a compressed transfer syntax.
type CompressCommand struct {
	syntax  string
	quality int
	near    int
	ratio   float64
	psnr    float64
	dist    float64
	chroma  string
	inPlace bool
	help    bool
}

// DecompressCommand writes a file's pixel data native.
type DecompressCommand struct {
	inPlace bool
	help    bool
}

// compressParams are what a lossy target is asked with: one of them, the one
// its param names, and for JPEG Baseline whether chroma is halved.
type compressParams struct {
	quality   int
	near      int
	ratio     float64
	psnr      float64
	distance  float64
	chroma422 bool
}

// The parameter a target takes. Every lossy coder takes one, and is used only
// when it is given: what to lose is the caller's to say.
const (
	paramNone    = ""
	paramQuality = "-quality"
	paramNear    = "-near"
	paramRate    = "-ratio or -psnr"
	paramDist    = "-distance"
)

// compressTarget is a syntax this library writes: an entry of the library's
// one table of coders (dataset.PixelEncoders), with the flag its parameter
// is given by.
type compressTarget struct {
	uid, name string
	param     string
	encoder   dataset.PixelEncoder
}

// paramFlags are the flags of each parameter a coder takes.
var paramFlags = map[dataset.EncoderParam]string{
	dataset.EncoderParamNone:           paramNone,
	dataset.EncoderParamJPEGQuality:    paramQuality,
	dataset.EncoderParamJPEGLSNear:     paramNear,
	dataset.EncoderParamJPEG2000Rate:   paramRate,
	dataset.EncoderParamJPEGXLDistance: paramDist,
}

// targetOf is the target of an encoder.
func targetOf(e dataset.PixelEncoder) compressTarget {
	return compressTarget{uid: e.UID, name: e.Name, param: paramFlags[e.Param], encoder: e}
}

// encoderParams are p as the data set's coders take them.
func (p compressParams) encoderParams() dataset.EncoderParams {
	return dataset.EncoderParams{JPEGQuality: p.quality, JPEGChroma422: p.chroma422, JPEGLSNear: p.near,
		JPEG2000Rate: compress.JPEG2000Rate{Ratio: p.ratio, PSNR: p.psnr}, JPEGXLDistance: p.distance}
}

// compress codes ds's pixel data in the target's syntax.
func (t compressTarget) compress(ds *dataset.Dataset, p compressParams) error {
	return t.encoder.EncodeInPlace(ds, p.encoderParams())
}

// lossy reports whether coding with p loses anything. JPEG-LS Near-Lossless
// with an allowed error of 0, and JPEG XL at a distance below 0.5, are
// lossless; every other target with a parameter is lossy at every value of
// it.
func (t compressTarget) lossy(p compressParams) bool {
	return t.encoder.Loses(p.encoderParams())
}

// compressKeywords maps what -syntax accepts to the registry keyword of a
// target's transfer syntax (PS3.6 Table A-1); the UID is the registry's, not
// typed here. The help text lists the UIDs too, and
// TestCompressHelpListsTheRegistrysUIDs holds each to its name.
var compressKeywords = map[string]string{
	"rle":                  "RLELossless",
	"jpeg-ls":              "JPEGLSLossless",
	"jpegls":               "JPEGLSLossless",
	"jls":                  "JPEGLSLossless",
	"jpeg-ls-near":         "JPEGLSNearLossless",
	"jls-near":             "JPEGLSNearLossless",
	"jpeg2000":             "JPEG2000Lossless",
	"jpeg-2000":            "JPEG2000Lossless",
	"j2k":                  "JPEG2000Lossless",
	"jpeg2000-lossy":       "JPEG2000",
	"j2k-lossy":            "JPEG2000",
	"jpeg2000-part2":       "JPEG2000MCLossless",
	"j2k-part2":            "JPEG2000MCLossless",
	"jpeg2000-part2-lossy": "JPEG2000MC",
	"j2k-part2-lossy":      "JPEG2000MC",
	"htj2k":                "HTJ2KLossless",
	"htj2k-rpcl":           "HTJ2KLosslessRPCL",
	"htj2k-lossy":          "HTJ2K",
	"jpeg-lossless":        "JPEGLossless",
	"jpeg-lossless-sv1":    "JPEGLosslessSV1",
	"jpeg":                 "JPEGBaseline8Bit",
	"jpeg-baseline":        "JPEGBaseline8Bit",
	"jpeg-extended":        "JPEGExtended12Bit",
	"jpeg-12bit":           "JPEGExtended12Bit",
	"jpeg-xl":              "JPEGXLLossless",
	"jpegxl":               "JPEGXLLossless",
	"jxl":                  "JPEGXLLossless",
	"jpeg-xl-lossy":        "JPEGXL",
	"jpegxl-lossy":         "JPEGXL",
	"jxl-lossy":            "JPEGXL",
	// Not "deflate": that reads as Deflated Explicit VR Little Endian, which
	// deflates the data set and is no compressed pixel syntax.
	"deflated-frame":       "DeflatedImageFrameCompression",
	"deflated-image-frame": "DeflatedImageFrameCompression",
}

// compressNames maps what -syntax accepts to a target's UID: compressKeywords
// resolved through the uid registry.
var compressNames = func() map[string]string {
	names := make(map[string]string, len(compressKeywords))
	for name, keyword := range compressKeywords {
		names[name] = uid.MustTransferSyntaxUID(keyword)
	}
	return names
}()

// findTarget reads -syntax: a name or a UID.
func findTarget(given string) (compressTarget, error) {
	key := strings.ToLower(strings.TrimSpace(given))
	if key == "" {
		return compressTarget{}, fmt.Errorf("give -syntax: %s", targetNames())
	}
	syntax := key
	if named, ok := compressNames[key]; ok {
		syntax = named
	}
	if e, ok := dataset.PixelEncoderFor(syntax); ok {
		return targetOf(e), nil
	}
	if valuerep.ValidateUID(syntax) != nil {
		return compressTarget{}, fmt.Errorf("%q is neither a syntax name nor a transfer syntax UID; the names are %s", given, targetNames())
	}
	if compress.IsEncapsulated(syntax) {
		return compressTarget{}, fmt.Errorf("%s is a compressed syntax this tool does not write; it writes %s", syntax, targetNames())
	}
	if uid.InTransferSyntaxRoot(syntax) {
		return compressTarget{}, fmt.Errorf("%s is not a compressed syntax; decompress writes native pixel data", syntax)
	}
	return compressTarget{}, fmt.Errorf("%q is neither a syntax name nor a transfer syntax UID; the names are %s", given, targetNames())
}

// targetNames lists the targets by their main names.
func targetNames() string {
	return "rle, jpeg-ls, jpeg-ls-near (with -near), jpeg2000, jpeg2000-lossy (with -ratio or -psnr), " +
		"jpeg2000-part2, jpeg2000-part2-lossy (with -ratio or -psnr), htj2k, htj2k-rpcl, htj2k-lossy (with -ratio or -psnr), jpeg-lossless, jpeg-lossless-sv1, deflated-frame, jpeg-xl, jpeg-xl-lossy (with -distance), jpeg and jpeg-extended (lossy, with -quality)"
}

// checkParams says whether the parameters given are the ones target takes:
// a lossy target's own, given and in range, and no other.
func checkParams(target compressTarget, p compressParams, nearGiven, distGiven bool) error {
	given := []struct {
		param string
		set   bool
	}{
		{paramQuality, p.quality != 0},
		{paramNear, nearGiven},
		{paramRate, p.ratio != 0 || p.psnr != 0},
		{paramDist, distGiven},
	}
	for _, g := range given {
		if param := g.param; g.set && param != target.param {
			if target.param == paramNone {
				return fmt.Errorf("%s is not for %s, which is lossless", param, target.name)
			}
			return fmt.Errorf("%s is not for %s, which takes %s", param, target.name, target.param)
		}
	}
	switch target.param {
	case paramQuality:
		if p.quality == 0 {
			// Lossy is never the default.
			return fmt.Errorf("%s is lossy; give -quality from 1 to 100 to accept that", target.name)
		}
		if p.quality < 1 || p.quality > 100 {
			return fmt.Errorf("-quality %d; it runs from 1 to 100", p.quality)
		}
	case paramNear:
		if !nearGiven {
			return fmt.Errorf("%s takes the error it may make on a sample; give -near, 0 for none", target.name)
		}
		if p.near < 0 || p.near > 255 {
			return fmt.Errorf("-near %d; it runs from 0 to 255", p.near)
		}
	case paramDist:
		if !distGiven {
			return fmt.Errorf("%s takes the distance, how much it may lose; give -distance, 0 for nothing", target.name)
		}
		if math.IsNaN(p.distance) || p.distance < 0 || p.distance > jpegxl.MaxDistance {
			return fmt.Errorf("-distance %g; it runs from 0 to %d", p.distance, jpegxl.MaxDistance)
		}
	case paramRate:
		switch {
		case p.ratio == 0 && p.psnr == 0:
			return fmt.Errorf("%s is lossy; give -ratio (a compression ratio, such as 10) or -psnr "+
				"(in decibels, such as 45) to accept that", target.name)
		case p.ratio != 0 && p.psnr != 0:
			return fmt.Errorf("give -ratio or -psnr, not both")
		case p.ratio < 0 || (p.ratio > 0 && p.ratio < 1):
			return fmt.Errorf("-ratio %g; it is 1 or more", p.ratio)
		case p.psnr < 0:
			return fmt.Errorf("-psnr %g; it is above zero", p.psnr)
		}
	}
	return nil
}

// checkChroma reads -chroma, which only JPEG Baseline takes: the one coder
// here that can halve chroma, and the syntax YBR_FULL_422 is written in.
func checkChroma(target compressTarget, chroma string) (bool, error) {
	if chroma == "" {
		return false, nil
	}
	if target.uid != compress.JPEGBaseline {
		return false, fmt.Errorf("-chroma is for jpeg (JPEG Baseline), not %s", target.name)
	}
	switch chroma {
	case "422", "4:2:2":
		return true, nil
	case "444", "4:4:4":
		return false, nil
	}
	return false, fmt.Errorf("-chroma %s; it is 422 or 444", chroma)
}

// withoutPrefix drops the "compress: " a data set's coder starts its error
// with, which the command's own prefix already says.
func withoutPrefix(err error) string {
	return strings.TrimPrefix(strings.TrimPrefix(err.Error(), "compress: "), "decompress: ")
}

// Name returns the command name.
func (cc *CompressCommand) Name() string { return "compress" }

// Description returns the command description.
func (cc *CompressCommand) Description() string {
	return "Write a file's pixel data in RLE, JPEG-LS, JPEG 2000, HTJ2K, JPEG XL, JPEG or Deflated Image Frame"
}

// AddFlags adds command flags to the flag set.
func (cc *CompressCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&cc.help, "h", false, "Show help for this command")
	fs.BoolVar(&cc.help, "help", false, "Show help for this command")
	fs.StringVar(&cc.syntax, "syntax", "", "The syntax to write: "+targetNames()+", or its UID")
	fs.IntVar(&cc.quality, "quality", 0, "For jpeg and jpeg-extended, which are lossy: quality from 1 to 100")
	fs.IntVar(&cc.near, "near", 0, "For jpeg-ls-near: the error allowed on each sample, 0 to 255 (0 is lossless)")
	fs.Float64Var(&cc.ratio, "ratio", 0, "For jpeg2000-lossy, jpeg2000-part2-lossy and htj2k-lossy: the compression ratio to meet, such as 10")
	fs.Float64Var(&cc.psnr, "psnr", 0, "For jpeg2000-lossy, jpeg2000-part2-lossy and htj2k-lossy: the PSNR to meet, in decibels, such as 45")
	fs.Float64Var(&cc.dist, "distance", 0, "For jpeg-xl-lossy: how much may be lost, 0 to 25 (below 0.5 is lossless)")
	fs.StringVar(&cc.chroma, "chroma", "", "For jpeg: 422 halves color resolution across (YBR_FULL_422); 444, the default, keeps it (YBR_FULL)")
	fs.BoolVar(&cc.inPlace, "in-place", false, "Write over the input instead of to a new file")
}

// Execute runs the compress command.
func (cc *CompressCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("compress", flag.ContinueOnError)
	cc.AddFlags(flags)
	flags.SetOutput(io.Discard)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("compress: %v\nRun 'go-dicom compress -h' for usage", err)
	}
	if cc.help {
		cc.showHelp()
		return nil
	}
	target, err := findTarget(cc.syntax)
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	// -near 0 is a value, lossless JPEG-LS Near-Lossless, and -distance 0
	// lossless JPEG XL, so whether they were given is asked of the flag set
	// and not of the value.
	nearGiven, distGiven := false, false
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "near":
			nearGiven = true
		case "distance":
			distGiven = true
		}
	})
	params := compressParams{quality: cc.quality, near: cc.near, ratio: cc.ratio, psnr: cc.psnr, distance: cc.dist}
	if err := checkParams(target, params, nearGiven, distGiven); err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	if params.chroma422, err = checkChroma(target, cc.chroma); err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	input, output, err := outputPaths("compress", positional, cc.inPlace)
	if err != nil {
		return err
	}
	df, ds, err := readForRewrite("compress", input)
	if err != nil {
		return err
	}
	if _, ok := ds.Get(tag.New(0x7FE0, 0x0010)); !ok {
		return fmt.Errorf("compress: %s has no Pixel Data to compress", input)
	}

	meta := instanceMeta(df, ds)
	if meta.TransferSyntaxUID == target.uid {
		return fmt.Errorf("compress: %s is %s already", input, target.name)
	}
	if err := target.compress(ds, params); err != nil {
		return fmt.Errorf("compress: %s: %s", input, withoutPrefix(err))
	}
	// A JPEG XL distance can round to no loss below 8 bits, which only the
	// coder knows: it records a loss in Lossy Image Compression, and a
	// lossy coder refuses pixel data that has one already.
	lossy := target.lossy(params) && lossyRecorded(ds)
	if lossy {
		// PS3.3 C.7.6.1.1.5: a lossily compressed image is a new instance.
		// The coder records the loss; the identity is the command's to give,
		// and the meta, made below from the data set, follows it.
		if _, err := newInstanceUID(ds); err != nil {
			return fmt.Errorf("compress: %w", err)
		}
		meta = instanceMeta(df, ds)
	}
	meta.TransferSyntaxUID = ds.TransferSyntaxUID()
	if err := writeDICOMInstance(output, meta, ds, filewriter.WriteOptions{}); err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	fmt.Printf("Wrote %s: %s (%s)\n", output, target.name, target.uid)
	if lossy {
		fmt.Printf("  lossy: Lossy Image Compression is 01, and the instance has a new SOP Instance UID, %s\n",
			meta.MediaStorageSOPInstanceUID)
	}
	return nil
}

// lossyRecorded reports whether Lossy Image Compression (0028,2110) is 01.
func lossyRecorded(ds *dataset.Dataset) bool {
	return strings.TrimSpace(ds.TextOrEmpty(tag.New(0x0028, 0x2110))) == "01"
}

func (cc *CompressCommand) showHelp() { printHelp(compressHelp) }

// compressHelp is the help of the compress command.
const compressHelp = `Write a file's pixel data in a compressed transfer syntax

USAGE:
  go-dicom compress -syntax <name|uid> [options] <input> <output>
  go-dicom compress -syntax <name|uid> [options] -in-place <file>

SYNTAXES:
  rle                     RLE Lossless                  1.2.840.10008.1.2.5
  jpeg-ls (jpegls, jls)   JPEG-LS Lossless              1.2.840.10008.1.2.4.80
  jpeg-ls-near (jls-near) JPEG-LS Near-Lossless, -near  1.2.840.10008.1.2.4.81
  jpeg2000 (j2k)          JPEG 2000 Lossless            1.2.840.10008.1.2.4.90
  jpeg2000-lossy          JPEG 2000, lossy, -ratio      1.2.840.10008.1.2.4.91
    (j2k-lossy)             or -psnr
  jpeg2000-part2          JPEG 2000 Part 2 Lossless     1.2.840.10008.1.2.4.92
    (j2k-part2)
  jpeg2000-part2-lossy    JPEG 2000 Part 2, lossy,      1.2.840.10008.1.2.4.93
    (j2k-part2-lossy)       -ratio or -psnr
  htj2k                   HTJ2K Lossless                1.2.840.10008.1.2.4.201
  htj2k-rpcl              HTJ2K Lossless, RPCL order    1.2.840.10008.1.2.4.202
  htj2k-lossy             HTJ2K, lossy, -ratio or       1.2.840.10008.1.2.4.203
                            -psnr
  jpeg-lossless           JPEG Lossless, Process 14     1.2.840.10008.1.2.4.57
  jpeg-lossless-sv1       JPEG Lossless, predictor 1    1.2.840.10008.1.2.4.70
  deflated-frame          Deflated Image Frame          1.2.840.10008.1.2.8.1
    (deflated-image-frame)  Compression, any image,
                            1-bit segmentations too
  jpeg-xl (jpegxl, jxl)   JPEG XL Lossless              1.2.840.10008.1.2.4.110
  jpeg-xl-lossy           JPEG XL, -distance            1.2.840.10008.1.2.4.112
    (jpegxl-lossy,
    jxl-lossy)
  jpeg (jpeg-baseline)    JPEG Baseline, lossy,         1.2.840.10008.1.2.4.50
                            -quality
  jpeg-extended           JPEG Extended (12-bit),       1.2.840.10008.1.2.4.51
    (jpeg-12bit)            lossy, -quality

  The lossless ones return every sample as it was. Compressed pixel data is
  decoded first, so a file moves from one syntax to another. A lossy one is
  used only when its parameter is given: what to lose is never chosen for you.

OPTIONS:
  -syntax <name|uid>   The syntax to write (required).
  -quality <1-100>     For jpeg and jpeg-extended, and required with them. They
                       lose detail at every quality.
  -chroma <422|444>    For jpeg: 422 codes color with its chroma halved across,
                       YBR_FULL_422, smaller and losing color detail finer than
                       two pixels; 444, the default, keeps every pixel's
                       chroma, YBR_FULL.
  -near <0-255>        For jpeg-ls-near, and required with it: every sample
                       comes back within this much of its value. 0 is lossless.
  -distance <0-25>     For jpeg-xl-lossy, and required with it: how much may
                       be lost. A gray sample comes back within half a
                       quantization step of its value, a color one within
                       two; the step is 3 at distance 1 for 8 bits, and
                       scales with the bit depth.
                       Below 0.5 is lossless. Not cjxl's perceptual scale.
  -ratio <r>           For jpeg2000-lossy, jpeg2000-part2-lossy and
                       htj2k-lossy: the compression ratio to meet, the
                       codestream no larger than the samples over r.
  -psnr <dB>           For the same, instead of -ratio: the PSNR the decoded
                       image is to have at least.
  -in-place            Write over the input, through a new file renamed over it.
  -h, -help            Show this help message

WHAT CHANGES:
  The transfer syntax and Pixel Data. A color image says Planar Configuration
  0; an RGB image in lossless JPEG 2000 (Part 1 or 2) and HTJ2K is YBR_RCT, in
  lossy JPEG 2000 (Part 1 or 2) and HTJ2K YBR_ICT, and in JPEG Baseline and Extended YBR_FULL; lossless JPEG and JPEG-LS keep
  RGB. JPEG Baseline takes 8-bit unsigned grayscale and color; JPEG Extended
  takes those and unsigned grayscale of up to 12 bits stored; JPEG-LS with
  -near above 0 and JPEG XL with a -distance that loses take unsigned images. Lossy JPEG 2000 and HTJ2K take signed
  images too.
  Lossless: the SOP Instance UID is kept, and so is any record of a loss
  made before.
  Lossy: Lossy Image Compression becomes 01, its ratio and method
  (ISO_10918_1, ISO_14495_1, ISO_15444_1, ISO_15444_15 or ISO_18181_1) are added to any recorded, and the
  instance is given a new SOP Instance UID, since a lossy copy is a different
  instance (PS3.3 C.7.6.1.1.5). Pixel data that has been through a lossy
  coding already (Lossy Image Compression 01, or a lossy syntax) is refused:
  a second loss is never added. A lossless syntax still takes it.

EXAMPLES:
  go-dicom compress -syntax rle ct.dcm ct-rle.dcm
  go-dicom compress -syntax jpeg-ls -in-place mr.dcm
  go-dicom compress -syntax jpeg-lossless-sv1 ct.dcm ct-jpll.dcm
  go-dicom compress -syntax deflated-frame seg.dcm seg-deflated.dcm
  go-dicom compress -syntax 1.2.840.10008.1.2.4.90 us.dcm us-j2k.dcm
  go-dicom compress -syntax jpeg -quality 90 sc.dcm sc-jpeg.dcm
  go-dicom compress -syntax jpeg -quality 90 -chroma 422 us.dcm us-jpeg.dcm
  go-dicom compress -syntax jpeg-extended -quality 90 cr.dcm cr-jpeg12.dcm
  go-dicom compress -syntax jpeg-ls-near -near 2 us.dcm us-jls.dcm
  go-dicom compress -syntax jpeg2000-lossy -ratio 10 mr.dcm mr-j2k.dcm
`

// Name returns the command name.
func (dc *DecompressCommand) Name() string { return "decompress" }

// Description returns the command description.
func (dc *DecompressCommand) Description() string {
	return "Write a file's pixel data uncompressed"
}

// AddFlags adds command flags to the flag set.
func (dc *DecompressCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&dc.help, "h", false, "Show help for this command")
	fs.BoolVar(&dc.help, "help", false, "Show help for this command")
	fs.BoolVar(&dc.inPlace, "in-place", false, "Write over the input instead of to a new file")
}

// Execute runs the decompress command.
func (dc *DecompressCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("decompress", flag.ContinueOnError)
	dc.AddFlags(flags)
	flags.SetOutput(io.Discard)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("decompress: %v\nRun 'go-dicom decompress -h' for usage", err)
	}
	if dc.help {
		dc.showHelp()
		return nil
	}
	input, output, err := outputPaths("decompress", positional, dc.inPlace)
	if err != nil {
		return err
	}
	df, ds, err := readForRewrite("decompress", input)
	if err != nil {
		return err
	}
	meta := instanceMeta(df, ds)
	if !compress.IsEncapsulated(meta.TransferSyntaxUID) {
		return fmt.Errorf("decompress: %s is not compressed: its transfer syntax is %s", input, meta.TransferSyntaxUID)
	}
	if err := ds.DecompressInPlace(); err != nil {
		return fmt.Errorf("decompress: %s: %s", input, withoutPrefix(err))
	}
	if _, ok := ds.Get(tag.New(0x7FE0, 0x0010)); ok {
		meta.TransferSyntaxUID = ds.TransferSyntaxUID()
	} else {
		// No pixel data: nothing to decode, and the data set is written in
		// the native syntax all the same.
		meta.TransferSyntaxUID = uid.ExplicitVRLittleEndian().String()
	}
	if err := writeDICOMInstance(output, meta, ds, filewriter.WriteOptions{}); err != nil {
		return fmt.Errorf("decompress: %w", err)
	}
	fmt.Printf("Wrote %s: Explicit VR Little Endian (%s)\n", output, meta.TransferSyntaxUID)
	return nil
}

func (dc *DecompressCommand) showHelp() {
	printHelp(`Write a file's pixel data uncompressed

USAGE:
  go-dicom decompress [options] <input> <output>
  go-dicom decompress [options] -in-place <file>

  Decodes the pixel data of a compressed file, in any syntax this tool
  reads (RLE, JPEG Baseline, Extended and Lossless, JPEG-LS, JPEG 2000, HTJ2K,
  JPEG XL, Deflated Image Frame Compression), and writes it as Explicit VR
  Little Endian.

OPTIONS:
  -in-place   Write over the input, through a new file renamed over it.
  -h, -help   Show this help message

WHAT CHANGES:
  The transfer syntax and Pixel Data, and what describes the samples as
  they come out: Planar Configuration 0 for color, YBR_FULL for a 4:2:2
  JPEG, RGB for a JPEG 2000 color transform. The SOP Instance UID is kept,
  and so is Lossy Image Compression: decoding does not undo a loss.

EXAMPLES:
  go-dicom decompress ct-jpeg.dcm ct.dcm
  go-dicom decompress -in-place us.dcm
`)
}
