package matching

import (
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/attrmatch"
)

// FuzzNegotiatedMatching fuzzes the matching Extended Negotiation turns on:
// fuzzy person names with each phonetic encoder, and dates and times moved
// between the zones of a query and a candidate. The names, values and
// offsets come from the network. It may say no to anything; it must never
// panic, and a name must always find itself.
//
//	go test ./matching/ -run='^$' -fuzz='^FuzzNegotiatedMatching$' -fuzztime=60s
func FuzzNegotiatedMatching(f *testing.F) {
	f.Add("jerome", "JÉRÔME^Pierre", "19980128103000", "+0000", "19980128073000-0300", "-0300")
	f.Add("Wang^XiaoDong=王^小東", "王^小東", "1998-1999", "+1400", "99991231235960.999999+1400", "-1200")
	f.Add("Sw*n^?", `Swayne\Swain`, "00000101000000-", "-1200", "0000", "+9999")
	f.Add("^^^^^=^^", "====", "-19980229", "+0060", "19980231", "")
	f.Add("Müller-Lüdenscheidt", "Mueller", "2020+0100-2021", "+0100", "2020+0100", "x")

	f.Fuzz(func(t *testing.T, queryName, storedName, queryDT, queryZone, storedDT, storedZone string) {
		if len(queryName)+len(storedName)+len(queryDT)+len(storedDT) > 1<<16 {
			return
		}
		for _, encoder := range []PhoneticEncoder{nil, Soundex, ColognePhonetic} {
			_ = matchFuzzyName(queryName, storedName, encoder)
			// One value: a key of several is split before it gets here.
			single := !strings.Contains(storedName, `\`)
			if single && !matchFuzzyName(storedName, storedName, encoder) {
				t.Errorf("%q did not find itself", storedName)
			}
		}
		qz, _ := attrmatch.ParseOffset(queryZone)
		sz, _ := attrmatch.ParseOffset(storedZone)
		_ = attrmatch.MatchDateTimeInZone(queryDT, storedDT, qz, sz)
		_ = attrmatch.MatchCombinedDateTimeInZone(queryDT, queryZone, storedDT, storedZone, qz, sz)
	})
}
