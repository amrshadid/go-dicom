# show

Prints the elements of a DICOM file as a table: tag, VR, length and value,
one line each, in the order they are stored. `file::Element` prints one
element, whole.

## When to use it

Use `show` to see what a file holds, as it is stored: every element of the
file meta group and the data set, nested sequence items included. With
`--json` it also says where each element sits in the file, byte by byte, and
with `-format dcmdump` it prints dcmtk's `dcmdump` format, line for line.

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

### Whose private elements they are

```bash
go-dicom show ct.dcm --private
```

```
=== DICOM File: ct.dcm ===
Tag          VR  Length  Value  # private creator: private name
─────────────────────────────────────────────
…
0019,1017    SS  2       2  # GEMS_ACQU_01: Series plane
0019,1018    LO  2       S   # GEMS_ACQU_01: First scan ras
0019,1019    DS  8       7.791870  # GEMS_ACQU_01: First scan location
…
0019,1023    DS  8       5.000000  # GEMS_ACQU_01: Table Speed [mm/rotation]
…
```

`--private` writes, after the value of each private element, the creator of
its block (PS3.5 7.8.1) and the private dictionary's name for it, as
`--json` gives them in `privateCreator` and `privateName`. Without it the
table is unchanged. It is refused with `--json`, which has those fields
already, and with `-format dcmdump`.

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

### In dcmdump's format

```bash
go-dicom show ct.dcm -format dcmdump
```

```
# Dicom-File-Format

# Dicom-Meta-Information-Header
# Used TransferSyntax: Little Endian Explicit
(0002,0000) UL 192                                      #   4, 1 FileMetaInformationGroupLength
(0002,0001) OB 00\01                                    #   2, 1 FileMetaInformationVersion
(0002,0002) UI =CTImageStorage                          #  26, 1 MediaStorageSOPClassUID
…

# Dicom-Data-Set
# Used TransferSyntax: Little Endian Explicit
(0008,0005) CS [ISO_IR 100]                             #  10, 1 SpecificCharacterSet
(0008,0008) CS [ORIGINAL\PRIMARY\AXIAL]                 #  22, 3 ImageType
…
(0010,1002) SQ (Sequence with explicit length #=2)      #  72, 1 OtherPatientIDsSequence
  (fffe,e000) na (Item with explicit length #=2)          #  28, 1 Item
    (0010,0020) LO [ABCD1234]                               #   8, 1 PatientID
    (0010,0022) CS [TEXT]                                   #   4, 1 TypeOfPatientID
  (fffe,e00d) na (ItemDelimitationItem for re-encoding)   #   0, 0 ItemDelimitationItem
…
```

Each line is `(gggg,eeee) VR value # length, multiplicity Keyword`, with the
items of a sequence indented and the delimitation items as lines of their
own, as `dcmdump` prints them; a UID the dictionary knows is written as its
name after `=`. Long values are cut as `dcmdump` cuts them, and `-long` prints
them whole, as `dcmdump +L` does. On `CT_small.dcm` the output is the same as
`dcmdump`'s, and with `-long` the same as `dcmdump +L`'s. `-long` without
`-format dcmdump` is refused.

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

### A video

For an MPEG-2, H.264 or HEVC file, the table ends with what the video stream
holds, read with [video](../packages/video.md)'s `Probe`:

```
─────────────────────────────────────────────
Video stream:
Codec:           H.264 Main 1
Container:       TS
Size:            64x48
Chroma:          4:2:0, 8 bits
Frame rate:      25 fps (25/1)
Frames:          6 (6 pictures), 0.24 s
Random access:   2 frames
```

`--json` gives the same as a `video` object (see
[show --json](../show-json.md)); `--quiet` leaves it out.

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
