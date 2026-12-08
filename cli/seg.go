package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/internal/planemap"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// segSchemaVersion is the version of the document `seg info -json` prints; it
// goes up when a field is renamed, removed or changes meaning.
const segSchemaVersion = 1

// SegCommand reads a segmentation, exports a segment of it, and makes one from
// a mask.
type SegCommand struct {
	// Version is what the command writes in the Software Versions of the
	// segmentations it makes.
	Version string
	help    bool
	// out is where the text and the JSON go; nil means standard output.
	out io.Writer
}

// Name returns the command name.
func (sc *SegCommand) Name() string { return "seg" }

// Description returns the command description.
func (sc *SegCommand) Description() string {
	return "Read a segmentation, export a segment as PNG or NIfTI, or make one from a NIfTI mask"
}

// AddFlags adds command flags to the flag set.
func (sc *SegCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&sc.help, "h", false, "Show help for this command")
	fs.BoolVar(&sc.help, "help", false, "Show help for this command")
}

// Execute runs the seg command.
func (sc *SegCommand) Execute(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("seg: expected info, export or create\nRun 'go-dicom seg -h' for usage")
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		sc.showHelp()
		return nil
	case "info":
		return sc.info(args[1:])
	case "export":
		return sc.export(args[1:])
	case "create":
		return sc.create(args[1:])
	}
	return fmt.Errorf("seg: unknown subcommand %q; the subcommands are info, export and create\nRun 'go-dicom seg -h' for usage", args[0])
}

func (sc *SegCommand) showHelp() {
	printHelp(`COMMAND: seg - Read a segmentation, export a segment, make one from a mask

USAGE:
  go-dicom seg info <file> [-json]
  go-dicom seg export <file> -segment N -format png|nifti [-source <dir>] [-o <out>]
  go-dicom seg create -source <dir> -mask <mask.nii[.gz]> -labels <labels.json> -o <out.dcm> [options]

DESCRIPTION:
  A segmentation (PS3.3 A.51) holds masks of the segments of an image: a
  BINARY one the pixels of each segment, a FRACTIONAL one a degree from 0 to a
  maximum, a LABELMAP one the number of the segment in every pixel.

  info    Print what the object says: its type, size, segments (number, label,
          property, algorithm), the frames of each and how each frame is tied
          to a source image, and what could not be understood. Reads any
          segmentation, whatever its transfer syntax.
  export  Write one segment as PNG pictures (one per frame, to a directory) or
          as one NIfTI volume. With -source <dir>, the series the segmentation
          was made on, the NIfTI is on the grid of that series, empty planes
          included; without it the grid is the one the frames' own positions
          make, and gaps between frames are filled with zeros when they are
          whole steps.
  create  Make a segmentation of a mask in NIfTI-1 (.nii or .nii.gz, uint8,
          int16 or float32) on a source series, with the segments described
          in a JSON file. The mask's affine must be the source series' grid,
          up to a permutation or flip of its axes: anything else is refused,
          as is a value in the mask the labels do not describe. Nothing is
          resampled, unless you give -resample.

OPTIONS:
  -h, --help          Show help for this command

  info:
  -json               Print the document as JSON, with "schemaVersion" 1

  export:
  -segment N          The segment to export (required)
  -format png|nifti   The picture or the volume (required)
  -source <dir>       The source series, for a NIfTI on its grid
  -o <out>            For png a directory (default <file>-segment<N>), for nifti
                      a file (default <file>-segment<N>.nii)
  -resample <mm>      For nifti on a source series whose slices are at unequal
                      distances (a slice missing, spacing that changes): a NIfTI
                      volume has one distance, so it is refused unless you ask for
                      slices this many millimeters apart (nearest neighbor)

  create:
  -source <dir>       The source series (required): DICOM files of one series
  -mask <file>        The mask, NIfTI-1 (required)
  -labels <file>      The JSON that describes the segments (required)
  -o <file>           The DICOM file to write (required)
  -type <t>           binary (the default), labelmap or fractional
  -fractional-type    probability (the default) or occupancy, for fractional
  -max-fractional N   Maximum Fractional Value, 1 to 255 (default 255)
  -deflate            Write Deflated Image Frame Compression (binary only)
  -keep-empty         Write the planes with no pixel set
  -tolerance <mm>     How far the mask's grid may be from the series' (default 0.01)
  -resample           Take, for each slice of the series, the nearest voxel of the
                      mask wherever its grid lies; needed when the series' slices are
                      at unequal distances (nothing is resampled otherwise)

LABELS FILE:
  {
    "contentLabel": "LESION",              required: capitals, digits, _ and space
    "seriesNumber": 901,                   required
    "seriesDescription": "Lesion",
    "contentDescription": "", "contentCreatorName": "", "instanceNumber": 1,
    "equipment": {"manufacturer": "...", "modelName": "...",
                  "softwareVersions": "...", "deviceSerialNumber": "..."},
    "segments": [
      {"value": 1,                         the value in the mask: the Segment Number
       "label": "Lesion",
       "category": {"code": "49755003", "scheme": "SCT", "meaning": "Morphologically Altered Structure"},
       "type": {"code": "4147007", "scheme": "SCT", "meaning": "Mass"},
       "algorithm": "MANUAL", "algorithmName": "", "description": ""}
    ]
  }
  For fractional there is one segment, and the mask holds 0 to 1.
`)
}

