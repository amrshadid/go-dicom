package cli

import (
	"fmt"

	"github.com/amrshadid/go-dicom/filewriter"
)

// What a command that rewrites a DICOM file in place or to a new one shares
// (modify, compress, decompress): its paths. The write, over the input or
// to a new file, is writeDICOMInstance's, which never leaves either half
// written.

// outputPaths reads the <input> <output> or -in-place <file> a command that
// rewrites a file takes, and refuses an output that is the input without
// -in-place.
func outputPaths(command string, positional []string, inPlace bool) (input, output string, err error) {
	switch {
	case inPlace && len(positional) == 1:
		return positional[0], positional[0], nil
	case inPlace:
		return "", "", fmt.Errorf("%s: -in-place takes one file, the one it changes", command)
	case len(positional) == 2:
		if sameFile(positional[0], positional[1]) {
			return "", "", fmt.Errorf("%s: the output is the input; give -in-place to change the input itself", command)
		}
		return positional[0], positional[1], nil
	}
	return "", "", fmt.Errorf("%s: expected an input and an output, or -in-place and one file\nRun 'go-dicom %s -h' for usage", command, command)
}

// unencodableFlag is -unencodable, what create and modify do with text the
// file's Specific Character Set cannot hold.
type unencodableFlag struct{ policy *filewriter.UnencodablePolicy }

func (f unencodableFlag) String() string {
	if f.policy == nil {
		return filewriter.UpgradeToUTF8.String()
	}
	return f.policy.String()
}

func (f unencodableFlag) Set(value string) error {
	for _, p := range []filewriter.UnencodablePolicy{filewriter.UpgradeToUTF8, filewriter.Replace, filewriter.Fail} {
		if value == p.String() {
			*f.policy = p
			return nil
		}
	}
	return fmt.Errorf("%q: the choices are upgrade, replace and fail", value)
}

// unencodableUsage is -unencodable's line in a command's flag listing.
const unencodableUsage = "Text the Specific Character Set cannot hold: upgrade (re-declare ISO_IR 192 and write the text in UTF-8), replace (write ? for each character) or fail"
