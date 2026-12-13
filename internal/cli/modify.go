package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/amrshadid/go-dicom/filewriter"
)

// ModifyCommand sets, inserts and deletes attributes of a DICOM file, one at
// a path or everywhere they occur, with a binary value taken from a file.
type ModifyCommand struct {
	edits         editList
	newUID        bool
	inPlace       bool
	ignoreMissing bool
	help          bool
	unencodable   filewriter.UnencodablePolicy
}

// editList collects -set, -insert and -delete in the order they were given:
// the three flags share it, so an insert followed by a delete of the same
// attribute does what it says.
type editList struct {
	edits []edit
}

// editFlag is one of the edit flags, appending to the shared list.
type editFlag struct {
	list *editList
	kind editKind
	// name is the flag as given, for the messages; fromFile and everywhere
	// are the two ways the edit differs from its plain form.
	name       string
	fromFile   bool
	everywhere bool
}

func (f editFlag) String() string { return "" }

func (f editFlag) Set(value string) error {
	e, err := parseEdit(f.kind, value)
	if err == nil {
		e.flagName, e.fromFile, e.everywhere = f.name, f.fromFile, f.everywhere
		err = e.checkMode()
	}
	if err != nil {
		return err
	}
	f.list.edits = append(f.list.edits, e)
	return nil
}

// Name returns the command name.
func (mc *ModifyCommand) Name() string {
	return "modify"
}

// Description returns the command description.
func (mc *ModifyCommand) Description() string {
	return "Set, insert or delete attributes of a DICOM file"
}

// AddFlags adds command flags to the flag set.
func (mc *ModifyCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&mc.help, "h", false, "Show help for this command")
	fs.BoolVar(&mc.help, "help", false, "Show help for this command")
	fs.Var(editFlag{list: &mc.edits, kind: editSet, name: "-set"}, "set", "Change an attribute that is there: path=value (repeatable)")
	fs.Var(editFlag{list: &mc.edits, kind: editInsert, name: "-insert"}, "insert", "Set an attribute, creating it and the items on its path: path=value (repeatable)")
	fs.Var(editFlag{list: &mc.edits, kind: editDelete, name: "-delete"}, "delete", "Remove an attribute, or an item when the path ends in one (repeatable)")
	fs.Var(editFlag{list: &mc.edits, kind: editSet, name: "-set-file", fromFile: true}, "set-file", "Change a binary attribute that is there to the bytes of a file: path=file (repeatable)")
	fs.Var(editFlag{list: &mc.edits, kind: editInsert, name: "-insert-file", fromFile: true}, "insert-file", "Set a binary attribute to the bytes of a file: path=file (repeatable)")
	fs.Var(editFlag{list: &mc.edits, kind: editSet, name: "-set-all", everywhere: true}, "set-all", "Change an attribute wherever it is, in every item of every sequence: tag=value (repeatable)")
	fs.Var(editFlag{list: &mc.edits, kind: editDelete, name: "-delete-all", everywhere: true}, "delete-all", "Remove an attribute wherever it is, in every item of every sequence (repeatable)")
	fs.BoolVar(&mc.newUID, "new-uid", false, "Give the instance a new SOP Instance UID")
	fs.BoolVar(&mc.inPlace, "in-place", false, "Write over the input instead of to a new file")
	fs.BoolVar(&mc.ignoreMissing, "ignore-missing", false, "Skip a -set or -delete whose attribute is not in the file")
	fs.Var(unencodableFlag{policy: &mc.unencodable}, "unencodable", unencodableUsage)
}

// Execute runs the modify command.
func (mc *ModifyCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("modify", flag.ContinueOnError)
	mc.AddFlags(flags)
	// A refused edit is reported once, in the error, not under a usage
	// listing that buries it.
	flags.SetOutput(io.Discard)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("modify: %v\nRun 'go-dicom modify -h' for usage", err)
	}
	if mc.help {
		mc.showHelp()
		return nil
	}

	input, output, err := outputPaths("modify", positional, mc.inPlace)
	if err != nil {
		return err
	}
	if len(mc.edits.edits) == 0 && !mc.newUID {
		return fmt.Errorf("modify: nothing to do; give -set, -insert, -delete, -set-file, -insert-file, -set-all, -delete-all or -new-uid")
	}
	df, ds, err := readForRewrite("modify", input)
	if err != nil {
		return err
	}

	// Everything is applied before anything is written, so a refused edit
	// leaves no file behind and the input untouched.
	changed := 0
	for i := range mc.edits.edits {
		mc.edits.edits[i].unencodable = mc.unencodable
	}
	for _, e := range mc.edits.edits {
		n, err := e.apply(ds)
		if errors.Is(err, errMissing) && mc.ignoreMissing {
			fmt.Fprintf(os.Stderr, "skipped %s %s: %v\n", e.flagName, e.given, err)
			continue
		}
		if err != nil {
			return fmt.Errorf("modify: %s %s: %w", e.flagName, e.given, err)
		}
		changed += n
	}
	if mc.newUID {
		if _, err := newInstanceUID(ds); err != nil {
			return fmt.Errorf("modify: %w", err)
		}
		changed++
	}

	meta := instanceMeta(df, ds)
	if err := writeDICOMInstance(output, meta, ds, filewriter.WriteOptions{UnencodableText: mc.unencodable, Preserve: true}); err != nil {
		return fmt.Errorf("modify: %w", err)
	}
	fmt.Printf("Wrote %s: %d change(s), transfer syntax %s\n", output, changed, meta.TransferSyntaxUID)
	return nil
}

