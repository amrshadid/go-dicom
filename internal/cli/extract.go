package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/encapdoc"
)

// ExtractCommand writes the document an encapsulated document instance holds.
type ExtractCommand struct {
	output string
	force  bool
	help   bool
}

// Name returns the command name.
func (ec *ExtractCommand) Name() string { return "extract" }

// Description returns the command description.
func (ec *ExtractCommand) Description() string {
	return "Write the PDF, CDA, STL, OBJ or MTL an encapsulated document holds"
}

// AddFlags adds command flags to the flag set.
func (ec *ExtractCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&ec.help, "h", false, "Show help for this command")
	fs.BoolVar(&ec.help, "help", false, "Show help for this command")
	fs.StringVar(&ec.output, "o", "", "The file to write (default: the input's name with the extension of the document)")
	fs.BoolVar(&ec.force, "f", false, "Overwrite the output when it exists")
}

// Execute runs the extract command.
func (ec *ExtractCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("extract", flag.ContinueOnError)
	ec.AddFlags(flags)
	flags.SetOutput(io.Discard)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("extract: %v\nRun 'go-dicom extract -h' for usage", err)
	}
	if ec.help {
		ec.showHelp()
		return nil
	}
	if len(positional) != 1 {
		return fmt.Errorf("extract: expected one DICOM file\nRun 'go-dicom extract -h' for usage")
	}
	input := positional[0]
	_, ds, err := readForRewrite("extract", input)
	if err != nil {
		return err
	}
	doc, info, err := encapdoc.Extract(ds)
	if err != nil {
		return fmt.Errorf("extract: %s: %w", input, err)
	}
	output := ec.output
	if output == "" {
		output = strings.TrimSuffix(input, filepath.Ext(input)) + info.Kind.Extension()
	}
	if sameFile(input, output) {
		return fmt.Errorf("extract: the output is the input")
	}
	if _, err := os.Stat(output); err == nil && !ec.force {
		return fmt.Errorf("extract: %s exists; give -f to overwrite it", output)
	}
	if err := os.WriteFile(output, doc, 0o644); err != nil {
		return fmt.Errorf("extract: %w", err)
	}
	fmt.Printf("Wrote %s: %s, %d bytes\n", output, describeDocument(info), len(doc))
	if !info.LengthKnown {
		fmt.Println("  the file has no Encapsulated Document Length, so the end of the document is not known; the bytes are as stored, less a pad byte only where the format shows the end")
	}
	for _, issue := range info.Issues {
		fmt.Printf("  warning: %s\n", issue)
	}
	return nil
}

// describeDocument names what a document is, for the report.
func describeDocument(info *encapdoc.Info) string {
	s := "an Encapsulated " + info.Kind.String()
	if info.Title != "" {
		s += fmt.Sprintf(" titled %q", info.Title)
	}
	return s
}

func (ec *ExtractCommand) showHelp() {
	printHelp(`Write the PDF, CDA, STL, OBJ or MTL an encapsulated document holds

USAGE:
  go-dicom extract [options] <file.dcm>

  The document is cut to its Encapsulated Document Length (0042,0015), so the
  file written is the bytes that went in, with no pad byte. A file without that
  attribute is written as it is stored; one pad byte is removed only where the
  format itself shows the end of the document (a PDF whose last line is %%EOF,
  a CDA whose last tag closes ClinicalDocument), and the report says the length
  is not known otherwise.

OPTIONS:
  -o <file>      The file to write (default: the input's name with the
                 extension of the document: .pdf, .xml, .stl, .obj or .mtl).
  -f             Overwrite the output when it exists.
  -h, -help      Show this help message
`)
}
