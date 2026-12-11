package cli

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/multiframe"
)

// The two native little endian syntaxes.
const (
	implicitVRLittleEndian = compress.ImplicitVRLittleEndian
	explicitVRLittleEndian = compress.ExplicitVRLittleEndian
)

// ConvertMultiframeCommand converts CT, MR and PET images between the Classic
// single-frame form and the enhanced multi-frame form (PS3.4 C.3.5).
type ConvertMultiframeCommand struct {
	to   string
	help bool
}

// Name returns the command name.
func (c *ConvertMultiframeCommand) Name() string { return "convert-multiframe" }

// Description returns the command description.
func (c *ConvertMultiframeCommand) Description() string {
	return "Convert CT, MR and PET images between Classic single-frame and enhanced multi-frame"
}

// AddFlags adds command flags to the flag set.
func (c *ConvertMultiframeCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.help, "h", false, "Show help for this command")
	fs.BoolVar(&c.help, "help", false, "Show help for this command")
	fs.StringVar(&c.to, "to", "", "The form to write: enhanced or classic")
}

// Execute runs the convert-multiframe command.
func (c *ConvertMultiframeCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("convert-multiframe", flag.ContinueOnError)
	c.AddFlags(flags)
	flags.SetOutput(io.Discard)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("convert-multiframe: %v\nRun 'go-dicom convert-multiframe -h' for usage", err)
	}
	if c.help {
		c.showHelp()
		return nil
	}
	var view multiframe.View
	switch c.to {
	case "enhanced":
		view = multiframe.EnhancedView
	case "classic":
		view = multiframe.ClassicView
	default:
		return fmt.Errorf("convert-multiframe: -to is enhanced or classic, not %q\nRun 'go-dicom convert-multiframe -h' for usage", c.to)
	}
	if len(positional) < 2 {
		return fmt.Errorf("convert-multiframe: expected one or more input files or directories and an output directory\nRun 'go-dicom convert-multiframe -h' for usage")
	}
	outDir := positional[len(positional)-1]
	paths, err := multiframeInputs(positional[:len(positional)-1])
	if err != nil {
		return err
	}
	var set []*dataset.Dataset
	// How each source was encoded, by SOP Instance UID, so that a result is
	// written in the character set (and the syntax) of what it was made from.
	encodings := map[string]dataset.SourceEncoding{}
	// The file each source was read from, by SOP Instance UID, whose meta a
	// result made from it carries (filewriter.MetaForDataset).
	files := map[string]*filereader.DICOMFile{}
	for _, p := range paths {
		df, ds, err := readForRewrite("convert-multiframe", p)
		if err != nil {
			return err
		}
		enc, haveEncoding := ds.SourceEncoding()
		if ts := instanceMeta(df, ds).TransferSyntaxUID; compress.IsEncapsulated(ts) {
			if err := ds.DecompressInPlace(); err != nil {
				return fmt.Errorf("convert-multiframe: %s: %s", p, withoutPrefix(err))
			}
			enc.TransferSyntaxUID = explicitVRLittleEndian
		}
		if haveEncoding {
			encodings[ds.TextOrEmpty(sopInstanceUIDTag)] = enc
		}
		files[ds.TextOrEmpty(sopInstanceUIDTag)] = df
		set = append(set, ds)
	}
	res, err := multiframe.ApplyView(set, view, multiframe.Options{})
	if err != nil {
		return fmt.Errorf("convert-multiframe: %w", err)
	}
	for _, u := range res.Unconverted {
		fmt.Fprintf(os.Stderr, "convert-multiframe: %d instance(s) not converted: %s\n", len(u.SOPInstanceUIDs), withoutPrefix(u.Reason))
	}
	if len(res.Conversions) == 0 {
		return fmt.Errorf("convert-multiframe: nothing to convert to %s: no %s in the input", c.to, map[string]string{
			"enhanced": "Classic CT, MR or PET images of a series",
			"classic":  "enhanced or Legacy Converted CT, MR or PET image",
		}[c.to])
	}
	results := map[string]bool{}
	from := map[string]string{} // result UID -> the first source's
	for _, cv := range res.Conversions {
		for _, r := range cv.Results {
			results[r] = true
			from[r] = cv.Sources[0]
		}
	}
	written := 0
	for _, ds := range res.Instances {
		u := ds.TextOrEmpty(sopInstanceUIDTag)
		if !results[u] {
			continue
		}
		// The first source's meta, its AE titles and Private Information
		// among it, naming the new instance; the preamble was that file's.
		meta := filewriter.MetaForDataset(files[from[u]], ds)
		meta.TransferSyntaxUID, meta.Preamble = explicitVRLittleEndian, nil
		// Written as its source was: its Specific Character Set declared as
		// the source declared it, and text unchanged since it was read as the
		// bytes read, so that a Latin-1 series stays Latin-1 instead of
		// becoming ISO_IR 192 (WriteOptions.Preserve). Preserve keeps bytes
		// only in the syntax they were read in, so the result takes the
		// source's when it is Implicit or Explicit VR Little Endian, the two
		// whose pixel data this command reads and writes as it is.
		if enc, ok := encodings[from[u]]; ok {
			ds.SetSourceEncoding(enc)
			if enc.TransferSyntaxUID == implicitVRLittleEndian || enc.TransferSyntaxUID == explicitVRLittleEndian {
				meta.TransferSyntaxUID = enc.TransferSyntaxUID
			}
		}
		out := filepath.Join(outDir, u+".dcm")
		if err := writeDICOMInstance(out, meta, ds, filewriter.WriteOptions{Preserve: true}); err != nil {
			return fmt.Errorf("convert-multiframe: %w", err)
		}
		written++
	}
	fmt.Printf("Wrote %d %s instance(s) to %s\n", written, c.to, outDir)
	return nil
}

