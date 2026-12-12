package cli

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/tag"
)

// Command interface all CLI commands must implement.
type Command interface {
	Name() string
	Description() string
	AddFlags(*flag.FlagSet)
	Execute([]string) error
}

// CLI represents the command-line interface.
type CLI struct {
	Name     string
	Version  string
	Commands map[string]Command
}

// FileSpec represents a parsed file specification (file.dcm or file.dcm::ElementName).
type FileSpec struct {
	FilePath string
	Element  string
	Index    int
}

// invokedAs is the name the binary was run under, which help text has to
// use: the same source ships as go-dicom and as dicom, and instructions for
// a command the user does not have are no help.
var invokedAs = "go-dicom"

// printHelp prints a command's help with the name the binary was run under
// in place of go-dicom.
//
// A replace over the finished text, as HelpCommand.print does: the name
// occurs dozens of times across these literals, always meaning the same.
// Every command's help goes through here, and `help <command>` runs the
// command's own -h, so there is one text per command and it names the right
// binary whichever way it is asked for (#242).
func printHelp(text string) {
	fmt.Print(strings.ReplaceAll(text, "go-dicom", invokedAs))
}

// NewCLI creates a new CLI instance.
func NewCLI(name, version string) *CLI {
	if name != "" {
		invokedAs = name
	}
	return &CLI{
		Name:     name,
		Version:  version,
		Commands: make(map[string]Command),
	}
}

// netCommands is the order network commands appear in the help output, and
// netDescriptions their one-line summaries.
//
// These are declared here rather than inside ShowHelp so a test can check them
// against the commands that actually exist. A name listed here with no entry in
// netDescriptions is skipped by the loop that prints them, so the command
// disappears from the help output while remaining perfectly runnable — nothing
// reports it, and a user simply never learns the command is there.
var netCommands = []string{
	"echoscu", "echoscp", "storescu", "storescp",
	"findscu", "movescu", "getscu", "commitscu", "mppsscu", "upsscu", "upsscp", "ianscu", "qrscp", "wlmscp",
}

var netDescriptions = map[string]string{
	"echoscu":   "DICOM Echo SCU — verification (ping)",
	"echoscp":   "DICOM Echo SCP — verification server",
	"storescu":  "DICOM Store SCU — send DICOM files (.dcm, .ima, etc.)",
	"storescp":  "DICOM Store SCP — receive and save DICOM files",
	"findscu":   "DICOM Find SCU — query for patients/studies/series",
	"movescu":   "DICOM Move SCU — retrieve studies to a destination",
	"getscu":    "DICOM Get SCU — retrieve on same association",
	"commitscu": "DICOM Storage Commitment SCU — ask a peer to take responsibility",
	"mppsscu":   "DICOM MPPS SCU — report a performed procedure step started, completed or discontinued",
	"upsscu":    "DICOM UPS SCU — create, query, claim, update and finish unified procedure steps",
	"upsscp":    "DICOM UPS SCP — keep a worklist of unified procedure steps, over DIMSE and UPS-RS",
	"ianscu":    "DICOM IAN SCU — tell a peer which instances are available, and where",
	"qrscp":     "DICOM Q/R SCP — combined store + query/retrieve server",
	"wlmscp":    "DICOM Modality Worklist SCP — serve the worklist files of a directory",
}

// webCommands and webDescriptions are the same for the DICOMweb commands.
var webCommands = []string{"qido", "wado", "stow"}

var webDescriptions = map[string]string{
	"qido": "DICOMweb search — find studies, series or instances (QIDO-RS)",
	"wado": "DICOMweb retrieve — download a study, series or instance (WADO-RS)",
	"stow": "DICOMweb store — upload DICOM files (STOW-RS)",
}

// RegisterCommand adds a command to the CLI.
//
// The help command is handed the registry as it grows, so that `help <name>` can
// fall back to a command's own -h output. Propagating on every registration keeps
// it independent of the order main registers things in: help is registered
// part-way through the list, and wiring it only at its own registration would
// leave out everything after it.
func (c *CLI) RegisterCommand(cmd Command) {
	c.Commands[cmd.Name()] = cmd

	if help, ok := c.Commands["help"].(*HelpCommand); ok {
		help.SetCommands(c.Commands)
		help.SetMainHelp(c.ShowHelp)
		help.SetProgramName(c.Name)
	}
}

