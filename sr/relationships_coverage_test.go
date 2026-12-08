package sr

import (
	"regexp"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/uid"
)

// noRelationshipRules are the Structured Report storage classes of the UID
// registry that PS3.3 gives no Relationship Content Constraints table, each
// with the reason. Every other class has rules.
var noRelationshipRules = map[string]string{
	"1.2.840.10008.5.1.4.1.1.88.1": "retired Trial Use class; PS3.3 A.35 has no IOD for it",
	"1.2.840.10008.5.1.4.1.1.88.2": "retired Trial Use class; PS3.3 A.35 has no IOD for it",
	"1.2.840.10008.5.1.4.1.1.88.3": "retired Trial Use class; PS3.3 A.35 has no IOD for it",
	"1.2.840.10008.5.1.4.1.1.88.4": "retired Trial Use class; PS3.3 A.35 has no IOD for it",
}

// TestEverySRStorageClassHasRulesOrASaidReason keeps the generated table from
// missing a class the registry names: a new Structured Report class in a
// later edition fails here until the generator covers it or the reason it has
// no rules is written down above.
func TestEverySRStorageClassHasRulesOrASaidReason(t *testing.T) {
	srClass := regexp.MustCompile(`SR Storage|Key Object Selection Document|Procedure Log|Rendition Selection Document|Spectacle Prescription Report|Macular Grid Thickness and Volume Report`)
	seen := 0
	for _, info := range uid.AllUIDInfos() {
		if info.Type != "SOPClass" || !srClass.MatchString(info.Name) {
			continue
		}
		seen++
		_, has := relationshipRules[info.UID]
		reason, listed := noRelationshipRules[info.UID]
		switch {
		case has && listed:
			t.Errorf("%s (%s) has rules and is also listed as having none", info.Name, info.UID)
		case !has && !listed:
			t.Errorf("%s (%s) has no relationship rules and no reason listed", info.Name, info.UID)
		case listed && strings.TrimSpace(reason) == "":
			t.Errorf("%s (%s) is listed without a reason", info.Name, info.UID)
		}
	}
	if seen < 20 {
		t.Errorf("only %d SR storage classes found in the registry; the test is not looking", seen)
	}
	for u := range noRelationshipRules {
		if info := uid.GetUIDInfo(u); info == nil {
			t.Errorf("%s is listed with no rules but is not in the registry", u)
		}
	}
}