// readSeg reads a segmentation, with its pixels.
func readSeg(path string) (*dataset.Dataset, *seg.Segmentation, error) {
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read %s: %v", path, err)
	}
	ds := df.GetDataset()
	s, err := seg.Read(ds)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %v", path, err)
	}
	if s.SOPClassUID != seg.SegmentationStorage && s.SOPClassUID != seg.LabelMapSegmentationStorage {
		return nil, nil, fmt.Errorf("%s is %s, not a segmentation", path, s.SOPClassUID)
	}
	return ds, s, nil
}

// ---- info

type segCodeDoc struct {
	Code    string `json:"code"`
	Scheme  string `json:"scheme"`
	Meaning string `json:"meaning,omitempty"`
}

type segSegmentDoc struct {
	Number        int          `json:"number"`
	Label         string       `json:"label"`
	Description   string       `json:"description,omitempty"`
	Category      segCodeDoc   `json:"category"`
	Type          segCodeDoc   `json:"type"`
	Algorithm     string       `json:"algorithm,omitempty"`
	AlgorithmName string       `json:"algorithmName,omitempty"`
	Frames        int          `json:"frames"`
	Modifiers     []segCodeDoc `json:"modifiers,omitempty"`
	TrackingID    string       `json:"trackingID,omitempty"`
}

type segInfoDoc struct {
	SchemaVersion       int             `json:"schemaVersion"`
	File                string          `json:"file"`
	SOPClassUID         string          `json:"sopClassUID"`
	Type                string          `json:"type"`
	FractionalType      string          `json:"fractionalType,omitempty"`
	MaxFractional       int             `json:"maxFractionalValue,omitempty"`
	Rows                int             `json:"rows"`
	Columns             int             `json:"columns"`
	BitsAllocated       int             `json:"bitsAllocated"`
	Frames              int             `json:"frames"`
	Organization        string          `json:"dimensionOrganization,omitempty"`
	SegmentsOverlap     string          `json:"segmentsOverlap,omitempty"`
	FrameOfReferenceUID string          `json:"frameOfReferenceUID,omitempty"`
	ReferencedInstances int             `json:"referencedInstances"`
	Segments            []segSegmentDoc `json:"segments"`
	// Mapping counts the frames by how they are tied to a source image: by the
	// reference they carry, or not at all.
	Mapping  map[string]int `json:"mapping"`
	Findings []string       `json:"findings"`
}

func codeDoc(c codes.Code) segCodeDoc {
	return segCodeDoc{Code: c.Value, Scheme: c.SchemeDesignator, Meaning: c.Meaning}
}

func (sc *SegCommand) info(args []string) error {
	fs := flag.NewFlagSet("seg info", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "")
	help := fs.Bool("h", false, "")
	fs.BoolVar(help, "help", false, "")
	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("seg info: failed to parse flags: %v", err)
	}
	if *help {
		sc.showHelp()
		return nil
	}
	if len(positional) != 1 {
		return fmt.Errorf("seg info: expected one file, got %d\nRun 'go-dicom seg -h' for usage", len(positional))
	}
	_, s, err := readSeg(positional[0])
	if err != nil {
		return fmt.Errorf("seg info: %v", err)
	}
	doc := &segInfoDoc{
		SchemaVersion: segSchemaVersion, File: positional[0], SOPClassUID: s.SOPClassUID, Type: s.Type.String(),
		Rows: s.Rows, Columns: s.Columns, BitsAllocated: s.BitsAllocated, Frames: len(s.Frames),
		Organization: s.Organization, SegmentsOverlap: s.SegmentsOverlap, FrameOfReferenceUID: s.FrameOfReferenceUID,
		ReferencedInstances: len(s.ReferencedSeries), Segments: []segSegmentDoc{}, Mapping: map[string]int{}, Findings: []string{},
	}
	if s.Type == seg.Fractional {
		doc.FractionalType, doc.MaxFractional = s.Fractional.String(), s.MaxFractional
	}
	perSegment := map[int]int{}
	for _, f := range s.Frames {
		doc.Mapping[f.MappedBy.String()]++
		perSegment[f.Segment]++
	}
	for _, seg := range s.Segments {
		d := segSegmentDoc{
			Number: seg.Number, Label: seg.Label, Description: seg.Description, Category: codeDoc(seg.Category),
			Type: codeDoc(seg.PropertyType), Algorithm: string(seg.Algorithm), AlgorithmName: seg.AlgorithmName,
			Frames: perSegment[seg.Number], TrackingID: seg.TrackingID,
		}
		if s.Type == 3 { // a label map's frames hold every segment
			d.Frames = len(s.Frames)
		}
		for _, m := range seg.Modifiers {
			d.Modifiers = append(d.Modifiers, codeDoc(m))
		}
		doc.Segments = append(doc.Segments, d)
	}
	for _, f := range s.Findings {
		doc.Findings = append(doc.Findings, f.String())
	}
	out := orStdout(sc.out)
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(doc)
	}
	return doc.writeText(out)
}

