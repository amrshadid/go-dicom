package cli

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/tag"
)

// ConvertCommand converts DICOM files to other formats.
type ConvertCommand struct {
	inputFile  string
	outputFile string
	format     string
	compressed bool
	help       bool

	// For --format png and jpeg.
	window   string
	voi      string
	frame    string
	quality  int
	icc      string
	overlays string
	annotate string

	// For --pstate.
	state    string
	viewport string
	pitch    string
}

// NewConvertCommand creates a new convert command.
func NewConvertCommand() *ConvertCommand {
	return &ConvertCommand{
		format: "json",
	}
}

// Name returns the command name.
func (cc *ConvertCommand) Name() string {
	return "convert"
}

// Description returns the command description.
func (cc *ConvertCommand) Description() string {
	return "Convert DICOM files to other formats (json, csv, nifti, png, jpeg, mp4, mpg, h264, h265)"
}

// AddFlags adds command flags to the flag set.
func (cc *ConvertCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&cc.help, "h", false, "Show help for this command")
	fs.BoolVar(&cc.help, "help", false, "Show help for this command")
	fs.StringVar(&cc.format, "format", "json", "Output format: json, dicom-json, dicom-xml, csv, nifti, png, jpeg, and for a video mp4, mpg, h264, h265 (default: from the output's extension, else json)")
	fs.BoolVar(&cc.compressed, "compress", false, "Write the output gzipped (json, csv, nifti); a name ending in .gz is written so too")
	fs.StringVar(&cc.window, "window", "", "For png and jpeg: window as center,width (default: the file's)")
	fs.StringVar(&cc.voi, "voi", "", "For png and jpeg: the file's own window or VOI LUT to use, as N, window:N or table:N, from 1")
	fs.StringVar(&cc.frame, "frame", "", "For png and jpeg: a frame number from 1, or all (default: 1)")
	fs.IntVar(&cc.quality, "quality", 90, "For jpeg: quality from 1 to 100")
	fs.StringVar(&cc.overlays, "overlays", "none", "For png and jpeg: overlay planes to draw, all, none or groups such as 6000,6002")
	fs.StringVar(&cc.annotate, "annotate", "", "For png and jpeg: text to burn in, patient, technique or patient,technique")
	fs.StringVar(&cc.icc, "icc", "", "For png and jpeg: convert into srgb, adobergb, rommrgb or displayp3 through the image's ICC profile")
	fs.StringVar(&cc.state, "pstate", "", "For png and jpeg: a presentation state file to show the image through")
	fs.StringVar(&cc.viewport, "viewport", "", "With --pstate: the box the displayed area is shown in, as width,height")
	fs.StringVar(&cc.pitch, "pixel-pitch", "", "With --pstate: the size of a display pixel in millimeters, for TRUE SIZE")
}

