package dcmstore_test

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// The point of the package is that a working archive is a few lines. This is
// those few lines, exercised over a real association: store four instances with
// C-STORE, find them with C-FIND at three levels, and retrieve them with C-GET.
//
// Everything else in this package is tested against the store directly. This is
// the test that would catch the store and the network layer disagreeing — a
// handler that satisfies the interface and answers nothing useful over the wire.
func TestAnArchiveOverARealAssociation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	scp := network.NewSCP(network.SCPConfig{
		AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t),
	})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())

	addr := serve(ctx, t, scp)

	// Store.
	scu := network.NewSCU(network.SCUConfig{
		CallingAE: "MODALITY", CalledAE: "ARCHIVE", Address: addr,
	})
	if err := scu.Associate(ctx, storageContexts()); err != nil {
		t.Fatalf("Associate for storage: %v", err)
	}
	for _, i := range corpus {
		if err := scu.Store(ctx, i.dataset()); err != nil {
			t.Fatalf("Store(%s): %v", i.sopInstanceUID, err)
		}
	}
	if err := scu.Release(ctx); err != nil {
		t.Fatalf("Release: %v", err)
	}

	if got := store.Count(); got != len(corpus) {
		t.Fatalf("the archive holds %d instances after storing %d", got, len(corpus))
	}

	// Find, at each level, over a fresh association.
	finder := network.NewSCU(network.SCUConfig{
		CallingAE: "WORKSTATION", CalledAE: "ARCHIVE", Address: addr,
	})
	if err := finder.Associate(ctx, queryContexts()); err != nil {
		t.Fatalf("Associate for query: %v", err)
	}
	defer func() { _ = finder.Release(ctx) }()

	// PATIENT is a level of Patient Root; Study Root has none, and a PATIENT
	// query on it is refused A900.
	for _, tc := range []struct {
		level string
		class string
		want  int
	}{
		{"PATIENT", network.PatientRootQueryRetrieveFind, 2},
		{"STUDY", network.StudyRootQueryRetrieveFind, 2},
		{"SERIES", network.StudyRootQueryRetrieveFind, 3},
		{"IMAGE", network.StudyRootQueryRetrieveFind, 4},
	} {
		results, err := finder.FindWithSOPClass(ctx, tc.class,
			query(tc.level, map[tag.Tag]string{
				tag.New(0x0010, 0x0020): "",
				tag.New(0x0020, 0x000D): "",
				tag.New(0x0020, 0x000E): "",
				tag.New(0x0008, 0x0018): "",
			}))
		if err != nil {
			t.Errorf("Find at %s: %v", tc.level, err)
			continue
		}

		count := 0
		for result := range results {
			if result.Err != nil {
				t.Errorf("Find at %s: %v", tc.level, result.Err)
				break
			}
			if result.DataSet != nil {
				count++
			}
		}
		if count != tc.want {
			t.Errorf("C-FIND at %s returned %d matches, want %d", tc.level, count, tc.want)
		}
	}
}

// C-GET retrieves over the same association, so the archive has to send back what
// it stored — the whole loop, out to disk and back over the wire.
func TestRetrievingAStudyWithCGet(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, i := range corpus {
		if _, err := store.Store(ctx, i.dataset()); err != nil {
			t.Fatalf("Store: %v", err)
		}
	}

	scp := network.NewSCP(network.SCPConfig{
		AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t),
	})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())

	addr := serve(ctx, t, scp)

	received := make(map[string]bool)
	scu := network.NewSCU(network.SCUConfig{
		CallingAE: "WORKSTATION", CalledAE: "ARCHIVE", Address: addr,
		OnCStore: func(_ context.Context, _, sopInstanceUID string, ds *dataset.Dataset) uint16 {
			// Confirm the instance arrived with its attributes, not just its UID:
			// an archive that returns empty instances would otherwise pass.
			if elem, ok := ds.Get(tag.New(0x0010, 0x0010)); !ok || valueOf(elem) == "" {
				return network.StatusUnableToProcess
			}
			received[sopInstanceUID] = true
			return network.StatusSuccess
		},
	})

	contexts := append(queryContexts(), retrieveContexts()...)
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	// Retrieve the three-instance CT study.
	if err := scu.Get(ctx, query("STUDY", map[tag.Tag]string{
		tag.New(0x0020, 0x000D): "1.2.1",
	})); err != nil {
		t.Fatalf("Get: %v", err)
	}

	want := []string{"1.2.1.1.1", "1.2.1.1.2", "1.2.1.2.1"}
	for _, uid := range want {
		if !received[uid] {
			t.Errorf("the C-GET did not deliver %s", uid)
		}
	}
	if len(received) != len(want) {
		t.Errorf("the C-GET delivered %d instances, want %d — a STUDY level retrieval "+
			"transfers every instance in the study", len(received), len(want))
	}
}

