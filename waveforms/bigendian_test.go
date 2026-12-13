package waveforms_test

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/waveforms"
)

// TestBigEndianWaveformDataAgreesWithDCMTK settles Explicit VR Big Endian for
// 32- and 64-bit waveforms. PS3.5 8.3 gives Waveform Data (and Channel
// Minimum and Maximum Value and Waveform Padding Value) the VR OW whatever
// Waveform Bits Allocated is (OB only for 8 bits), and PS3.5 7.3 lists OW
// among the 2-byte VRs whose bytes a byte order swaps. So in a big endian
// file the Waveform Data of 32- or 64-bit samples is swapped by 16-bit words,
// not as 4- or 8-byte numbers: the words keep their order and only the two
// bytes of each are exchanged. (The standard retired Big Endian in 2016b and
// states no other rule for it.) DCMTK does the same. Each format is written
// in both syntaxes by the ordinary writer, converted both ways by dcmconv,
// and the Waveform Data bytes on disk and the samples our reader returns
// must be equal.
func TestBigEndianWaveformDataAgreesWithDCMTK(t *testing.T) {
	if _, err := exec.LookPath("dcmconv"); err != nil {
		t.Skip("dcmconv not installed")
	}
	rng := rand.New(rand.NewSource(5))
	dir := t.TempDir()
	for _, f := range []waveforms.SampleFormat{
		{BitsAllocated: 16, Interpretation: "SS"}, {BitsAllocated: 32, Interpretation: "SL"},
		{BitsAllocated: 32, Interpretation: "UL"}, {BitsAllocated: 64, Interpretation: "SV"},
		{BitsAllocated: 64, Interpretation: "UV"},
	} {
		g := sampleGroup(t, f, 3, 7, rng)
		ds := anyFormatInstance(t, g)
		name := f.Interpretation
		le, be := filepath.Join(dir, name+"-le.dcm"), filepath.Join(dir, name+"-be.dcm")
		toBE, toLE := filepath.Join(dir, name+"-dcmtk-be.dcm"), filepath.Join(dir, name+"-dcmtk-le.dcm")
		writeInstance(t, le, ds, "1.2.840.10008.1.2.1")
		writeInstance(t, be, ds, "1.2.840.10008.1.2.2")
		for _, c := range [][]string{{"+tb", le, toBE}, {"+te", be, toLE}} {
			if out, err := exec.Command("dcmconv", c...).CombinedOutput(); err != nil {
				t.Fatalf("dcmconv %v: %v\n%s", c, err, out)
			}
		}
		// The bytes of Waveform Data on disk: ours and DCMTK's agree in each syntax.
		for _, pair := range [][2]string{{le, toLE}, {be, toBE}} {
			a, b := waveformDataOnDisk(t, pair[0]), waveformDataOnDisk(t, pair[1])
			if string(a) != string(b) {
				t.Errorf("%s: %s differs from DCMTK's %s", f, filepath.Base(pair[0]), filepath.Base(pair[1]))
			}
		}
		if le, be := waveformDataOnDisk(t, le), waveformDataOnDisk(t, be); len(le) != len(be) {
			t.Fatalf("%s: lengths %d and %d", f, len(le), len(be))
		} else {
			for i := 0; i+1 < len(le); i += 2 {
				if le[i] != be[i+1] || le[i+1] != be[i] {
					t.Fatalf("%s: byte pair %d is not swapped between the syntaxes: %x %x", f, i, le[i:i+2], be[i:i+2])
				}
			}
		}
		// Our reader gets the same samples from all four files.
		for _, p := range []string{le, be, toBE, toLE} {
			back, err := readInstance(t, p).ReadWaveforms()
			if err != nil || len(back) != 1 || back[0].Err != nil {
				t.Fatalf("%s: read %s: %v %+v", f, filepath.Base(p), err, back)
			}
			for ch := range g.Data {
				for i := 0; i < 7; i++ {
					if back[0].Data[ch].Int64(i) != g.Data[ch].Int64(i) ||
						samplesText(back[0].Data[ch], i) != samplesText(g.Data[ch], i) {
						t.Fatalf("%s: %s: sample %d of channel %d", f, filepath.Base(p), i, ch)
					}
				}
			}
		}
	}
}

// waveformDataOnDisk is the value bytes of the last Waveform Data (5400,1010)
// of an Explicit VR file, in the file's byte order (a name ending "be.dcm" is
// big endian).
func waveformDataOnDisk(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	big := strings.HasSuffix(path, "be.dcm")
	key := []byte{0x00, 0x54, 0x10, 0x10, 'O', 'W', 0, 0}
	if big {
		key = []byte{0x54, 0x00, 0x10, 0x10, 'O', 'W', 0, 0}
	}
	i := bytes.LastIndex(data, key)
	if i < 0 || i+12 > len(data) {
		t.Fatalf("%s: no Waveform Data", path)
	}
	var n uint32
	if big {
		n = binary.BigEndian.Uint32(data[i+8:])
	} else {
		n = binary.LittleEndian.Uint32(data[i+8:])
	}
	return data[i+12 : i+12+int(n)]
}