func (d *segInfoDoc) writeText(out io.Writer) error {
	w := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format, args...) }
	w("%s segmentation, %d by %d, %d frame(s), %d bit(s) allocated\n", d.Type, d.Rows, d.Columns, d.Frames, d.BitsAllocated)
	w("SOP class %s\n", d.SOPClassUID)
	if d.FractionalType != "" {
		w("Fractional type %s, maximum %d\n", d.FractionalType, d.MaxFractional)
	}
	if d.Organization != "" {
		w("Dimension organization %s\n", d.Organization)
	}
	if d.SegmentsOverlap != "" {
		w("Segments overlap: %s\n", d.SegmentsOverlap)
	}
	if d.FrameOfReferenceUID != "" {
		w("Frame of reference %s\n", d.FrameOfReferenceUID)
	}
	w("%d referenced instance(s)\n", d.ReferencedInstances)
	var kinds []string
	for k := range d.Mapping {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		w("  %d frame(s) mapped by %s\n", d.Mapping[k], k)
	}
	w("%d segment(s)\n", len(d.Segments))
	for _, s := range d.Segments {
		w("  %d  %q  %s [%s, %s]  %s [%s, %s]", s.Number, s.Label, s.Type.Meaning, s.Type.Code, s.Type.Scheme, s.Category.Meaning, s.Category.Code, s.Category.Scheme)
		if s.Algorithm != "" {
			w("  %s", s.Algorithm)
			if s.AlgorithmName != "" {
				w(" %s", s.AlgorithmName)
			}
		}
		w("  %d frame(s)\n", s.Frames)
	}
	for _, f := range d.Findings {
		w("Finding: %s\n", f)
	}
	return nil
}

// ---- export

func (sc *SegCommand) export(args []string) error {
	fs := flag.NewFlagSet("seg export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	segment := fs.Int("segment", 0, "")
	format := fs.String("format", "", "")
	source := fs.String("source", "", "")
	outPath := fs.String("o", "", "")
	resample := fs.Float64("resample", 0, "")
	help := fs.Bool("h", false, "")
	fs.BoolVar(help, "help", false, "")
	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("seg export: failed to parse flags: %v", err)
	}
	if *help {
		sc.showHelp()
		return nil
	}
	if len(positional) != 1 {
		return fmt.Errorf("seg export: expected one file, got %d\nRun 'go-dicom seg -h' for usage", len(positional))
	}
	if *segment < 1 {
		return fmt.Errorf("seg export: -segment N is required, the number of a segment (see 'seg info')")
	}
	if *format != "png" && *format != "nifti" {
		return fmt.Errorf("seg export: -format is png or nifti")
	}
	file := positional[0]
	ds, s, err := readSeg(file)
	if err != nil {
		return fmt.Errorf("seg export: %v", err)
	}
	if _, ok := s.Segment(*segment); !ok {
		return fmt.Errorf("seg export: %s has no segment %d", file, *segment)
	}
	p, err := s.Pixels(ds)
	if err != nil {
		return fmt.Errorf("seg export: %s: %v", file, err)
	}
	base := strings.TrimSuffix(file, filepath.Ext(file))
	if *format == "png" {
		dir := *outPath
		if dir == "" {
			dir = fmt.Sprintf("%s-segment%d", base, *segment)
		}
		return sc.exportPNG(s, p, *segment, dir)
	}
	target := *outPath
	if target == "" {
		target = fmt.Sprintf("%s-segment%d.nii", base, *segment)
	}
	return sc.exportNifti(s, p, *segment, *source, target, *resample)
}