// RegisterAll registers every command the go-dicom binary has, with c.Version
// as the version the version command reports.
func (c *CLI) RegisterAll() {
	for _, cmd := range registeredCommands(c.Version) {
		c.RegisterCommand(cmd)
	}
}

// registeredCommands is every command the binary has, in the order they are
// registered. It is the one list: main registers it through RegisterAll and
// the tests walk it. The tests had a copy of their own, which missed validate,
// so every check run over all commands skipped it.
func registeredCommands(version string) []Command {
	return []Command{
		// File commands.
		&ShowCommand{},
		&InfoCommand{},
		&ConvertCommand{},
		&TagDocCommand{},
		&CodifyCommand{},
		&CompressCommand{},
		&DecompressCommand{},
		&ConvertMultiframeCommand{},
		&CreateCommand{Version: version},
		&ExtractCommand{},
		&AnonymizeCommand{},
		&ReidentifyCommand{},
		&DICOMDIRCommand{},
		&ModifyCommand{},
		&ShareCommand{},
		&DiffCommand{},
		&SRCommand{},
		&SegCommand{Version: version},
		&RTStructCommand{},
		&WaveformCommand{},
		&ValidateCommand{},
		&HelpCommand{},
		&VersionCommand{AppName: "go-dicom", AppVersion: version},

		// Network commands.
		&EchoSCUCommand{},
		&EchoSCPCommand{},
		&StoreSCUCommand{},
		&StoreSCPCommand{},
		&CommitSCUCommand{},
		&MPPSSCUCommand{},
		&UPSSCUCommand{},
		&UPSSCPCommand{},
		&IANSCUCommand{},
		&FindSCUCommand{},
		&MoveSCUCommand{},
		&GetSCUCommand{},
		&QRSCPCommand{},
		&WLMSCPCommand{},
		&AccessCheckCommand{},

		// DICOMweb commands.
		&QidoCommand{},
		&WadoCommand{},
		&StowCommand{},
	}
}

// Run executes a command based on arguments.
func (c *CLI) Run(args []string) error {
	args, dictionaries, err := splitDictionaryFlags(args)
	if err != nil {
		return err
	}

	// Handle global flags first, before trying to parse commands
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help":
			c.ShowHelp()
			return nil
		case "-v", "--version":
			PrintVersion(c.Name, c.Version)
			return nil
		}
	}

	// If no arguments provided, show help instead of error
	if len(args) == 0 {
		c.ShowHelp()
		return nil
	}

	cmdName := args[0]
	cmd, exists := c.Commands[cmdName]
	if !exists {
		return fmt.Errorf("unknown command: %s\nRun '%s --help' for usage", cmdName, c.Name)
	}

	// -h is never a failure: a command that leaves it to the flag package has
	// its usage printed here, on standard output, with exit status 0.
	if flagHelp(cmd, args[1:]) {
		return nil
	}

	quietLibrary()

	if err := loadDictionaries(dictionaries); err != nil {
		return err
	}

	err = cmd.Execute(args[1:])
	afterCommand()
	return err
}

// dictionaryEnv names a list of dictionary files loaded before any command,
// separated as PATH is (':', or ';' on Windows), as DCMTK's DCMDICTPATH is.
const dictionaryEnv = "GO_DICOM_DICT"

// splitDictionaryFlags takes the global -dict options from the front of the
// arguments, before the command's name: -dict file, -dict=file, and the
// same with two dashes. Each may be given more than once.
func splitDictionaryFlags(args []string) (rest, files []string, err error) {
	for len(args) > 0 {
		arg := args[0]
		switch {
		case arg == "-dict" || arg == "--dict":
			if len(args) < 2 || args[1] == "" {
				return nil, nil, fmt.Errorf("%s needs a dictionary file", arg)
			}
			files = append(files, args[1])
			args = args[2:]
		case strings.HasPrefix(arg, "-dict=") || strings.HasPrefix(arg, "--dict="):
			_, file, _ := strings.Cut(arg, "=")
			if file == "" {
				return nil, nil, fmt.Errorf("%s needs a dictionary file", arg)
			}
			files = append(files, file)
			args = args[1:]
		default:
			return args, files, nil
		}
	}
	return args, files, nil
}

