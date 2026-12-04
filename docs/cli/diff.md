# diff

Compares two DICOM files element by element, into sequences and items, and
prints what one file has that the other lacks and what both have with a
different VR or value. It prints nothing when the files are equal.

## When to use it

Use `diff` to see what a tool changed: what [anonymize](anonymize.md)
removed, what [modify](modify.md) set, what a PACS altered on the way back.
Its exit status answers "do these differ?" for a script.

It compares values as what they mean, not as bytes: the padding of a text,
the character set a text is in and the byte order of a number do not make
files differ. It does not compare pixels as images; Pixel Data is compared
as bytes (encapsulated Pixel Data fragment by fragment), so a file and its
losslessly compressed copy differ.

The closest tools are dcmtk's `dcmdump` run on both files and fed to
`diff(1)`, or pydicom's `Dataset` comparison in a script.

## Examples

### What anonymize changed

```bash
go-dicom diff ct.dcm ct-anon.dcm --ignore-meta --ignore-private
```

```
--- ct.dcm
+++ ct-anon.dcm
(0008,0005) Specific Character Set
- CS ISO_IR 100
+ CS ISO_IR 192
…
(0008,0201) Timezone Offset From UTC
- SH -0500
(0008,1010) Station Name
- SH CT01_OC0
+ SH
…
(0010,0010) Patient's Name
- PN CompressedSamples^CT1
+ PN
…
```

Each difference is the element's path and name, then the element in the
first file after `-` and in the second after `+`. An element only one file
has shows one line. Inside a sequence the path names each item:
`(0008,1140)[0]/(0008,1150)`.

### Leave out what you expect to differ

```bash
go-dicom diff ct.dcm ct-jane.dcm --ignore-meta --ignore SpecificCharacterSet
```

```
--- ct.dcm
+++ ct-jane.dcm
(0010,0010) Patient's Name
- PN CompressedSamples^CT1
+ PN Doe^Jane
```

`--ignore` takes a keyword or a tag (`(0010,0010)`, `0010,0010`,
`00100010`), repeated or separated by commas, and leaves the element out at
every depth. `--ignore-meta` leaves out the file meta group (0002), which any
writer changes (Implementation Class UID, Implementation Version Name).

### In a script

```bash
go-dicom diff -q ct.dcm scan.dcm && echo same
```

```
same
```

`-q` prints nothing; the exit status is the answer.

### As JSON

```bash
go-dicom diff ct.dcm ct-jane.dcm --json
```

```json
{
  "schemaVersion": 1,
  "a": "ct.dcm",
  "b": "ct-jane.dcm",
  "equal": false,
  …
  "differences": [
    …
    {
      "path": "(0010,0010)",
      "tag": "(0010,0010)",
      "keyword": "PatientName",
      "name": "Patient's Name",
      "kind": "changed",
      "differs": [
        "value"
      ],
      "a": {
        "vr": "PN",
        "value": "CompressedSamples^CT1",
        "length": 22
      },
      "b": {
        "vr": "PN",
        "value": "Doe^Jane",
        "length": 8
      }
    }
  ]
}
```

`kind` is `onlyInA`, `onlyInB` or `changed`. The document is printed whether
or not the files differ.

## Notes

- Exit status: 0 when the files are equal, 1 when they differ, 2 when the
  comparison could not be made (a file missing or not DICOM, or wrong
  arguments), as `diff(1)` does.
- Elements are matched by tag, and sequence items by position: an item
  inserted at the front makes every later item differ.
- A VR is compared only where both files state one; an implicit VR file
  states none.
- File Meta Information Group Length (0002,0000) is never compared.
- Bulk values are read in chunks and never held whole, so large files compare
  in little memory.

## See also

- [show](show.md), [anonymize](anonymize.md), [modify](modify.md)
- [Reading and writing files](../guides/reading-and-writing.md)
- [Examples](../examples.md)
