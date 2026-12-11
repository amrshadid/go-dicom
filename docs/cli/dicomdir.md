# dicomdir

Writes the DICOMDIR that indexes the DICOM files under a directory, or lists
the records of an existing one.

## When to use it

Use `dicomdir` to prepare a directory for media (a CD, DVD or USB stick a
viewer reads with PS3.10 media rules), or to see what a DICOMDIR you were
given holds. It writes one record for each patient, study, series and
instance, and for an instance that is not an image the record type PS3.3
F.5 gives its SOP class: SR DOCUMENT, PRESENTATION, WAVEFORM, RT DOSE,
ENCAP DOC, RADIOTHERAPY and the rest under its series; HANGING PROTOCOL,
PALETTE, the IMPLANT types and INVENTORY at the top, where Table F.4-1
puts them; and PRIVATE, naming the class in Private Record UID, for a
private SOP class.

A DICOMDIR names files by File IDs, which PS3.10 8.5 limits to at most eight
components of at most eight characters from `A-Z`, `0-9` and `_`, with no
extension. Most directories do not keep to that (`ct.dcm`), so the command
refuses them by name and never renames a file. `--copy-to` copies the files
into a new directory under names that keep to the rule and writes the
DICOMDIR there.

The closest tools are dcmtk's `dcmmkdir` and pydicom's `FileSet`.

## Examples

### A directory whose names will not do

```bash
go-dicom dicomdir export/
```

```
Error: dicomdir: 3 file(s) are not named as a File ID must be (PS3.10 8.5: components of at most 8 characters from A-Z, 0-9 and _, no extension), so a DICOMDIR could not index them for media; nothing was written. Rename them, or copy them under names that do with --copy-to <new directory>:
  ct.dcm
  mr.dcm
  report.dcm
```

### Copy the files under File IDs and index them

```bash
go-dicom dicomdir --copy-to media/ export/
```

```
Wrote media/DICOMDIR: 3 patient, 3 study, 3 series, 2 image, 1 sr document
```

The files go to `media/DICOM/IM000001`, `IM000002` and so on, in the order
of their paths; the originals are left as they were. The target must not
exist or must be empty.

### A directory already named for media

```bash
go-dicom dicomdir named/
```

```
skipped named/README (not a DICOM instance)
Wrote named/DICOMDIR: 1 patient, 1 study, 1 series, 1 image
```

Subdirectories are walked. Files that are not DICOM are left out and named
on standard error.

### List a DICOMDIR

```bash
go-dicom dicomdir --list media/DICOMDIR
```

```
DICOMDIR media/DICOMDIR
PATIENT  PatientName=CompressedSamples^CT1  PatientID=1CT1
  STUDY  StudyDate=20040119  StudyID=1CT1  StudyInstanceUID=1.3.6.1.4.1.5962.1.2.1.20040119072730.12322
    SERIES  Modality=CT  SeriesNumber=1  SeriesInstanceUID=1.3.6.1.4.1.5962.1.3.1.1.20040119072730.12322
      IMAGE  DICOM/IM000001  InstanceNumber=1  ReferencedSOPInstanceUIDInFile=1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322
…
3 patient, 3 study, 3 series, 2 image, 1 sr document
```

`--list` takes the DICOMDIR or the directory it sits in. Add `--json` for the
records as JSON with `"schemaVersion": 1`, their counts and each record's
attributes.

### Replace one, with a label

```bash
go-dicom dicomdir --force --file-set-id STUDY_2026 media/
```

```
Wrote media/DICOMDIR: 3 patient, 3 study, 3 series, 2 image, 1 sr document
```

An existing DICOMDIR is replaced only with `--force`
(`Error: dicomdir: media/DICOMDIR already exists; --force replaces it`), and
is never indexed itself. `--file-set-id` sets the File-set ID, the label of
the media, at most 16 characters.

## Notes

- Nothing is written when any file breaks the File ID rule: the command
  lists every such file and exits 1.
- The DICOMDIR is written at the root of the directory it indexes (or of the
  `--copy-to` directory). Exit status is 0 on success, 1 on any error.
- `--copy-to` never replaces a file: each copy is written to a temporary file
  and linked into place only if nothing is at its path, so a copy that fails
  or is interrupted leaves no partial file. On a file system without hard
  links it is renamed after a check instead.
- To de-identify files for media, run [anonymize](anonymize.md) first, then
  `dicomdir` on its output: anonymize does not write a DICOMDIR.
- See [CONFORMANCE.md, Media, Key Object Selection and video](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#86-media-key-object-selection-and-video).

## See also

- [anonymize](anonymize.md), [show](show.md)
- [Media and DICOMDIR](../guides/media-and-dicomdir.md)
- [Examples](../examples.md)