func (mc *ModifyCommand) showHelp() {
	printHelp(`Set, insert or delete attributes of a DICOM file

USAGE:
  go-dicom modify [options] <input> <output>
  go-dicom modify [options] -in-place <file>

  The input is read whole, every edit is made in the order given, and the
  result is written to <output>. Nothing is written if any edit is refused.
  The input is changed only with -in-place, and then through a new file
  renamed over it, so it is never left half written.

OPTIONS:
  -set <path>=<value>     Change an attribute that is in the file. It is an
                          error if it is not (dcmodify -m).
  -insert <path>=<value>  Set an attribute whether it is there or not,
                          creating the sequences and items on its path
                          (dcmodify -i).
  -delete <path>          Remove an attribute, or an item when the path ends
                          in [n], or every item with [*] (dcmodify -e).
  -set-file <path>=<file>
                          Change a binary attribute that is in the file to
                          the bytes of <file> (dcmodify -mf).
  -insert-file <path>=<file>
                          Set a binary attribute to the bytes of <file>, as
                          -insert does (dcmodify -if).
  -set-all <tag>=<value>  Change the attribute wherever it is: in the data
                          set and in every item of every sequence, to any
                          depth (dcmodify -ma). An error if it is nowhere.
  -delete-all <tag>       Remove the attribute wherever it is (dcmodify -ea).
  -new-uid                Give the instance a new SOP Instance UID. Without
                          it the instance keeps its UID, whatever changed.
  -in-place               Write over the input.
  -ignore-missing         Skip a -set or -delete whose attribute is not in
                          the file, saying so, instead of failing.
  -unencodable upgrade|replace|fail
                          Text the file's Specific Character Set cannot
                          hold (any text outside ASCII when it declares
                          none): upgrade (the default) re-declares the file
                          ISO_IR 192 and writes its text in UTF-8, replace
                          writes ? for each such character, fail refuses.
  -h, -help               Show this help message

  Each edit flag may be given many times. -set-all and -delete-all take one
  attribute, a keyword, a tag or a private attribute by its creator, and no
  item: it is looked for in every item. They count each occurrence as a change.

PATHS:
  An attribute is a keyword or a tag:
    PatientName   (0010,0010)   0010,0010   00100010
  Inside a sequence, the item is named in brackets, counted from 0, or [*]
  for every item, and the attribute in it follows a dot, to any depth:
    ReferencedSeriesSequence[0].SeriesInstanceUID
    (0008,1115)[*].(0008,114A)[0].(0008,1155)
  A private attribute is named by its group, its element within the block
  as xxee, and its private creator in double quotes; a VR may follow when
  the private dictionary does not know it:
    (0029,xx10,"ACME 1.0")        (0029,xx10,"ACME 1.0",LO)
  Its block (the xx) is looked up in the file. An insert reserves one when
  the creator has none, as PS3.5 7.8.1 requires. A private tag by number,
  (0029,1010), may be set or deleted, and inserted only when the creator of
  its block is there.

VALUES:
  Multiple values are separated by a backslash: -set 'ImageType=DERIVED\SECONDARY'.
  An empty value (Tag=) writes the attribute with no value.
  Each value is checked against the attribute's VR before anything is
  written: dates (DA) as YYYYMMDD, UIDs, code strings, the range of US, SS,
  UL and SL, the number of values the dictionary allows, and the lengths
  PS3.5 6.2 gives. Text outside ASCII needs a Specific Character Set: in a
  file that declares none, the file is declared ISO_IR 192, with a note,
  unless -unencodable says otherwise.
  Binary values (OB, OW, OF, OD, OL, OV, UN) are not given as text but with
  -set-file or -insert-file: the bytes of the file are the value, held
  little endian whatever the file's transfer syntax (the writer swaps a big
  endian one). A file of an odd length is padded with a NUL (PS3.5 7.1.1);
  for OW, OF, OD, OL and OV its length must be a whole number of 2, 4, 8, 4
  and 8-byte words. A private attribute not in the dictionary takes its VR
  from the path. Pixel Data is not set here. The file meta group (0002) is written from the data set and the
  transfer syntax, so it is not edited directly: change SOPInstanceUID, or
  give -new-uid, and the meta follows.

WHAT IS KEPT:
  Everything not edited, as it was read (filewriter preserve mode): the
  transfer syntax, each element's bytes and VR, each sequence's length
  form, the file's meta (Source Application Entity Title, Private
  Information) and preamble. Pixel data is copied as it was read,
  compressed or not, and nothing is decoded or encoded again. A file that
  declares a character set keeps the declaration and its bytes when the
  edits fit that set; it is re-declared ISO_IR 192 only for text the set
  cannot hold (-unencodable). SpecificCharacterSet may only be set to
  ISO_IR 192, which writes all the file's text in UTF-8: another set might
  not hold the text, and none would leave text outside ASCII undeclared.

EXAMPLES:
  go-dicom modify -set PatientName='Doe^Jane' in.dcm out.dcm
  go-dicom modify -insert AccessionNumber=A1234 -delete PatientBirthDate in.dcm out.dcm
  go-dicom modify -insert 'RequestAttributesSequence[0].RequestedProcedureID=RP1' in.dcm out.dcm
  go-dicom modify -delete 'ReferencedImageSequence[1]' in.dcm out.dcm
  go-dicom modify -insert '(0029,xx10,"ACME 1.0",LO)=v2' in.dcm out.dcm
  go-dicom modify -insert-file '(0009,xx10,"ACME 1.0",OB)=blob.bin' in.dcm out.dcm
  go-dicom modify -delete-all InstanceCreationDate -set-all StationName=X in.dcm out.dcm
  go-dicom modify -new-uid -set SeriesDescription=Corrected -in-place scan.dcm
`)
}
