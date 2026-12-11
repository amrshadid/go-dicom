package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// receivedAsSentCorpus are pydicom files whose data sets hold what a decoder
// and re-encoder would change: sequences and items of undefined length
// (liver_1frame, reportsi, waveform_ecg), a private UN element holding a
// sequence of undefined length (UN_sequence (4453,100C)), a private
// sequence in implicit VR (priv_SQ), a character set other than UTF-8
// (CT_small, reportsi), implicit VR (MR_small_implicit) and big endian
// (MR_small_bigendian).
var receivedAsSentCorpus = []string{
	"UN_sequence.dcm", "priv_SQ.dcm", "reportsi.dcm", "liver_1frame.dcm",
	"waveform_ecg.dcm", "CT_small.dcm", "MR_small_implicit.dcm", "MR_small_bigendian.dcm",
}

// sentFile is a corpus file to send, and the data set a receiver must keep.
type sentFile struct {
	name      string
	raw, want []byte
	req       network.StoreStreamRequest
}

// receivedAsSentFiles reads receivedAsSentCorpus from GODICOM_PYDICOM_DATA,
// skipping the test when it is not set.
func receivedAsSentFiles(t *testing.T) []sentFile {
	t.Helper()
	root := os.Getenv("GODICOM_PYDICOM_DATA")
	if root == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	var files []sentFile
	for _, name := range receivedAsSentCorpus {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, sentFile{name: name, raw: raw, req: storeRequest(t, raw), want: dataSetAfterMeta(t, raw)})
	}
	return files
}

