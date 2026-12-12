package dcmstore_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// Classes and syntaxes no registry knows, as a modality's private ones are.
const (
	privateClass  = "1.3.12.2.1107.5.9.1"
	privateSyntax = "1.2.840.113619.5.2"
)

// streamStore stores body as a C-STORE given as a stream, and returns the
// status the handler answered and its error.
func streamStore(t *testing.T, h *dcmstore.Handler, class, instance, syntax string, body io.Reader) (uint16, error) {
	t.Helper()
	rsp, err := h.HandleCStoreStream(context.Background(), &network.CStoreRequest{
		MessageID: 1, AffectedSOPClass: class, AffectedSOPInstance: instance,
	}, syntax, body)
	if rsp == nil {
		return 0, err
	}
	return rsp.Status, err
}

// storedBody is the data set of an instance's file, what follows its File
// Meta Information, and the transfer syntax the meta names.
func storedBody(t *testing.T, store *dcmstore.Store, uid string) ([]byte, string) {
	t.Helper()
	inst, ok := store.Instance(uid)
	if !ok {
		t.Fatalf("%s is not in the store", uid)
	}
	data, err := os.ReadFile(filepath.Join(store.Root(), filepath.FromSlash(inst.Path)))
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(data)),
		filereader.ReadOptions{Visit: func(filereader.Visit) (filereader.VisitAction, error) {
			return filereader.VisitKeep, filereader.ErrStopVisit
		}})
	if err != nil {
		t.Fatal(err)
	}
	return data[df.DataSetOffset:], df.FileMetaInfo.TransferSyntaxUID
}

// noSpool fails when anything but the store's own files is left in its root:
// a spool file a failed store did not remove.
func noSpool(t *testing.T, store *dcmstore.Store) {
	t.Helper()
	entries, err := os.ReadDir(store.Root())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("%s was left in the store", e.Name())
		}
	}
}

// TestAStreamedInstanceIsKeptAsSent: a C-STORE given as a stream is written
// byte for byte, in the syntax it arrived in, implicit VR included, and
// indexed from its header as a decoded one is.
func TestAStreamedInstanceIsKeptAsSent(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := dcmstore.NewHandler(store)
	in := instance{"P1", "SMITH^JOHN", "1.2.1", "20240115", "1.2.1.1", "CT", "1.2.1.1.1", "1"}
	body, err := network.EncodeDataset(in.dataset(), network.ImplicitVRLittleEndianUID)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := streamStore(t, h, "1.2.840.10008.5.1.4.1.1.2", in.sopInstanceUID,
		network.ImplicitVRLittleEndianUID, bytes.NewReader(body)); err != nil || status != network.StatusSuccess {
		t.Fatalf("status 0x%04X, %v", status, err)
	}
	got, syntax := storedBody(t, store, in.sopInstanceUID)
	if !bytes.Equal(got, body) || syntax != network.ImplicitVRLittleEndianUID {
		t.Errorf("stored %d bytes in %s, sent %d in Implicit VR Little Endian", len(got), syntax, len(body))
	}
	inst, _ := store.Instance(in.sopInstanceUID)
	if inst.TransferSyntaxUID != network.ImplicitVRLittleEndianUID {
		t.Errorf("indexed in %q", inst.TransferSyntaxUID)
	}
	if !strings.HasPrefix(inst.Path, "1.2.1/1.2.1.1/") {
		t.Errorf("filed at %s, not under its study and series", inst.Path)
	}
	matched, err := store.MatchingInstances(context.Background(), query("STUDY", map[tag.Tag]string{
		tag.New(0x0010, 0x0020): "P1", tag.New(0x0020, 0x000D): "1.2.1"}))
	if err != nil || len(matched) != 1 {
		t.Errorf("a query by patient matched %d, %v", len(matched), err)
	}
	if ds, err := store.Load(context.Background(), inst); err != nil || ds == nil {
		t.Errorf("Load: %v", err)
	}
	noSpool(t, store)
}

// TestAStreamedInstanceInAnUnknownSyntaxIsKeptByItsCommand: an instance whose
// data set this library cannot read, a private class in a private syntax, is
// still kept as sent, filed and indexed by the SOP Class and Instance UIDs
// of its command, and found by its SOP Instance UID.
func TestAStreamedInstanceInAnUnknownSyntaxIsKeptByItsCommand(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := dcmstore.NewHandler(store)
	body := []byte("bytes no reader can make a data set of, in a private syntax")
	if status, err := streamStore(t, h, privateClass, "1.2.3.4", privateSyntax, bytes.NewReader(body)); err != nil || status != network.StatusSuccess {
		t.Fatalf("status 0x%04X, %v", status, err)
	}
	got, syntax := storedBody(t, store, "1.2.3.4")
	if !bytes.Equal(got, body) || syntax != privateSyntax {
		t.Errorf("stored %q in %s", got, syntax)
	}
	inst, _ := store.Instance("1.2.3.4")
	if inst.SOPClassUID != privateClass || inst.TransferSyntaxUID != privateSyntax {
		t.Errorf("indexed as %+v", inst)
	}
	matched, err := store.MatchingInstances(context.Background(), query("IMAGE", map[tag.Tag]string{
		tag.New(0x0008, 0x0018): "1.2.3.4"}))
	if err != nil || len(matched) != 1 {
		t.Errorf("a retrieval by SOP Instance UID matched %d, %v", len(matched), err)
	}

	// Opened again, the store finds it from its file as it was indexed.
	_ = store.Close() // one Store holds a directory at a time
	reopened, err := dcmstore.Open(store.Root())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if err := reopened.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if inst, ok := reopened.Instance("1.2.3.4"); !ok || inst.SOPClassUID != privateClass || inst.TransferSyntaxUID != privateSyntax {
		t.Errorf("rebuilt as %+v, %v", inst, ok)
	}
}

