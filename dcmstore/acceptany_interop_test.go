package dcmstore_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// Interoperability of an archive that accepts what it does not know
// (SCPConfig.AcceptAbstractSyntax and AcceptTransferSyntax), checked with
// DCMTK and pynetdicom as the peers.

// acceptingArchive starts an SCP over store as qrscp starts one with
// -accept-unknown-classes and -accept-unknown-syntaxes, or as a default
// qrscp when accept is false.
func acceptingArchive(t *testing.T, ctx context.Context, store *dcmstore.Store, accept bool,
	moves map[string]string) *network.Server {
	t.Helper()
	cfg := network.SCPConfig{AETitle: "GO_ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		MoveDestinations: moves,
		AbstractSyntaxes: dcmstore.SupportedSOPClasses(),
		TransferSyntaxes: dcmstore.SupportedTransferSyntaxes(),
	}
	if accept {
		cfg.AcceptAbstractSyntax = network.AcceptStorageLike
		cfg.AcceptTransferSyntax = func(string, string) bool { return true }
	}
	server, err := network.StartServer(ctx, cfg, dcmstore.NewHandler(store))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return server
}

// writeFixture writes a Part 10 file of SOP class class and instance uid in
// Explicit VR Little Endian, with a private block, and returns its path.
func writeFixture(t *testing.T, dir, class, uid string) string {
	t.Helper()
	in := instance{"PRIV", "PRIVATE^CLASS", "1.2.826.0.1.3680043.10.511.77", "20240115",
		"1.2.826.0.1.3680043.10.511.77.1", "OT", uid, "1"}
	ds := in.dataset()
	_ = ds.Remove(tag.New(0x0008, 0x0016))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, class))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0029, 0x0010), dataelem.LO, "SIEMENS CSA NON-IMAGE"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0029, 0x1008), dataelem.CS, "SPEC NUM 4"))
	path := filepath.Join(dir, uid+".dcm")
	meta := &filewriter.FileMetaInfo{MediaStorageSOPClassUID: class, MediaStorageSOPInstanceUID: uid,
		TransferSyntaxUID: network.ExplicitVRLittleEndianUID}
	if err := filewriter.WriteFile(context.Background(), path, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return path
}

// dataSetOf is what follows the File Meta Information of a Part 10 file.
func dataSetOf(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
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
	return data[df.DataSetOffset:]
}

// waitListening waits until something accepts connections on port.
func waitListening(t *testing.T, ctx context.Context, port int) {
	t.Helper()
	for ctx.Err() == nil {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("nothing listened on %d", port)
}

// TestAPrivateClassStoredAndMovedWithDCMTK: DCMTK's storescu sends Siemens
// CSA Non-Image Storage, a private class; a default archive refuses it, one
// that accepts unknown classes keeps the data set byte for byte, and a
// C-MOVE by movescu delivers the same bytes to DCMTK's storescp.
func TestAPrivateClassStoredAndMovedWithDCMTK(t *testing.T) {
	storescu := outsidetools.Dcmtk(t, "storescu")
	movescu := outsidetools.Dcmtk(t, "movescu")
	storescp := outsidetools.Dcmtk(t, "storescp")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	const uid = "1.2.826.0.1.3680043.10.511.77.1.1"
	fixture := writeFixture(t, t.TempDir(), "1.3.12.2.1107.5.9.1", uid)

	// storescu proposes a class it does not know only from a profile of
	// its configuration file; -R refuses such a file before it connects.
	profile := filepath.Join(t.TempDir(), "storescu.cfg")
	if err := os.WriteFile(profile, []byte(`[[TransferSyntaxes]]
[Uncompressed]
TransferSyntax1 = LocalEndianExplicit
TransferSyntax2 = LittleEndianImplicit

[[PresentationContexts]]
[Private]
PresentationContext1 = 1.3.12.2.1107.5.9.1\Uncompressed

[[Profiles]]
[Private]
PresentationContexts = Private
`), 0o600); err != nil {
		t.Fatal(err)
	}
	send := func(host, port string) ([]byte, error) {
		return exec.CommandContext(ctx, storescu, "-xf", profile, "Private", "-aec", "GO_ARCHIVE", host, port, fixture).CombinedOutput()
	}

	refusing, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = refusing.Close() })
	server := acceptingArchive(t, ctx, refusing, false, nil)
	host, port, _ := net.SplitHostPort(server.Addr())
	if out, err := send(host, port); err == nil &&
		!strings.Contains(string(out), "o presentation context") {
		t.Errorf("a default archive took a private class:\n%s", out)
	}
	if refusing.Count() != 0 {
		t.Errorf("a default archive stored %d instances", refusing.Count())
	}

	destPort := freePort(t)
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server = acceptingArchive(t, ctx, store, true, map[string]string{"DCMTK_SCP": fmt.Sprintf("127.0.0.1:%d", destPort)})
	host, port, _ = net.SplitHostPort(server.Addr())
	if out, err := send(host, port); err != nil {
		t.Fatalf("storescu: %v\n%s", err, out)
	}
	inst, ok := store.Instance(uid)
	if !ok {
		t.Fatal("the private instance was not stored")
	}
	sent := dataSetOf(t, fixture)
	if kept := dataSetOf(t, filepath.Join(store.Root(), filepath.FromSlash(inst.Path))); !bytes.Equal(kept, sent) {
		t.Errorf("the archive kept %d bytes of data set, storescu sent %d", len(kept), len(sent))
	}

	received := t.TempDir()
	scp := exec.CommandContext(ctx, storescp, "-pm", "-aet", "DCMTK_SCP", "-od", received, fmt.Sprint(destPort))
	if err := scp.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scp.Process.Kill(); _ = scp.Wait() }()
	waitListening(t, ctx, destPort)
	if out, err := exec.CommandContext(ctx, movescu, "-S", "-aec", "GO_ARCHIVE", "-aem", "DCMTK_SCP",
		"-k", "QueryRetrieveLevel=IMAGE", "-k", "SOPInstanceUID="+uid, host, port).CombinedOutput(); err != nil {
		t.Fatalf("movescu: %v\n%s", err, out)
	}
	files, err := filepath.Glob(filepath.Join(received, "*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("storescp received %v, %v", files, err)
	}
	if got := dataSetOf(t, files[0]); !bytes.Equal(got, sent) {
		t.Errorf("storescp received %d bytes of data set, storescu sent %d", len(got), len(sent))
	}
}

