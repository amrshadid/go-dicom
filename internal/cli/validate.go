package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// ValidateCommand checks a file against the IOD of its SOP class.
type ValidateCommand struct {
	json bool
	help bool
	// The checks beyond the module tables: each on unless turned off, and
	// notInIOD off unless turned on (validate.Options).
	vr, cid, consistency, video, retired, private, notInIOD bool
	coverage                                                bool
}

// Name returns the command name.
func (vc *ValidateCommand) Name() string { return "validate" }

// Description returns the command description.
func (vc *ValidateCommand) Description() string {
	return "Check a file against what its SOP class requires (PS3.3)"
}

// AddFlags adds command flags to the flag set.
func (vc *ValidateCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&vc.help, "h", false, "Show help for this command")
	fs.BoolVar(&vc.help, "help", false, "Show help for this command")
	fs.BoolVar(&vc.json, "json", false, "Print the findings as JSON")
	fs.BoolVar(&vc.vr, "vr", true, "Check the form of every value against its VR (PS3.5 6.2)")
	fs.BoolVar(&vc.cid, "cid", true, "Check coded values against the context groups PS3.3 names (PS3.16)")
	fs.BoolVar(&vc.consistency, "consistency", true, "Check the rules that tie one attribute to another")
	fs.BoolVar(&vc.video, "video", true, "Check a video against its transfer syntax and its stream (PS3.5 8.2.5 to 8.2.11)")
	fs.BoolVar(&vc.retired, "retired", true, "Warn of retired attributes (PS3.6)")
	fs.BoolVar(&vc.private, "private", true, "Check private data elements and their creators (PS3.5 7.8.1)")
	fs.BoolVar(&vc.notInIOD, "not-in-iod", false, "Warn of standard attributes the IOD does not name")
	fs.BoolVar(&vc.coverage, "coverage", false, "Print how many of PS3.3's conditions are evaluated, and exit")
}

// options are the validate.Options the flags ask for.
func (vc *ValidateCommand) options() validate.Options {
	return validate.Options{SkipVR: !vc.vr, SkipContextGroups: !vc.cid, SkipConsistency: !vc.consistency,
		SkipVideo: !vc.video, SkipRetired: !vc.retired, SkipPrivate: !vc.private, NotInIOD: vc.notInIOD}
}

// Exit statuses of validate, by the worst finding. 1 is any command that
// could not run. The status is carried to main by ExitError.
const (
	validateWarnings = 2
	validateErrors   = 3
)

// Execute runs the validate command.
func (vc *ValidateCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("validate", flag.ContinueOnError)
	vc.AddFlags(flags)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("validate: failed to parse flags: %v", err)
	}
	if vc.help {
		vc.showHelp()
		return nil
	}
	if vc.coverage {
		printCoverage()
		return nil
	}
	if len(positional) != 1 {
		return fmt.Errorf("validate: expected one file\nRun 'go-dicom validate -h' for usage")
	}
	path := positional[0]

	report, err := checkFileWith(path, true, vc.options())
	if err != nil {
		return fmt.Errorf("validate: %s: %w", path, err)
	}
	report.Sort()

	if vc.json {
		out := struct {
			File string `json:"file"`
			*validate.Report
			Counts map[string]int `json:"counts"`
		}{path, report, map[string]int{
			"error":       report.Count(validate.Error),
			"warning":     report.Count(validate.Warning),
			"not checked": report.Count(validate.NotChecked),
		}}
		if out.Findings == nil {
			out.Findings = []validate.Finding{}
		}
		data, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fmt.Errorf("validate: %w", err)
		}
		fmt.Println(string(data))
	} else {
		printReport(path, report)
	}

	errors, warnings := report.Count(validate.Error), report.Count(validate.Warning)
	switch {
	case errors > 0:
		return &ExitError{Code: validateErrors, Err: fmt.Errorf("validate: %s: %d error(s), %d warning(s)", path, errors, warnings)}
	case warnings > 0:
		return &ExitError{Code: validateWarnings, Err: fmt.Errorf("validate: %s: %d warning(s)", path, warnings)}
	}
	return nil
}

// validateBulkThreshold is the longest binary value validate still reads into
// memory. The checker needs a bulk value's presence and length, never its
// bytes, so Pixel Data and long OB, OW, OF... values stay in the file. Short
// ones are read, as a few binary attributes have values to check.
const validateBulkThreshold = 1024

