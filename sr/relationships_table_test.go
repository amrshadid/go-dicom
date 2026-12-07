package sr

import (
	"regexp"
	"testing"
)

// TestRelationshipTableKeysAreUIDs holds the generated table to plain UIDs:
// the standard's text carries zero width spaces after the dots, and a key with
// one never matches a document's SOP Class UID.
func TestRelationshipTableKeysAreUIDs(t *testing.T) {
	uid := regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`)
	for k := range relationshipRules {
		if !uid.MatchString(k) {
			t.Errorf("key %q is not a UID", k)
		}
	}
}