// Execute runs the convert command.
func (cc *ConvertCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("convert", flag.ContinueOnError)
	cc.AddFlags(fs)

	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("convert: failed to parse flags: %v", err)
	}

	// Check if help flag was set
	if cc.help {
		cc.showHelp()
		return nil
	}

	remainingArgs := positional
	if len(remainingArgs) < 2 {
		return fmt.Errorf("convert: missing arguments (input output)\nRun 'go-dicom convert -h' for usage")
	}

	cc.inputFile = remainingArgs[0]
	cc.outputFile = remainingArgs[1]

	// With no --format the output's name says what it is: ct.png is a PNG
	// and ct.nii.gz a gzipped NIfTI file. A name ending in .gz is gzip
	// whatever the format; --format given is taken as given.
	formatGiven := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "format" {
			formatGiven = true
		}
	})
	inferred, gzipped := formatOfName(cc.outputFile)
	if !formatGiven && inferred != "" {
		cc.format = inferred
	}
	if gzipped {
		cc.compressed = true
	}

	if _, err := os.Stat(cc.inputFile); os.IsNotExist(err) {
		return fmt.Errorf("convert: input file not found: %s", cc.inputFile)
	}

	validFormats := map[string]bool{
		"json":  true,
		"csv":   true,
		"nifti": true,
		"png":   true,
		"jpeg":  true,

		"dicom-json": true,
		"dicom-xml":  true,
	}
	if !validFormats[cc.format] && !isVideoFormat(cc.format) {
		return fmt.Errorf("convert: unsupported format: %s", cc.format)
	}
	if (cc.state != "" || cc.viewport != "" || cc.pitch != "") && cc.format != "png" && cc.format != "jpeg" {
		return fmt.Errorf("convert: --pstate, --viewport and --pixel-pitch are for png and jpeg, not %s", cc.format)
	}

	// A video's stream, written out as it is or put in another container,
	// never decoded.
	if isVideoFormat(cc.format) {
		if cc.compressed {
			return fmt.Errorf("convert: --compress does not apply to %s, which is compressed already", cc.format)
		}
		if err := writeVideoFormat(cc.inputFile, cc.outputFile, strings.ToLower(cc.format)); err != nil {
			return fmt.Errorf("convert: %v", err)
		}
		fmt.Printf("Wrote %s\n", cc.outputFile)
		return nil
	}

	// DICOM JSON is made from the data set, sequences and binary values
	// included, which the element list behind "json" leaves out.
	if cc.format == "dicom-json" {
		if cc.compressed {
			return fmt.Errorf("convert: --compress does not apply to dicom-json")
		}
		return convertToDICOMJSON(cc.inputFile, cc.outputFile)
	}
	if cc.format == "dicom-xml" {
		if cc.compressed {
			return fmt.Errorf("convert: --compress does not apply to dicom-xml")
		}
		return convertToDICOMXML(cc.inputFile, cc.outputFile)
	}

	// An image is rendered from the data set, not from the element list the
	// other formats are built on, and may be several files.
	if cc.format == "png" || cc.format == "jpeg" {
		if cc.compressed {
			return fmt.Errorf("convert: --compress does not apply to %s, which is compressed already", cc.format)
		}
		opts := imageOptions{
			format: cc.format, window: cc.window, voi: cc.voi, frame: cc.frame, quality: cc.quality,
			colorSpace: dataset.RenderColorSpace(cc.icc), overlays: cc.overlays, annotate: cc.annotate,
		}
		var written []string
		var err error
		if cc.state != "" {
			written, err = writePresentation(cc.inputFile, cc.outputFile, opts,
				stateOptions{state: cc.state, viewport: cc.viewport, pitch: cc.pitch})
		} else if cc.viewport != "" || cc.pitch != "" {
			err = fmt.Errorf("--viewport and --pixel-pitch go with --pstate")
		} else {
			written, err = convertToImages(cc.inputFile, cc.outputFile, opts)
		}
		if err != nil {
			return fmt.Errorf("convert: %v", err)
		}
		for _, name := range written {
			fmt.Printf("Wrote %s\n", name)
		}
		return nil
	}

	fmt.Printf("Reading DICOM file: %s\n", cc.inputFile)
	elements, err := readDICOMFile(cc.inputFile)
	if err != nil {
		return fmt.Errorf("convert: failed to read DICOM file: %v", err)
	}

	fmt.Printf("Converting to %s format (%d elements)...\n", cc.format, len(elements))

	var data []byte
	switch cc.format {
	case "json":
		data, err = convertToJSON(elements)
	case "csv":
		data, err = convertToCSV(elements)
	case "nifti":
		data, err = convertToNifti(cc.inputFile)
	}

	if err != nil {
		return fmt.Errorf("convert: conversion failed: %v", err)
	}

	if cc.compressed {
		fmt.Println("Applying gzip compression...")
		originalSize := len(data)
		compressed, err := gzipBytes(data)
		if err != nil {
			return fmt.Errorf("convert: compression failed: %v", err)
		}
		data = compressed
		fmt.Printf("Compression ratio: %.1f%% (%d -> %d bytes)\n",
			float64(len(data))/float64(originalSize)*100, originalSize, len(data))
	}

	fmt.Printf("Writing output: %s\n", cc.outputFile)
	if err := atomicfile.WriteFile(cc.outputFile, data, 0o644); err != nil {
		return fmt.Errorf("convert: failed to write output file: %v", err)
	}

	fmt.Printf("Output size: %d bytes\n", len(data))
	if cc.compressed {
		fmt.Println("Conversion completed successfully (compressed)!")
	} else {
		fmt.Println("Conversion completed successfully!")
	}

	return nil
}

// formatOfName returns the format an output name's extension stands for, ""
// when it stands for none, and whether the name ends in .gz, which is looked
// past: ct.nii.gz is NIfTI, gzipped.
func formatOfName(name string) (format string, gzipped bool) {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".gz") {
		gzipped = true
		lower = strings.TrimSuffix(lower, ".gz")
	}
	switch filepath.Ext(lower) {
	case ".json":
		format = "json"
	case ".csv":
		format = "csv"
	case ".nii":
		format = "nifti"
	case ".png":
		format = "png"
	case ".jpg", ".jpeg":
		format = "jpeg"
	case ".xml":
		format = "dicom-xml"
	case ".mp4":
		format = "mp4"
	case ".mpg", ".mpeg", ".m2v":
		format = "mpg"
	case ".264", ".h264":
		format = "h264"
	case ".265", ".h265", ".hevc":
		format = "h265"
	}
	return format, gzipped
}

