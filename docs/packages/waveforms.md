# waveforms

Waveform data (ECG, hemodynamic, EEG, audio and the rest) as structs: the
Waveform Module of PS3.3 C.10.9 with every sample format the standard
defines, the limits of the 16 Waveform Storage IODs, annotations and
presentation states, and simple analysis of a channel.

`import "github.com/amrshadid/go-dicom/waveforms"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms)

## When to use it

When you read or write the Waveform Sequence (5400,0100). The model cannot
read a data set itself, since [dataset](dataset.md) imports this package: a
data set's groups are `Dataset.ReadWaveforms`, they are written with
`Dataset.SetWaveforms`, and a whole instance of a Waveform Storage IOD is made
with `dataset.NewWaveformInstance`.

From the command line, [`go-dicom waveform`](../cli/waveform.md) shows the
groups of a file and writes a channel as CSV, and
[`go-dicom create`](../cli/create.md#a-waveform-from-a-csv) makes an instance
from a CSV.

## Key types and functions

| Name | What it is for |
|---|---|
| [`MultiplexGroup`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#MultiplexGroup) | One Waveform Sequence item: channels sampled together at one rate. `Data` is the samples by channel, `Raw` the Waveform Data as stored, `Err` what was wrong with the group, `Item` the item as read. |
| [`Channel`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#Channel) | One Channel Definition Sequence item: label, source and modifiers (as [codes](codes.md) `Code`), sensitivity and its units, correction factor, baseline, skew, filters, minimum and maximum. |
| [`SampleFormat`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#SampleFormat) | Waveform Bits Allocated and Sample Interpretation: 8 bits SB, UB, MB (mu-law) and AB (A-law); 16 bits SS and US; 32 bits SL and UL; 64 bits SV and UV. |
| [`Samples`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#Samples), [`Int16Samples`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#Int16Samples) and the like | One channel's samples, a concrete slice type per format; `Int64` and `Float64` give a sample as a number. |
| [`MultiplexGroup.Physical`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#MultiplexGroup.Physical) | A channel in physical units: sample × sensitivity × correction factor + baseline, the formula of pydicom's `multiplex_array(as_raw=False)`. A padding sample is NaN. |
| [`Demultiplex`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#Demultiplex), [`Multiplex`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#Multiplex) | Waveform Data bytes to channels and back. |
| [`WaveformIOD`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#WaveformIOD), [`WaveformIODs`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#WaveformIODs) | The 16 Waveform Storage SOP classes (PS3.3 A.34); `Check` enforces the numbers each IOD states: groups, sample formats, channels, samples, sampling frequency. |
| [`Annotation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#Annotation), [`PresentationState`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#PresentationState) | Waveform annotations (C.10.10) and waveform presentation states (A.92), read as data. A Waveform Annotation SR is read into the same `Annotation` by [sr](sr.md)'s `ReadWaveformAnnotations`. |
| [`ResolveAnnotations`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#ResolveAnnotations), [`ResolvedAnnotation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#ResolvedAnnotation), [`ResolvedChannel`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#ResolvedChannel) | Where each annotation applies in a waveform's groups: the channel by multiplex group and channel number (counted from 1; channel 0 is every channel of the group, PS3.3 C.10.10.1.1, and 0,0 every channel), and the instants by sample position or time offset, each converted to the other. A channel the waveform does not have is an error wrapping `ErrAnnotationReference`. |
| [`Dataset.ReadWaveforms`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.ReadWaveforms), [`Dataset.SetWaveforms`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.SetWaveforms) | Read and write the groups of a data set (in package dataset). |
| [`NewWaveformInstance`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#NewWaveformInstance) | An instance of a Waveform Storage IOD from groups, held to the IOD's limits (in package dataset). |
| **The int16 view** | |
| [`WaveformGroup`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#WaveformGroup), [`Dataset.GetWaveforms`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.GetWaveforms), [`AddWaveforms`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.AddWaveforms) | The `[channel][sample]int16` form earlier releases offered, made from `MultiplexGroup`. A sample int16 cannot hold is an error there. |
| [`WaveformManager`](https://pkg.go.dev/github.com/amrshadid/go-dicom/waveforms#WaveformManager) | Groups by index, with `AnalyzeChannel` (minimum, maximum, mean), `GetChannelSegment`, a threshold `DetectQRSComplex` and `CalculateHeartRate`. |

## Example

```go
// Read the multiplex groups of an ECG, and a channel in physical units.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filereader"
)

func main() {
	df, err := filereader.ReadFile(context.Background(), os.Args[1], filereader.ReadOptions{})
	if err != nil {
		log.Fatal(err)
	}
	groups, err := df.GetDataset().ReadWaveforms()
	if err != nil {
		log.Fatal(err)
	}
	for _, g := range groups {
		fmt.Printf("%s: %d channels, %d samples at %g Hz, %s\n",
			g.Label, len(g.Channels), g.NumberOfSamples, g.SamplingFrequency, g.Format)
		ch := g.Channels[0]
		values, err := g.Physical(0)
		if err != nil {
			log.Fatal(err)
		}
		units := ""
		if ch.SensitivityUnits != nil {
			units = ch.SensitivityUnits.Value
		}
		fmt.Printf("  %s: first sample %d stored, %.4g %s\n", ch.Name(), g.Data[0].Int64(0), values[0], units)
	}
}
```

On pydicom's `waveform_ecg.dcm` it prints:

```
RHYTHM: 12 channels, 10000 samples at 1000 Hz, 16 SS
  Lead I (Einthoven): first sample 80 stored, 100 uV
MEDIAN BEAT: 12 channels, 1200 samples at 1000 Hz, 16 SS
  Lead I (Einthoven): first sample 10 stored, 12.5 uV
```

## Memory

Reading a group costs one copy of the Waveform Data more than the data set
holds. `Data` is one decoded copy, at the width of the sample format (no wider
than the stored bytes); `Raw`, and the Waveform Data element of `Item`, are not
copies but the data set's own bytes. Measured on 12 channels of 1,000,000
16-bit samples (24.0 MB of Waveform Data) read from a file:

| | Held |
|---|---|
| The data set | 24.1 MB |
| `ReadWaveforms` adds (the copy in `Data`) | 24.1 MB |
| In all | 48.2 MB |
| The data set dropped, the groups kept | 48.2 MB, since `Raw` and `Item` keep the bytes |
| `Physical` for one channel | 8.0 MB: a `[]float64`, 8 bytes a sample whatever the format, made on request and not held by the group |

Decoding is not lazy. A program that keeps only samples can set `Raw` and
`Item` to nil once it has read them, which lets the Waveform Data go with the
data set; the group is then written from `Data` alone, and the attributes of
`Item` that the model has no field for are not written back with it.

## Notes

- Nothing a file holds is refused. A group whose sample format no edition
  defines is returned with `Err` set and its bytes in `Raw`, and written back
  as it was. Any other fault in a group's data, such as too few bytes, is in
  `Err` the same way, with `Raw` kept.
- When a group is written, every attribute of a channel's `Item` that has no
  field in `Channel`, such as the filter characteristic sequences of C.10.12,
  is written back as it was.
- `TimeOffset` and `TriggerTimeOffset` are milliseconds (C.10.9.1);
  `Channel.TimeSkew` is seconds and `SampleSkew` samples.
- Mu-law and A-law samples are stored as their codes; `Int64`, `Float64` and
  `Physical` give the G.711 linear value, which pydicom does not expand.
- In Explicit VR Big Endian (retired in 2016b), Waveform Data is OW, so 32-
  and 64-bit samples are swapped by 16-bit words, as PS3.5 7.3 says and
  DCMTK's dcmconv does.
- `WaveformIOD.Check` enforces what PS3.3 A.34 states in numbers; the rules it
  gives in prose only, such as the Channel Source and annotation code lists,
  are not checked.
- The QRS detector of `WaveformManager` is a simple threshold, not a clinical
  algorithm.

## See also

[dataset](dataset.md) · [codes](codes.md) · [sr](sr.md) · [dataelem](dataelem.md) ·
[waveform](../cli/waveform.md)