// TestAStreamedInstanceThatContradictsItsCommandIsRefused: a data set the
// library reads whose SOP Instance UID is not its command's is refused with
// A900, as DCMTK's storescp refuses one, and nothing is kept.
func TestAStreamedInstanceThatContradictsItsCommandIsRefused(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := dcmstore.NewHandler(store)
	in := instance{"P1", "SMITH^JOHN", "1.2.1", "20240115", "1.2.1.1", "CT", "1.2.1.1.1", "1"}
	body, err := network.EncodeDataset(in.dataset(), network.ExplicitVRLittleEndianUID)
	if err != nil {
		t.Fatal(err)
	}
	status, err := streamStore(t, h, "1.2.840.10008.5.1.4.1.1.2", "1.2.1.1.9", network.ExplicitVRLittleEndianUID, bytes.NewReader(body))
	if err != nil || status != network.StatusDataSetNotMatch {
		t.Errorf("status 0x%04X, %v; want A900", status, err)
	}
	if store.Count() != 0 {
		t.Errorf("the store holds %d instances", store.Count())
	}
	noSpool(t, store)
}

// failingReader fails partway, as a data set whose association ended does.
type failingReader struct{ n int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := min(len(p), r.n)
	r.n -= n
	return n, nil
}

// TestAStreamedInstanceThatDoesNotArriveIsNotKept: a data set that ends
// partway is an error, and neither a file nor an index entry is left.
func TestAStreamedInstanceThatDoesNotArriveIsNotKept(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := dcmstore.NewHandler(store)
	if _, err := streamStore(t, h, privateClass, "1.2.3.4", privateSyntax, &failingReader{n: 1000}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v, want one for a data set that did not arrive", err)
	}
	if store.Count() != 0 {
		t.Errorf("the store holds %d instances", store.Count())
	}
	noSpool(t, store)
}