// loadDictionaries registers the dictionaries GO_DICOM_DICT names, then the
// -dict files, in order, so a later file's entries replace an earlier
// one's. A file named .json is read as tag.DictionaryJSON, any other as
// DCMTK's dic format. Private entries add to or replace the built-in
// private table's; a public entry for a tag the built-in edition already
// defines is skipped (tag.LoadDictionary).
func loadDictionaries(files []string) error {
	var all []string
	for _, f := range filepath.SplitList(os.Getenv(dictionaryEnv)) {
		if f != "" {
			all = append(all, f)
		}
	}
	all = append(all, files...)
	for _, path := range all {
		if err := loadDictionary(path); err != nil {
			return err
		}
	}
	return nil
}

func loadDictionary(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("dictionary: %w", err)
	}
	defer func() { _ = f.Close() }()
	format := tag.DCMTKDic
	if strings.EqualFold(filepath.Ext(path), ".json") {
		format = tag.DictionaryJSON
	}
	if _, err := tag.LoadDictionary(f, format); err != nil {
		return fmt.Errorf("dictionary %s: %w", path, err)
	}
	return nil
}

// libraryLogEnv names the level the library logs at while a command runs:
// warn, info or debug. Unset, it logs errors alone.
const libraryLogEnv = "GODICOM_LOG"

