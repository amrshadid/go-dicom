package network_test

import (
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// TestUPSGetReturnsOnlyTheAttributesAsked: the UPS handler answered every
// N-GET with the whole step, whatever its Attribute Identifier List named,
// so `upsscu -get -attrs` printed everything (PS3.7 10.1.2.1.4). Asked for
// Modality alone, it returns Modality and not the Procedure Step State, and
// the stored step keeps all its attributes. Asked with no list, it still
// returns every attribute.
func TestUPSGetReturnsOnlyTheAttributesAsked(t *testing.T) {
	h, store := newScheduledStep(t)
	ctx := context.Background()
	modality, state := tag.New(0x0008, 0x0060), tag.New(0x0074, 0x1000)

	resp, err := h.HandleNGet(ctx, &network.NGetRequest{
		RequestedSOPInstance: upsInstance,
		AttributeList:        []tag.Tag{modality, tag.New(0x0010, 0x0010)},
	})
	if err != nil {
		t.Fatalf("N-GET: %v", err)
	}
	if resp.Status != network.StatusSuccess {
		t.Fatalf("N-GET status 0x%04X", resp.Status)
	}
	if _, ok := resp.DataSet.Get(modality); !ok {
		t.Error("the attribute asked for is missing")
	}
	if _, ok := resp.DataSet.Get(state); ok {
		t.Error("an attribute not asked for was returned")
	}
	step, _, _ := store.FindUPS(ctx, upsInstance)
	if _, ok := step.Attributes.Get(state); !ok {
		t.Error("answering the N-GET removed an attribute from the stored step")
	}

	all, err := h.HandleNGet(ctx, &network.NGetRequest{RequestedSOPInstance: upsInstance})
	if err != nil {
		t.Fatalf("N-GET: %v", err)
	}
	for _, want := range []tag.Tag{modality, state} {
		if _, ok := all.DataSet.Get(want); !ok {
			t.Errorf("an N-GET with no list did not return %s", want)
		}
	}
}