// multiframeInputs expands directories into the files below them, in name order.
func multiframeInputs(args []string) ([]string, error) {
	var paths []string
	for _, a := range args {
		info, err := os.Stat(a)
		if err != nil {
			return nil, fmt.Errorf("convert-multiframe: %w", err)
		}
		if !info.IsDir() {
			paths = append(paths, a)
			continue
		}
		var found []string
		err = filepath.WalkDir(a, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !e.IsDir() {
				found = append(found, p)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("convert-multiframe: %w", err)
		}
		sort.Strings(found)
		paths = append(paths, found...)
	}
	return paths, nil
}

func (c *ConvertMultiframeCommand) showHelp() {
	printHelp(`Convert CT, MR and PET images between Classic single-frame and enhanced multi-frame

USAGE:
  go-dicom convert-multiframe -to enhanced <file|dir>... <output-dir>
  go-dicom convert-multiframe -to classic <file|dir>... <output-dir>

  -to enhanced  The Classic CT, MR or PET images of each series become one
                Legacy Converted Enhanced image (PS3.3 A.70, A.71, A.72), in
                the order of their Instance Number. What is the same in every
                image is in the Shared Functional Groups, what differs in the
                Per-Frame Functional Groups, and what no macro holds in the
                Unassigned Converted Attributes (C.7.6.16.2.25).
  -to classic   Each enhanced or Legacy Converted image becomes one Classic
                image for each frame.

  Other instances in the input are not written. Directories are read
  recursively. The result files are named by SOP Instance UID.

OPTIONS:
  -to <form>  enhanced or classic
  -h, -help   Show this help message

WHAT CHANGES:
  Every converted instance has a new SOP Instance UID, derived from the
  images it is made of, so converting the same images again gives the same
  UIDs (PS3.4 C.3.5), and a Contributing Equipment Sequence item naming this
  tool. A MONOCHROME1 image is written MONOCHROME2, as the enhanced IODs
  require, with its samples inverted. Compressed input is decoded; the
  output is Explicit VR Little Endian, or the syntax of the source when that
  is Implicit VR Little Endian. The Specific Character Set of the source is
  kept, and text it held is written as the bytes it had.

EXAMPLES:
  go-dicom convert-multiframe -to enhanced ct-series/ enhanced/
  go-dicom convert-multiframe -to classic enhanced/ classic/
`)
}
