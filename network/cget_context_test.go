package network

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestCGetSendsOnTheInstancesOwnSyntax: a requestor that proposes each image
// class in several syntaxes, as getscu does with DefaultGetContexts, has
// several contexts accepted for CT. The sub-operation took whichever one a map
// iteration gave first, so an uncompressed instance went out on the lossy
// JPEG 2000 context about one time in three, could not be coded in it, and the
// C-GET failed with A702. It now goes on its own syntax every time; the
// retrieval is repeated so that a random choice would show.
func TestCGetSendsOnTheInstancesOwnSyntax(t *testing.T) {
	inst := makeInstance(CTImageStorageUID, "1.2.3.4.5.6.7.1", "Doe^Jane")
	inst.SetTransferSyntaxUID(ExplicitVRLittleEndianUID)
	us := func(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0028, 0x0002), dataelem.US, us(1)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, []byte("MONOCHROME2 ")),
		dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, us(8)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0011), dataelem.US, us(8)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, us(8)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0101), dataelem.US, us(8)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, us(7)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0103), dataelem.US, us(0)),
		dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, make([]byte, 64)),
	} {
		_ = inst.Add(e)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	handler := &QueryRetrieveHandler{
		OnGet: func(context.Context, string, *dataset.Dataset) ([]*dataset.Dataset, error) {
			return []*dataset.Dataset{inst.Clone()}, nil
		},
	}
	server, err := StartServer(ctx, SCPConfig{AETitle: "GET_SCP", Port: 0, BindAddress: "127.0.0.1"}, handler)
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()
	// Accept every syntax this library reads, as qrscp does, so that each
	// class has several contexts accepted.
	server.SetSupportedTransferSyntaxes(AllTransferSyntaxes())

	contexts := DefaultGetContexts(PatientRootQueryRetrieveGet)
	for run := 0; run < 15; run++ {
		var mu sync.Mutex
		var got []string
		scu := NewSCU(SCUConfig{
			CallingAE: "GET_SCU",
			CalledAE:  "GET_SCP",
			Address:   server.Addr(),
			ExtendedNegotiation: &ExtendedNegotiation{
				RoleSelections: DefaultGetRoleSelections(contexts),
			},
			OnCStore: func(_ context.Context, _, sopInstance string, _ *dataset.Dataset) uint16 {
				mu.Lock()
				got = append(got, sopInstance)
				mu.Unlock()
				return StatusSuccess
			},
		})
		if err := scu.Associate(ctx, contexts); err != nil {
			t.Fatalf("run %d: Associate: %v", run, err)
		}
		query := dataset.NewDataset()
		_ = query.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0052), dataelem.CS, []byte("STUDY ")))
		getErr := scu.Get(ctx, query)
		_ = scu.Release(ctx)
		if getErr != nil {
			t.Fatalf("run %d: C-GET: %v", run, getErr)
		}
		if len(got) != 1 {
			t.Fatalf("run %d: %d instances received, want 1", run, len(got))
		}
	}
}
