package network_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// A send codes pixel data with dataset.Dataset.Transcode, so what a send
// refuses and what a program's own transcode refuses are the same, and the
// two sentinels are one.

// TestASendNeverCodesLossyPixelsLossilyAgain: an image whose Lossy Image
// Compression (0028,2110) is "01" is not coded as JPEG Baseline for a peer
// that takes only that, even with a quality set, and the refusal is both
// network.ErrLossyNotAllowed and dataset.ErrLossyNotAllowed.
func TestASendNeverCodesLossyPixelsLossilyAgain(t *testing.T) {
	if network.ErrLossyNotAllowed != dataset.ErrLossyNotAllowed {
		t.Fatal("network.ErrLossyNotAllowed is not dataset.ErrLossyNotAllowed")
	}
	ds, _ := nativeGray(t)
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x2110), dataelem.CS, []byte("01"))); err != nil {
		t.Fatal(err)
	}
	received, err := jpegOnlyStore(t, ds, 95)
	if received != nil {
		t.Fatal("pixel data coded lossily once was coded lossily again and sent")
	}
	if !errors.Is(err, network.ErrLossyNotAllowed) || !errors.Is(err, dataset.ErrLossyNotAllowed) ||
		errors.Is(err, dataset.ErrNoEncoder) {
		t.Errorf("the refusal %q is not ErrLossyNotAllowed alone", err)
	}

	// The same instance and the same allowance, through the program's own
	// transcoder: the same answer.
	_, direct := ds.Transcode(network.JPEGBaselineUID, dataset.TranscodeOptions{JPEGQuality: 95})
	if !errors.Is(direct, network.ErrLossyNotAllowed) {
		t.Errorf("Transcode: %v, want ErrLossyNotAllowed", direct)
	}
}

// TestTranscodeStream: a bare data set is written in another syntax and reads
// back to the same pixels, through native, compressed and big endian syntaxes;
// a lossy syntax not allowed is refused and writes nothing.
func TestTranscodeStream(t *testing.T) {
	ds, original := nativeGray(t)
	data, err := network.EncodeDataset(ds, network.ExplicitVRLittleEndianUID)
	if err != nil {
		t.Fatal(err)
	}
	chain := []string{network.RLELosslessUID, network.ExplicitVRBigEndianUID, network.JPEGLSLosslessUID,
		network.DeflatedExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID, network.ExplicitVRLittleEndianUID}
	source := network.ExplicitVRLittleEndianUID
	for _, target := range chain {
		var out bytes.Buffer
		if err := network.TranscodeStream(bytes.NewReader(data), source, target, dataset.TranscodeOptions{}, &out); err != nil {
			t.Fatalf("%s to %s: %v", source, target, err)
		}
		got, err := network.DecodeDataset(out.Bytes(), target)
		if err != nil {
			t.Fatalf("reading the %s data set back: %v", target, err)
		}
		decoded, err := got.Transcode(network.ExplicitVRLittleEndianUID, dataset.TranscodeOptions{})
		if err != nil {
			t.Fatalf("decoding the %s data set: %v", target, err)
		}
		elem, _ := decoded.Get(tag.New(0x7FE0, 0x0010))
		if px, _ := elem.GetValue().([]byte); !bytes.Equal(px, original) {
			t.Fatalf("%s to %s: the pixels read back differ", source, target)
		}
		data, source = out.Bytes(), target
	}

	var out bytes.Buffer
	err = network.TranscodeStream(bytes.NewReader(data), source, network.JPEGBaselineUID, dataset.TranscodeOptions{}, &out)
	if !errors.Is(err, dataset.ErrLossyNotAllowed) || out.Len() != 0 {
		t.Errorf("to JPEG Baseline unasked: %v, %d bytes written", err, out.Len())
	}
	if err := network.TranscodeStream(bytes.NewReader(data), source, network.JPEGBaselineUID,
		dataset.TranscodeOptions{JPEGQuality: 90}, &out); err != nil || out.Len() == 0 {
		t.Errorf("to JPEG Baseline at quality 90: %v", err)
	}
}
