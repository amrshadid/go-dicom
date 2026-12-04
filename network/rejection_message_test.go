package network

import (
	"strings"
	"testing"
)

// TestAssociationRejectionNamesItsReason: a rejection was reported as
// "result=1, source=1, reason=7" and nothing else, which a reader had to look
// up in PS3.8 Table 9-21. The message keeps the numbers, so text that matched
// them still does, and names them after.
func TestAssociationRejectionNamesItsReason(t *testing.T) {
	err := NewAssociationRejection(RJResultRejectedPermanent, RJSourceServiceUser, RJReasonCalledAETitleNotRecognized)
	msg := err.Error()
	for _, want := range []string{"result=1, source=1, reason=7", "called-AE-title-not-recognized", "rejected-permanent"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the rejection %q does not say %q", msg, want)
		}
	}
}