// frameMask is the plane of a frame for a segment as bytes: the stored value for
// BINARY and FRACTIONAL, 1 where the label is the segment for a LABELMAP.
func frameMask(s *seg.Segmentation, p *seg.Pixels, frame, segment int) ([]byte, error) {
	labels, err := p.Labels(frame)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(labels))
	for i, v := range labels {
		switch {
		case s.Type == seg.LabelMap:
			if int(v) == segment {
				out[i] = 1
			}
		case v > 255:
			return nil, fmt.Errorf("frame %d holds a value of %d, which a byte does not", frame+1, v)
		default:
			out[i] = byte(v)
		}
	}
	return out, nil
}

// segmentFrames lists the frames (from 0) that hold a segment.
func segmentFrames(s *seg.Segmentation, segment int) []int {
	var out []int
	for i, f := range s.Frames {
		if s.Type == seg.LabelMap || f.Segment == segment {
			out = append(out, i)
		}
	}
	return out
}

func (sc *SegCommand) exportPNG(s *seg.Segmentation, p *seg.Pixels, segment int, dir string) error {
	frames := segmentFrames(s, segment)
	if len(frames) == 0 {
		return fmt.Errorf("seg export: segment %d has no frame", segment)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("seg export: %v", err)
	}
	scale := 255.0
	if s.Type == seg.Fractional && s.MaxFractional > 0 {
		scale = 255.0 / float64(s.MaxFractional)
	} else if s.Type != seg.Fractional {
		scale = 255
	}
	for _, i := range frames {
		mask, err := frameMask(s, p, i, segment)
		if err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
		img := image.NewGray(image.Rect(0, 0, s.Columns, s.Rows))
		for k, v := range mask {
			img.SetGray(k%s.Columns, k/s.Columns, color.Gray{Y: uint8(math.Round(float64(v) * scale))})
		}
		name := filepath.Join(dir, fmt.Sprintf("frame-%04d.png", i+1))
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, img); err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
		if err := atomicfile.WriteFile(name, encoded.Bytes(), 0o644); err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
	}
	_, _ = fmt.Fprintf(orStdout(sc.out), "Wrote %d picture(s) of segment %d to %s\n", len(frames), segment, dir)
	return nil
}

// loadSeries reads the DICOM files of a directory (the series), geometry only.
func loadSeries(dir string) ([]*dataset.Dataset, error) {
	var out []*dataset.Dataset
	var seriesUID string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{SkipBulkData: true})
		if err != nil {
			return nil // not a DICOM file
		}
		ds := df.GetDataset()
		uid := ds.TextOrEmpty(tag.New(0x0020, 0x000E))
		if seriesUID == "" {
			seriesUID = uid
		} else if uid != seriesUID {
			return fmt.Errorf("%s is of series %s and the first file is of %s: give one series", path, uid, seriesUID)
		}
		out = append(out, ds)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no DICOM file in %s", dir)
	}
	return out, nil
}

func (sc *SegCommand) exportNifti(s *seg.Segmentation, p *seg.Pixels, segment int, source, target string, resample float64) error {
	var dim [3]int
	var affine [4][4]float64
	var data []uint16
	if source != "" {
		series, err := loadSeries(source)
		if err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
		v, err := volume.Assemble(series, volume.Options{})
		if err != nil {
			return fmt.Errorf("seg export: the source series is not one volume: %v", err)
		}
		if !v.Regular && resample == 0 {
			return unevenRefusal("seg export", v)
		}
		if err := s.MapToSources(series, seg.Tolerance{}); err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
		mv, err := p.Volume(segment, v, series)
		if err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
		g := v.Grid()
		dim = [3]int{g.Columns, g.Rows, g.Slices}
		affine = g.Affine
		for k := 0; k < g.Slices; k++ {
			plane, err := mv.Plane(k)
			if err != nil {
				return fmt.Errorf("seg export: %v", err)
			}
			for _, b := range plane {
				data = append(data, uint16(b))
			}
		}
		if resample != 0 {
			to, err := regularGrid(v, resample)
			if err != nil {
				return fmt.Errorf("seg export: %v", err)
			}
			data, err = volume.Resample(g, data, to, volume.Nearest)
			if err != nil {
				return fmt.Errorf("seg export: %v", err)
			}
			g = to.Grid()
			dim = [3]int{g.Columns, g.Rows, g.Slices}
			affine = g.Affine
		}
	} else {
		var err error
		dim, affine, data, err = gridOfFrames(s, p, segment)
		if err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
	}
	raw, err := niftiFromGrid(dim, affine, niftiUint8, data, fmt.Sprintf("SEG segment %d", segment))
	if err != nil {
		return fmt.Errorf("seg export: %v", err)
	}
	if strings.HasSuffix(target, ".gz") {
		raw, err = gzipBytes(raw)
		if err != nil {
			return fmt.Errorf("seg export: %v", err)
		}
	}
	if err := atomicfile.WriteFile(target, raw, 0o644); err != nil {
		return fmt.Errorf("seg export: %v", err)
	}
	_, _ = fmt.Fprintf(orStdout(sc.out), "Wrote segment %d as a %d by %d by %d volume to %s\n", segment, dim[0], dim[1], dim[2], target)
	return nil
}

