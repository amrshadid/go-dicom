package network

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// TestMoveOriginatorMessageIDZeroGoesWithItsTitle: Move Originator AE Title
// and Message ID are a pair (PS3.7 9.3.1.1), and 0 is a Message ID like any
// other, so a title sends the ID even when it is 0. With no title, an ID of 0
// is taken as not set.
func TestMoveOriginatorMessageIDZeroGoesWithItsTitle(t *testing.T) {
	cases := []struct {
		ae             string
		id             uint16
		wantAE, wantID bool
	}{
		{"ORIGINATOR", 0, true, true},
		{"ORIGINATOR", 42, true, true},
		{"", 9, false, true},
		{"", 0, false, false},
	}
	for _, c := range cases {
		command := dataset.NewDataset()
		addMoveOriginator(command, StoreStreamRequest{MoveOriginatorAETitle: c.ae, MoveOriginatorMessageID: c.id})
		_, hasAE := command.Get(tagMoveOriginatorAE)
		elem, hasID := command.Get(tagMoveOriginatorMessageID)
		if hasAE != c.wantAE || hasID != c.wantID {
			t.Errorf("%q, %d: title %v, message ID %v; want %v, %v", c.ae, c.id, hasAE, hasID, c.wantAE, c.wantID)
			continue
		}
		if hasID {
			if got, err := getUSValue(command, tagMoveOriginatorMessageID); err != nil || got != c.id {
				t.Errorf("%q, %d: message ID %d (%v, %v)", c.ae, c.id, got, err, elem)
			}
		}
	}
}
