# create

Makes a DICOM file from DICOM JSON, from Native DICOM Model XML, from a PNG
or JPEG picture (as a Secondary Capture image), from a PDF (as an
Encapsulated PDF), a CDA, an STL, an OBJ or an MTL (as the Encapsulated document or 3D model of that kind, with [`extract`](extract.md) to take it out again), or from a CSV of waveform values (as a Waveform Storage
instance).

## When to use it

Use `create` to:

- turn DICOM JSON back into files: what [convert](convert.md)
  `--format dicom-json` wrote, or what a DICOMweb server returned for
  [wado](wado.md) `-metadata`, after editing it in a script;
- read DICOM XML written by `convert --format dicom-xml` or dcmtk's
  `dcm2xml --native-format`;
- add a screenshot, a photo or a scanned report to a patient's study, joined
  to it by `-template` or by the patient and study flags;
- turn a recorded signal, an ECG, an EEG, a respiration or an audio trace,
  into a waveform instance of the IOD it belongs to.

It does not make images of other IODs from pictures, and it does not fetch
anything: a JSON `BulkDataURI` that is `http:` or `https:` is refused.

The closest tools are dcmtk's `xml2dcm`, `img2dcm` and `pdf2dcm`, and
pydicom's `Dataset.from_json`.

## Examples

### DICOM JSON back to a file

```bash
go-dicom convert ct.dcm ct.json --format dicom-json
go-dicom create ct.json copy.dcm
```

```
Wrote ct.json: DICOM JSON, 258 top-level elements
Wrote copy.dcm: from DICOM JSON, 1.2.840.10008.1.2.1
```

JSON writes DS and IS values as numbers, so a value such as `5.000000` comes
back as `5`. DICOM XML keeps them as written:

```bash
go-dicom create ct.xml copy-xml.dcm
```

```
Wrote copy-xml.dcm: from the Native DICOM Model, 1.2.840.10008.1.2.1
```

### Compressed pixel data needs its syntax

```bash
go-dicom create j2k.json j2k-copy.dcm
go-dicom create -syntax 1.2.840.10008.1.2.4.91 j2k.json j2k-copy.dcm
```

```
Error: create: j2k.json: its Pixel Data is encapsulated fragments; give -syntax with the transfer syntax they are in
Wrote j2k-copy.dcm: from DICOM JSON, 1.2.840.10008.1.2.4.91
```

JSON carries no transfer syntax; `convert` prints the `-syntax` to give when
it writes such a file.

### An array of instances, one file each

```bash
go-dicom create study.json instances/
```

```
Wrote instances/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm: from DICOM JSON, 1.2.840.10008.1.2.1
Wrote instances/1.3.6.1.4.1.5962.1.1.4.1.1.20040826185059.5457.dcm: from DICOM JSON, 1.2.840.10008.1.2.1
Wrote 2 files to instances/
```

Each file is named `<SOP Instance UID>.dcm`, as `wado` names them. Two
objects with one UID, or one object that is refused, make no file at all.

### A screenshot into a patient's study

```bash
go-dicom create -template ct.dcm ct.png sc.dcm
```

```
Wrote sc.dcm: a Secondary Capture image from a PNG, 1.2.840.10008.1.2.1
```

`-template` copies the Patient module and the General Study attributes of
the file named, so the new image sits in that study, in a new series. A PNG
is decoded (gray as `MONOCHROME2`, color and palette as `RGB`); one that is
not fully opaque is refused.

### A photo, with patient details given on the line

```bash
go-dicom create -patient-name 'Doe^Jane' -patient-id 12345 rgb.jpg photo.dcm
```

```
Wrote photo.dcm: a Secondary Capture image from a JPEG, 1.2.840.10008.1.2.4.50
```

A JPEG goes in as it is, in JPEG Baseline, with nothing decoded or encoded
again, and is recorded as lossily compressed. Only a baseline 8-bit JPEG
fits; a progressive one is refused.

### A PDF report

```bash
go-dicom create -template ct.dcm -title 'Radiology report' report.pdf report-pdf.dcm
```

```
Wrote report-pdf.dcm: an Encapsulated PDF, 1.2.840.10008.1.2.1
```

The document's bytes go in as they are. `-burned-in no` records that the
document does not identify the patient (the default is `yes`).

### A waveform from a CSV

```bash
cat ecg-small.csv
go-dicom create -iod 'General ECG' -units mV ecg-small.csv small.dcm
go-dicom waveform small.dcm
```

