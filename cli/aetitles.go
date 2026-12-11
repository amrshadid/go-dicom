package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/network"
)

// aeTitlesFlag is the -aet of the servers: the AE titles one server answers
// to on its port (network.SCPConfig.AETitle and AETitles), comma separated
// and repeatable, "-aet ARCHIVE,ARCHIVE_QR". The first is the title the
// server is known by and calls out as when no request names one. Given at
// all, it replaces the default.
type aeTitlesFlag struct {
	titles []string
	given  bool
}

// newAETitles is the flag with the server's default title.
func newAETitles(def string) aeTitlesFlag { return aeTitlesFlag{titles: []string{def}} }

func (f *aeTitlesFlag) add(fs *flag.FlagSet) {
	fs.Var(f, "aet", "AE titles this server answers to, comma separated and repeatable "+
		"(ARCHIVE,ARCHIVE_QR); a caller calling any other is refused called-AE-title-not-recognized. "+
		"The first is the one it calls out as when no request names one (default "+f.String()+")")
}

func (f *aeTitlesFlag) String() string {
	if f == nil {
		return ""
	}
	return strings.Join(f.titles, ",")
}

// Set adds a comma-separated list of titles, each of which must be an AE
// title (PS3.5 6.2): a title that is not one would be answered to by no
// caller, and the server would start refusing everyone without a word.
func (f *aeTitlesFlag) Set(value string) error {
	if !f.given {
		f.titles, f.given = nil, true
	}
	for _, entry := range strings.Split(value, ",") {
		title, ok := network.CleanAETitle(entry)
		if !ok {
			return fmt.Errorf("-aet %q is not an AE title: 1 to 16 characters of the default repertoire, no backslash (PS3.5 6.2)", entry)
		}
		f.titles = append(f.titles, title)
	}
	return nil
}

// primary is the first title, network.SCPConfig.AETitle.
func (f *aeTitlesFlag) primary() string { return f.titles[0] }

// others are the rest, network.SCPConfig.AETitles.
func (f *aeTitlesFlag) others() []string { return append([]string(nil), f.titles[1:]...) }

// describe lists the titles for the line a server prints when it starts.
func (f *aeTitlesFlag) describe() string { return strings.Join(f.titles, ", ") }
