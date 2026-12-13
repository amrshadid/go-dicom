package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// writePart10 writes a file whose meta names class, uid and syntax, with body
// as its data set, and returns its path.
func writePart10(t *testing.T, dir, class, uid, syntax string, body []byte) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := WriteCStoreFile(context.Background(), &b, &CStoreRequest{AffectedSOPClass: class, AffectedSOPInstance: uid},
		syntax, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, uid+".dcm")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestContextsForFilesProposesWhatTheFilesHold: one context per pair of
// class and syntax, in the order the files give them, the file's syntax
// first; a private class, a retired class and a private syntax as they are;
// a file with no meta header by its data set.
func TestContextsForFilesProposesWhatTheFilesHold(t *testing.T) {
	dir := t.TempDir()
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, MRImageStorageSOP))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.9"))
	raw, err := EncodeDataset(ds, ImplicitVRLittleEndianUID)
	if err != nil {
		t.Fatal(err)
	}
	noMeta := filepath.Join(dir, "raw")
	if err := os.WriteFile(noMeta, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		writePart10(t, dir, CTImageStorageSOP, "1.2.3.1", JPEGLSLosslessUID, []byte("x")),
		writePart10(t, dir, CTImageStorageSOP, "1.2.3.2", JPEGLSLosslessUID, []byte("x")),
		writePart10(t, dir, "1.3.12.2.1107.5.9.1", "1.2.3.3", "1.2.840.113619.5.2", []byte("x")),
		writePart10(t, dir, "1.2.840.10008.5.1.4.1.1.6", "1.2.3.4", ExplicitVRLittleEndianUID, []byte("x")),
		noMeta,
	}
	contexts, err := ContextsForFiles(paths, ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID)
	if err != nil {
		t.Fatal(err)
	}
	want := []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageSOP, TransferSyntaxes: []string{JPEGLSLosslessUID, ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: "1.3.12.2.1107.5.9.1", TransferSyntaxes: []string{"1.2.840.113619.5.2", ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: "1.2.840.10008.5.1.4.1.1.6", TransferSyntaxes: []string{ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID}},
		{ID: 7, AbstractSyntax: MRImageStorageSOP, TransferSyntaxes: []string{ImplicitVRLittleEndianUID, ExplicitVRLittleEndianUID}},
	}
	if len(contexts) != len(want) {
		t.Fatalf("got %d contexts, want %d: %+v", len(contexts), len(want), contexts)
	}
	for i := range want {
		if contexts[i].ID != want[i].ID || contexts[i].AbstractSyntax != want[i].AbstractSyntax ||
			!slices.Equal(contexts[i].TransferSyntaxes, want[i].TransferSyntaxes) {
			t.Errorf("context %d: %+v, want %+v", i, contexts[i], want[i])
		}
	}

	if _, err := ContextsForFiles([]string{filepath.Join(dir, "absent")}); err == nil {
		t.Error("a file that is not there gave no error")
	}
}

// TestContextsForFilesStopsAt128: files needing 129 contexts are an error
// wrapping ErrTooManyContexts, and 128 are not.
func TestContextsForFilesStopsAt128(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for i := range 129 {
		paths = append(paths, writePart10(t, dir, fmt.Sprintf("1.2.826.0.1.3680043.10.511.99.%d", i+1),
			fmt.Sprintf("1.2.3.%d", i+1), ExplicitVRLittleEndianUID, []byte("x")))
	}
	if contexts, err := ContextsForFiles(paths[:128]); err != nil || len(contexts) != 128 || contexts[127].ID != 255 {
		t.Fatalf("128 classes: %d contexts, %v", len(contexts), err)
	}
	if contexts, err := ContextsForFiles(paths); !errors.Is(err, ErrTooManyContexts) || contexts != nil {
		t.Errorf("129 classes: %d contexts, %v; want ErrTooManyContexts", len(contexts), err)
	}
}
