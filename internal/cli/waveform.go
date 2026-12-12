package cli

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/waveforms"
)

// waveformSchemaVersion is the version of the document `waveform --json`
// prints. It goes up when a field is renamed, removed or changes meaning; a
// field added does not change it.
const waveformSchemaVersion = 1

// WaveformCommand lists the multiplex groups and channels of a file's
// Waveform Sequence (PS3.3 C.10.9), or writes the samples of one group as CSV.
type WaveformCommand struct {
	asJSON bool
	csv    string
	raw    bool
	// annotations is a Waveform Annotation SR to list against the file.
	annotations string
	help        bool
	// out is where the listing goes; nil means standard output.
	out io.Writer
}

// Name returns the command name.
func (wc *WaveformCommand) Name() string { return "waveform" }

// Description returns the command description.
func (wc *WaveformCommand) Description() string {
	return "List the waveform groups and channels of a file, or export one group as CSV"
}

// AddFlags adds command flags to the flag set.
func (wc *WaveformCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&wc.help, "h", false, "Show help for this command")
	fs.BoolVar(&wc.help, "help", false, "Show help for this command")
	fs.BoolVar(&wc.asJSON, "json", false, "Print the groups and channels as JSON")
	fs.StringVar(&wc.csv, "csv", "", "Write the samples of this multiplex group (its index, counted from 0) as CSV")
	fs.BoolVar(&wc.raw, "raw", false, "With -csv: the values as stored, not in physical units")
	fs.StringVar(&wc.annotations, "annotations", "", "List the annotations of this Waveform Annotation SR file that refer to the waveform")
}

// Execute runs the waveform command.
func (wc *WaveformCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("waveform", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wc.AddFlags(fs)
	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("waveform: %v\nRun 'go-dicom waveform -h' for usage", err)
	}
	if wc.help {
		wc.showHelp()
		return nil
	}
	if len(positional) != 1 {
		return fmt.Errorf("waveform: expected one file, got %d\nRun 'go-dicom waveform -h' for usage", len(positional))
	}
	csvGiven := false
	fs.Visit(func(f *flag.Flag) { csvGiven = csvGiven || f.Name == "csv" })
	if wc.raw && !csvGiven {
		return fmt.Errorf("waveform: -raw is for -csv")
	}
	if wc.asJSON && csvGiven {
		return fmt.Errorf("waveform: -json and -csv are two outputs; give one")
	}
	if wc.annotations != "" && csvGiven {
		return fmt.Errorf("waveform: -annotations is for the listing, not for -csv")
	}

	path := positional[0]
	df, _, err := readForRewrite("waveform", path)
	if err != nil {
		return err
	}
	ds := df.GetDataset()
	groups, err := ds.ReadWaveforms()
	if err != nil {
		return fmt.Errorf("waveform: %s: %w", path, err)
	}
	if len(groups) == 0 {
		return fmt.Errorf("waveform: %s has no Waveform Sequence", path)
	}
	out := orStdout(wc.out)
	if csvGiven {
		index, err := strconv.Atoi(strings.TrimSpace(wc.csv))
		if err != nil || index < 0 || index >= len(groups) {
			return fmt.Errorf("waveform: -csv %q: a group index from 0 to %d", wc.csv, len(groups)-1)
		}
		return writeWaveformCSV(out, groups[index], wc.raw)
	}
	doc := newWaveformDocument(path, ds.TextOrEmpty(sopClassUIDTag), groups)
	if wc.annotations != "" {
		_, reportDS, err := readForRewrite("waveform", wc.annotations)
		if err != nil {
			return err
		}
		resolved, err := sr.ResolveWaveformAnnotations(reportDS, ds)
		if err != nil {
			return fmt.Errorf("waveform: %s: %w", wc.annotations, err)
		}
		doc.Annotations = newWaveformAnnotations(resolved)
		doc.annotationFile = wc.annotations
	}
	if wc.asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		return encoder.Encode(doc)
	}
	doc.writeText(out)
	return nil
}

// waveformDocument is what `waveform --json` prints.
type waveformDocument struct {
	SchemaVersion int             `json:"schemaVersion"`
	File          string          `json:"file"`
	SOPClassUID   string          `json:"sopClassUID,omitempty"`
	SOPClassName  string          `json:"sopClassName,omitempty"`
	Groups        []waveformGroup `json:"groups"`
	// Annotations are those of the SR given with -annotations that refer to
	// this instance, resolved to channel and time; absent without the flag.
	Annotations    []waveformAnnotation `json:"annotations,omitempty"`
	annotationFile string
}

