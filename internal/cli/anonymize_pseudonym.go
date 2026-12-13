package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/anonymize"
)

// pseudonyms returns what -pseudonymize asks for, with the key of -key-file.
// The key is given whether or not a field is selected: it also writes the AE
// titles retain-device-identity cleans as keyed pseudonyms
// (anonymize.Pseudonyms.Key). It is the zero value when neither is given.
//
// The key is read the way -uids keyed reads it (readKeyFile), and one key
// file serves both flags. A list with an unknown or no field is refused, so
// that a misspelled field is not taken for none.
func (ac *AnonymizeCommand) pseudonyms() (anonymize.Pseudonyms, error) {
	var p anonymize.Pseudonyms
	if ac.pseudonymize == "" {
		if ac.keyFile == "" {
			return p, nil
		}
		key, err := readKeyFile(ac.keyFile)
		p.Key = key
		return p, err
	}
	selected := false
	for _, name := range strings.Split(ac.pseudonymize, ",") {
		switch strings.TrimSpace(name) {
		case "id":
			p.PatientID = true
		case "name":
			p.PatientName = true
		case "accession":
			p.AccessionNumber = true
		case "study-id":
			p.StudyID = true
		case "":
			continue
		default:
			return p, fmt.Errorf("-pseudonymize %q: the fields are id, name, accession and study-id", name)
		}
		selected = true
	}
	if !selected {
		return p, errors.New("-pseudonymize names no field: use id, name, accession or study-id, separated by commas")
	}
	if ac.keyFile == "" {
		return p, errors.New("-pseudonymize derives the values from a secret key: give it with -key-file")
	}
	key, err := readKeyFile(ac.keyFile)
	if err != nil {
		return p, err
	}
	p.Key = key
	return p, nil
}
