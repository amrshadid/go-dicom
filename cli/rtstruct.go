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
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/rtstruct"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/volume"
)

// rtstructSchemaVersion is the version of the document `rtstruct info -json`
// prints; it goes up when a field is renamed, removed or changes meaning.
const rtstructSchemaVersion = 1

// RTStructCommand reads an RT Structure Set and exports one of its ROIs.
type RTStructCommand struct {
	help bool
	// out is where the text and the JSON go; nil means standard output.
	out io.Writer
}

// Name returns the command name.
func (rc *RTStructCommand) Name() string { return "rtstruct" }

// Description returns the command description.
func (rc *RTStructCommand) Description() string {
	return "Read an RT Structure Set, or export one of its ROIs as PNG or NIfTI"
}

// AddFlags adds command flags to the flag set.
func (rc *RTStructCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&rc.help, "h", false, "Show help for this command")
	fs.BoolVar(&rc.help, "help", false, "Show help for this command")
}

// Execute runs the rtstruct command.
func (rc *RTStructCommand) Execute(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("rtstruct: expected info or export\nRun 'go-dicom rtstruct -h' for usage")
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		rc.showHelp()
		return nil
	case "info":
		return rc.info(args[1:])
	case "export":
		return rc.export(args[1:])
	}
	return fmt.Errorf("rtstruct: unknown subcommand %q; the subcommands are info and export\nRun 'go-dicom rtstruct -h' for usage", args[0])
}

func (rc *RTStructCommand) showHelp() {
	printHelp(`COMMAND: rtstruct - Read an RT Structure Set, export one of its ROIs

USAGE:
  go-dicom rtstruct info <file> [-json]
  go-dicom rtstruct export <file> -roi NAME|NUMBER -series <dir> -format png|nifti [-o <out>] [-rule evenodd|union] [-tolerance <mm>] [-resample <mm>]

DESCRIPTION:
  An RT Structure Set (PS3.3 A.19) holds the contours of a patient's structures
  (organs, targets, avoidance regions) on the images of a series.

  info    Print what the set says: its label, the frame of reference, the images
          it refers to, and every ROI with its number, name, interpreted type,
          generation algorithm, display color, and its contours by geometric
          type with their point counts; and what could not be understood.
  export  Fill the closed contours of one ROI on the grid of the series the set
          was made on, and write the mask as PNG pictures (one per slice with a
          voxel set, to a directory) or as one NIfTI volume (uint8, 0 and 1, on
          the series' grid). A voxel is in when its center is in the contour
          (the even-odd rule of matplotlib and scikit-image): a planning system
          that fills sub-voxels counts differently at the boundary. Contours that
          enclose no area (points, open contours) or that are not parallel to the
          image plane or lie between two slices are reported and not filled.

OPTIONS:
  -h, --help          Show help for this command

  info:
  -json               Print the document as JSON, with "schemaVersion" 1

  export:
  -roi NAME|NUMBER    The ROI to export, by name or by ROI Number (required)
  -series <dir>       The series the contours lie on: DICOM files of one series (required)
  -format png|nifti   The pictures or the volume (required)
  -o <out>            For png a directory (default <file>-roi<N>), for nifti a
                      file (default <file>-roi<N>.nii; a name ending .gz is compressed)
  -rule <r>           How the contours of a slice combine: evenodd (the default;
                      an inner contour is a hole) or union
  -tolerance <mm>     How far a contour's points may be from a slice (default the
                      larger of 0.01 and 1% of the slice spacing)
  -resample <mm>      For nifti, a series whose slices are at unequal distances
                      (a slice missing, spacing that changes) is refused unless
                      you ask for a regular grid: the mask is put on slices this
                      many millimeters apart (nearest neighbor). png never needs it:
                      each slice is filled on its own plane.
`)
}

func readStructureSet(path string) (*rtstruct.StructureSet, error) {
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %v", path, err)
	}
	s, err := rtstruct.Read(df.GetDataset())
	if err != nil {
		return s, fmt.Errorf("%s: %v", path, err)
	}
	return s, nil
}

// ---- info

