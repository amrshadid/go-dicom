# create

Makes a DICOM file from DICOM JSON, from Native DICOM Model XML, from a PNG
or JPEG picture (as a Secondary Capture image), or from a PDF (as an
Encapsulated PDF).

## When to use it

Use `create` to:

- turn DICOM JSON back into files: what [convert](convert.md)
  `--format dicom-json` wrote, or what a DICOMweb server returned for
  [wado](wado.md) `-metadata`, after editing it in a script;
- read DICOM XML written by `convert --format dicom-xml` or dcmtk's
  `dcm2xml --native-format`;
- add a screenshot, a photo or a scanned report to a patient's study, joined
  to it by `-template` or by the patient and study flags.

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

## Notes

- The source type comes from its extension (`.json`, `.xml`, `.png`, `.jpg`,
  `.jpeg`, `.pdf`), or from `-from json|xml|picture|pdf`.
- The patient and study flags (`-patient-name`, `-patient-id`,
  `-birth-date`, `-sex`, `-study-uid`, `-study-id`, `-accession`,
  `-study-date`, `-study-time`, `-study-description`,
  `-referring-physician`, `-series-description`, `-modality`) replace what
  the template or the JSON gives. What nothing gives is present and empty,
  as Type 2 asks.
- A picture or PDF gets new Series and SOP Instance UIDs (`2.25` UUID UIDs),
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

- [convert](convert.md), [wado](wado.md), [modify](modify.md), [validate](validate.md)
- [Reading and writing files](../guides/reading-and-writing.md)
- [DICOMweb client](../guides/dicomweb-client.md)
- [Examples](../examples.md)
