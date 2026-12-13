package cli

import (
	"flag"

	"github.com/amrshadid/go-dicom/network"
)

// acceptUnknownFlags are storescp's and qrscp's -accept-unknown-classes and
// -accept-unknown-syntaxes: an archive that keeps what it is sent, whatever
// it is.
type acceptUnknownFlags struct {
	classes  bool
	syntaxes bool
}

func (a *acceptUnknownFlags) add(fs *flag.FlagSet) {
	fs.BoolVar(&a.classes, "accept-unknown-classes", false,
		"Accept, for C-STORE only, a SOP class the server does not list: a private one, or a storage class "+
			"of a later edition than this program's dictionary. A class the dictionary knows as a service "+
			"(a query model, an N-service) is still refused. Any other request sent on such a context is "+
			"answered 0211H, Unrecognized Operation")
	fs.BoolVar(&a.syntaxes, "accept-unknown-syntaxes", false,
		"Accept, for C-STORE only, a transfer syntax the server does not list, a private one such as GE's "+
			"Implicit VR Big Endian included: the instance is kept as its bytes arrived, never decoded, and "+
			"sent on only to a peer that accepts that same syntax")
}

// apply sets the configuration's hooks the flags ask for.
func (a *acceptUnknownFlags) apply(cfg *network.SCPConfig) {
	if a.classes {
		cfg.AcceptAbstractSyntax = network.AcceptStorageLike
	}
	if a.syntaxes {
		cfg.AcceptTransferSyntax = func(string, string) bool { return true }
	}
}

// describe is the line the server prints for what it accepts beyond its
// lists, or "" for nothing.
func (a *acceptUnknownFlags) describe() string {
	switch {
	case a.classes && a.syntaxes:
		return "unknown SOP classes and transfer syntaxes, for C-STORE"
	case a.classes:
		return "unknown SOP classes, for C-STORE"
	case a.syntaxes:
		return "unknown transfer syntaxes, for C-STORE"
	}
	return ""
}