// The store refuses an instance rather than aborting the association, so the rest
// of what a peer is sending still gets through.
func TestARefusedInstanceDoesNotEndTheAssociation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	scp := network.NewSCP(network.SCPConfig{
		AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t),
	})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())

	addr := serve(ctx, t, scp)

	scu := network.NewSCU(network.SCUConfig{
		CallingAE: "MODALITY", CalledAE: "ARCHIVE", Address: addr,
	})
	if err := scu.Associate(ctx, storageContexts()); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	// A UID that cannot name a file. The C-STORE fails...
	hostile := instance{
		patientID: "P9", studyUID: "1.2.9", seriesUID: "1.2.9.1",
		sopInstanceUID: "../../escape", modality: "CT",
	}
	if err := scu.Store(ctx, hostile.dataset()); err == nil {
		t.Error("the archive accepted an instance whose UID cannot name a file")
	}

	// ...and the association survives, so a good instance still stores.
	good := corpus[0]
	if err := scu.Store(ctx, good.dataset()); err != nil {
		t.Fatalf("a valid instance failed after a refused one: %v", err)
	}
	if got := store.Count(); got != 1 {
		t.Errorf("the archive holds %d instances, want 1", got)
	}
}

// freePort returns a port nothing is listening on.
//
// SCPConfig.Port defaults to 11112 when it is zero, so there is no way to ask for
// an ephemeral port through the public API. Binding one and releasing it leaves a
// small window where something else could take it, which is preferable to several
// tests in this file contending for the standard DICOM port.
func freePort(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("finding a free port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("releasing the probed port: %v", err)
	}
	return port
}

// serve starts scp and returns the address it bound.
func serve(ctx context.Context, t *testing.T, scp *network.SCP) string {
	t.Helper()

	go func() { _ = scp.ListenAndServe(ctx) }()
	t.Cleanup(func() { _ = scp.Close() })

	// ListenAndServe binds asynchronously, so wait for the address rather than
	// racing the first connection against the listener.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if addr := scp.Addr(); addr != "" {
			return addr
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the SCP did not bind within five seconds")
	return ""
}

func storageContexts() []network.PresentationContextItem {
	return []network.PresentationContextItem{{
		ID:               1,
		AbstractSyntax:   "1.2.840.10008.5.1.4.1.1.2", // CT Image Storage
		TransferSyntaxes: network.DefaultTransferSyntaxes(),
	}}
}

func queryContexts() []network.PresentationContextItem {
	return []network.PresentationContextItem{{
		ID:               1,
		AbstractSyntax:   network.StudyRootQueryRetrieveFind,
		TransferSyntaxes: network.DefaultTransferSyntaxes(),
	}, {
		ID:               7,
		AbstractSyntax:   network.PatientRootQueryRetrieveFind,
		TransferSyntaxes: network.DefaultTransferSyntaxes(),
	}, {
		ID:               3,
		AbstractSyntax:   network.StudyRootQueryRetrieveGet,
		TransferSyntaxes: network.DefaultTransferSyntaxes(),
	}}
}

// retrieveContexts adds the storage context a C-GET needs, with the SCP role
// negotiated: the peer sends C-STORE back over the same association, so this side
// has to act as an SCP for that SOP class.
func retrieveContexts() []network.PresentationContextItem {
	return []network.PresentationContextItem{{
		ID:               5,
		AbstractSyntax:   "1.2.840.10008.5.1.4.1.1.2",
		TransferSyntaxes: network.DefaultTransferSyntaxes(),
	}}
}

