package dataset_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// TestSupportedCompressionsListEveryCoder: IsCompressionSupported,
// SupportedCompressions and GetSupportedCompressions name every syntax the
// library writes pixel data in, and the native syntaxes, and nothing else.
func TestSupportedCompressionsListEveryCoder(t *testing.T) {
	names := map[string]bool{}
	for _, n := range dataset.SupportedCompressions() {
		if names[n] {
			t.Errorf("SupportedCompressions lists %q twice", n)
		}
		names[n] = true
	}
	infos := map[string]dataset.CompressionInfo{}
	for _, info := range dataset.GetSupportedCompressions() {
		infos[info.TransferSyntax] = info
	}
	for _, e := range dataset.PixelEncoders() {
		if !dataset.IsCompressionSupported(e.UID) {
			t.Errorf("IsCompressionSupported(%s) is false; the library writes %s", e.UID, e.Name)
		}
		if !names[e.Name] {
			t.Errorf("SupportedCompressions leaves out %s", e.Name)
		}
		info, ok := infos[e.UID]
		switch {
		case !ok:
			t.Errorf("GetSupportedCompressions leaves out %s", e.Name)
		case info.Lossy != e.Lossy || !info.Lossless && !e.Lossy:
			t.Errorf("GetSupportedCompressions says %s is lossy %v, lossless %v", e.Name, info.Lossy, info.Lossless)
		}
	}
	for _, native := range []string{"1.2.840.10008.1.2", "1.2.840.10008.1.2.1", "1.2.840.10008.1.2.2"} {
		if !dataset.IsCompressionSupported(native) {
			t.Errorf("IsCompressionSupported(%s) is false", native)
		}
	}
	for _, not := range []string{"1.2.840.10008.1.2.4.100", "1.2.840.10008.1.2.4.111", "1.2.3.4", ""} {
		if dataset.IsCompressionSupported(not) {
			t.Errorf("IsCompressionSupported(%q) is true; nothing writes it", not)
		}
	}
}
