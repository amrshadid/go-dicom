package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// ShowCommand displays DICOM file contents.
type ShowCommand struct {
	filespec       string
	element        string
	excludePrivate bool
	topLevelOnly   bool
	quiet          bool
	json           bool
	full           bool
	private        bool
	format         string
	long           bool
	help           bool
	// out is where --json writes; nil means standard output.
	out io.Writer
}

// NewShowCommand creates a new show command.
func NewShowCommand() *ShowCommand {
	return &ShowCommand{}
}

// Name returns the command name.
func (sc *ShowCommand) Name() string {
	return "show"
}

// Description returns the command description.
func (sc *ShowCommand) Description() string {
	return "Display DICOM file contents"
}

// AddFlags adds command flags to the flag set.
func (sc *ShowCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&sc.help, "h", false, "Show help for this command")
	fs.BoolVar(&sc.help, "help", false, "Show help for this command")
	fs.BoolVar(&sc.excludePrivate, "exclude-private", false, "Exclude private tags")
	fs.BoolVar(&sc.topLevelOnly, "top", false, "Only show top-level elements")
	fs.BoolVar(&sc.quiet, "quiet", false, "Minimal output")
	fs.BoolVar(&sc.json, "json", false, "Print every element as JSON with its byte offsets in the file")
	fs.BoolVar(&sc.full, "full", false, "Print whole values in the table, where it prints the first 100 bytes")
	fs.BoolVar(&sc.private, "private", false, "Name the private creator and the private dictionary name of each private element")
	fs.StringVar(&sc.format, "format", "", "Print in another tool's format: dcmdump")
	fs.BoolVar(&sc.long, "long", false, "With -format dcmdump, print long values whole, as dcmdump's +L does")
}

// Execute runs the show command.
func (sc *ShowCommand) Execute(args []string) error {
	// Parse flags
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	sc.AddFlags(fs)

	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("show: failed to parse flags: %v", err)
	}

	// Check if help flag was set
	if sc.help {
		sc.showHelp()
		return nil
	}

	remaining := positional
	if len(remaining) == 0 {
		return fmt.Errorf("show: missing file specification\nRun 'go-dicom show -h' for usage")
	}

	fileSpec := remaining[0]
	parts := strings.Split(fileSpec, "::")
	sc.filespec = parts[0]
	if len(parts) > 1 {
		sc.element = parts[1]
	}

	if _, err := os.Stat(sc.filespec); os.IsNotExist(err) {
		return fmt.Errorf("show: file not found: %s", sc.filespec)
	}

	if sc.format != "" || sc.long {
		if sc.format != "dcmdump" {
			return fmt.Errorf("show: -format takes dcmdump, and -long goes with it")
		}
		if sc.json || sc.element != "" || sc.quiet || sc.full || sc.topLevelOnly || sc.excludePrivate || sc.private {
			return fmt.Errorf("show: -format dcmdump prints the whole file; it goes with -long only")
		}
		if err := writeDcmdump(orStdout(sc.out), sc.filespec, sc.long); err != nil {
			return fmt.Errorf("show: failed to read DICOM file: %v", err)
		}
		return nil
	}

	if sc.json {
		if sc.private {
			return fmt.Errorf("show: --json has the creator and the name as privateCreator and privateName; -private is for the table")
		}
		if sc.element != "" {
			return fmt.Errorf("show: --json describes the whole file; leave out ::%s", sc.element)
		}
		if err := writeShowJSON(orStdout(sc.out), sc.filespec); err != nil {
			return fmt.Errorf("show: failed to read DICOM file: %v", err)
		}
		return nil
	}

	// With the group length that opens the file meta group: show lists what
	// is in the file, as --json does.
	//
	// One element asked for by name is asked for whole. The table is read in
	// a terminal and prints the start of a long value unless told --full.
	whole := sc.full || sc.element != ""
	elements, err := readDICOMElements(sc.filespec, listing{skipBulk: true, metaGroupLength: true, whole: whole})
	if err != nil {
		return fmt.Errorf("show: failed to read DICOM file: %v", err)
	}
	out := orStdout(sc.out)
	limit, quietLimit := shownBytes, 50
	if whole {
		limit, quietLimit = 0, 0
	}

	if sc.element != "" {
		// The element is named the way diff names one: by tag, in any of the
		// forms people write it, or by keyword (PatientName). The dictionary
		// name, "Patient's Name", is still taken for what it matched before,
		// and it is all a private element has.
		want, parseErr := parseTagOrKeyword(sc.element)
		for i, elem := range elements {
			byTag := parseErr == nil && strings.EqualFold(elem.Tag, fmt.Sprintf("%04X,%04X", want.Group(), want.Element()))
			if byTag || strings.EqualFold(elem.Name, sc.element) {
				displayElement(out, elem, limit, sc.private)
				// A sequence's value is its items: the elements listed
				// after it, deeper than it, are printed with it, as the
				// full listing prints them.
				for _, inner := range elements[i+1:] {
					if inner.Depth <= elem.Depth {
						break
					}
					displayElement(out, inner, limit, sc.private)
				}
				return nil
			}
		}
		return fmt.Errorf("show: element '%s' not found", sc.element)
	}

	if !sc.quiet {
		fmt.Fprintf(out, "=== DICOM File: %s ===\n", sc.filespec)
		if sc.private {
			fmt.Fprintln(out, "Tag          VR  Length  Value"+privateColumnMark+"private creator: private name")
		} else {
			fmt.Fprintln(out, "Tag          VR  Length  Value")
		}
		fmt.Fprintln(out, "─────────────────────────────────────────────")
	}

	for _, elem := range elements {
		if sc.excludePrivate && isPrivateTag(elem.Tag) {
			continue
		}

		if sc.topLevelOnly && elem.Depth > 0 {
			continue
		}

		if sc.quiet {
			fmt.Fprintf(out, "%s: %s%s\n", elem.Tag, elem.display(quietLimit), elem.privateColumn(sc.private))
		} else {
			displayElement(out, elem, limit, sc.private)
		}
	}

	// A video's stream, under the table: what it holds.
	if !sc.quiet {
		if in, err := probeVideoFile(sc.filespec); err != nil {
			fmt.Fprintf(out, "─────────────────────────────────────────────\nVideo stream: cannot be read: %v\n", err)
		} else if in != nil {
			fmt.Fprintln(out, "─────────────────────────────────────────────")
			fmt.Fprintln(out, "Video stream:")
			printVideoInfo(out, in)
		}
	}

	return nil
}

