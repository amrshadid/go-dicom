# extract

Write the PDF, CDA, STL, OBJ or MTL that an encapsulated document instance
holds.

```
go-dicom extract [options] <file.dcm>
```

The document is cut to its Encapsulated Document Length (0042,0015), so the
file written is the bytes that went in, with no pad byte. A file without that
attribute is written as it is stored; one pad byte is removed only where the
format itself shows the end of the document (a PDF whose last line is `%%EOF`,
a CDA whose last tag closes `ClinicalDocument`), and the report says the length
is not known otherwise.

| Option | |
|---|---|
| `-o <file>` | The file to write. Default: the input's name with the extension of the document: `.pdf`, `.xml`, `.stl`, `.obj` or `.mtl`. |
| `-f` | Overwrite the output when it exists. |

## Example

```bash
go-dicom create -title Discharge report.pdf report.dcm
mv report.pdf original.pdf
go-dicom extract report.dcm
go-dicom extract report.dcm
```

```
Wrote report.dcm: an Encapsulated PDF, 1.2.840.10008.1.2.1
Wrote report.pdf: an Encapsulated PDF titled "Discharge", 36 bytes
Error: extract: report.pdf exists; give -f to overwrite it
```

An instance that is not one of the five encapsulated document classes is
refused, with its SOP class. A length that is longer than the value, or a MIME
type that is not the kind's, is reported as a warning and the value written as
stored.

This is the library's [encapdoc](../packages/encapdoc.md) `Extract`. It reads
what DCMTK's `dcmencap` (`pdf2dcm`, `cda2dcm`, `stl2dcm`) writes and writes
what `dcmdecap` (`dcm2pdf`, `dcm2cda`) reads.

## See also

[create](create.md) · [encapdoc](../packages/encapdoc.md)