// waveformAnnotation is one annotation of a Waveform Annotation SR, resolved
// against the waveform's groups (sr.ResolveWaveformAnnotations).
type waveformAnnotation struct {
	// Group is the Waveform Annotation Group Number the SR gives.
	Group *int `json:"group,omitempty"`
	// Concept is what is annotated (the item's concept name), Value its coded
	// value, Text a note, Numeric a measurement and Units its unit.
	Concept       *srCode  `json:"concept,omitempty"`
	Value         *srCode  `json:"value,omitempty"`
	Text          string   `json:"text,omitempty"`
	Numeric       *float64 `json:"numeric,omitempty"`
	Units         *srCode  `json:"units,omitempty"`
	TemporalRange string   `json:"temporalRange,omitempty"`
	// DateTimes are the instants given as absolute date and time, which are
	// not resolved to samples.
	DateTimes []string                    `json:"dateTimes,omitempty"`
	Channels  []waveformAnnotationChannel `json:"channels"`
}

// waveformAnnotationChannel is a channel an annotation applies to. Group and
// Channel count from 1, as the SR does; Samples (from 1) and Seconds (after
// the start of the group's data) are absent for an annotation of the whole
// channel.
type waveformAnnotationChannel struct {
	Group   int       `json:"group"`
	Channel int       `json:"channel"`
	Label   string    `json:"label,omitempty"`
	Samples []int     `json:"samples,omitempty"`
	Seconds []float64 `json:"seconds,omitempty"`
}

// newWaveformAnnotations is the JSON form of resolved annotations.
func newWaveformAnnotations(resolved []waveforms.ResolvedAnnotation) []waveformAnnotation {
	out := make([]waveformAnnotation, 0, len(resolved))
	for _, r := range resolved {
		a := r.Annotation
		wa := waveformAnnotation{
			Group: a.GroupNumber, Text: a.Text, Numeric: a.Numeric, TemporalRange: a.TemporalRange,
			DateTimes: a.DateTimes, Channels: []waveformAnnotationChannel{},
		}
		wa.Concept = convertSRCode(a.ConceptName)
		wa.Value = convertSRCode(a.Concept)
		wa.Units = convertSRCode(a.Units)
		for _, c := range r.Channels {
			wa.Channels = append(wa.Channels, waveformAnnotationChannel{
				Group: c.Group, Channel: c.Channel, Label: c.Label, Samples: c.Samples, Seconds: c.Seconds,
			})
		}
		out = append(out, wa)
	}
	return out
}

// waveformGroup is one multiplex group.
type waveformGroup struct {
	Index       int    `json:"index"`
	Originality string `json:"originality,omitempty"`
	Label       string `json:"label,omitempty"`
	// Channels is how many there are, Samples how many each holds, and
	// Duration is Samples over SamplingFrequency, in seconds.
	ChannelCount      int     `json:"channelCount"`
	Samples           int     `json:"samples"`
	SamplingFrequency float64 `json:"samplingFrequency"`
	BitsAllocated     int     `json:"bitsAllocated"`
	Interpretation    string  `json:"sampleInterpretation"`
	Duration          float64 `json:"duration"`
	// TimeOffset is the Multiplex Group Time Offset (0018,1068) in
	// milliseconds, as the standard has it.
	TimeOffset   *float64          `json:"timeOffset,omitempty"`
	PaddingValue *int64            `json:"paddingValue,omitempty"`
	Error        string            `json:"error,omitempty"`
	Channels     []waveformChannel `json:"channels"`
}

// waveformChannel is one channel definition.
type waveformChannel struct {
	Number           int      `json:"number,omitempty"`
	Label            string   `json:"label,omitempty"`
	Status           []string `json:"status,omitempty"`
	Source           *srCode  `json:"source,omitempty"`
	Modifiers        []srCode `json:"sourceModifiers,omitempty"`
	Sensitivity      *float64 `json:"sensitivity,omitempty"`
	SensitivityUnits *srCode  `json:"sensitivityUnits,omitempty"`
	CorrectionFactor *float64 `json:"correctionFactor,omitempty"`
	Baseline         *float64 `json:"baseline,omitempty"`
	TimeSkew         *float64 `json:"timeSkew,omitempty"`
	SampleSkew       *float64 `json:"sampleSkew,omitempty"`
	Offset           *float64 `json:"offset,omitempty"`
	BitsStored       int      `json:"bitsStored,omitempty"`
	FilterLow        *float64 `json:"filterLowFrequency,omitempty"`
	FilterHigh       *float64 `json:"filterHighFrequency,omitempty"`
	NotchFrequency   *float64 `json:"notchFilterFrequency,omitempty"`
	NotchBandwidth   *float64 `json:"notchFilterBandwidth,omitempty"`
	Minimum          *int64   `json:"minimum,omitempty"`
	Maximum          *int64   `json:"maximum,omitempty"`
}

