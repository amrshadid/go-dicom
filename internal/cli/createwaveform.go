package cli

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/waveforms"
)

// waveformOptions are the flags create takes for a waveform source.
type waveformOptions struct {
	iod, units, interpretation string
	frequency, sensitivity     float64
}

// maxExactInteger is the largest integer a float64 holds exactly, 2^53. A
// 64-bit sample is made from a CSV number, a float64, so a value past this
// is not the one that was written.
const maxExactInteger = 1 << 53

// createFromWaveformCSV makes a Waveform Storage instance of one multiplex
// group (PS3.3 A.34) from a CSV of physical values: a header of channel
// labels, with an optional first column named time or time_s, then a row for
// each sample time. The instance is made by dataset.NewWaveformInstance, which
// holds it to what waveforms.WaveformIOD.Check says of the IOD.
//
// Each value is stored as an integer of the sample interpretation, and the
// channel's Sensitivity says what one step is: the flag's, or for each channel
// the smallest of 1, 2 and 5 times a power of ten that makes its largest value
// fit. A value is then stored within half a step of what the CSV says, and a
// number with no more decimals than the step has is stored exactly. For an
// unsigned interpretation Channel Baseline is the channel's lowest value. An
// empty cell, or NaN, is a sample that was not measured: the group gets a
// Waveform Padding Value and the sample is stored as it (PS3.3 C.10.9.1.4.2).
func createFromWaveformCSV(path string, opt waveformOptions) (*created, error) {
	iod, err := waveformIODByName(opt.iod)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opt.units) == "" {
		return nil, errors.New("-units: the UCUM unit of the values, such as mV, is needed")
	}
	format, err := waveformFormat(opt.interpretation)
	if err != nil {
		return nil, err
	}
	if format.Interpretation == "MB" || format.Interpretation == "AB" {
		return nil, fmt.Errorf("-interpretation %s: G.711 samples are not made from physical values", format.Interpretation)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	labels, times, columns, gaps, err := readWaveformCSV(f)
	if err != nil {
		return nil, err
	}
	freq, err := waveformFrequency(opt.frequency, times)
	if err != nil {
		return nil, err
	}

	group := &waveforms.MultiplexGroup{
		Originality: "ORIGINAL", SamplingFrequency: freq, NumberOfSamples: len(columns[0]), Format: format,
	}
	signed := format.Interpretation[0] == 'S'
	usable := usableSteps(format)
	if gaps {
		// The value a gap is stored as, outside the range the others use.
		padding := usable + 1
		if signed {
			padding = -usable - 1
		}
		group.PaddingValue = &padding
	}
	for ch, values := range columns {
		lo, hi := valueRange(values)
		// A signed channel is stored about zero; an unsigned one from its
		// lowest value, which Baseline then restores.
		base, span := 0.0, math.Max(math.Abs(lo), math.Abs(hi))
		if !signed {
			base, span = lo, hi-lo
		}
		sens := opt.sensitivity
		if sens == 0 {
			sens = niceSensitivity(span, float64(usable))
		}
		samples, err := waveforms.NewSamples(format, len(values))
		if err != nil {
			return nil, err
		}
		for i, v := range values {
			stored := int64(0)
			if math.IsNaN(v) {
				stored = *group.PaddingValue
			} else if stored = int64(math.Round((v - base) / sens)); stored > usable || stored < -usable && signed || stored < 0 && !signed {
				return nil, fmt.Errorf("channel %q, row %d: %v does not fit %s with a sensitivity of %v; "+
					"give a larger -sensitivity, or leave it out", labels[ch], i+1, v, format, sens)
			}
			setStored(samples, i, stored)
		}
		units := waveforms.Code{Value: strings.TrimSpace(opt.units), SchemeDesignator: "UCUM", Meaning: strings.TrimSpace(opt.units)}
		channelSens, channelBase := sens, base
		group.Data = append(group.Data, samples)
		group.Channels = append(group.Channels, waveforms.Channel{
			Number: ch + 1, Label: labels[ch],
			// Channel Source is Type 1, and a CSV names no coded source: the
			// label is made one, in a private scheme (a designator that
			// begins with 99), the one the sr package's local codes use.
			Source:           waveforms.Code{Value: labels[ch], SchemeDesignator: codes.LocalScheme, Meaning: labels[ch]},
			Sensitivity:      &channelSens,
			SensitivityUnits: &units,
			Baseline:         &channelBase,
		})
	}
	ds, err := dataset.NewWaveformInstance(iod, []*waveforms.MultiplexGroup{group}, nil)
	if err != nil {
		return nil, err
	}
	return &created{
		ds: ds, syntax: explicitLittleEndian,
		what: fmt.Sprintf("%s, %d channel(s), %d samples at %v Hz", iod.Name(), len(columns), group.NumberOfSamples, freq),
	}, nil
}