type rtContourDoc struct {
	Type   string `json:"type"`
	Count  int    `json:"count"`
	Points int    `json:"points"`
}

type rtROIDoc struct {
	Number          int            `json:"number"`
	Name            string         `json:"name"`
	Description     string         `json:"description,omitempty"`
	InterpretedType string         `json:"interpretedType,omitempty"`
	Algorithm       string         `json:"algorithm,omitempty"`
	Color           *[3]uint8      `json:"color,omitempty"`
	Contours        []rtContourDoc `json:"contours"`
}

type rtInfoDoc struct {
	SchemaVersion        int        `json:"schemaVersion"`
	File                 string     `json:"file"`
	Label                string     `json:"label"`
	Name                 string     `json:"name,omitempty"`
	Date                 string     `json:"date,omitempty"`
	Time                 string     `json:"time,omitempty"`
	FrameOfReferenceUIDs []string   `json:"frameOfReferenceUIDs"`
	ReferencedImages     int        `json:"referencedImages"`
	ROIs                 []rtROIDoc `json:"rois"`
	Findings             []string   `json:"findings"`
}

func (rc *RTStructCommand) info(args []string) error {
	fs := flag.NewFlagSet("rtstruct info", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "")
	help := fs.Bool("h", false, "")
	fs.BoolVar(help, "help", false, "")
	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("rtstruct info: failed to parse flags: %v", err)
	}
	if *help {
		rc.showHelp()
		return nil
	}
	if len(positional) != 1 {
		return fmt.Errorf("rtstruct info: expected one file, got %d\nRun 'go-dicom rtstruct -h' for usage", len(positional))
	}
	s, err := readStructureSet(positional[0])
	if err != nil && s == nil {
		return fmt.Errorf("rtstruct info: %v", err)
	}
	doc := &rtInfoDoc{
		SchemaVersion: rtstructSchemaVersion, File: positional[0], Label: s.Label, Name: s.Name, Date: s.Date, Time: s.Time,
		FrameOfReferenceUIDs: append([]string{}, s.FrameOfReferenceUIDs...), ReferencedImages: len(s.References),
		ROIs: []rtROIDoc{}, Findings: []string{},
	}
	for _, r := range s.ROIs {
		d := rtROIDoc{Number: r.Number, Name: r.Name, Description: r.Description, InterpretedType: r.InterpretedType,
			Algorithm: r.Algorithm, Color: r.Color, Contours: []rtContourDoc{}}
		byType := map[string]*rtContourDoc{}
		var types []string
		for _, c := range r.Contours {
			e, ok := byType[c.Type]
			if !ok {
				e = &rtContourDoc{Type: c.Type}
				byType[c.Type] = e
				types = append(types, c.Type)
			}
			e.Count++
			e.Points += len(c.Points)
		}
		sort.Strings(types)
		for _, t := range types {
			d.Contours = append(d.Contours, *byType[t])
		}
		doc.ROIs = append(doc.ROIs, d)
	}
	for _, f := range s.Findings {
		doc.Findings = append(doc.Findings, f.String())
	}
	if err != nil {
		doc.Findings = append(doc.Findings, err.Error())
	}
	out := orStdout(rc.out)
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(doc)
	}
	return doc.writeText(out)
}

func (d *rtInfoDoc) writeText(out io.Writer) error {
	w := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format, args...) }
	w("RT Structure Set %q", d.Label)
	if d.Name != "" && d.Name != d.Label {
		w(" (%s)", d.Name)
	}
	w("\n")
	if d.Date != "" {
		w("Made %s %s\n", d.Date, d.Time)
	}
	for _, f := range d.FrameOfReferenceUIDs {
		w("Frame of reference %s\n", f)
	}
	w("%d referenced image(s)\n", d.ReferencedImages)
	w("%d ROI(s)\n", len(d.ROIs))
	for _, r := range d.ROIs {
		w("  %d  %q", r.Number, r.Name)
		if r.InterpretedType != "" {
			w("  %s", r.InterpretedType)
		}
		if r.Algorithm != "" {
			w("  %s", strings.ToLower(r.Algorithm))
		}
		if r.Color != nil {
			w("  color %d,%d,%d", r.Color[0], r.Color[1], r.Color[2])
		}
		w("\n")
		for _, c := range r.Contours {
			w("      %d %s contour(s), %d point(s)\n", c.Count, c.Type, c.Points)
		}
		if len(r.Contours) == 0 {
			w("      no contour\n")
		}
	}
	for _, f := range d.Findings {
		w("Finding: %s\n", f)
	}
	return nil
}