// A modality that stores JPEG-LS or JPEG 2000 natively — most modern equipment —
// used to be turned away: the library proposes and accepts the four uncompressed
// transfer syntaxes by default, matching pynetdicom, so every compressed context
// was refused and the association was established with nothing usable on it.
//
// A storage SCP does not have to decode an instance to keep it. This archive writes
// a compressed instance with its encapsulated pixel data intact and serves it back
// unchanged, which is what CONFORMANCE.md §8.2 says an archive or router needs.
func TestAnArchiveAcceptsCompressedPixelData(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	scp := network.NewSCP(network.SCPConfig{
		AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t),
	})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	scp.SetSupportedTransferSyntaxes(dcmstore.SupportedTransferSyntaxes())

	addr := serve(ctx, t, scp)

	// JPEG-LS Lossless, which this library decodes, and JPEG 2000, which it does
	// not. Both must store: storing is not decoding.
	for _, syntax := range []string{
		network.JPEGLSLosslessUID,
		network.JPEG2000LosslessUID,
		network.RLELosslessUID,
	} {
		t.Run(syntax, func(t *testing.T) {
			scu := network.NewSCU(network.SCUConfig{
				CallingAE: "MODALITY", CalledAE: "ARCHIVE", Address: addr,
			})

			// The modality proposes only its own syntax, as one that stores
			// natively would.
			if err := scu.Associate(ctx, []network.PresentationContextItem{{
				ID:               1,
				AbstractSyntax:   "1.2.840.10008.5.1.4.1.1.2",
				TransferSyntaxes: []string{syntax},
			}}); err != nil {
				t.Fatalf("a modality proposing only %s could not associate: %v", syntax, err)
			}
			defer func() { _ = scu.Release(ctx) }()

			uid := "1.2.9." + syntax
			ds := instance{
				patientID: "P9", patientName: "COMPRESSED^TEST",
				studyUID: "1.2.9", seriesUID: "1.2.9.1",
				sopInstanceUID: uid, modality: "CT",
			}.dataset()

			if err := scu.Store(ctx, ds); err != nil {
				t.Fatalf("storing over %s failed: %v", syntax, err)
			}

			if _, ok := store.Instance(uid); !ok {
				t.Errorf("the instance stored over %s is not in the index", syntax)
			}
		})
	}
}

// TestACompressedInstanceIsStoredInItsOwnSyntax is what the test above could not
// see. Its instances carry no pixel data, so a store reporting success was all
// it could check — and success was reported for files that could not be read.
//
// Every instance was written as Explicit VR Little Endian, so a compressed one
// became a file declaring native pixels and holding encapsulated fragments.
// Nothing can decode that, and nothing in the file says what the fragments are.
//
// The modality here holds native pixels and the SCU compresses them for the
// negotiated context, so the archive receives real RLE and JPEG-LS data.
func TestACompressedInstanceIsStoredInItsOwnSyntax(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scp := network.NewSCP(network.SCPConfig{
		AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t),
	})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	scp.SetSupportedTransferSyntaxes(dcmstore.SupportedTransferSyntaxes())
	addr := serve(ctx, t, scp)

	pixels := make([]byte, 16*16)
	for i := range pixels {
		pixels[i] = byte(i * 7)
	}
	u16 := func(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }

	for _, syntax := range []string{network.RLELosslessUID, network.JPEGLSLosslessUID} {
		t.Run(syntax, func(t *testing.T) {
			uid := "1.2.10." + syntax
			ds := instance{
				patientID: "P10", patientName: "PIXELS^TEST",
				studyUID: "1.2.10", seriesUID: "1.2.10.1",
				sopInstanceUID: uid, modality: "CT",
			}.dataset()
			for _, e := range []*dataelem.DataElement{
				dataelem.NewDataElement(tag.New(0x0028, 0x0002), dataelem.US, u16(1)),
				dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, []byte("MONOCHROME2 ")),
				dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, u16(16)),
				dataelem.NewDataElement(tag.New(0x0028, 0x0011), dataelem.US, u16(16)),
				dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, u16(8)),
				dataelem.NewDataElement(tag.New(0x0028, 0x0101), dataelem.US, u16(8)),
				dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, u16(7)),
				dataelem.NewDataElement(tag.New(0x0028, 0x0103), dataelem.US, u16(0)),
				dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, pixels),
			} {
				_ = ds.Add(e)
			}
			ds.SetTransferSyntaxUID(network.ExplicitVRLittleEndianUID)

			scu := network.NewSCU(network.SCUConfig{
				CallingAE: "MODALITY", CalledAE: "ARCHIVE", Address: addr,
			})
			if err := scu.Associate(ctx, []network.PresentationContextItem{{
				ID: 1, AbstractSyntax: "1.2.840.10008.5.1.4.1.1.2",
				TransferSyntaxes: []string{syntax},
			}}); err != nil {
				t.Fatalf("associate: %v", err)
			}
			defer func() { _ = scu.Release(ctx) }()
			if err := scu.Store(ctx, ds); err != nil {
				t.Fatalf("Store: %v", err)
			}

			inst, ok := store.Instance(uid)
			if !ok {
				t.Fatal("the instance is not in the index")
			}
			back, err := store.Load(ctx, inst)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := back.TransferSyntaxUID(); got != syntax {
				t.Errorf("the stored file declares %s; the instance arrived as %s", got, syntax)
			}
			decoded, err := back.DecodedPixelData()
			if err != nil {
				t.Fatalf("the stored pixel data does not decode: %v", err)
			}
			if !bytes.Equal(decoded, pixels) {
				t.Errorf("the stored pixel data decodes to %d bytes that differ from the %d sent",
					len(decoded), len(pixels))
			}
		})
	}
}