// waveformIODByName finds a Waveform Storage SOP class by its UID or by its
// name in PS3.6 (the uid registry's, as waveforms.WaveformIOD.Name gives it),
// without regard to case, or by a part of the name that only one class has.
func waveformIODByName(name string) (waveforms.WaveformIOD, error) {
	name = strings.TrimSpace(name)
	all := waveforms.WaveformIODs()
	var part []waveforms.WaveformIOD
	for _, iod := range all {
		if name != "" && (iod.UID() == name || strings.EqualFold(iod.Name(), name)) {
			return iod, nil
		}
		if name != "" && strings.Contains(strings.ToLower(iod.Name()), strings.ToLower(name)) {
			part = append(part, iod)
		}
	}
	if len(part) == 1 {
		return part[0], nil
	}
	names := make([]string, len(all))
	for i, iod := range all {
		names[i] = "  " + iod.Name()
	}
	why := "-iod is needed"
	if name != "" {
		why = fmt.Sprintf("-iod %q names %d Waveform Storage classes", name, len(part))
	}
	return "", fmt.Errorf("%s; the classes are:\n%s", why, strings.Join(names, "\n"))
}

// waveformFormat is the sample format of an interpretation, defaulting to SS:
// the pair is the one waveforms.SampleFormat.Known says it is.
func waveformFormat(interpretation string) (waveforms.SampleFormat, error) {
	if interpretation == "" {
		interpretation = "SS"
	}
	interpretation = strings.ToUpper(strings.TrimSpace(interpretation))
	for _, bits := range []int{8, 16, 32, 64} {
		if f := (waveforms.SampleFormat{BitsAllocated: bits, Interpretation: interpretation}); f.Known() {
			return f, nil
		}
	}
	return waveforms.SampleFormat{}, fmt.Errorf("-interpretation %q: SB, UB, SS, US, SL, UL, SV or UV (PS3.3 C.10.9.1.5)", interpretation)
}

// readWaveformCSV reads the header, the time column if there is one, and the
// values by channel. gaps says a cell was empty or NaN, which is NaN in the
// columns.
func readWaveformCSV(r io.Reader) (labels []string, times []float64, columns [][]float64, gaps bool, err error) {
	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true
	records, err := cr.ReadAll()
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("not a CSV: %w", err)
	}
	if len(records) < 2 {
		return nil, nil, nil, false, errors.New("the CSV needs a header of channel labels and at least one row of values")
	}
	header := records[0]
	first := 0
	if h := strings.ToLower(strings.TrimSpace(header[0])); h == "time" || h == "time_s" {
		first = 1
	}
	if len(header) == first {
		return nil, nil, nil, false, errors.New("the CSV has no channel columns")
	}
	for _, h := range header[first:] {
		labels = append(labels, strings.TrimSpace(h))
	}
	columns = make([][]float64, len(labels))
	for line, rec := range records[1:] {
		if first == 1 {
			t, err := strconv.ParseFloat(strings.TrimSpace(rec[0]), 64)
			if err != nil {
				return nil, nil, nil, false, fmt.Errorf("row %d: time %q is not a number", line+1, rec[0])
			}
			times = append(times, t)
		}
		for ch := range labels {
			cell := strings.TrimSpace(rec[first+ch])
			if cell == "" || strings.EqualFold(cell, "nan") {
				gaps = true
				columns[ch] = append(columns[ch], math.NaN())
				continue
			}
			v, err := strconv.ParseFloat(cell, 64)
			if err != nil || math.IsInf(v, 0) {
				return nil, nil, nil, false, fmt.Errorf("row %d, channel %q: %q is not a number", line+1, labels[ch], cell)
			}
			columns[ch] = append(columns[ch], v)
		}
	}
	return labels, times, columns, gaps, nil
}

