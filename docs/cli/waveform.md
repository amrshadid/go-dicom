# waveform

Lists the multiplex groups and channels of a waveform file, or of an image
that holds a Waveform Sequence, and writes the samples of one group as CSV.

## When to use it

Use `waveform` to see what an ECG, EEG, hemodynamic, audio or other waveform
file records: each multiplex group (PS3.3 C.10.9) with its sample count,
sampling frequency and sample interpretation, and each channel with its source,
the sensitivity and units that turn a stored value into a physical one, its
baseline and its filters. `-csv` writes one group's samples for a spreadsheet,
a plotting tool or a script, in physical units or, with `-raw`, as stored.
`-json` gives the groups and channels to a program. `-annotations` lists the
annotations a Waveform Annotation SR (PS3.3 A.35.23) makes of the file,
against its channels and times.

It reads only. To make a waveform file from such a CSV, use
[create](create.md). It does not draw the waveform or analyse it. The closest
tools are pydicom's `Dataset.waveform_array` and dcmtk's `dcmdump`, which
prints the Waveform Data as numbers but not by channel.

## Examples

### List the groups and channels

```bash
go-dicom waveform ecg.dcm
```

```
12-lead ECG Waveform Storage
2 multiplex group(s)

Group 0: ORIGINAL, 12 channel(s), 10000 samples at 1000 Hz (10 s), 16-bit SS
  Label: RHYTHM
  Time offset: 0 ms
  Channel 0: source Lead I (Einthoven) (5.6.3-9-1, SCPECG); sensitivity 1.25 uV; baseline 0; high-pass 0.05 Hz; low-pass 300 Hz; notch 0 Hz
  Channel 1: source Lead II (5.6.3-9-2, SCPECG); sensitivity 1.25 uV; baseline 0; high-pass 0.05 Hz; low-pass 300 Hz; notch 0 Hz
  …

Group 1: DERIVED, 12 channel(s), 1200 samples at 1000 Hz (1.2 s), 16-bit SS
  Label: MEDIAN BEAT
  Time offset: 0 ms
  Channel 0: source Lead I (Einthoven) (5.6.3-9-1, SCPECG); sensitivity 1.25 uV; baseline 0
  …
```

That is pydicom's `waveform_ecg.dcm`. Groups and channels are counted from 0,
as `-csv` takes them. A channel's source is the code meaning of its Channel
Source Sequence with the code value and scheme; a channel with a Channel Label
shows it first.

### One group as CSV, in physical units

```bash
go-dicom waveform -csv 0 ecg.dcm > rhythm.csv
head -3 rhythm.csv
```

```
time_s,Lead I (Einthoven),Lead II,Lead III,Lead aVR,Lead aVL,Lead aVF,Lead V1,Lead V2,Lead V3,Lead V4,Lead V5,Lead V6
0,100,112.5,12.5,-106.25,43.75,62.5,50,18.75,-12.5,-25,-68.75,-50
0.001,81.25,106.25,25,-93.75,27.5,65,50,25,-12.5,-25,-75,-50
```

The first column is the time of each sample in seconds, from the group's
sampling frequency; then a column for each channel, named by its label or
source. A value is stored value x Channel Sensitivity x Channel Sensitivity
Correction Factor + Channel Baseline, in the channel's units (here
microvolts): the values pydicom's `waveform_array` gives. A sample that is the
group's Waveform Padding Value is an empty cell.

### The values as stored

```bash
go-dicom waveform -csv 0 -raw ecg.dcm | head -3
```

```
time_s,Lead I (Einthoven),Lead II,Lead III,Lead aVR,Lead aVL,Lead aVF,Lead V1,Lead V2,Lead V3,Lead V4,Lead V5,Lead V6
0,80,90,10,-85,35,50,40,15,-10,-20,-55,-40
0.001,65,85,20,-75,22,52,40,20,-10,-20,-60,-40
```

`-raw` writes the stored integers. A mu-law or A-law (G.711) sample is the
linear value its code stands for.

### As JSON

```bash
go-dicom waveform -json ecg.dcm
```