// retrieveAll runs a stored-bytes C-GET for query and returns its plan and the
// bytes of each item, by SOP Instance UID.
func retrieveAll(t *testing.T, h *dcmstore.Handler, class string, q *dataset.Dataset) (*network.RetrievePlan, map[string][]byte, map[string]string) {
	t.Helper()
	ctx := context.Background()
	req := &network.CGetRequest{MessageID: 1, AffectedSOPClass: class, DataSet: q}
	plan, err := h.PlanCGet(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan network.RetrieveItem)
	done := make(chan error, 1)
	go func() {
		done <- h.SendCGet(ctx, req, out)
		close(out)
	}()
	got, syntaxes := map[string][]byte{}, map[string]string{}
	for item := range out {
		r, err := item.Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[item.Request.SOPInstanceUID] = b
		syntaxes[item.Request.SOPInstanceUID] = item.Request.TransferSyntaxUID
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return plan, got, syntaxes
}

// TestARetrievalSendsTheStoredBytes: C-GET and C-MOVE plan from the index and
// send each instance as its file holds it, a private one in its private
// syntax included, and an instance stored decoded too.
func TestARetrievalSendsTheStoredBytes(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := dcmstore.NewHandler(store)
	in := instance{"P1", "SMITH^JOHN", "1.2.1", "20240115", "1.2.1.1", "CT", "1.2.1.1.1", "1"}
	body, err := network.EncodeDataset(in.dataset(), network.ImplicitVRLittleEndianUID)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := streamStore(t, h, "1.2.840.10008.5.1.4.1.1.2", in.sopInstanceUID,
		network.ImplicitVRLittleEndianUID, bytes.NewReader(body)); err != nil || status != network.StatusSuccess {
		t.Fatalf("status 0x%04X, %v", status, err)
	}
	private := []byte("private bytes")
	if status, err := streamStore(t, h, privateClass, "1.2.3.4", privateSyntax, bytes.NewReader(private)); err != nil || status != network.StatusSuccess {
		t.Fatalf("status 0x%04X, %v", status, err)
	}
	decoded := instance{"P1", "SMITH^JOHN", "1.2.1", "20240115", "1.2.1.1", "CT", "1.2.1.1.2", "2"}
	if _, err := store.Store(context.Background(), decoded.dataset()); err != nil {
		t.Fatal(err)
	}

	plan, got, syntaxes := retrieveAll(t, h, network.StudyRootQueryRetrieveGet,
		query("SERIES", map[tag.Tag]string{tag.New(0x0020, 0x000D): "1.2.1", tag.New(0x0020, 0x000E): "1.2.1.1"}))
	if plan.Count != 2 || len(got) != 2 {
		t.Fatalf("the series: plan %+v, %d sent", plan, len(got))
	}
	if !bytes.Equal(got[in.sopInstanceUID], body) || syntaxes[in.sopInstanceUID] != network.ImplicitVRLittleEndianUID {
		t.Errorf("the streamed instance went as %d bytes in %s", len(got[in.sopInstanceUID]), syntaxes[in.sopInstanceUID])
	}
	if syntaxes[decoded.sopInstanceUID] != network.ExplicitVRLittleEndianUID {
		t.Errorf("the decoded instance went in %s", syntaxes[decoded.sopInstanceUID])
	}
	if len(plan.Contexts) != 2 {
		t.Errorf("plan contexts %+v", plan.Contexts)
	}

	plan, got, syntaxes = retrieveAll(t, h, network.StudyRootQueryRetrieveGet,
		query("IMAGE", map[tag.Tag]string{tag.New(0x0008, 0x0018): "1.2.3.4"}))
	if plan.Count != 1 || !bytes.Equal(got["1.2.3.4"], private) || syntaxes["1.2.3.4"] != privateSyntax {
		t.Errorf("the private instance: plan %+v, sent %q in %s", plan, got["1.2.3.4"], syntaxes["1.2.3.4"])
	}
	if len(plan.Contexts) != 1 || plan.Contexts[0] != (network.RetrieveContext{SOPClassUID: privateClass, TransferSyntaxUID: privateSyntax}) {
		t.Errorf("plan contexts %+v", plan.Contexts)
	}

	moveReq := &network.CMoveRequest{MessageID: 1, AffectedSOPClass: network.StudyRootQueryRetrieveMove,
		DataSet: query("STUDY", map[tag.Tag]string{tag.New(0x0020, 0x000D): "1.2.1"})}
	if plan, err := h.PlanCMove(context.Background(), moveReq); err != nil || plan.Count != 2 {
		t.Errorf("C-MOVE plan %+v, %v", plan, err)
	}
	moveReq.DataSet = query("PATIENT", map[tag.Tag]string{tag.New(0x0010, 0x0020): "P1"})
	if _, err := h.PlanCMove(context.Background(), moveReq); err == nil {
		t.Error("a PATIENT-level C-MOVE on Study Root was planned")
	}
}

// TestRetrievalReEncodesUnlessToldNotTo: the plan lets an instance travel in
// a syntax other than its own when the peer accepts none of its own, as the
// decoding retrieval always did, unless SendAsStored is set.
func TestRetrievalReEncodesUnlessToldNotTo(t *testing.T) {
	store := openWithCorpus(t)
	h := dcmstore.NewHandler(store)
	req := &network.CGetRequest{MessageID: 1, AffectedSOPClass: network.StudyRootQueryRetrieveGet,
		DataSet: query("STUDY", map[tag.Tag]string{tag.New(0x0020, 0x000D): "1.2.1"})}
	plan, err := h.PlanCGet(context.Background(), req)
	if err != nil || !plan.Transcode {
		t.Errorf("plan %+v, %v; want Transcode", plan, err)
	}
	h.SendAsStored = true
	if plan, err := h.PlanCGet(context.Background(), req); err != nil || plan.Transcode {
		t.Errorf("with SendAsStored, plan %+v, %v", plan, err)
	}
}

// TestAnUnreadableInstanceInAKnownSyntaxIsRefused: a data set that does not
// parse in a transfer syntax the library knows is refused with C000
// (cannot understand, PS3.4 B.2.3) and nothing is kept. It was answered
// Success and filed by its command, so the requestor could delete its copy,
// Storage Commitment committed it, and a query found a study with no Study
// Instance UID.
func TestAnUnreadableInstanceInAKnownSyntaxIsRefused(t *testing.T) {
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := dcmstore.NewHandler(store)
	// (0008,0018) announcing 0x7FFFFFFF bytes, followed by three.
	body := []byte{0x08, 0x00, 0x18, 0x00, 'U', 'N', 0, 0, 0xFF, 0xFF, 0xFF, 0x7F, '1', '.', '2'}
	status, err := streamStore(t, h, "1.2.840.10008.5.1.4.1.1.2", "1.2.3.4.8", network.ExplicitVRLittleEndianUID, bytes.NewReader(body))
	if err != nil || status != network.StatusUnableToProcess {
		t.Errorf("status 0x%04X, %v; want 0xC000", status, err)
	}
	if _, ok := store.Instance("1.2.3.4.8"); ok {
		t.Error("the unreadable instance was kept")
	}
	noSpool(t, store)
}