// gridOfFrames makes the grid the frames of a segment lie on, from their own
// positions: the frames are in one orientation, on one line, a whole number of
// steps apart; the steps between them with no frame are filled with zeros.
func gridOfFrames(s *seg.Segmentation, p *seg.Pixels, segment int) ([3]int, [4][4]float64, []uint16, error) {
	var dim [3]int
	var affine [4][4]float64
	frames := segmentFrames(s, segment)
	if len(frames) == 0 {
		return dim, affine, nil, fmt.Errorf("segment %d has no frame", segment)
	}
	var items []planemap.Item
	for _, i := range frames {
		f := s.Frames[i]
		if f.Position == nil || f.Orientation == nil || f.PixelSpacing == nil {
			return dim, affine, nil, fmt.Errorf("frame %d has no position, orientation or pixel spacing of its own; give -source", i+1)
		}
		items = append(items, planemap.Item{Geometry: volume.Plane{Position: *f.Position, Orientation: *f.Orientation, PixelSpacing: *f.PixelSpacing, Rows: s.Rows, Columns: s.Columns}})
	}
	layout, err := planemap.Arrange(items)
	if err != nil {
		return dim, affine, nil, fmt.Errorf("%v; give -source", err)
	}
	if layout.PerFrameOrientation {
		return dim, affine, nil, fmt.Errorf("the frames differ in orientation, so they are not a stack; give -source")
	}
	order := layout.Order
	d0 := layout.Distance[order[0]]
	step := 0.0
	for k := 1; k < len(order); k++ {
		if diff := layout.Distance[order[k]] - layout.Distance[order[k-1]]; diff > planemap.PositionTolerance && (step == 0 || diff < step) {
			step = diff
		}
	}
	slot := make([]int, len(order))
	slices := 1
	if step > 0 {
		for k, at := range order {
			m := math.Round((layout.Distance[at] - d0) / step)
			if math.Abs(layout.Distance[at]-d0-m*step) > planemap.PositionTolerance {
				return dim, affine, nil, fmt.Errorf("the frames are not a whole number of steps of %.4g mm apart (frame %d); give -source", step, frames[at]+1)
			}
			slot[k] = int(m)
		}
		slices = slot[len(slot)-1] + 1
	}
	first := items[order[0]].Geometry
	var stepVec [3]float64
	if slices > 1 {
		last := items[order[len(order)-1]].Geometry
		for a := range stepVec {
			stepVec[a] = (last.Position[a] - first.Position[a]) / float64(slices-1)
		}
		for k, at := range order {
			for a := 0; a < 3; a++ {
				want := first.Position[a] + float64(slot[k])*stepVec[a]
				if math.Abs(items[at].Geometry.Position[a]-want) > 10*planemap.PositionTolerance {
					return dim, affine, nil, fmt.Errorf("frame %d is off the line of the others; give -source", frames[at]+1)
				}
			}
		}
	} else {
		for a := range stepVec {
			stepVec[a] = layout.Normal[a]
		}
	}
	const maxVoxels = 1 << 28
	if slices*s.Rows*s.Columns > maxVoxels {
		return dim, affine, nil, fmt.Errorf("%d slices of %d by %d is more than is exported", slices, s.Rows, s.Columns)
	}
	row := [3]float64{first.Orientation[0], first.Orientation[1], first.Orientation[2]}
	col := [3]float64{first.Orientation[3], first.Orientation[4], first.Orientation[5]}
	for a := 0; a < 3; a++ {
		affine[a][0] = row[a] * first.PixelSpacing[1]
		affine[a][1] = col[a] * first.PixelSpacing[0]
		affine[a][2] = stepVec[a]
		affine[a][3] = first.Position[a]
	}
	affine[3][3] = 1
	dim = [3]int{s.Columns, s.Rows, slices}
	data := make([]uint16, slices*s.Rows*s.Columns)
	for k, at := range order {
		mask, err := frameMask(s, p, frames[at], segment)
		if err != nil {
			return dim, affine, nil, err
		}
		base := slot[k] * s.Rows * s.Columns
		for i, v := range mask {
			data[base+i] = uint16(v)
		}
	}
	return dim, affine, data, nil
}

// ---- create