// newWaveformDocument describes the groups a file holds. The code type is
// the sr command's: one JSON shape for a coded concept.
func newWaveformDocument(file, sopClass string, groups []*waveforms.MultiplexGroup) *waveformDocument {
	doc := &waveformDocument{SchemaVersion: waveformSchemaVersion, File: file, SOPClassUID: sopClass, Groups: []waveformGroup{}}
	if info := uid.GetUIDInfo(sopClass); info != nil {
		doc.SOPClassName = info.Name
	}
	for i, g := range groups {
		wg := waveformGroup{
			Index: i, Originality: g.Originality, Label: g.Label,
			ChannelCount: len(g.Channels), Samples: g.NumberOfSamples,
			SamplingFrequency: g.SamplingFrequency,
			BitsAllocated:     g.Format.BitsAllocated, Interpretation: g.Format.Interpretation,
			TimeOffset: g.TimeOffset, PaddingValue: g.PaddingValue, Channels: []waveformChannel{},
		}
		if g.SamplingFrequency > 0 {
			wg.Duration = float64(g.NumberOfSamples) / g.SamplingFrequency
		}
		if g.Err != nil {
			wg.Error = g.Err.Error()
		}
		for _, c := range g.Channels {
			wc := waveformChannel{
				Number: c.Number, Label: c.Label, Status: c.Status,
				Sensitivity: c.Sensitivity, CorrectionFactor: c.CorrectionFactor, Baseline: c.Baseline,
				TimeSkew: c.TimeSkew, SampleSkew: c.SampleSkew, Offset: c.Offset, BitsStored: c.BitsStored,
				FilterLow: c.FilterLow, FilterHigh: c.FilterHigh,
				NotchFrequency: c.NotchFrequency, NotchBandwidth: c.NotchBandwidth,
				Minimum: c.Minimum, Maximum: c.Maximum,
			}
			if c.Source != (waveforms.Code{}) {
				wc.Source = waveformCode(c.Source)
			}
			for _, m := range c.Modifiers {
				wc.Modifiers = append(wc.Modifiers, *waveformCode(m))
			}
			if c.SensitivityUnits != nil {
				wc.SensitivityUnits = waveformCode(*c.SensitivityUnits)
			}
			wg.Channels = append(wg.Channels, wc)
		}
		doc.Groups = append(doc.Groups, wg)
	}
	return doc
}

func waveformCode(c waveforms.Code) *srCode {
	return newSRCode(c)
}

// writeText prints the groups and their channels for a person.
func (d *waveformDocument) writeText(out io.Writer) {
	if d.SOPClassName != "" {
		_, _ = fmt.Fprintf(out, "%s\n", d.SOPClassName)
	}
	_, _ = fmt.Fprintf(out, "%d multiplex group(s)\n", len(d.Groups))
	for _, g := range d.Groups {
		_, _ = fmt.Fprintf(out, "\nGroup %d: %s, %d channel(s), %d samples at %s Hz (%s s), %d-bit %s\n",
			g.Index, orDash(g.Originality), g.ChannelCount, g.Samples,
			formatFloat(g.SamplingFrequency), formatFloat(g.Duration), g.BitsAllocated, orDash(g.Interpretation))
		if g.Label != "" {
			_, _ = fmt.Fprintf(out, "  Label: %s\n", g.Label)
		}
		if g.TimeOffset != nil {
			_, _ = fmt.Fprintf(out, "  Time offset: %s ms\n", formatFloat(*g.TimeOffset))
		}
		if g.PaddingValue != nil {
			_, _ = fmt.Fprintf(out, "  Padding value: %d\n", *g.PaddingValue)
		}
		if g.Error != "" {
			_, _ = fmt.Fprintf(out, "  Samples not read: %s\n", g.Error)
		}
		for i, c := range g.Channels {
			_, _ = fmt.Fprintf(out, "  Channel %d: %s\n", i, waveformChannelLine(c))
		}
	}
	if d.annotationFile != "" {
		_, _ = fmt.Fprintf(out, "\n%d annotation(s) in %s that refer to this waveform\n", len(d.Annotations), d.annotationFile)
		for i, a := range d.Annotations {
			_, _ = fmt.Fprintf(out, "  %d. %s\n", i+1, waveformAnnotationLine(a))
			for _, c := range a.Channels {
				_, _ = fmt.Fprintf(out, "     %s\n", waveformAnnotationChannelLine(c))
			}
		}
	}
}

