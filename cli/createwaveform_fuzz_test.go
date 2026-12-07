package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// FuzzCreateWaveformCSV fuzzes `create` from a waveform CSV: the CSV reader and
// the instance made from what it reads (PS3.3 A.34, C.10.9).
//
// The file is the user's and need not be a signal: a ragged row, a time column
// that is not evenly spaced, a value that is NaN, infinite or past what the
// interpretation holds, a header with no channel. It may be refused; what it
// must never do is panic, and an instance it makes must be one the waveform
// reader reads back with the channels and samples that went in.
//
//	go test ./cli/ -run='^$' -fuzz='^FuzzCreateWaveformCSV$' -fuzztime=60s
func FuzzCreateWaveformCSV(f *testing.F) {
	f.Add([]byte("time_s,Lead I,Lead II\n0,0.5,1\n0.002,0.75,1.25\n0.004,-0.25,0\n"), uint8(0))
	f.Add([]byte("Lead I\n1\n2\n3\n"), uint8(1))
	f.Add([]byte("time,A\n0,1\n1,nan\n2,\n"), uint8(2))
	f.Add([]byte("time,A\n0,1\n1,2\n1,3\n"), uint8(3))
	f.Add([]byte("A,B\n1\n"), uint8(0))
	f.Add([]byte(""), uint8(0))

	interpretations := []string{"SS", "US", "SL", "UB", "SB", "UL", "SV", "UV"}
	dir := f.TempDir()
	path := filepath.Join(dir, "signal.csv")

	f.Fuzz(func(t *testing.T, data []byte, which uint8) {
		if len(data) > 64<<10 {
			return
		}
		// The reader on its own, over the bytes as they are.
		_, _, _, _, _ = readWaveformCSV(bytes.NewReader(data))

		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		made, err := createFromWaveformCSV(path, waveformOptions{
			iod: "General ECG", units: "mV", interpretation: interpretations[int(which)%len(interpretations)],
			frequency: 500,
		})
		if err != nil || made == nil {
			return
		}
		groups, err := made.ds.ReadWaveforms()
		if err != nil || len(groups) != 1 {
			t.Fatalf("the instance made reads back as %d groups: %v", len(groups), err)
		}
	})
}
