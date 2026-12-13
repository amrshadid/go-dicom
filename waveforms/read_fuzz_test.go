package waveforms_test

import (
	"bytes"
	"context"
	"math/rand"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/fuzzseed"
	"github.com/amrshadid/go-dicom/waveforms"
)

// waveformFile writes a Waveform Storage instance of one group as a Part 10
// file, for a seed.
func waveformFile(f *testing.F, iod waveforms.WaveformIOD, format waveforms.SampleFormat, channels, samples int, freq float64) []byte {
	f.Helper()
	group := sampleGroup(f, format, channels, samples, rand.New(rand.NewSource(int64(channels*samples))))
	if freq != 0 {
		group.SamplingFrequency = freq
	}
	ds, err := dataset.NewWaveformInstance(iod, []*waveforms.MultiplexGroup{group}, nil)
	if err != nil {
		f.Fatal(err)
	}
	var buf bytes.Buffer
	if err := filewriter.Write(context.Background(), &buf, nil, ds, filewriter.WriteOptions{}); err != nil {
		f.Fatal(err)
	}
	return buf.Bytes()
}

// FuzzReadWaveforms fuzzes the reader of the Waveform Sequence (PS3.3 C.10.9)
// and of the annotations and presentation state beside it, over a file's
// bytes.
//
// The sample counts, the channel counts, the bits allocated and the length of
// Waveform Data are the file's, and need not agree. The reader may refuse a
// group, or return it with Err set; what it must never do is panic, or hold
// more than the file's own bytes make.
//
//	go test ./waveforms/ -run='^$' -fuzz='^FuzzReadWaveforms$' -fuzztime=60s
func FuzzReadWaveforms(f *testing.F) {
	f.Add(waveformFile(f, waveforms.GeneralECG, waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"}, 2, 16, 0))
	f.Add(waveformFile(f, waveforms.General32BitECG, waveforms.SampleFormat{BitsAllocated: 32, Interpretation: "SL"}, 3, 8, 0))
	f.Add(waveformFile(f, waveforms.BasicVoiceAudio, waveforms.SampleFormat{BitsAllocated: 8, Interpretation: "UB"}, 1, 32, 8000))
	for _, data := range fuzzseed.Files(64<<10, "../dataset/testdata/lut/*.dcm") {
		f.Add(data)
	}
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil || df == nil {
			return
		}
		ds := df.GetDataset()
		groups, _ := ds.ReadWaveforms()
		for _, g := range groups {
			if g == nil {
				continue
			}
			_ = g.Check()
			if g.Err != nil {
				continue
			}
			for ch := range g.Channels {
				_, _ = g.Physical(ch)
			}
		}
		_, _ = ds.ReadWaveformAnnotations()
		_, _ = dataelem.ReadWaveformPresentationState(ds)
	})
}
