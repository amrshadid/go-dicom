// Package cli is the implementation of the go-dicom command line: its
// commands, their flags and what they print. main is its only importer,
// beside the deprecated package cli, which keeps the names 1.12 exported as
// aliases of these.
//
// It is not part of the library's API. The 1.x compatibility promise covers
// the library packages, not this one: its exported names exist for main and
// for the command's tests, and may change or go in any release. What is
// stable is the command itself, its flags and output, documented in docs/cli
// and changed only as the CHANGELOG says. A program that needs what a command
// does uses the library package the command is built on (dataset, filereader,
// filewriter, network, dicomweb, dcmstore and the rest).
//
// # Core Components
//
// The CLI framework consists of:
//   - CLI: Main command-line interface manager
//   - Command: Interface for implementing CLI commands
//   - FileSpec: Parsed file specification with optional element selector
//
// # Built-in Commands
//
// The following commands are available:
//   - show: Display DICOM file contents
//   - info: Get file information and statistics
//   - convert: Convert DICOM files to different formats
//   - diff: Compare two files element by element; its exit status is the
//     answer (0 equal, 1 different, 2 error), carried by ExitError
//   - dicomdir: Write the DICOMDIR of a directory, or list one
//   - sr: Print the content tree of a structured report
//   - modify: Set, insert or delete attributes, into sequences by a path,
//     keeping the transfer syntax and the pixel data as they are
//   - compress, decompress: Write a file in another transfer syntax: RLE,
//     JPEG-LS and JPEG 2000 lossless, JPEG Baseline when given a quality, or
//     native
//   - create: Make a DICOM file from DICOM JSON or the Native DICOM Model
//     (XML), a PNG or JPEG picture (a
//     Secondary Capture), or a PDF (an Encapsulated PDF)
//   - help: Display help information
//   - version: Display version information
//   - tagdoc: Look up DICOM tag documentation
//   - codify: Generate code from DICOM templates
//
// # Quick Start
//
// Creating and using a CLI:
//
//	cli := NewCLI("dicom", "1.0.0")
//	cli.RegisterCommand(NewShowCommand())
//	cli.RegisterCommand(NewInfoCommand())
//	cli.RegisterCommand(NewConvertCommand())
//	err := cli.Run(os.Args[1:])
//
// File Specifications:
//
// File specs support optional element selection using :: delimiter:
//
//	patient.dcm              // Entire file
//	patient.dcm::PatientName // Specific element
//	study.dcm::0008,1030     // Tag notation
//
// # Implementing Custom Commands
//
// Implement the Command interface:
//
//	type MyCommand struct{}
//
//	func (c *MyCommand) Name() string { return "mycommand" }
//	func (c *MyCommand) Description() string { return "My custom command" }
//	func (c *MyCommand) AddFlags(fs *flag.FlagSet) { /* add flags */ }
//	func (c *MyCommand) Execute(args []string) error { /* execute logic */ }
//
// # Flag Management
//
// Commands can define custom flags using the standard flag package:
//
//	func (c *MyCommand) AddFlags(fs *flag.FlagSet) {
//	    fs.BoolVar(&c.verbose, "v", false, "verbose output")
//	    fs.StringVar(&c.output, "o", "", "output file")
//	}
//
// # Error Handling
//
// Commands should return errors for:
//   - Missing required arguments
//   - Invalid file paths
//   - Unsupported file formats
//   - I/O failures
//
// # Thread Safety
//
// The CLI struct and Command implementations should be thread-safe
// as they may be called from multiple goroutines.
//
// # References
//
//   - DICOM Standard: https://www.dicomstandard.org/
//   - Go Flag Package: https://golang.org/pkg/flag/
package cli