// quietLibrary keeps the library's log off the terminal a command is using.
//
// The library logs what it notices as it reads: a retired attribute, an
// element written without its VR. To a program that embeds it those go to a
// logger the program chose. Here they went to standard error in the logger's
// own format, among the command's output, forty lines of it across pydicom's
// corpus for show alone, and said nothing the person running the command
// asked about (#283). What a command has to tell of a file it tells itself.
//
// Only here, where a command is about to run. A program using this package
// as a library keeps the logger it set.
func quietLibrary() {
	level := slog.LevelError
	switch strings.ToLower(os.Getenv(libraryLogEnv)) {
	case "warn":
		level = slog.LevelWarn
	case "info":
		level = slog.LevelInfo
	case "debug":
		level = slog.LevelDebug
	}
	config.SetLogger(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}

// ShowHelp displays the main help message for the CLI.
func (c *CLI) ShowHelp() {
	fmt.Printf("Go DICOM Command Line Interface\n\n")
	fmt.Printf("USAGE:\n")
	fmt.Printf("  %s <command> [options] [arguments]\n\n", c.Name)
	fmt.Printf("COMMANDS:\n")

	// Display commands in a specific order
	fmt.Printf("  FILE COMMANDS:\n")
	fileCommands := []string{"show", "info", "convert", "anonymize", "reidentify", "share", "diff", "dicomdir", "sr", "seg", "rtstruct", "waveform", "validate", "modify", "compress", "decompress", "convert-multiframe", "create", "extract", "tag-doc", "codify", "access-check"}
	fileDescriptions := map[string]string{
		"show":         "Display DICOM file contents",
		"info":         "Show DICOM file metadata and information",
		"validate":     "Check a file against what its SOP class requires (PS3.3)",
		"convert":      "Convert DICOM files to other formats (JSON, CSV, NIfTI, PNG, JPEG)",
		"modify":       "Set, insert or delete attributes of a DICOM file",
		"anonymize":    "De-identify a DICOM file or directory (PS3.15 Annex E)",
		"reidentify":   "Restore what anonymize -encrypt-for kept for a certificate",
		"share":        "Render an image as a PNG or JPEG that is safe to hand on",
		"diff":         "Compare two DICOM files element by element",
		"dicomdir":     "Write the DICOMDIR of a directory, or list one",
		"sr":           "Print the content tree of a structured report",
		"seg":          "Read a segmentation, export a segment as PNG or NIfTI, make one from a NIfTI mask",
		"rtstruct":     "Read an RT Structure Set, export one of its ROIs as PNG or NIfTI",
		"waveform":     "List the waveform groups and channels of a file, or export one as CSV",
		"tag-doc":      "Generate documentation for DICOM tags",
		"codify":       "Read a DICOM file and produce Go code to create it",
		"access-check": "Check an access policy file for the servers and print what it admits",

		"compress":           "Write a file's pixel data in RLE, JPEG-LS, JPEG 2000, HTJ2K, JPEG XL, JPEG or Deflated Image Frame",
		"decompress":         "Write a file's pixel data uncompressed",
		"convert-multiframe": "Convert CT, MR and PET between Classic single-frame and enhanced multi-frame",
		"create":             "Make a DICOM file from DICOM JSON, a picture, a PDF, a CDA or a 3D model",
		"extract":            "Write the PDF, CDA, STL, OBJ or MTL an encapsulated document holds",
	}
	for _, cmdName := range fileCommands {
		if desc, ok := fileDescriptions[cmdName]; ok {
			fmt.Printf("    %-19s %s\n", cmdName, desc)
		}
	}

	fmt.Printf("\n  NETWORK COMMANDS:\n")
	for _, cmdName := range netCommands {
		if desc, ok := netDescriptions[cmdName]; ok {
			fmt.Printf("    %-19s %s\n", cmdName, desc)
		}
	}

	fmt.Printf("\n  WEB COMMANDS:\n")
	for _, cmdName := range webCommands {
		fmt.Printf("    %-19s %s\n", cmdName, webDescriptions[cmdName])
	}

	fmt.Printf("\n  OTHER:\n")
	fmt.Printf("    %-19s %s\n", "help", "Display help for commands")
	fmt.Printf("    %-19s %s\n", "version", "Display version information")

	fmt.Printf("\nGLOBAL OPTIONS:\n")
	fmt.Printf("  -h, --help      Show help message\n")
	fmt.Printf("  -v, --version   Show version information\n")
	fmt.Printf("  -dict <file>    Load a data dictionary before the command runs, given\n")
	fmt.Printf("                  before the command's name; may be repeated. A .json\n")
	fmt.Printf("                  file is go-dicom's JSON format, any other DCMTK's .dic\n")
	fmt.Printf("                  format (such as DCMTK's private.dic). Its private\n")
	fmt.Printf("                  attributes name and type private elements read after it\n")
	fmt.Printf("\nENVIRONMENT:\n")
	fmt.Printf("  %s   Dictionary files to load before any -dict, separated\n", dictionaryEnv)
	fmt.Printf("                  as PATH is\n")
	fmt.Printf("\nEXAMPLES:\n")
	fmt.Printf("  %s show patient.dcm\n", c.Name)
	fmt.Printf("  %s -dict /usr/share/dcmtk/private.dic show --json ct.dcm\n", c.Name)
	fmt.Printf("  %s anonymize study/ clean-study/\n", c.Name)
	fmt.Printf("  %s share -redact 0,0,640,40 ultrasound.dcm ultrasound.png\n", c.Name)
	fmt.Printf("  %s echoscu -aec PACS pacs.hospital.com:11112\n", c.Name)
	fmt.Printf("  %s storescu -aec PACS pacs:11112 study/*.dcm\n", c.Name)
	fmt.Printf("  %s storescp -bind 127.0.0.1 -port 11112 -output ./received/\n", c.Name)
	fmt.Printf("  %s findscu -aec PACS -patient-name \"Smith*\" pacs:11112\n", c.Name)
	fmt.Printf("  %s movescu -aec PACS -dest MY_SCP -study 1.2.3.4 pacs:11112\n", c.Name)
	fmt.Printf("  %s qido -match \"PatientName=Smith*\" https://pacs.hospital.com/dicom-web\n", c.Name)
	fmt.Printf("\nUse '%s help <command>' for more information on a specific command.\n", c.Name)
}

// ParseFileSpec parses a file specification string (file.dcm or file.dcm::ElementName).
func ParseFileSpec(spec string) (*FileSpec, error) {
	fs := &FileSpec{
		Index: -1,
	}

	parts := strings.Split(spec, "::")
	fs.FilePath = parts[0]

	if len(parts) > 1 {
		fs.Element = parts[1]
	}

	if _, err := os.Stat(fs.FilePath); os.IsNotExist(err) {
		return nil, fmt.Errorf("file not found: %s", fs.FilePath)
	}

	return fs, nil
}