```
time_s,Lead I,Lead II
0,0.1,0.2
0.002,0.15,
0.004,0.12,0.25
Wrote small.dcm: General ECG Waveform Storage, 2 channel(s), 3 samples at 500 Hz, 1.2.840.10008.1.2.1
General ECG Waveform Storage
1 multiplex group(s)

Group 0: ORIGINAL, 2 channel(s), 3 samples at 500 Hz (0.006 s), 16-bit SS
  Padding value: -32768
  Channel 0: label Lead I; source Lead I (Lead I, 99GODICOM); sensitivity 5e-06 mV; baseline 0
  Channel 1: label Lead II; source Lead II (Lead II, 99GODICOM); sensitivity 1e-05 mV; baseline 0
```

The CSV is the form [waveform](waveform.md) `-csv` writes: a header of
channel labels, with an optional first column named `time` or `time_s`, then a
row of physical values for each sample time. The sampling frequency comes from
the time column (500 Hz here), or from `-frequency`; when both are given they
must agree, and the times must be evenly spaced. An empty cell, or `NaN`, is a
sample not measured: the group gets a Waveform Padding Value and the sample is
stored as it (PS3.3 C.10.9.1.4.2).

Each value is stored as an integer of the sample interpretation (`SS` unless
`-interpretation` says otherwise), and each channel gets a Channel Sensitivity
that says what one step is: the smallest of 1, 2 and 5 times a power of ten
that lets its largest value fit, or `-sensitivity` for every channel. A value
is stored within half a step of what the CSV says; one with no more decimals
than the step has is stored exactly. For an unsigned interpretation Channel
Baseline is the channel's lowest value. A channel's source is its label as a
code in the private scheme `99GODICOM`, since a CSV names no coded source.

`-iod` names the Waveform Storage SOP class by its name in PS3.6, by a part of
the name only one class has (`'General ECG'`, `'Basic Voice'`), or by its UID,
and `-units` the UCUM unit of the values. Both are needed; without `-iod` the
command lists the sixteen classes. The group is held to what that IOD allows
(PS3.3 A.34): its sample interpretations, sampling frequency, number of
channels and samples. G.711 (`MB`, `AB`) is not made from values.

A CSV that `waveform -csv` wrote from a file goes back the same way:

```bash
go-dicom waveform -csv 0 ecg.dcm > rhythm.csv
go-dicom create -iod '12-lead ECG' -units uV rhythm.csv rhythm.dcm
```

```
Wrote rhythm.dcm: 12-lead ECG Waveform Storage, 12 channel(s), 10000 samples at 1000 Hz, 1.2.840.10008.1.2.1
```

## Notes

- The source type comes from its extension (`.json`, `.xml`, `.png`, `.jpg`,
  `.jpeg`, `.pdf`, `.csv`), or from `-from json|xml|picture|pdf|cda|stl|obj|mtl|waveform`. `.xml` is a Native DICOM Model, so a CDA is always named with `-from cda`.
- The patient and study flags (`-patient-name`, `-patient-id`,
  `-birth-date`, `-sex`, `-study-uid`, `-study-id`, `-accession`,
  `-study-date`, `-study-time`, `-study-description`,
  `-referring-physician`, `-series-description`, `-modality`) replace what
  the template or the JSON gives. What nothing gives is present and empty,
  as Type 2 asks.
- A picture is made by the [capture](../packages/capture.md) package, and writes an empty Laterality (0020,0060), which General Series makes Type 2C.
- An STL or an OBJ needs `-frame-of-reference <uid>`, the space its vertices are in; none is made up. A 3D model is Modality M3D, in millimeters, made by `go-dicom create`, and an ASCII STL is refused (the IOD holds binary). `-title` and `-burned-in` are for every document kind.
- A picture, a PDF, a CDA, a model or a waveform gets new Series and SOP Instance UIDs (`2.25` UUID UIDs),
  and a new Study Instance UID unless `-template` or `-study-uid` gives one.
- A JSON `BulkDataURI` is read only for a binary VR, only as a `file:` URI or
  a path, and only from inside `-bulk-dir` (default: the JSON file's
  directory).
- `-unencodable upgrade|replace|fail` says what to do with text outside ASCII
  when nothing declares a Specific Character Set: `upgrade` (the default)
  declares `ISO_IR 192` and writes it in UTF-8, `replace` writes `?` for each
  character, `fail` refuses.
- Exit status is 0 when every file was written, 1 otherwise.

## See also

- [convert](convert.md), [wado](wado.md), [modify](modify.md), [validate](validate.md), [waveform](waveform.md)
- [Reading and writing files](../guides/reading-and-writing.md)
- [DICOMweb client](../guides/dicomweb-client.md)
- [Examples](../examples.md)