// TestARetiredClassIsStoredByDefault: DCMTK's storescu sends Ultrasound
// Image Storage (Retired), which old modalities still send, to a default
// archive, and it is kept.
func TestARetiredClassIsStoredByDefault(t *testing.T) {
	storescu := outsidetools.Dcmtk(t, "storescu")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const uid = "1.2.826.0.1.3680043.10.511.77.1.2"
	fixture := writeFixture(t, t.TempDir(), "1.2.840.10008.5.1.4.1.1.6", uid)
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server := acceptingArchive(t, ctx, store, false, nil)
	host, port, _ := net.SplitHostPort(server.Addr())
	if out, err := exec.CommandContext(ctx, storescu, "-R", "-aec", "GO_ARCHIVE", host, port, fixture).CombinedOutput(); err != nil {
		t.Fatalf("storescu: %v\n%s", err, out)
	}
	if _, ok := store.Instance(uid); !ok {
		t.Error("the retired class was not stored")
	}
}

// TestAPrivateSyntaxStoredAndGotWithPynetdicom: pynetdicom stores a private
// class in GE's Implicit VR Big Endian, whose bytes this library never
// decodes; the archive keeps them, a C-GET proposing that syntax gets the
// same bytes back, a C-GET proposing only Explicit VR Little Endian has the
// sub-operation fail and counted rather than receive a corrupted instance,
// and a C-FIND sent on the storage-only context is answered 0211H.
func TestAPrivateSyntaxStoredAndGotWithPynetdicom(t *testing.T) {
	python := outsidetools.Pynetdicom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	const (
		class  = "1.3.12.2.1107.5.9.1"
		syntax = "1.2.840.113619.5.2"
		uid    = "1.2.826.0.1.3680043.10.511.77.1.3"
	)
	// The data set travels opaque: the archive keeps and sends its bytes and
	// never decodes them. They are encoded as GE's syntax defines, implicit
	// VR in big endian, which no reader takes for anything without that
	// definition. pynetdicom sends the file as its bytes stand
	// (STORE_SEND_CHUNKED_DATASET), without reading the data set either.
	body := implicitBigEndian(map[tag.Tag]string{
		tag.New(0x0008, 0x0016): class,
		tag.New(0x0008, 0x0018): uid,
		tag.New(0x0010, 0x0020): "PRIV",
	})
	dir := t.TempDir()
	file := filepath.Join(dir, "private.dcm")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := network.WriteCStoreFile(ctx, f, &network.CStoreRequest{AffectedSOPClass: class, AffectedSOPInstance: uid},
		syntax, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server := acceptingArchive(t, ctx, store, true, nil)

	script := filepath.Join(dir, "private.py")
	source := `
import sys, hashlib
from pydicom.dataset import Dataset
from pynetdicom import AE, evt, build_role, _config
from pynetdicom.sop_class import StudyRootQueryRetrieveInformationModelGet as GET

host, port = sys.argv[1].rsplit(":", 1)
path, cls, ts, uid = sys.argv[2:6]
# Sent as the file's bytes, which pydicom cannot read in a private syntax.
_config.STORE_SEND_CHUNKED_DATASET = True

ae = AE(ae_title="PY_STORE")
ae.add_requested_context(cls, ts)
assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE")
if not assoc.is_established:
    sys.exit("store: not established")
status = assoc.send_c_store(path)
print("store %04X" % status.Status)
assoc.release()

# A C-FIND on a context of the private class, which the archive accepted
# for C-STORE alone; pynetdicom encodes the identifier, so in Explicit VR
# Little Endian.
ae = AE(ae_title="PY_FIND")
ae.add_requested_context(cls, "1.2.840.10008.1.2.1")
assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE")
if not assoc.is_established:
    sys.exit("find: not established")
q = Dataset()
q.QueryRetrieveLevel = "IMAGE"
q.SOPInstanceUID = uid
for status, identifier in assoc.send_c_find(q, cls):
    if status:
        print("find %04X" % status.Status)
assoc.release()

def get(syntaxes):
    got = []
    def on_store(event):
        got.append(event.request.DataSet.getvalue())
        return 0x0000
    ae = AE(ae_title="PY_GET")
    ae.add_requested_context(GET)
    ae.add_requested_context(cls, syntaxes)
    assoc = ae.associate(host, int(port), ae_title="GO_ARCHIVE", ext_neg=[build_role(cls, scp_role=True)],
                         evt_handlers=[(evt.EVT_C_STORE, on_store)])
    if not assoc.is_established:
        sys.exit("get: not established")
    final = None
    for status, identifier in assoc.send_c_get(q, GET):
        if status:
            final = status
    assoc.release()
    failed = final.get("NumberOfFailedSuboperations", 0) if final else -1
    return "%04X failed=%d %s" % (final.Status, failed, ",".join(hashlib.sha256(b).hexdigest()[:16] for b in got) or "-")

print("get-private", get([ts]))
print("get-explicit", get(["1.2.840.10008.1.2.1"]))
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, python, "-I", script, server.Addr(), file, class, syntax, uid).CombinedOutput()
	if err != nil {
		t.Fatalf("pynetdicom: %v\n%s", err, out)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if k, v, ok := strings.Cut(line, " "); ok {
			got[k] = v
		}
	}
	if got["store"] != "0000" {
		t.Errorf("C-STORE in a private syntax: %q\n%s", got["store"], out)
	}
	if got["find"] != "0211" {
		t.Errorf("C-FIND on a storage-only context: %q, want 0211\n%s", got["find"], out)
	}
	if kept, _ := storedBody(t, store, uid); !bytes.Equal(kept, body) {
		t.Errorf("the archive kept %d bytes, pynetdicom sent %d", len(kept), len(body))
	}
	if want := "0000 failed=0 " + shortHash(body); got["get-private"] != want {
		t.Errorf("C-GET in the private syntax: %q, want %q\n%s", got["get-private"], want, out)
	}
	explicit := got["get-explicit"]
	counted := strings.HasPrefix(explicit, "B000") || strings.HasPrefix(explicit, "A702")
	if !counted || !strings.HasSuffix(explicit, "failed=1 -") {
		t.Errorf("C-GET in Explicit VR Little Endian only: %q, want the sub-operation failed and counted\n%s",
			got["get-explicit"], out)
	}
}

// shortHash is the first 16 hex digits of the SHA-256 of b, as the script
// prints it.
func shortHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])[:16]
}

// implicitBigEndian encodes elements in implicit VR, big endian, in tag
// order: GE's Implicit VR Big Endian (1.2.840.113619.5.2). Each value is
// padded to even length with a NUL, as a UI is.
func implicitBigEndian(elements map[tag.Tag]string) []byte {
	tags := make([]tag.Tag, 0, len(elements))
	for t := range elements {
		tags = append(tags, t)
	}
	slices.Sort(tags)
	var out []byte
	for _, t := range tags {
		value := []byte(elements[t])
		if len(value)%2 == 1 {
			value = append(value, 0)
		}
		out = binary.BigEndian.AppendUint16(out, t.Group())
		out = binary.BigEndian.AppendUint16(out, t.Element())
		out = binary.BigEndian.AppendUint32(out, uint32(len(value)))
		out = append(out, value...)
	}
	return out
}