// waveformAnnotationLine is what an annotation says on one line: its concept,
// then its value (a code, a number with its unit, or a note), then its group.
func waveformAnnotationLine(a waveformAnnotation) string {
	line := "-"
	if a.Concept != nil {
		line = orDash(a.Concept.Meaning)
	}
	switch {
	case a.Value != nil:
		line += ": " + codeText(a.Value)
	case a.Numeric != nil:
		line += ": value " + formatFloat(*a.Numeric)
		if a.Units != nil && a.Units.Value != "1" {
			line += " " + a.Units.Value
		}
	case a.Text != "":
		line += ": " + a.Text
	}
	if a.Group != nil {
		line += fmt.Sprintf(" (group %d)", *a.Group)
	}
	return line
}

// waveformAnnotationChannelLine is a channel an annotation applies to and the
// instants it marks there: two instants as a range, others as a list.
func waveformAnnotationChannelLine(c waveformAnnotationChannel) string {
	line := fmt.Sprintf("%s (group %d channel %d): ", orDash(c.Label), c.Group, c.Channel)
	if len(c.Samples) == 0 {
		return line + "whole recording"
	}
	samples, times := make([]string, len(c.Samples)), make([]string, len(c.Seconds))
	for i, v := range c.Samples {
		samples[i] = strconv.Itoa(v)
	}
	for i, v := range c.Seconds {
		times[i] = formatFloat(v)
	}
	if len(samples) == 2 {
		return line + fmt.Sprintf("samples %s to %s, %s s to %s s", samples[0], samples[1], times[0], times[1])
	}
	return line + fmt.Sprintf("samples %s, %s s", strings.Join(samples, ", "), strings.Join(times, ", "))
}

// waveformChannelLine is one channel on one line: the label, what it
// measures, how a stored value becomes a physical one, and its filters. Filter
// Low Frequency (003A,0220) is the corner of the high-pass filter and Filter
// High Frequency (003A,0221) that of the low-pass filter (PS3.3 C.10.9).
func waveformChannelLine(c waveformChannel) string {
	var parts []string
	if c.Label != "" {
		parts = append(parts, "label "+c.Label)
	}
	if c.Source != nil {
		parts = append(parts, "source "+codeText(c.Source))
	}
	if c.Sensitivity != nil {
		s := "sensitivity " + formatFloat(*c.Sensitivity)
		if c.SensitivityUnits != nil {
			s += " " + c.SensitivityUnits.Value
		}
		if c.CorrectionFactor != nil && *c.CorrectionFactor != 1 {
			s += " x " + formatFloat(*c.CorrectionFactor)
		}
		parts = append(parts, s)
	}
	if c.Baseline != nil {
		parts = append(parts, "baseline "+formatFloat(*c.Baseline))
	}
	if c.FilterLow != nil {
		parts = append(parts, "high-pass "+formatFloat(*c.FilterLow)+" Hz")
	}
	if c.FilterHigh != nil {
		parts = append(parts, "low-pass "+formatFloat(*c.FilterHigh)+" Hz")
	}
	if c.NotchFrequency != nil {
		n := "notch " + formatFloat(*c.NotchFrequency) + " Hz"
		if c.NotchBandwidth != nil {
			n += " (" + formatFloat(*c.NotchBandwidth) + " Hz wide)"
		}
		parts = append(parts, n)
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, "; ")
}