// storeRequest is a new request for a file: its DataSet is a reader, read
// once by each send.
func storeRequest(t *testing.T, raw []byte) network.StoreStreamRequest {
	t.Helper()
	req, err := network.StoreStreamRequestFromFile(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// sendAsStored sends a file's data set to addr as the bytes in the file
// (SCU.StoreStream), so that any change is the receiver's.
func sendAsStored(ctx context.Context, t *testing.T, addr string, f sentFile) {
	t.Helper()
	scu := network.NewSCU(network.SCUConfig{CallingAE: "SENDER", CalledAE: "ARCHIVE", Address: addr})
	if err := scu.Associate(ctx, []network.PresentationContextItem{{
		ID: 1, AbstractSyntax: f.req.SOPClassUID, TransferSyntaxes: []string{f.req.TransferSyntaxUID},
	}}); err != nil {
		t.Fatalf("%s: associate: %v", f.name, err)
	}
	status, err := scu.StoreStream(ctx, storeRequest(t, f.raw))
	_ = scu.Release(ctx)
	if err != nil || status != network.StatusSuccess {
		t.Fatalf("%s: status %04X, %v", f.name, status, err)
	}
}

// archive starts an SCP with handler that takes the classes and syntaxes of
// files.
func archive(ctx context.Context, t *testing.T, handler network.Handler, files []sentFile) *network.Server {
	t.Helper()
	server, err := network.StartServer(ctx, network.SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1"}, handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	var classes, syntaxes []string
	for _, f := range files {
		classes = append(classes, f.req.SOPClassUID)
		syntaxes = append(syntaxes, f.req.TransferSyntaxUID)
	}
	server.SetSupportedAbstractSyntaxes(classes)
	server.SetSupportedTransferSyntaxes(syntaxes)
	return server
}

// dataSetAfterMeta is the encoded data set of a Part 10 file: what follows
// the preamble, the prefix and the File Meta Information group, whose length
// File Meta Information Group Length (0002,0000) gives (PS3.10 7.1).
func dataSetAfterMeta(t *testing.T, file []byte) []byte {
	t.Helper()
	if len(file) < 144 || string(file[128:132]) != "DICM" || !bytes.Equal(file[132:138], []byte{2, 0, 0, 0, 'U', 'L'}) {
		t.Fatal("not a Part 10 file with a meta group length")
	}
	n := int(file[140]) | int(file[141])<<8 | int(file[142])<<16 | int(file[143])<<24
	return file[144+n:]
}

// checkKept fails when the data set of the Part 10 file at path is not f's.
func checkKept(t *testing.T, path string, f sentFile) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if ds := dataSetAfterMeta(t, got); !bytes.Equal(ds, f.want) {
		t.Errorf("%s: the stored data set (%d bytes) is not the one sent (%d bytes)", f.name, len(ds), len(f.want))
	}
}

// TestStoredAsReceived proves the storage SCPs keep an instance as it was
// sent (PS3.4 B.4.1, level 2 "full": every attribute, private ones
// included): storescp's handler and dcmstore's (qrscp) each write the data
// set a peer sent over a real association byte for byte, sequence length
// forms, UN sequences and character set included, after their own File Meta
// Information.
func TestStoredAsReceived(t *testing.T) {
	files := receivedAsSentFiles(t)
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storescpDir := t.TempDir()
	receivers := []struct {
		name    string
		handler network.Handler
		stored  func(t *testing.T, instance string) string
	}{
		{"storescp", &receivedFiles{dir: storescpDir, events: &eventsFlag{}}, func(t *testing.T, instance string) string {
			return filepath.Join(storescpDir, instance+".dcm")
		}},
		{"qrscp (dcmstore)", dcmstore.NewHandler(store), func(t *testing.T, instance string) string {
			inst, ok := store.Instance(instance)
			if !ok {
				t.Fatalf("%s is not in the store", instance)
			}
			return filepath.Join(store.Root(), inst.Path)
		}},
	}
	for _, r := range receivers {
		t.Run(r.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			server := archive(ctx, t, r.handler, files)
			for _, f := range files {
				sendAsStored(ctx, t, server.Addr(), f)
				checkKept(t, r.stored(t, f.req.SOPInstanceUID), f)
			}
		})
	}
}

// TestGetscuStoresAsReceived proves getscu writes each instance a C-GET
// brings as the bytes the archive sent. It took the instances decoded
// (SCUConfig.OnCStore) and wrote the data set again, and the network
// decoder does not keep how a data set was encoded: reportsi came back
// with every sequence of undefined length given an explicit one. The
// archive here is dcmstore, which sends a stored instance as its bytes.
// The files are those of receivedAsSentCorpus that have a study to
// retrieve them by, a class getscu proposes (it does not propose the
// Segmentation of liver_1frame or the ECG of waveform_ecg) and Explicit VR
// Little Endian: getscu offers the uncompressed syntaxes in one context,
// the archive accepts Explicit VR Little Endian of them, and an implicit
// VR instance is then re-encoded by the archive, not kept.
func TestGetscuStoresAsReceived(t *testing.T) {
	binary := buildCLI(t)
	wanted := map[string]bool{"reportsi.dcm": true, "CT_small.dcm": true}
	var files []sentFile
	for _, f := range receivedAsSentFiles(t) {
		if wanted[f.name] {
			files = append(files, f)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := archive(ctx, t, dcmstore.NewHandler(store), files)
	for _, f := range files {
		sendAsStored(ctx, t, server.Addr(), f)
	}
	// Now the archive's own classes and syntaxes, for the C-GET.
	server.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	server.SetSupportedTransferSyntaxes(dcmstore.SupportedTransferSyntaxes())
	for _, f := range files {
		df, err := filereader.ReadFile(ctx, filepath.Join(os.Getenv("GODICOM_PYDICOM_DATA"), f.name), filereader.ReadOptions{SkipBulkData: true})
		if err != nil {
			t.Fatal(err)
		}
		study, ok := df.GetDataset().Get(tag.New(0x0020, 0x000D))
		if !ok {
			t.Fatalf("%s has no Study Instance UID", f.name)
		}
		studyUID, _ := study.Text()
		out := t.TempDir()
		got, err := exec.CommandContext(ctx, binary, "getscu", "-aec", "ARCHIVE", "-timeout", "30",
			"-study", studyUID, "-output", out, server.Addr()).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: getscu: %v\n%s", f.name, err, got)
		}
		checkKept(t, filepath.Join(out, f.req.SOPInstanceUID+".dcm"), f)
	}
}
