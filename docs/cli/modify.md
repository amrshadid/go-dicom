# modify

Sets, inserts or deletes attributes of a DICOM file, at any depth in its
sequences, and writes the result to a new file or over the input.

## When to use it

Use `modify` to correct a patient name, add an accession number, remove an
attribute, fill in a sequence item or set a private attribute, from a shell
or a script. Every value is checked against its VR before anything is
written, and nothing is written if any edit is refused.

Only what it edits changes. Every element it does not touch is written as
the file had it, byte for byte: the same VR (a UN stays UN), the same
padding, the same character set, sequences and items with the length form
they had. It keeps the transfer syntax and copies Pixel Data as it was read,
so it never decodes or re-encodes an image; it does not set Pixel Data. It
keeps the file's meta group (Source Application Entity Title and Private
Information among it) and its preamble, and names itself as the
implementation that wrote the file. It does not edit the meta group directly:
change `SOPInstanceUID`, or give `-new-uid`, and the meta follows. To
de-identify, use [anonymize](anonymize.md), which knows what to remove.

The flags follow dcmtk's `dcmodify`: `-set` is `-m`, `-insert` is `-i`,
`-delete` is `-e`, `-set-all` is `-ma`, `-delete-all` is `-ea`, `-set-file`
is `-mf`, `-insert-file` is `-if`. In pydicom this is `ds.PatientName = ...`
and `ds.save_as`.

## Examples

### Change a value that is there

```bash
go-dicom modify -set PatientName='Doe^Jane' ct.dcm out.dcm
```

```
Wrote out.dcm: 1 change(s), transfer syntax 1.2.840.10008.1.2.1
```

`-set` fails if the attribute is not in the file:

```
Error: modify: -set InstitutionAddress=x: (0008,0081): not in the file
```

### Insert one attribute and delete another

```bash
go-dicom modify -insert AccessionNumber=A1234 -delete PatientBirthDate ct.dcm out.dcm
```

```
Wrote out.dcm: 2 change(s), transfer syntax 1.2.840.10008.1.2.1
```

`-insert` sets an attribute whether it is there or not. Edits run in the
order given, and each flag may be repeated. Multiple values are separated by
a backslash: `-set 'ImageType=DERIVED\SECONDARY'`. `Tag=` writes the
attribute with no value. Add `-ignore-missing` to skip a `-set` or `-delete`
whose attribute is absent instead of failing.

### Inside a sequence

```bash
go-dicom modify -insert 'RequestAttributesSequence[0].RequestedProcedureID=RP1' ct.dcm out.dcm
```

The item is named in brackets, counted from 0, or `[*]` for every item; the
attribute in it follows a dot, to any depth. `-insert` creates the sequence
and item on the way. `-delete 'ReferencedImageSequence[1]'` removes an item.
Tags work as well as keywords: `(0008,1115)[*].(0008,114A)[0].(0008,1155)`.

### Everywhere in the file

```bash
go-dicom modify -delete-all InstanceCreationDate -set-all StationName=X ct.dcm out.dcm
```

```
Wrote out.dcm: 2 change(s), transfer syntax 1.2.840.10008.1.2.1
```

`-set-all` and `-delete-all` act on the data set and on every item of every
sequence, and count each occurrence as a change.

### Private attributes

```bash
go-dicom modify -insert '(0029,xx10,"ACME 1.0",LO)=v2' ct.dcm out.dcm
go-dicom modify -insert-file '(0009,xx10,"ACME 1.0",OB)=blob.bin' ct.dcm out.dcm
```

A private attribute is named by group, element within its block as `xxee`,
and private creator in double quotes, with a VR when the private dictionary
does not know it. The block is looked up in the file; an insert reserves one
when the creator has none (here `(0029,0011) ACME 1.0`, so the value lands in
`(0029,1110)`). Binary values come from a file with `-set-file` or
`-insert-file`.

### Nothing else changes

```bash
go-dicom modify -set PatientName='Doe^Jane' ct.dcm out.dcm
go-dicom diff ct.dcm out.dcm
```

```
Wrote out.dcm: 1 change(s), transfer syntax 1.2.840.10008.1.2.1
--- ct.dcm
+++ out.dcm
(0002,0012) Implementation Class UID
- UI 1.3.6.1.4.1.5962.2
+ UI 1.2.826.0.1.3680043.10.511
(0002,0013) Implementation Version Name
- SH DCTOOL100
+ SH GO-DICOM-1.12.1
(0010,0010) Patient's Name
- PN CompressedSamples^CT1
+ PN Doe^Jane
```

`ct.dcm` declares `ISO_IR 100` (Latin-1), and so does `out.dcm`. A value
that Latin-1 can hold is written in Latin-1 (`Müller` stays one byte a
letter); one it cannot hold re-declares the file `ISO_IR 192` and writes its
text in UTF-8, under `-unencodable`.

### Change the file itself, as a new instance

```bash
go-dicom modify -new-uid -insert SeriesDescription=Corrected -in-place scan.dcm
```

```
Wrote scan.dcm: 2 change(s), transfer syntax 1.2.840.10008.1.2.1
```

`-new-uid` gives the instance a new SOP Instance UID (and the file meta's
Media Storage SOP Instance UID with it). Without it the instance keeps its
UID, whatever changed.

> [!WARNING]
> `-in-place` replaces the input. It writes a new file and renames it over
> the original, so the input is never left half written, but the old content
> is gone. Without `-in-place`, naming the input as output is refused.

## Notes

- Values are checked before anything is written: dates as `YYYYMMDD`, UIDs,
  code strings, the range of US, SS, UL and SL, value multiplicity and the
  lengths of PS3.5 6.2. A refusal names the edit:
  `Error: modify: -set StudyDate=2024-01-01: (0008,0020) DA: "2024-01-01": length validation: VR DA value length 10 exceeds maximum 8`.
- The output keeps the Specific Character Set the input declared, and the
  bytes of every text value not edited. An edited value is encoded in that
  set; when the set cannot hold it, the file is re-declared `ISO_IR 192` and
  its text written in UTF-8. A file that declares no character set and is
  given text outside ASCII is declared `ISO_IR 192`, with a note on standard
  error:
  `modify: (0010,0010): the text is not ASCII and the file declares no Specific Character Set; the file is re-declared ISO_IR 192 and its text written in UTF-8 (-unencodable upgrade)`.
  `-unencodable upgrade|replace|fail` chooses otherwise: `replace` writes `?`
  for each character, `fail` refuses. `SpecificCharacterSet` may only be set
  to `ISO_IR 192`.
- Binary values from a file are taken as little endian; an odd length is
  padded with a NUL.
- Exit status is 0 when the file was written, 1 when any edit was refused or
  the file could not be read.

## See also

- [anonymize](anonymize.md), [diff](diff.md), [validate](validate.md), [show](show.md)
- [Reading and writing files](../guides/reading-and-writing.md)
- [Character sets](../guides/character-sets.md)
- [Coming from dcmtk](../coming-from-dcmtk.md)
- [Examples](../examples.md)