// codeText words a code as its meaning, with its value and scheme.
func codeText(c *srCode) string {
	if c.Meaning == "" {
		return fmt.Sprintf("(%s, %s)", c.Value, c.Scheme)
	}
	return fmt.Sprintf("%s (%s, %s)", c.Meaning, c.Value, c.Scheme)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// formatFloat is a number in its shortest exact decimal form.
func formatFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// rawSample is sample i as stored, in decimal. Int64 wraps a 64-bit unsigned
// (UV) value above the largest int64 to a negative number (Uint64Samples), so
// those are written from the unsigned value.
func rawSample(s waveforms.Samples, i int) string {
	if u, ok := s.(waveforms.Uint64Samples); ok {
		return strconv.FormatUint(u[i], 10)
	}
	return strconv.FormatInt(s.Int64(i), 10)
}

// writeWaveformCSV writes the samples of a group: a time column in seconds
// from the first sample (empty when the group has no sampling frequency),
// then a column for each channel, named by its label.
// The values are physical (MultiplexGroup.Physical), a sample that is the
// Waveform Padding Value an empty cell; with raw they are as stored, for G.711
// the linear value the code stands for.
func writeWaveformCSV(out io.Writer, g *waveforms.MultiplexGroup, raw bool) error {
	if g.Data == nil {
		if g.Err != nil {
			return fmt.Errorf("waveform: the group's samples were not read: %w", g.Err)
		}
		return fmt.Errorf("waveform: the group holds no samples")
	}
	// Number of Waveform Channels (003A,0005) of 0 leaves no column to write,
	// and no channel to count the rows by (the Waveform Module, PS3.3 C.10.9).
	if len(g.Data) == 0 {
		return fmt.Errorf("waveform: the group has no channels")
	}
	w := csv.NewWriter(out)
	header := []string{"time_s"}
	for i, c := range g.Channels {
		name := c.Name()
		if name == "" {
			name = fmt.Sprintf("channel%d", i)
		}
		header = append(header, name)
	}
	if err := w.Write(header); err != nil {
		return err
	}
	columns := make([][]float64, len(g.Data))
	if !raw {
		for ch := range g.Data {
			var err error
			if columns[ch], err = g.Physical(ch); err != nil {
				return fmt.Errorf("waveform: %w", err)
			}
		}
	}
	// A sample has a time only at a known, finite Sampling Frequency
	// (003A,001A); without one the time cell is empty, not NaN or +Inf.
	timed := g.SamplingFrequency > 0 && !math.IsInf(g.SamplingFrequency, 1)
	n := g.Data[0].Len()
	row := make([]string, 1+len(g.Data))
	for i := 0; i < n; i++ {
		row[0] = ""
		if timed {
			row[0] = formatFloat(float64(i) / g.SamplingFrequency)
		}
		for ch, s := range g.Data {
			switch {
			case raw:
				row[1+ch] = rawSample(s, i)
			case math.IsNaN(columns[ch][i]):
				row[1+ch] = ""
			default:
				row[1+ch] = formatFloat(columns[ch][i])
			}
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func (wc *WaveformCommand) showHelp() {
	printHelp(`List the waveform groups and channels of a file, or export one group as CSV

USAGE:
  go-dicom waveform [options] <file>

  Reads the Waveform Sequence (PS3.3 C.10.9) of an ECG, EEG, audio or other
  waveform file, or of an image that holds one. Prints each multiplex group
  (its index from 0, originality, channels, samples, sampling frequency,
  sample interpretation, duration) and each channel (label, source, the
  sensitivity and units that turn a stored value into a physical one,
  baseline, filter settings).

OPTIONS:
  -json          Print the groups and channels as JSON.
  -csv <group>   Write the samples of one group as CSV: a time_s column, then
                 a column for each channel with the values in physical units
                 (stored value x sensitivity x correction factor + baseline,
                 the values pydicom's waveform_array gives). A sample that is
                 the Waveform Padding Value is an empty cell.
  -raw           With -csv: the values as stored. A mu-law or A-law sample is
                 the linear value its code stands for.
  -annotations <sr file>
                 Also list the annotations of a Waveform Annotation SR (PS3.3
                 A.35.23) that refer to this waveform: each with its concept
                 and value, the channels it applies to by label, and the
                 samples and seconds it marks. With -json they are the
                 "annotations" field.
  -h, -help      Show this help message

EXAMPLES:
  go-dicom waveform ecg.dcm
  go-dicom waveform -annotations review.dcm ecg.dcm
  go-dicom waveform -json ecg.dcm
  go-dicom waveform -csv 0 ecg.dcm > lead-group.csv
  go-dicom waveform -csv 1 -raw ecg.dcm > stored.csv
`)
}