// TestAnArchiveCommitsWhatItStored is #113 over a real association: a modality
// stores an instance, then asks the archive to commit it and one it never sent.
// The Push Model was not among the archive's classes, so the context was
// refused before the handler was reached, and commitscu had no go-dicom peer.
func TestAnArchiveCommitsWhatItStored(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scp := network.NewSCP(network.SCPConfig{
		AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t),
	})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	addr := serve(ctx, t, scp)

	scu := network.NewSCU(network.SCUConfig{CallingAE: "MODALITY", CalledAE: "ARCHIVE", Address: addr})
	contexts := append(storageContexts(), network.StorageCommitmentPresentationContexts()...)
	for i := range contexts {
		contexts[i].ID = byte(2*i + 1)
	}
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	stored := instance{patientID: "P113", studyUID: "1.2.113", seriesUID: "1.2.113.1", sopInstanceUID: "1.2.113.1.1"}
	if err := scu.Store(ctx, stored.dataset()); err != nil {
		t.Fatalf("Store: %v", err)
	}

	const ct = "1.2.840.10008.5.1.4.1.1.2"
	rsp, err := scu.RequestStorageCommitment(ctx, &network.StorageCommitmentRequest{
		TransactionUID: "1.2.113.7",
		Instances: []network.SOPInstanceReference{
			{SOPClassUID: ct, SOPInstanceUID: "1.2.113.1.1"},
			{SOPClassUID: ct, SOPInstanceUID: "1.2.113.404"},
		},
	})
	if err != nil {
		t.Fatalf("the archive refused the commitment request: %v", err)
	}
	if rsp.Status != network.StatusSuccess {
		t.Fatalf("N-ACTION status 0x%04X", rsp.Status)
	}

	result, err := scu.ReceiveStorageCommitmentResult(ctx)
	if err != nil {
		t.Fatalf("ReceiveStorageCommitmentResult: %v", err)
	}
	if result.TransactionUID != "1.2.113.7" {
		t.Errorf("transaction %q, want the request's", result.TransactionUID)
	}
	if len(result.Successful) != 1 || result.Successful[0].SOPInstanceUID != "1.2.113.1.1" {
		t.Errorf("committed %+v, want the stored instance", result.Successful)
	}
	if len(result.Failed) != 1 || result.Failed[0].Reason != network.StorageCommitmentFailureNoSuchObject {
		t.Errorf("failed %+v, want the unknown instance with 0x0112", result.Failed)
	}
	if got := result.EventTypeID(); got != network.StorageCommitmentEventFailures {
		t.Errorf("event type %d, want %d: one instance failed", got, network.StorageCommitmentEventFailures)
	}
}