// ---- export

func (rc *RTStructCommand) export(args []string) error {
	fs := flag.NewFlagSet("rtstruct export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	roiArg := fs.String("roi", "", "")
	series := fs.String("series", "", "")
	format := fs.String("format", "", "")
	outPath := fs.String("o", "", "")
	rule := fs.String("rule", "evenodd", "")
	tolerance := fs.Float64("tolerance", 0, "")
	resample := fs.Float64("resample", 0, "")
	help := fs.Bool("h", false, "")
	fs.BoolVar(help, "help", false, "")
	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("rtstruct export: failed to parse flags: %v", err)
	}
	if *help {
		rc.showHelp()
		return nil
	}
	if len(positional) != 1 {
		return fmt.Errorf("rtstruct export: expected one file, got %d\nRun 'go-dicom rtstruct -h' for usage", len(positional))
	}
	if *roiArg == "" {
		return fmt.Errorf("rtstruct export: -roi is required, the name or number of an ROI (see 'rtstruct info')")
	}
	if *series == "" {
		return fmt.Errorf("rtstruct export: -series <dir> is required, the series the contours lie on")
	}
	if *format != "png" && *format != "nifti" {
		return fmt.Errorf("rtstruct export: -format is png or nifti")
	}
	opts := rtstruct.RasterOptions{Tolerance: *tolerance}
	switch *rule {
	case "evenodd":
	case "union":
		opts.Rule = rtstruct.Union
	default:
		return fmt.Errorf("rtstruct export: -rule is evenodd or union")
	}
	file := positional[0]
	s, err := readStructureSet(file)
	if err != nil {
		return fmt.Errorf("rtstruct export: %v", err)
	}
	roi, err := pickROI(s, *roiArg)
	if err != nil {
		return fmt.Errorf("rtstruct export: %s: %v", file, err)
	}
	sources, err := loadSeries(*series)
	if err != nil {
		return fmt.Errorf("rtstruct export: %v", err)
	}
	v, err := volume.Assemble(sources, volume.Options{})
	if err != nil {
		return fmt.Errorf("rtstruct export: the series is not one volume: %v", err)
	}
	if *resample != 0 && *format != "nifti" {
		return fmt.Errorf("rtstruct export: -resample is for -format nifti; the pictures are made on each slice of the series as it is")
	}
	if *format == "nifti" && !v.Regular && *resample == 0 {
		return unevenRefusal("rtstruct export", v)
	}
	opts.Sources = sources
	res, err := roi.Rasterize(v, opts)
	if err != nil {
		return fmt.Errorf("rtstruct export: %v", err)
	}
	out := orStdout(rc.out)
	for _, u := range res.Unmatched {
		_, _ = fmt.Fprintf(out, "Not filled: contour %d of ROI %d: %s\n", u.Contour+1, u.ROI, u.Reason)
	}
	for _, f := range res.Findings {
		_, _ = fmt.Fprintf(out, "Finding: %s\n", f)
	}
	if res.Voxels() == 0 {
		return fmt.Errorf("rtstruct export: ROI %d %q has no contour that fills a voxel of the series", roi.Number, roi.Name)
	}
	base := strings.TrimSuffix(file, filepath.Ext(file))
	if *format == "png" {
		dir := *outPath
		if dir == "" {
			dir = fmt.Sprintf("%s-roi%d", base, roi.Number)
		}
		return rc.exportPNG(res, v, roi, dir)
	}
	target := *outPath
	if target == "" {
		target = fmt.Sprintf("%s-roi%d.nii", base, roi.Number)
	}
	if *resample != 0 {
		to, err := regularGrid(v, *resample)
		if err != nil {
			return fmt.Errorf("rtstruct export: %v", err)
		}
		mask, err := volume.Resample(v.Grid(), res.Mask.Data, to, volume.Nearest)
		if err != nil {
			return fmt.Errorf("rtstruct export: %v", err)
		}
		res.Mask = seg.MaskArray{Rows: to.Rows, Columns: to.Columns, Data: mask}
		v = to
	}
	return rc.exportNifti(res, v, roi, target)
}