// privateColumnMark opens the private column of the table, which -private
// adds after the value.
const privateColumnMark = "  # "

// privateColumn is what -private adds after a private element's value: the
// creator of its block and the private dictionary's name for it, as show
// --json gives them. It is empty without the flag, for an element that is not
// private, and for one whose block has no creator.
func (e DicomElement) privateColumn(private bool) string {
	if !private || e.Creator == "" {
		return ""
	}
	if e.PrivateName == "" {
		return privateColumnMark + e.Creator
	}
	return privateColumnMark + e.Creator + ": " + e.PrivateName
}

// displayElement prints one row of the table: the value up to limit bytes,
// or whole when limit is 0, and with private the private column.
func displayElement(out io.Writer, elem DicomElement, limit int, private bool) {
	value := elem.display(limit)

	// Indent by nesting level so elements inside a sequence item are
	// distinguishable from those at the top of the data set.
	indent := strings.Repeat("  ", elem.Depth)
	fmt.Fprintf(out, "%-12s %-3s %-7d %s%s%s\n", elem.Tag, elem.VR, elem.Length, indent, value, elem.privateColumn(private))
}

// showHelp displays help information for the show command.
func (sc *ShowCommand) showHelp() {
	printHelp(`COMMAND: show - Display DICOM file contents

USAGE:
  go-dicom show <file> [options]

DESCRIPTION:
  Display all tags and values from a DICOM file. With file::Element, print
  that one element, whole; a sequence is printed with the elements of its
  items beneath it. Element is a keyword (PatientName), a tag (0010,0010 or
  (0010,0010)) or the dictionary name ("Patient's Name").

OPTIONS:
  -h, --help           Show help for this command
  --exclude-private    Exclude private tags
  --top                Show only top-level elements
  --quiet              Show minimal output
  --private            After the value of each private element, name the
                       creator of its block (PS3.5 7.8.1) and the private
                       dictionary's name for it, as --json gives them in
                       privateCreator and privateName. Without it the output
                       is unchanged.
  --full               Print whole values. The table prints the first 100
                       bytes of a value and how long it is; asking for one
                       element (file::Element) always prints it whole.
                       Bulk binary such as Pixel Data is a count of bytes
                       either way.
  --json               Describe the file as JSON: every element with its
                       value and where its tag, VR, length and value sit in
                       the file, nested items and delimiters included, and
                       the preamble, prefix, file meta and data set regions.
                       Offsets count from the start of the file, except in a
                       deflated data set, where they count from the start of
                       the inflated one; "offsetsRelativeTo" says which.
  -format dcmdump      Print in the line format of DCMTK's dcmdump,
                       (gggg,eeee) VR [value]  # length, vm Keyword, with
                       nested items indented and delimitation items as lines.
                       Long values are cut as dcmdump cuts them.
  -long                With -format dcmdump, print long values whole, as
                       dcmdump's +L does.

EXAMPLES:
  go-dicom show patient.dcm
  go-dicom show patient.dcm -format dcmdump
  go-dicom show patient.dcm --exclude-private
  go-dicom show patient.dcm --private
  go-dicom show patient.dcm --top --quiet
  go-dicom show patient.dcm --json
  go-dicom show patient.dcm::ImageComments     One element, whole
  go-dicom show patient.dcm::PatientName       The same, by keyword
  go-dicom show patient.dcm::0010,0010         The same, by tag
  go-dicom show patient.dcm --full
  go-dicom show -h
`)
}
