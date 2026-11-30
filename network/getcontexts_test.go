package network

import (
	"context"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// TestDefaultGetContexts: within the 128 contexts an association holds, each
// image class has a context of its own for every compressed syntax.
func TestDefaultGetContexts(t *testing.T) {
	contexts := DefaultGetContexts(StudyRootQueryRetrieveGet)
	if len(contexts) != 119 || len(contexts) > maxPresentationContexts {
		t.Fatalf("%d contexts", len(contexts))
	}
	seen := map[byte]bool{}
	pairs := map[RetrieveContext]bool{}
	for _, c := range contexts {
		if c.ID%2 == 0 || seen[c.ID] {
			t.Errorf("context ID %d is even or repeated", c.ID)
		}
		seen[c.ID] = true
		if len(c.TransferSyntaxes) == 1 {
			pairs[RetrieveContext{c.AbstractSyntax, c.TransferSyntaxes[0]}] = true
		}
	}
	for _, class := range GetImageClasses() {
		for _, syntax := range GetCompressedSyntaxes() {
			if !pairs[RetrieveContext{class, syntax}] {
				t.Errorf("no context for %s in %s alone", class, syntax)
			}
		}
	}
	if contexts[0].AbstractSyntax != StudyRootQueryRetrieveGet {
		t.Errorf("the first context is %s", contexts[0].AbstractSyntax)
	}

	// Too many classes: cut at 128.
	many := make([]string, 40)
	for i := range many {
		many[i] = CTImageStorageUID
	}
	if got := len(GetContexts(StudyRootQueryRetrieveGet, many, GetCompressedSyntaxes())); got != maxPresentationContexts {
		t.Errorf("%d contexts, want the cap of %d", got, maxPresentationContexts)
	}
}

// TestDefaultGetContextsReceiveCompressedAsStored: a C-GET proposing
// DefaultGetContexts, with the SCP role, receives a JPEG 2000 and an RLE
// instance of one study each in its own syntax, from an archive that sends
// as stored.
func TestDefaultGetContextsReceiveCompressedAsStored(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	j2k, _ := nativeCT("1.3.1")
	rle, _ := nativeCT("1.3.2")
	archive := &storedArchive{instances: []storedInstance{
		{class: CTImageStorageUID, uid: "1.3.1", syntax: JPEG2000LosslessUID, data: storedIn(t, j2k, JPEG2000LosslessUID)},
		{class: CTImageStorageUID, uid: "1.3.2", syntax: RLELosslessUID, data: storedIn(t, rle, RLELosslessUID)},
	}}
	server, _ := startArchive(t, ctx, archive, SCPConfig{})

	var mu sync.Mutex
	got := map[string]string{}
	contexts := DefaultGetContexts(StudyRootQueryRetrieveGet)
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: server.Addr(),
		ExtendedNegotiation: &ExtendedNegotiation{RoleSelections: DefaultGetRoleSelections(contexts)},
		OnCStore: func(_ context.Context, _, uid string, ds *dataset.Dataset) uint16 {
			mu.Lock()
			got[uid] = ds.TransferSyntaxUID()
			mu.Unlock()
			return StatusSuccess
		}})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()
	result, err := scu.GetWithSOPClass(ctx, StudyRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusSuccess {
		t.Errorf("final status 0x%04X", result.Status)
	}
	mu.Lock()
	defer mu.Unlock()
	if got["1.3.1"] != JPEG2000LosslessUID || got["1.3.2"] != RLELosslessUID {
		t.Errorf("arrived as %v; want JPEG 2000 Lossless and RLE", got)
	}
}
