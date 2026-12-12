package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// TestStoreSCUSendsInAnUncompressedSyntax: -syntax implicit and big-endian
// send on a context of that syntax, the samples as they were. Checked at
// the SCP, which sees the syntax the data set came in; a store would write
// it in its own.
func TestStoreSCUSendsInAnUncompressedSyntax(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type arrival struct {
		syntax string
		px     []byte
	}
	arrived := make(chan arrival, 4)
	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		TransferSyntaxes: network.AllTransferSyntaxes(),
	}, &network.StorageHandler{OnStore: func(_ context.Context, _, _ string, ds *dataset.Dataset) uint16 {
		elem, _ := ds.Get(tag.New(0x7FE0, 0x0010))
		px, _ := elem.GetValue().([]byte)
		arrived <- arrival{ds.TransferSyntaxUID(), px}
		return network.StatusSuccess
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	dir := t.TempDir()
	for _, c := range []struct{ name, want string }{
		{"implicit", implicitLE},
		{"big-endian", network.ExplicitVRBigEndianUID},
	} {
		path, px := writeGrayImage(t, dir, c.name+".dcm", "1.2.700.4", 16)
		if err := (&StoreSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", "-syntax", c.name, server.Addr(), path}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := <-arrived
		if got.syntax != c.want {
			t.Errorf("-syntax %s: sent as %s, want %s", c.name, got.syntax, c.want)
		}
		if !bytes.Equal(got.px, px) {
			t.Errorf("-syntax %s: the samples changed", c.name)
		}
	}
}

const (
	implicitLE = "1.2.840.10008.1.2"
	jpegLS     = "1.2.840.10008.1.2.4.80"
	rle        = "1.2.840.10008.1.2.5"
)

// TestStoreSCUSendsInTheSyntaxAsked: -syntax takes compress's names, and an
// uncompressed syntax too, and each image arrives in it with its samples.
func TestStoreSCUSendsInTheSyntaxAsked(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, addr := startArchive(t, ctx, dcmstore.SupportedTransferSyntaxes())
	dir := t.TempDir()

	for _, c := range []struct {
		args     []string
		bits     int
		instance string
		want     string
		lossy    bool
	}{
		{[]string{"-syntax", "jpeg-ls"}, 16, "1.2.700.1", jpegLS, false},
		{[]string{"-syntax", "RLE"}, 8, "1.2.700.2", rle, false},
		{[]string{"-syntax", jpegLS}, 8, "1.2.700.3", jpegLS, false},
		{[]string{"-syntax", "jpeg", "-quality", "90"}, 8, "1.2.700.5", jpegBaseline, true},
	} {
		path, px := writeGrayImage(t, dir, c.instance+".dcm", c.instance, c.bits)
		args := append(append([]string{"-aec", "ARCHIVE"}, c.args...), addr, path)
		if err := (&StoreSCUCommand{}).Execute(args); err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		syntax, got := stored(t, ctx, store, c.instance)
		if syntax != c.want {
			t.Errorf("%v: stored as %s, want %s", c.args, syntax, c.want)
		}
		if !c.lossy && !bytes.Equal(got, px) {
			t.Errorf("%v: the samples changed", c.args)
		}
		if c.lossy && len(got) != len(px) {
			t.Errorf("%v: %d samples came back for %d", c.args, len(got), len(px))
		}
	}
}

// TestStoreSCUDecodesForAnUncompressedSyntax: a compressed file sent with
// -syntax explicit arrives uncompressed.
func TestStoreSCUDecodesForAnUncompressedSyntax(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, addr := startArchive(t, ctx, dcmstore.SupportedTransferSyntaxes())
	dir := t.TempDir()
	native, px := writeGrayImage(t, dir, "native.dcm", "1.2.700.10", 16)
	packed := filepath.Join(dir, "rle.dcm")
	if err := (&CompressCommand{}).Execute([]string{"-syntax", "rle", native, packed}); err != nil {
		t.Fatal(err)
	}
	if err := (&StoreSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", "-syntax", "explicit", addr, packed}); err != nil {
		t.Fatal(err)
	}
	if syntax, got := stored(t, ctx, store, "1.2.700.10"); syntax != explicitLE || !bytes.Equal(got, px) {
		t.Errorf("stored as %s, samples equal %v; want Explicit VR Little Endian and the samples", syntax, bytes.Equal(got, px))
	}
}

// TestStoreSCUSendsAsItIsWhenThePeerRefusesTheSyntax: a peer that does not
// take the syntax asked gets the image as it is.
func TestStoreSCUSendsAsItIsWhenThePeerRefusesTheSyntax(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, addr := startArchive(t, ctx, []string{explicitLE, implicitLE})
	path, px := writeGrayImage(t, t.TempDir(), "eight.dcm", "1.2.700.20", 8)
	if err := (&StoreSCUCommand{}).Execute([]string{"-aec", "ARCHIVE", "-syntax", "jpeg-ls", addr, path}); err != nil {
		t.Fatal(err)
	}
	if syntax, got := stored(t, ctx, store, "1.2.700.20"); syntax == jpegLS || !bytes.Equal(got, px) {
		t.Errorf("stored as %s, changed: %v; want the image as it was", syntax, !bytes.Equal(got, px))
	}
}

// TestStoreSCUSyntaxParameters: the parameters are compress's, refused
// where the syntax takes none and required where it is lossy, before any
// association.
func TestStoreSCUSyntaxParameters(t *testing.T) {
	path, _ := writeGrayImage(t, t.TempDir(), "eight.dcm", "1.2.700.30", 8)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-syntax", "jpeg"}, "give -quality"},
		{[]string{"-syntax", "jpeg2000-lossy"}, "give -ratio"},
		{[]string{"-syntax", "jpeg-ls-near"}, "give -near"},
		{[]string{"-syntax", "rle", "-quality", "50"}, "-quality is not for"},
		{[]string{"-syntax", "implicit", "-quality", "50"}, "uncompressed"},
		{[]string{"-quality", "50"}, "no -syntax"},
		{[]string{"-syntax", "jpeg", "-quality", "90", "-jpeg-quality", "90"}, "-syntax jpeg -quality 90"},
		{[]string{"-syntax", "rle", "-chroma", "422"}, "-chroma is for jpeg"},
		{[]string{"-syntax", "nonesuch"}, "neither a syntax name"},
	} {
		err := (&StoreSCUCommand{}).Execute(append(c.args, "127.0.0.1:1", path))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want an error saying %q", c.args, err, c.want)
		}
	}
}
