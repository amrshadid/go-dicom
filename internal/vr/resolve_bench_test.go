package vr

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// mapScope is a data set as a map of element bytes.
type mapScope map[tag.Tag][]byte

func (m mapScope) Bytes(t tag.Tag) ([]byte, bool) {
	b, ok := m[t]
	return b, ok
}

// BenchmarkPrivateVR measures settling the VR of a private element of an
// Implicit VR data set: one creator read, one dictionary lookup. It runs for
// every private element of every implicit file, so the runtime dictionary
// must not make it slower for a program that registers nothing.
func BenchmarkPrivateVR(b *testing.B) {
	scope := mapScope{tag.New(0x0043, 0x0011): []byte("GEMS_PARM_01")}
	known := tag.New(0x0043, 0x1102)   // Gradient offset in X, SS, block 0x11
	unknown := tag.New(0x0043, 0x11FE) // not in the creator's dictionary
	raw := []byte{1, 0}

	b.Run("known", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if PrivateVR(known, raw, true, scope) != "SS" {
				b.Fatal("wrong VR")
			}
		}
	})
	b.Run("unknown", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if PrivateVR(unknown, raw, true, scope) != "" {
				b.Fatal("wrong VR")
			}
		}
	})
}