// waveformFrequency is the sampling frequency: the flag's, or what the time
// column's spacing says. When both are there they must agree, and a time column
// must be evenly spaced, since a group has one Sampling Frequency.
func waveformFrequency(flagged float64, times []float64) (float64, error) {
	if flagged < 0 || math.IsNaN(flagged) || math.IsInf(flagged, 0) {
		return 0, fmt.Errorf("-frequency %v is not a frequency", flagged)
	}
	if len(times) < 2 {
		if flagged == 0 {
			return 0, errors.New("-frequency, the sampling frequency in Hz, is needed: the CSV has no time column to derive it from")
		}
		return flagged, nil
	}
	step := times[1] - times[0]
	if !(step > 0) {
		return 0, errors.New("the time column does not increase")
	}
	for i, t := range times {
		if math.Abs(t-(times[0]+float64(i)*step)) > step*1e-3 {
			return 0, fmt.Errorf("row %d: the time column is not evenly spaced, and one multiplex group has one sampling frequency", i+1)
		}
	}
	derived := 1 / step
	if flagged == 0 {
		return derived, nil
	}
	if math.Abs(derived-flagged) > flagged*1e-6 {
		return 0, fmt.Errorf("-frequency %v disagrees with the time column, which is %v Hz", flagged, derived)
	}
	return flagged, nil
}

// valueRange is the lowest and highest of the values that are numbers, 0 and 0
// where there are none.
func valueRange(values []float64) (lo, hi float64) {
	first := true
	for _, v := range values {
		if math.IsNaN(v) {
			continue
		}
		if first || v < lo {
			lo = v
		}
		if first || v > hi {
			hi = v
		}
		first = false
	}
	return lo, hi
}

// niceSensitivity is the smallest of 1, 2 and 5 times a power of ten that is
// at least span / usable, so span steps fit the stored range.
func niceSensitivity(span, usable float64) float64 {
	if !(span > 0) {
		return 1
	}
	need := span / usable
	e := int(math.Floor(math.Log10(need)))
	for _, m := range []int{1, 2, 5, 10} {
		// Parsed, not multiplied, so 5e-3 is the double nearest 0.005.
		s, _ := strconv.ParseFloat(fmt.Sprintf("%de%d", m, e), 64)
		if s >= need {
			return s
		}
	}
	return math.Pow(10, float64(e+1))
}

// usableSteps is how many steps from zero a sample of the format holds for
// values: the signed range's half, or for an unsigned format all but the top
// value, which a Waveform Padding Value may take. A 64-bit format is held to
// what a float64 reaches.
func usableSteps(f waveforms.SampleFormat) int64 {
	if f.BitsAllocated >= 54 {
		return maxExactInteger
	}
	if f.Interpretation[0] == 'S' {
		return int64(1)<<(f.BitsAllocated-1) - 1
	}
	return int64(1)<<f.BitsAllocated - 2
}

// setStored puts a stored value in sample i. The format is one of the
// integer ones, which waveforms.NewSamples made the slice for.
func setStored(s waveforms.Samples, i int, v int64) {
	switch s := s.(type) {
	case waveforms.Int8Samples:
		s[i] = int8(v)
	case waveforms.Uint8Samples:
		s[i] = uint8(v)
	case waveforms.Int16Samples:
		s[i] = int16(v)
	case waveforms.Uint16Samples:
		s[i] = uint16(v)
	case waveforms.Int32Samples:
		s[i] = int32(v)
	case waveforms.Uint32Samples:
		s[i] = uint32(v)
	case waveforms.Int64Samples:
		s[i] = v
	case waveforms.Uint64Samples:
		s[i] = uint64(v)
	}
}
