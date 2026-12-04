# show

Prints the elements of a DICOM file as a table: tag, VR, length and value,
one line each, in the order they are stored. `file::Element` prints one
element, whole.

## When to use it

Use `show` to see what a file holds, as it is stored: every element of the
file meta group and the data set, nested sequence items included. With
`--json` it also says where each element sits in the file, byte by byte.

It does not interpret the file: for the patient, study and image size at a
glance use [info](info.md), for a structured report's content tree use
[sr](sr.md), and to compare two files use [diff](diff.md). It changes
nothing.

The closest tools are dcmtk's `dcmdump` and pydicom's `pydicom show` (or
`print(ds)`).

## Examples

### List every element

```bash
go-dicom show ct.dcm
```

```
=== DICOM File: ct.dcm ===
Tag          VR  Length  Value
─────────────────────────────────────────────
0002,0000    UL  4       192
0002,0001    OB  2       <2 bytes>
0002,0002    UI  26      1.2.840.10008.5.1.4.1.1.2
…
0008,0060    CS  2       CT
0008,0070    LO  18      GE MEDICAL SYSTEMS
…
7FE0,0010    OW  32768   <32768 bytes>
```

The elements of a sequence item follow the sequence, indented by two spaces.

### Print one element

```bash
go-dicom show ct.dcm::PatientName
go-dicom show ct.dcm::0010,0010
go-dicom show "ct.dcm::Patient's Name"
```

```
0010,0010    PN  22      CompressedSamples^CT1
```

The element is named by its keyword, its tag (`0010,0010` or `(0010,0010)`)
or its dictionary name. The value is printed whole, however long it is. A
sequence is printed with the elements of its items beneath it, as
the full listing prints them:

```bash
go-dicom show ct.dcm::OtherPatientIDsSequence
```

```
0010,1002    SQ  0
0010,0020    LO  8         ABCD1234
0010,0022    CS  4         TEXT
0010,0020    LO  8         1234ABCD
0010,0022    CS  4         TEXT
```

### Only the top level, without private tags

```bash
go-dicom show ct.dcm --top --exclude-private
```

`--top` leaves out the items of sequences; `--exclude-private` leaves out
private elements. On `CT_small.dcm` the two together cut 273 lines to 90.

### A terse listing

```bash
go-dicom show ct.dcm --top --quiet
```

```
0002,0000: 192
0002,0001: <2 bytes>
0002,0002: 1.2.840.10008.5.1.4.1.1.2
…
```

### Whole values

```bash
go-dicom show ct.dcm --full
```

The table prints the first 100 bytes of a value; `--full` prints every value
whole. Bulk binary such as Pixel Data is still shown as a count of bytes.

### Where each element sits in the file

```bash
go-dicom show ct.dcm --json
```

```json
{
  "schemaVersion": 1,
  "file": "ct.dcm",
  "size": 39206,
  "preamble": true,
  "regions": [
    {
      "name": "preamble",
      "offset": 0,
      "endOffset": 128
    },
…
```

Each element carries the offsets of its tag, VR, length and value, and the
items and delimiters of sequences are listed. [show --json](../show-json.md)
describes the document and its schema.

## Notes

- `show` reads the file and writes to standard output only. It exits 0 on
  success and 1 when the file is missing, is not DICOM, or the element asked
  for is not in it (`Error: show: element 'NoSuchThing' not found`).
- Values are shown as stored, padding included: a text value of odd length
  keeps its trailing space.
- In a deflated data set, `--json` offsets count from the start of the
  inflated data set, not the file; the field `offsetsRelativeTo` says which.

## See also

- [info](info.md), [sr](sr.md), [diff](diff.md), [tag-doc](tag-doc.md)
- [show --json](../show-json.md)
- [Reading and writing files](../guides/reading-and-writing.md)
- [Coming from dcmtk](../coming-from-dcmtk.md)
- [Examples](../examples.md)