// gzipBytes returns data as one gzip member (RFC 1952), which is what a
// .nii.gz holds and what gzip and NIfTI tools read.
func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// convertToDICOMJSON writes the data set as the DICOM JSON Model (PS3.18
// Annex F), binary values inline, which `create` reads back.
//
// The model has no file meta, so it cannot say what transfer syntax the
// pixel data is in. Native pixel data needs nothing more; encapsulated
// fragments are written as they are and the syntax to give `create` is
// printed, since decoding them here would make a different file.
func convertToDICOMJSON(input, output string) error {
	df, ds, err := readForRewrite("convert", input)
	if err != nil {
		return err
	}
	m, err := ds.ToDICOMJSON()
	if err != nil {
		return fmt.Errorf("convert: %w", err)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("convert: %w", err)
	}
	if err := atomicfile.WriteFile(output, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("convert: %w", err)
	}
	fmt.Printf("Wrote %s: DICOM JSON, %d top-level elements\n", output, len(m))
	if syntax := instanceMeta(df, ds).TransferSyntaxUID; compress.IsEncapsulated(syntax) && ds.Contains(tag.New(0x7FE0, 0x0010)) {
		fmt.Printf("  its Pixel Data is compressed, in %s; create it back with -syntax %s\n", syntax, syntax)
	}
	return nil
}

// convertToDICOMXML writes the data set as the Native DICOM Model (PS3.19
// Annex A), binary values inline, which `create` reads back, as DICOM JSON
// is written; what holds for the transfer syntax there holds here.
func convertToDICOMXML(input, output string) error {
	df, ds, err := readForRewrite("convert", input)
	if err != nil {
		return err
	}
	// Replaced whole: a failure part way leaves the file that was there, not
	// a truncated one.
	err = atomicfile.Replace(output, 0o644, func(f *os.File) error {
		return ds.WriteDICOMXML(f, dataset.DICOMXMLOptions{})
	})
	if err != nil {
		return fmt.Errorf("convert: %w", err)
	}
	fmt.Printf("Wrote %s: Native DICOM Model XML, %d top-level elements\n", output, ds.Length())
	if syntax := instanceMeta(df, ds).TransferSyntaxUID; compress.IsEncapsulated(syntax) && ds.Contains(tag.New(0x7FE0, 0x0010)) {
		fmt.Printf("  its Pixel Data is compressed, in %s; create it back with -syntax %s\n", syntax, syntax)
	}
	return nil
}