```json
{
  "schemaVersion": 1,
  "file": "ecg.dcm",
  "sopClassUID": "1.2.840.10008.5.1.4.1.1.9.1.1",
  "sopClassName": "12-lead ECG Waveform Storage",
  "groups": [
    {
      "index": 0,
      "originality": "ORIGINAL",
      "label": "RHYTHM",
      "channelCount": 12,
      "samples": 10000,
      "samplingFrequency": 1000,
      "bitsAllocated": 16,
      "sampleInterpretation": "SS",
      "duration": 10,
      "timeOffset": 0,
      "channels": [
        {
          "source": {
            "value": "5.6.3-9-1",
            "scheme": "SCPECG",
            "schemeVersion": "1.3",
            "meaning": "Lead I (Einthoven)"
          },
          "sensitivity": 1.25,
          "sensitivityUnits": {
            "value": "uV",
            "scheme": "UCUM",
            "schemeVersion": "1.4",
            "meaning": "microvolt"
          },
          "correctionFactor": 1,
          "baseline": 0,
          "sampleSkew": 0,
          "bitsStored": 16,
          "filterLowFrequency": 0.05,
          "filterHighFrequency": 300,
          "notchFilterFrequency": 0
        },
…
```

`duration` is in seconds and `timeOffset` (Multiplex Group Time Offset) in
milliseconds, as PS3.3 C.10.9.1 gives it. A field is present only where the
file has it.

### With the annotations of an SR

```bash
go-dicom waveform -annotations review.dcm ecg.dcm
```

```
General ECG Waveform Storage
1 multiplex group(s)

Group 0: ORIGINAL, 2 channel(s), 1000 samples at 500 Hz (2 s), 16-bit SS
  Channel 0: label Lead I; source Lead I (Lead I, 99TEST); sensitivity 1 uV; baseline 0
  Channel 1: label Lead II; source Lead II (Lead II, 99TEST); sensitivity 1 uV; baseline 0

2 annotation(s) in review.dcm that refer to this waveform
  1. Pattern Event: Irregular heart rate (3:3158, MDC) (group 3)
     Lead I (group 1 channel 1): samples 251 to 501, 0.5 s to 1 s
  2. Circum head: value 72.5 (group 3)
     Lead II (group 1 channel 2): whole recording
```

`review.dcm` is a Waveform Annotation SR whose annotations refer to `ecg.dcm`
(here a two-channel test file at 500 Hz). Each annotation is listed with its
concept and value and its annotation group number; then the channels it
applies to, by label, with the multiplex group and channel counted from 1 as
the SR names them; and the sample positions it marks (the first sample is 1)
with their times in seconds, or `whole recording` when it marks none.
Annotations of the SR that refer to another instance are left out.

With `-json` they are an `annotations` field beside `groups` (the
`schemaVersion` stays 1, and without `-annotations` there is no such field):

```bash
go-dicom waveform -json -annotations review.dcm ecg.dcm
```

```json
  "annotations": [
    {
      "group": 3,
      "concept": {
        "value": "130860",
        "scheme": "DCM",
        "meaning": "Pattern Event"
      },
      "value": {
        "value": "3:3158",
        "scheme": "MDC",
        "meaning": "Irregular heart rate"
      },
      "temporalRange": "SEGMENT",
      "channels": [
        {
          "group": 1,
          "channel": 1,
          "label": "Lead I",
          "samples": [
            251,
            501
          ],
          "seconds": [
            0.5,
            1
          ]
        }
      ]
    },
    {
      "group": 3,
      "concept": {
        "value": "2:22784",
        "scheme": "MDC",
        "meaning": "Circum head"
      },
      "numeric": 72.5,
      "units": {
        "value": "1",
        "scheme": "UCUM",
        "meaning": "no units"
      },
      "channels": [
        {
          "group": 1,
          "channel": 2,
          "label": "Lead II"
        }
      ]
    }
  ]
```

## Notes

- A file with no Waveform Sequence is refused with exit status 1:
  `Error: waveform: ct.dcm has no Waveform Sequence`. So is a group that is
  not there: `Error: waveform: -csv "5": a group index from 0 to 1`.
- Every sample format the standard defines is read: SB, UB, MB and AB at 8
  bits, SS and US at 16, SL and UL at 32, SV and UV at 64. A group whose
  samples could not be read, such as one of a format no edition defines, is
  listed with `Samples not read:` and the reason, and `-csv` refuses it.
- `-raw` goes with `-csv`, and `-json` and `-csv` are two outputs: give one.
  `-annotations` is for the listing and `-json`; with `-csv` it is refused
  (`Error: waveform: -annotations is for the listing, not for -csv`). A file
  given to `-annotations` that is not an SR document is refused.
- An annotation that names a multiplex group or channel the file does not
  have is an error, not left out.
- New JSON fields are added without a new `schemaVersion`; it changes only
  when a field is renamed, removed or changes meaning.
- Exit status is 0 on success, 1 otherwise.

## See also

- [create](create.md) (a waveform file from a CSV), [show](show.md),
  [validate](validate.md)
- [CONFORMANCE.md, Waveforms](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#89-waveforms)
- [Examples](../examples.md)