type segLabelsFile struct {
	ContentLabel       string `json:"contentLabel"`
	ContentDescription string `json:"contentDescription"`
	ContentCreatorName string `json:"contentCreatorName"`
	SeriesNumber       int    `json:"seriesNumber"`
	SeriesDescription  string `json:"seriesDescription"`
	InstanceNumber     int    `json:"instanceNumber"`
	Equipment          struct {
		Manufacturer       string `json:"manufacturer"`
		ModelName          string `json:"modelName"`
		SoftwareVersions   string `json:"softwareVersions"`
		DeviceSerialNumber string `json:"deviceSerialNumber"`
	} `json:"equipment"`
	Segments []struct {
		Value         int        `json:"value"`
		Label         string     `json:"label"`
		Description   string     `json:"description"`
		Category      segCodeDoc `json:"category"`
		Type          segCodeDoc `json:"type"`
		Algorithm     string     `json:"algorithm"`
		AlgorithmName string     `json:"algorithmName"`
	} `json:"segments"`
}

func (sc *SegCommand) create(args []string) error {
	fs := flag.NewFlagSet("seg create", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	source := fs.String("source", "", "")
	maskPath := fs.String("mask", "", "")
	labelsPath := fs.String("labels", "", "")
	outPath := fs.String("o", "", "")
	typ := fs.String("type", "binary", "")
	fractional := fs.String("fractional-type", "probability", "")
	maxFractional := fs.Int("max-fractional", 255, "")
	deflate := fs.Bool("deflate", false, "")
	keepEmpty := fs.Bool("keep-empty", false, "")
	tolerance := fs.Float64("tolerance", planemap.PositionTolerance, "")
	resample := fs.Bool("resample", false, "")
	help := fs.Bool("h", false, "")
	fs.BoolVar(help, "help", false, "")
	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("seg create: failed to parse flags: %v", err)
	}
	if *help {
		sc.showHelp()
		return nil
	}
	if len(positional) != 0 {
		return fmt.Errorf("seg create: unexpected argument %q\nRun 'go-dicom seg -h' for usage", positional[0])
	}
	for name, v := range map[string]string{"-source": *source, "-mask": *maskPath, "-labels": *labelsPath, "-o": *outPath} {
		if v == "" {
			return fmt.Errorf("seg create: %s is required\nRun 'go-dicom seg -h' for usage", name)
		}
	}
	opts := seg.WriteOptions{KeepEmptyFrames: *keepEmpty}
	switch *typ {
	case "binary":
		opts.Type = seg.Binary
	case "labelmap":
		opts.Type = seg.LabelMap
	case "fractional":
		opts.Type = seg.Fractional
		opts.MaxFractional = *maxFractional
		switch *fractional {
		case "probability":
			opts.FractionalType = seg.Probability
		case "occupancy":
			opts.FractionalType = seg.Occupancy
		default:
			return fmt.Errorf("seg create: -fractional-type is probability or occupancy")
		}
	default:
		return fmt.Errorf("seg create: -type is binary, labelmap or fractional")
	}
	if *deflate {
		opts.TransferSyntax = compress.DeflatedImageFrameCompression
	}

	rawLabels, err := os.ReadFile(*labelsPath)
	if err != nil {
		return fmt.Errorf("seg create: %v", err)
	}
	var labels segLabelsFile
	dec := json.NewDecoder(strings.NewReader(string(rawLabels)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&labels); err != nil {
		return fmt.Errorf("seg create: %s: %v", *labelsPath, err)
	}
	if len(labels.Segments) == 0 {
		return fmt.Errorf("seg create: %s describes no segment", *labelsPath)
	}
	opts.ContentLabel, opts.ContentDescription, opts.ContentCreatorName = labels.ContentLabel, labels.ContentDescription, labels.ContentCreatorName
	opts.InstanceNumber = labels.InstanceNumber
	opts.Series = derive.SeriesInfo{Number: labels.SeriesNumber, Description: labels.SeriesDescription}
	opts.Equipment = derive.Equipment{
		Manufacturer: orDefault(labels.Equipment.Manufacturer, "go-dicom"), ModelName: orDefault(labels.Equipment.ModelName, "go-dicom seg create"),
		SoftwareVersions: orDefault(labels.Equipment.SoftwareVersions, orDefault(sc.Version, "go-dicom")), DeviceSerialNumber: orDefault(labels.Equipment.DeviceSerialNumber, "0"),
	}
	byValue := map[int]bool{}
	for _, l := range labels.Segments {
		if byValue[l.Value] {
			return fmt.Errorf("seg create: %s: the value %d is used by two segments", *labelsPath, l.Value)
		}
		byValue[l.Value] = true
		opts.Segments = append(opts.Segments, seg.Segment{
			Number: l.Value, Label: l.Label, Description: l.Description,
			Category:     codes.Code{Value: l.Category.Code, SchemeDesignator: l.Category.Scheme, Meaning: l.Category.Meaning},
			PropertyType: codes.Code{Value: l.Type.Code, SchemeDesignator: l.Type.Scheme, Meaning: l.Type.Meaning},
			Algorithm:    seg.AlgorithmType(strings.ToUpper(l.Algorithm)), AlgorithmName: l.AlgorithmName,
		})
	}
	if opts.Type == seg.Fractional && len(labels.Segments) != 1 {
		return fmt.Errorf("seg create: a fractional segmentation has one segment, and %s describes %d", *labelsPath, len(labels.Segments))
	}

	rawMask, err := os.ReadFile(*maskPath)
	if err != nil {
		return fmt.Errorf("seg create: %v", err)
	}
	mask, err := readNifti(rawMask)
	if err != nil {
		return fmt.Errorf("seg create: %s: %v", *maskPath, err)
	}
	series, err := loadSeries(*source)
	if err != nil {
		return fmt.Errorf("seg create: %v", err)
	}
	v, err := volume.Assemble(series, volume.Options{})
	if err != nil {
		return fmt.Errorf("seg create: the source series is not one volume: %v", err)
	}
	var onGrid []float64
	switch {
	case *resample:
		// Asked for: each slice of the series takes the nearest voxel of the
		// mask, wherever the mask's own grid lies.
		grid := volume.Grid{Columns: mask.Dim[0], Rows: mask.Dim[1], Slices: mask.Dim[2], Affine: mask.Affine}
		onGrid, err = volume.Resample(grid, mask.Data, v, volume.Nearest)
		if err != nil {
			return fmt.Errorf("seg create: %v", err)
		}
	case !v.Regular:
		return fmt.Errorf("seg create: the slices of the source series are at unequal distances (from %.4g to %.4g mm over %d slices), so the mask has no grid of the series to lie on. "+
			"Nothing is resampled unless you ask: give -resample to take, for each slice of the series, the nearest voxel of the mask",
			slices.Min(v.Intervals), slices.Max(v.Intervals), len(v.Frames))
	default:
		onGrid, err = maskOnGrid(mask, v.Grid(), *tolerance)
		if err != nil {
			return fmt.Errorf("seg create: %s does not lie on the source series: %v", *maskPath, err)
		}
	}

	masks := map[int]seg.MaskVolume{}
	g := v.Grid()
	cells := g.Rows * g.Columns
	if opts.Type == seg.Fractional {
		values := make([]float32, len(onGrid))
		for i, x := range onGrid {
			if !(x >= 0 && x <= 1) {
				return fmt.Errorf("seg create: voxel %d of the mask is %g; a fractional mask holds 0 to 1", i, x)
			}
			values[i] = float32(x)
		}
		masks[labels.Segments[0].Value] = seg.FractionArray{Rows: g.Rows, Columns: g.Columns, Data: values}
	} else {
		perSegment := map[int][]byte{}
		for i, x := range onGrid {
			if x == 0 {
				continue
			}
			n := int(x)
			if float64(n) != x {
				return fmt.Errorf("seg create: voxel %d of the mask is %g; a mask of segments holds whole numbers", i, x)
			}
			if !byValue[n] {
				return fmt.Errorf("seg create: the mask has the value %d (first at slice %d, row %d, column %d), which %s does not describe", n, i/cells, (i%cells)/g.Columns, i%g.Columns, *labelsPath)
			}
			if perSegment[n] == nil {
				perSegment[n] = make([]byte, len(onGrid))
			}
			perSegment[n][i] = 1
		}
		for n, data := range perSegment {
			masks[n] = seg.MaskArray{Rows: g.Rows, Columns: g.Columns, Data: data}
		}
		if len(masks) == 0 && !*keepEmpty {
			return fmt.Errorf("seg create: the mask has no voxel set")
		}
		for _, l := range labels.Segments {
			if masks[l.Value] == nil {
				masks[l.Value] = seg.MaskArray{Rows: g.Rows, Columns: g.Columns, Data: make([]byte, len(onGrid))}
			}
		}
	}
	ds, err := seg.FromVolume(series, v, masks, opts)
	if err != nil {
		return fmt.Errorf("seg create: %v", err)
	}
	if err := filewriter.WriteFile(context.Background(), *outPath, nil, ds, filewriter.WriteOptions{}); err != nil {
		return fmt.Errorf("seg create: %v", err)
	}
	_, _ = fmt.Fprintf(orStdout(sc.out), "Wrote %s: a %s segmentation of %d segment(s) on %d source image(s)\n", *outPath, opts.Type, len(labels.Segments), len(series))
	return nil
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// maskOnGrid returns the values of a NIfTI mask laid out on a grid (slice, row,
// column), when the mask's voxels are the grid's: its affine, through the
// grid's inverse, is a permutation of the axes with flips and a whole-voxel
// shift, to within tol millimeters. It never interpolates.
func maskOnGrid(mask *niftiImage, g volume.Grid, tol float64) ([]float64, error) {
	var a [3][4]float64
	for r := 0; r < 3; r++ {
		copy(a[r][:], g.Affine[r][:])
	}
	inv, err := g.Inverse()
	if err != nil {
		return nil, err
	}
	var m [3][4]float64
	for r := 0; r < 3; r++ {
		for c := 0; c < 4; c++ {
			for k := 0; k < 4; k++ {
				m[r][c] += inv[r][k] * mask.Affine[k][c]
			}
		}
	}
	// Each axis of the mask is one axis of the grid, whole voxels long.
	var perm [3]int
	var sign [3]int
	used := [3]bool{}
	for c := 0; c < 3; c++ {
		found := -1
		for r := 0; r < 3; r++ {
			switch {
			case math.Abs(math.Abs(m[r][c])-1) <= 1e-3:
				if found >= 0 {
					return nil, fmt.Errorf("the mask's axis %d is along two axes of the series", c)
				}
				found = r
				sign[c] = 1
				if m[r][c] < 0 {
					sign[c] = -1
				}
			case math.Abs(m[r][c]) > 1e-3:
				return nil, fmt.Errorf("the mask's axis %d is not along an axis of the series: its voxel is %.4g of the series' along axis %d (the mask has a different orientation or voxel size; resample it first)", c, m[r][c], r)
			}
		}
		if found < 0 || used[found] {
			return nil, fmt.Errorf("the mask's axes are not a permutation of the series' axes")
		}
		used[found] = true
		perm[c] = found
	}
	size := [3]int{g.Columns, g.Rows, g.Slices}
	var shift [3]int
	for r := 0; r < 3; r++ {
		shift[r] = int(math.Round(m[r][3]))
		if math.Abs(m[r][3]-float64(shift[r])) > 1e-3 {
			// The offset in millimeters along that axis of the series.
			l := math.Sqrt(a[0][r]*a[0][r] + a[1][r]*a[1][r] + a[2][r]*a[2][r])
			return nil, fmt.Errorf("the mask is %.4g mm off the series' grid along its axis %d (the tolerance is %g mm)", math.Abs(m[r][3]-float64(shift[r]))*l, r, tol)
		}
	}
	// Within the tolerance in millimeters, not voxels.
	for r := 0; r < 3; r++ {
		l := math.Sqrt(a[0][r]*a[0][r] + a[1][r]*a[1][r] + a[2][r]*a[2][r])
		if math.Abs(m[r][3]-float64(shift[r]))*l > tol {
			return nil, fmt.Errorf("the mask is %.4g mm off the series' grid along its axis %d (the tolerance is %g mm)", math.Abs(m[r][3]-float64(shift[r]))*l, r, tol)
		}
	}
	for c := 0; c < 3; c++ {
		if mask.Dim[c] != size[perm[c]] {
			return nil, fmt.Errorf("the mask is %d by %d by %d and the series %d by %d by %d (columns, rows, slices), with the axes matched", mask.Dim[0], mask.Dim[1], mask.Dim[2], size[0], size[1], size[2])
		}
	}
	// Every corner of the mask is a voxel of the series.
	for corner := 0; corner < 8; corner++ {
		var idx [3]int
		for r := 0; r < 3; r++ {
			idx[r] = shift[r]
		}
		for c := 0; c < 3; c++ {
			if corner&(1<<c) != 0 {
				idx[perm[c]] += sign[c] * (mask.Dim[c] - 1)
			}
		}
		for r := 0; r < 3; r++ {
			if idx[r] < 0 || idx[r] >= size[r] {
				return nil, fmt.Errorf("the mask extends beyond the series along its axis %d", r)
			}
		}
	}
	out := make([]float64, g.Columns*g.Rows*g.Slices)
	for k := 0; k < mask.Dim[2]; k++ {
		for j := 0; j < mask.Dim[1]; j++ {
			for i := 0; i < mask.Dim[0]; i++ {
				in := [3]int{i, j, k}
				var idx [3]int
				for r := 0; r < 3; r++ {
					idx[r] = shift[r]
				}
				for c := 0; c < 3; c++ {
					idx[perm[c]] += sign[c] * in[c]
				}
				out[(idx[2]*g.Rows+idx[1])*g.Columns+idx[0]] = mask.Data[(k*mask.Dim[1]+j)*mask.Dim[0]+i]
			}
		}
	}
	return out, nil
}
