package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// modelArchive is a dcmstore archive holding a hanging protocol (1.9.6.1)
// and a four-frame secondary capture (1.9.6.2), moving to the AE titles
// moves names.
func modelArchive(t *testing.T, moves map[string]string) (*dcmstore.Store, string) {
	t.Helper()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	put := func(elements ...*dataelem.DataElement) {
		ds := dataset.NewDataset()
		for _, e := range elements {
			if err := ds.Add(e); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Store(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	}
	el := func(g, e uint16, vr dataelem.VR, v any) *dataelem.DataElement {
		return dataelem.NewDataElement(tag.New(g, e), vr, v)
	}
	put(el(0x0008, 0x0016, dataelem.UI, network.HangingProtocolStorageUID), el(0x0008, 0x0018, dataelem.UI, "1.9.6.1"),
		el(0x0072, 0x0002, dataelem.SH, "CHEST PA"))
	put(el(0x0008, 0x0016, dataelem.UI, network.SecondaryCaptureImageStorageUID), el(0x0008, 0x0018, dataelem.UI, "1.9.6.2"),
		el(0x0020, 0x000D, dataelem.UI, "1.9.6"), el(0x0028, 0x0008, dataelem.IS, "4"),
		el(0x0028, 0x0010, dataelem.US, []byte{1, 0}), el(0x0028, 0x0011, dataelem.US, []byte{2, 0}),
		el(0x0028, 0x0002, dataelem.US, []byte{1, 0}), el(0x0028, 0x0100, dataelem.US, []byte{8, 0}),
		el(0x0028, 0x0101, dataelem.US, []byte{8, 0}), el(0x0028, 0x0102, dataelem.US, []byte{7, 0}),
		el(0x0028, 0x0103, dataelem.US, []byte{0, 0}), el(0x0028, 0x0004, dataelem.CS, "MONOCHROME2"),
		el(0x7FE0, 0x0010, dataelem.OB, []byte{1, 1, 2, 2, 3, 3, 4, 4}))
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "QR", Port: 0, BindAddress: "127.0.0.1", MoveDestinations: moves,
		AbstractSyntaxes: dcmstore.SupportedSOPClasses(),
	}, dcmstore.NewHandler(store))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return store, server.Addr()
}

// TestQueryAndRetrieveByModel: findscu -model finds a hanging protocol on
// the Hanging Protocol model; getscu -model composite-instance-root -frames
// gets frames 2 and 4 of an image as a new instance; movescu -model moves
// the hanging protocol by SOP Instance UID; a model without the operation,
// or unknown, is refused with the commands that have it, or the names.
func TestQueryAndRetrieveByModel(t *testing.T) {
	binary := buildCLI(t)
	dest, destAddr := modelArchive(t, nil)
	_, addr := modelArchive(t, map[string]string{"QR": destAddr})
	run := func(args ...string) (string, error) {
		out, err := exec.Command(binary, args...).CombinedOutput()
		return string(out), err
	}

	out, err := run("findscu", "-aec", "QR", "-timeout", "20", "-model", "hanging-protocol",
		"-key", "0072,0002=CHEST*", "-key", "0008,0018", addr)
	if err != nil || !strings.Contains(out, "Found 1 result(s)") || !strings.Contains(out, "1.9.6.1") {
		t.Errorf("findscu -model hanging-protocol: %v\n%s", err, out)
	}

	dir := t.TempDir()
	out, err = run("getscu", "-aec", "QR", "-timeout", "20", "-model", "composite-instance-root",
		"-instance", "1.9.6.2", "-frames", "2,4", "-output", dir, addr)
	if err != nil || !strings.Contains(out, "1 instance(s) retrieved") {
		t.Fatalf("getscu -frames: %v\n%s", err, out)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	if len(files) != 1 || filepath.Base(files[0]) == "1.9.6.2.dcm" {
		t.Errorf("getscu wrote %v, want one new instance", files)
	} else if b, _ := os.ReadFile(files[0]); !strings.Contains(string(b), "\x02\x02\x04\x04") {
		t.Errorf("the new instance does not hold frames 2 and 4")
	}

	out, err = run("movescu", "-aec", "QR", "-timeout", "20", "-model", "hanging-protocol",
		"-instance", "1.9.6.1", "-dest", "QR", addr)
	if err != nil || !strings.Contains(out, "1 instance(s) moved") {
		t.Errorf("movescu -model hanging-protocol: %v\n%s", err, out)
	}
	if _, ok := dest.Instance("1.9.6.1"); !ok {
		t.Error("the destination did not receive the hanging protocol")
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"findscu", "-model", "composite-instance-root", addr}, "use movescu or getscu"},
		{[]string{"findscu", "-model", "nope", addr}, "hanging-protocol"},
		{[]string{"movescu", "-dest", "DEST", "-model", "without-bulk-data", addr}, "use getscu"},
		{[]string{"getscu", "-model", "hanging-protocol", addr}, "pass -instance"},
		{[]string{"getscu", "-frames", "2", addr}, "-frames needs -model composite-instance-root"},
	} {
		out, err := run(c.args...)
		if err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%v: %v, want an error saying %q\n%s", c.args, err, c.want, out)
		}
	}
}