// showHelp displays help information for the convert command.
func (cc *ConvertCommand) showHelp() {
	printHelp(`COMMAND: convert - Convert DICOM to other formats

USAGE:
  go-dicom convert <input> <output> [options]

DESCRIPTION:
  Convert a DICOM file to another format for integration with other tools
  or for data analysis.

OPTIONS:
  -h, --help          Show help for this command
  --format <format>   Output format: json, dicom-json, dicom-xml, csv, nifti,
                      png, jpeg, and for a video mp4, mpg, h264, h265.
                      Default: the output's extension says it (.json, .csv,
                      .nii, .png, .jpg or .jpeg, .xml for dicom-xml, .mp4,
                      .mpg, .264, .265), and json for any other name.
  --compress          Write the output gzipped (json, csv, nifti). A name
                      ending in .gz, such as image.nii.gz, is written gzipped
                      without it.

DICOM JSON (--format dicom-json):
  The DICOM JSON Model of PS3.18 Annex F, as DICOMweb serves it: every
  element, sequences and binary values (as InlineBinary) included, which
  "go-dicom create" reads back into a file. "json" is a flat rendering for
  reading, without sequences or binary values, and cannot be read back.

DICOM XML (--format dicom-xml):
  The Native DICOM Model of PS3.19 Annex A, as dcmtk's dcm2xml
  --native-format writes it: the same data set as dicom-json, in XML, with
  DS and IS kept as written. "go-dicom create" reads it back into a file.

IMAGES (--format png or jpeg):
  --window <c,w>      Window center and width, in the image's output units
                      (Hounsfield units for CT). Default: the file's own
                      window, or the full range of the data when it has none.
  --voi <choice>      Which of the file's own windows and VOI LUTs to use,
                      when it has several (PS3.3 C.11.2): N for the Nth of
                      all of them, its VOI LUT Sequence items first and then
                      its windows, or window:N or table:N, counted from 1.
                      Default: the first VOI LUT, else the first window. A
                      choice the file does not have is refused with the list
                      of those it has.
  --frame <n|all>     The frame to write, counted from 1 (default: 1). With
                      "all", each frame is written beside the output name as
                      name-0001.png, name-0002.png and so on.
  --quality <1-100>   JPEG quality (default: 90). PNG is lossless.
  --overlays <which>  Draw the file's overlay planes (PS3.3 C.9) in white
                      over the picture: all, none, or groups in hexadecimal
                      such as 6000,6002 (default: none). Overlays embedded
                      in the pixel data's unused bits are drawn too; a group
                      the file does not have is refused.
  --annotate <which>  Burn text into the picture's corners: patient (name,
                      ID, birth date, sex), technique (modality, study
                      date, series and instance, frame, window, slice,
                      kVp and mAs), or patient,technique. A picture under
                      64 pixels on a side gets none.
  --icc <space>       Convert the picture through the image's ICC profile
                      into srgb, adobergb, rommrgb or displayp3, and embed
                      that color space's profile instead of the image's. An
                      image without a profile is taken to be sRGB. Matrix
                      and tone curve profiles and those of lookup tables,
                      integer or floating point, are applied; a link,
                      abstract or named color profile is refused.

  --pstate <file>     Show the image through a presentation state (PS3.3
                      A.33: grayscale, color, pseudo-color, XA/XRF or
                      variable modality LUT) that refers to it: its lookup
                      tables, mask subtraction, shutters, activated overlays,
                      displayed area, rotation and flip, and graphic and
                      text annotations, in the order of PS3.4 N.2. --frame
                      chooses among the frames it names, all of them with
                      "all". --window, --voi, --overlays and --annotate do
                      not go with it. A Blending state, which needs two
                      series registered, is refused.
  --viewport <w,h>    With --pstate: the box the displayed area is shown
                      in. SCALE TO FIT makes it as large as fits; MAGNIFY
                      and TRUE SIZE are cut to it about the center. Default:
                      the displayed area at one pixel an image column.
  --pixel-pitch <mm>  With --pstate: the size of a display pixel, for TRUE
                      SIZE. Without it TRUE SIZE is shown as SCALE TO FIT,
                      with a warning.

  The image is what a viewer shows: through the file's lookup tables or its
  rescale and window, inverted where MONOCHROME1 or Presentation LUT Shape
  says, and color converted to RGB, at 8 bits. An image's ICC profile goes
  into the PNG or JPEG as it is, so a viewer that manages color shows it as
  the image means; the samples are not converted unless --icc asks. Apart
  from that profile, which describes a device, it holds pixels only, so
  none of the file's attributes are in it. Text burned into the picture
  itself still is.

VIDEO (--format mp4, mpg, h264 or h265):
  The video stream of an MPEG-2, H.264 or HEVC file (PS3.5 8.2.5 to
  8.2.11), written without decoding it. mp4 is an MP4 file: one held as
  MP4 is written as it is, H.264 or HEVC in a transport stream or bare is
  put into a fragmented MP4 with every NAL unit unchanged; MPEG-2 has no
  MP4 form here. h264 and h265 are the Annex B stream, mpg the MPEG-2
  stream as it is held (elementary, program or transport stream). The
  stream is read where it lies in the file, so a long video is not held
  in memory. With --format png or jpeg and --frame N, a frame of an
  MPEG-2 video, or an intra frame of an H.264 or HEVC video, is decoded and
  written as a picture, in RGB; an H.264 or HEVC frame predicted from other frames
  is refused, naming the nearest frames that decode.

EXAMPLES:
  go-dicom convert patient.dcm output.json
  go-dicom convert patient.dcm output.json --format json
  go-dicom convert patient.dcm dicom.json --format dicom-json
  go-dicom convert patient.dcm dicom.xml --format dicom-xml
  go-dicom convert patient.dcm data.csv --format csv
  go-dicom convert patient.dcm image.nii --format nifti
  go-dicom convert patient.dcm image.nii.gz
  go-dicom convert ct.dcm ct.png --format png --window 40,400
  go-dicom convert ct.dcm low.png --voi window:2
  go-dicom convert cine.dcm frame.jpg --format jpeg --frame all
  go-dicom convert slide.dcm slide.png --format png --icc srgb
  go-dicom convert ct.dcm ct.png --pstate ps.dcm --viewport 512,512
  go-dicom convert endoscopy.dcm endoscopy.mp4
  go-dicom convert endoscopy.dcm endoscopy.265 --format h265
  go-dicom convert patient.dcm output.json.gz --compress
  go-dicom convert -h
`)
}