// validateFile reads a file and checks it, with its bulk values left in the
// file: memory follows the metadata and not the image. A 200 MB CT took 240
// MB to check when it was read whole.
func validateFile(path string) (*validate.Report, error) {
	return checkFile(path, true)
}

// checkFile reads a file, with its bulk values left in it or not, and checks
// it. The IOD is the data set's SOP Class UID's, or the file meta's when the
// data set has none, which is then reported as missing like any other Type 1
// attribute.
//
// A deflated file is read the same way: its values are in the inflated bytes
// (PS3.5 A.5), which the read counts without holding.
func checkFile(path string, skipBulk bool) (*validate.Report, error) {
	return checkFileWith(path, skipBulk, validate.Options{})
}

// checkFileWith is checkFile with the checks beyond the module tables chosen
// by opts.
func checkFileWith(path string, skipBulk bool, opts validate.Options) (*validate.Report, error) {
	df, err := readForValidation(path, skipBulk)
	if err != nil {
		return nil, err
	}
	ds := df.GetDataset()
	if skipBulk {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if ds, opts.Values, err = df.GetDatasetWithValuesIn(f); err != nil {
			return nil, err
		}
	}
	if m := df.FileMetaInfo; m != nil && opts.FileMeta == nil {
		opts.FileMeta = &validate.FileMeta{MediaStorageSOPClassUID: m.MediaStorageSOPClassUID,
			MediaStorageSOPInstanceUID: m.MediaStorageSOPInstanceUID, TransferSyntaxUID: m.TransferSyntaxUID,
			Elements: fileMetaElements(df)}
	}
	if ds.TextOrEmpty(tag.New(0x0008, 0x0016)) == "" && df.FileMetaInfo != nil && df.FileMetaInfo.MediaStorageSOPClassUID != "" {
		return validate.DatasetWithOptions(ds, df.FileMetaInfo.MediaStorageSOPClassUID, opts)
	}
	return validate.DatasetWithOptions(ds, "", opts)
}

// fileMetaElements are the elements of a file's group 0002 as it holds them,
// for validate's checks of PS3.10 Table 7.1-1: the VR written for each, and
// the group length first when there is one.
func fileMetaElements(df *filereader.DICOMFile) []validate.FileMetaElement {
	out := []validate.FileMetaElement{}
	elems := df.MetaElements
	if df.MetaGroupLength != nil {
		elems = append([]*filereader.DataElementValue{df.MetaGroupLength}, elems...)
	}
	for _, e := range elems {
		vr := e.WrittenVR
		if vr == "" {
			vr = e.VR
		}
		out = append(out, validate.FileMetaElement{Tag: uint32(e.Tag), VR: vr, Value: e.Value})
	}
	return out
}

// readForValidation reads a file, with its bulk values left in it or not.
func readForValidation(path string, skipBulk bool) (*filereader.DICOMFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
		filereader.ReadOptions{SkipBulkData: skipBulk, BulkDataThreshold: validateBulkThreshold})
}

// printReport prints a report as text: what it was checked as, each finding
// on a line, worst first, and the counts.
func printReport(path string, r *validate.Report) {
	fmt.Printf("%s: %s, checked as the %s IOD (PS3.3 %s, %s)\n", path, r.SOPClassUID, r.IOD, r.IODSection, r.Edition)
	for _, f := range r.Findings {
		where := f.Module
		if f.Path != "" {
			where = f.Path + " " + f.Name
		}
		rule := f.Rule
		if f.Code != "" {
			rule += " (" + f.Code + ")"
		}
		fmt.Printf("  %-11s %s: %s: %s [%s; %s]\n", f.Severity, where, rule, f.Message, f.Module, f.Reference)
	}
	fmt.Printf("%d error(s), %d warning(s), %d not checked\n",
		r.Count(validate.Error), r.Count(validate.Warning), r.Count(validate.NotChecked))
}

// printCoverage prints how many of PS3.3's conditions the checker evaluates.
func printCoverage() {
	c := validate.Coverage()
	pct := func(n, of int) float64 { return 100 * float64(n) / float64(max(of, 1)) }
	fmt.Printf("Conditions of PS3.3 %s evaluated:\n", validate.Edition())
	line := func(what string, evaluated, of, only int) {
		fmt.Printf("  %-29s %4d of %4d (%.0f%%), %d of them by its own presence\n", what, evaluated, of,
			pct(evaluated, of), only)
	}
	line("Type 1C and 2C attributes", c.AttributesEvaluated, c.Attributes, c.AttributesRecordedOnlyHere)
	line("Conditional modules", c.ModulesEvaluated, c.Modules, c.ModulesRecordedOnlyHere)
	line("Conditional functional groups", c.FunctionalGroupsEvaluated, c.FunctionalGroups, c.FunctionalGroupsRecordedOnlyHere)
	fmt.Println("A condition decided by its own presence asks about something only the module, macro or attribute")
	fmt.Println("records (\"Required if cardiac synchronization was applied\"): it is neither required nor forbidden.")
}