// pickROI finds the ROI a -roi argument means: a number is an ROI Number when
// one has it, else the argument is a name (exact match first, then ignoring case);
// a name used by two ROIs is refused.
func pickROI(s *rtstruct.StructureSet, arg string) (*rtstruct.ROI, error) {
	if n, err := strconv.Atoi(arg); err == nil {
		if r, ok := s.ROI(n); ok {
			return r, nil
		}
	}
	var exact, folded []*rtstruct.ROI
	for i := range s.ROIs {
		switch {
		case s.ROIs[i].Name == arg:
			exact = append(exact, &s.ROIs[i])
		case strings.EqualFold(s.ROIs[i].Name, arg):
			folded = append(folded, &s.ROIs[i])
		}
	}
	for _, found := range [][]*rtstruct.ROI{exact, folded} {
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		}
		var numbers []string
		for _, r := range found {
			numbers = append(numbers, strconv.Itoa(r.Number))
		}
		return nil, fmt.Errorf("%d ROIs are named %q (numbers %s): give the number", len(found), arg, strings.Join(numbers, ", "))
	}
	return nil, fmt.Errorf("no ROI is numbered or named %q (see 'rtstruct info')", arg)
}

func (rc *RTStructCommand) exportPNG(res *rtstruct.RasterResult, v *volume.Volume, roi *rtstruct.ROI, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("rtstruct export: %v", err)
	}
	written := 0
	for k := range v.Frames {
		plane, err := res.Mask.Plane(k)
		if err != nil {
			return fmt.Errorf("rtstruct export: %v", err)
		}
		if !bytes.Contains(plane, []byte{1}) {
			continue
		}
		img := image.NewGray(image.Rect(0, 0, v.Columns, v.Rows))
		for i, b := range plane {
			if b != 0 {
				img.SetGray(i%v.Columns, i/v.Columns, color.Gray{Y: 255})
			}
		}
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, img); err != nil {
			return fmt.Errorf("rtstruct export: %v", err)
		}
		if err := atomicfile.WriteFile(filepath.Join(dir, fmt.Sprintf("slice-%04d.png", k+1)), encoded.Bytes(), 0o644); err != nil {
			return fmt.Errorf("rtstruct export: %v", err)
		}
		written++
	}
	_, _ = fmt.Fprintf(orStdout(rc.out), "Wrote %d picture(s) of ROI %d %q to %s\n", written, roi.Number, roi.Name, dir)
	return nil
}

func (rc *RTStructCommand) exportNifti(res *rtstruct.RasterResult, v *volume.Volume, roi *rtstruct.ROI, target string) error {
	g := v.Grid()
	data := make([]uint16, len(res.Mask.Data))
	for i, b := range res.Mask.Data {
		data[i] = uint16(b)
	}
	raw, err := niftiFromGrid([3]int{g.Columns, g.Rows, g.Slices}, g.Affine, niftiUint8, data, fmt.Sprintf("ROI %d", roi.Number))
	if err != nil {
		return fmt.Errorf("rtstruct export: %v", err)
	}
	if strings.HasSuffix(target, ".gz") {
		if raw, err = gzipBytes(raw); err != nil {
			return fmt.Errorf("rtstruct export: %v", err)
		}
	}
	if err := atomicfile.WriteFile(target, raw, 0o644); err != nil {
		return fmt.Errorf("rtstruct export: %v", err)
	}
	_, _ = fmt.Fprintf(orStdout(rc.out), "Wrote ROI %d %q as a %d by %d by %d volume to %s\n", roi.Number, roi.Name, g.Columns, g.Rows, g.Slices, target)
	return nil
}