func (vc *ValidateCommand) showHelp() {
	printHelp(`Check a file against what its SOP class requires

USAGE:
  go-dicom validate [--json] [-vr=false] [-cid=false] [-consistency=false]
                    [-video=false] [-retired=false] [-private=false] [-not-in-iod] <file>
  go-dicom validate -coverage

  The file's SOP Class UID names its IOD (PS3.4 Table B.5-1), and the IOD
  its modules (PS3.3 Annex A). Each module that is Mandatory, or that is
  present, is checked attribute by attribute against its table (PS3.3 Annex
  C), into sequences:

    Type 1   present, with a value          Type 2   present
    Value Multiplicity, from the dictionary (PS3.6)
    Enumerated Values (an error) and Defined Terms (a warning) where the
      table, or the section it names for the attribute, lists them
    how many items a sequence holds, where its description says

  An enhanced multi-frame image's Shared and Per-Frame Functional Groups
  are checked against the IOD's Functional Group Macros table: each macro
  the IOD requires is there for every frame, none is in both or where the
  table forbids it, and each is checked like a module.

  Each overlay group (6000 to 601E, even) is checked against the Overlay
  Plane module on its own, and what it lacks is reported by its tag in that
  group: an overlay with no Overlay Rows is an error for (6002,0010).

  The rules are generated from the standard (the edition is printed), not
  written by hand. Pixel Data and other bulk values are left in the file:
  their presence and length are checked, not their bytes.

  A condition PS3.3 states in a fixed form naming one attribute ("Required
  if Pixel Data Provider URL (0028,7FE0) is not present", "... is present",
  "... has a Value of YES") is evaluated: a Type 1C or 2C attribute, or a
  Conditional module, absent where its condition holds is an error, and so
  is one present where it does not, unless PS3.3 says "May be present
  otherwise".

  Beyond the module tables, and each on unless turned off:

    Value Representation  the form of every value, wherever it is: its
      characters, length, date, time, number and UID syntax, PN groups and
      components, padding (PS3.5 6.2); an error
    Context Group  a code not in the context group PS3.3 names for the
      attribute (PS3.16): an error for a non-extensible group the attribute
      is defined by, a warning otherwise
    Consistency  rules that tie one attribute to another: Bits Stored and
      High Bit, Pixel Data's length, the file meta's UIDs
    Video  for MPEG-2, H.264 and HEVC: the attributes the transfer syntax
      fixes (PS3.5 8.2.5 to 8.2.11), and Rows, Columns, Number of Frames,
      Frame Time, Cine Rate and Bits Stored against what the stream holds,
      with its profile, level, chroma format and container against the
      syntax; an error, each with a code such as video-rows-mismatch
    Retired  a warning for each retired attribute (PS3.6)
    Private  a private data element without the Private Creator of its
      block, and a Private Creator that is empty, not LO, repeated in its
      group or outside the default repertoire (PS3.5 7.8.1); an error

  and, when asked, Not in IOD: a warning for each standard attribute no
  module of the IOD names.

NOT CHECKED:
  A condition PS3.3 states in prose is reported as "not checked", never
  passed. -coverage prints how many are evaluated.

OPTIONS:
  --json             Print the findings as JSON
  -vr=false          Leave out the value representation checks
  -cid=false         Leave out the context group checks
  -consistency=false Leave out the rules between attributes
  -video=false       Leave out the checks of a video against its syntax and
                     its stream
  -retired=false     Leave out the warnings for retired attributes
  -private=false     Leave out the checks of private data elements and
                     their creators (PS3.5 7.8.1)
  -not-in-iod        Warn of standard attributes the IOD does not name
  -coverage          Print how many conditions are evaluated, and exit
  -h, -help          Show this help message

EXIT STATUS:
  0  no error or warning     2  warnings, no error
  1  the file could not be checked     3  errors

EXAMPLES:
  go-dicom validate ct.dcm
  go-dicom validate --json ct.dcm
`)
}
