# filewriter

Writes DICOM Part 10 files: the preamble, the File Meta group and the data set,
encoded in the transfer syntax the meta group names.

`import "github.com/amrshadid/go-dicom/filewriter"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter)

## When to use it

- Save a [`dataset.Dataset`](dataset.md): `ElementsFromDataset`, then
  `DICOMFileWriter`.
- Write back a data set read with `SkipBulkData` without loading its pixels:
  the skipped values are copied from the source file (`SetValueSource`).
- Put a Part 10 header in front of a data set that is already encoded, such as
  one received over the network (`EncodeFileHeader`).

Reading is [filereader](filereader.md). Writing a DICOMDIR is
[fileset](fileset.md). Changing pixel encoding before writing is
`dataset.Dataset.Transcode` or `DecompressInPlace`.

## Key types and functions

| Name | What it is for |
|---|---|
| [`NewDICOMFileWriter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#NewDICOMFileWriter), [`DICOMFileWriter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#DICOMFileWriter) | The writer for a whole file: meta group, elements, `Write`. |
| [`DICOMFileWriter.SetFileMetaInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#DICOMFileWriter.SetFileMetaInfo), [`FileMetaInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#FileMetaInfo) | The SOP Class and Instance UID and the transfer syntax to write. |
| [`ElementsFromDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#ElementsFromDataset) | Turn a data set into elements to write, sequences included, each with a resolved VR. |
| [`DICOMFileWriter.AddDataElements`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#DICOMFileWriter.AddDataElements), [`Write`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#DICOMFileWriter.Write) | Queue the elements, then write the file. |
| [`StorageTransferSyntax`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#StorageTransferSyntax) | The syntax to store a data set in: Explicit VR Little Endian for native data, the arrival syntax for compressed. |
| [`DICOMFileWriter.SetValueSource`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#DICOMFileWriter.SetValueSource) | The file the values left in it are copied from. |
| [`EncodeFileHeader`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#EncodeFileHeader) | Preamble, `DICM` and meta group as bytes, for a data set already encoded. |
| [`DataElement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#DataElement) | An element to write: bytes, nested `Items`, an `InFile` reference or a `Stream`. |
| [`SetValidationMode`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#SetValidationMode), [`ValidationMode`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#ValidationMode) | How much the writer checks: none, warn (default) or strict. |

## Example

```go
// Read a file, change one attribute and write it back as a new Part 10 file.
package main

import (
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

func main() {
	in, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer in.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(in))
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()
	if err := ds.SetStringByKeyword("PatientID", "ANON-0001"); err != nil {
		log.Fatal(err)
	}

	out, err := os.Create(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(out))
	w.SetFileMetaInfo(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    ds.GetStringByKeyword("SOPClassUID"),
		MediaStorageSOPInstanceUID: ds.GetStringByKeyword("SOPInstanceUID"),
		TransferSyntaxUID:          filewriter.StorageTransferSyntax(ds),
	})
	if err := w.AddDataElements(filewriter.ElementsFromDataset(ds)); err != nil {
		log.Fatal(err)
	}
	if err := w.Write(); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
}
```

Run as `go run . CT_small.dcm out.dcm`; reading `out.dcm` back gives the same
data set with the new Patient ID.

## Notes

- `ElementsFromDataset` is the conversion to use. A hand-written one that copies
  `Value` and ignores `Items` writes sequences with no items and no error.
- The values of a data set are held little endian whatever the source; the
  writer encodes them in the syntax `FileMetaInfo.TransferSyntaxUID` names.
  Explicit VR Little Endian, Implicit VR Little Endian, Explicit VR Big Endian
  and Deflated are written; compressed pixel data is written as it is held.
- Text held as Go text is written in the character set its Specific Character
  Set scope declares. Text that set cannot hold is handled as
  [`WriteOptions.UnencodableText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#WriteOptions)
  says (pass it to `ElementsFromDatasetWithOptions`): `UpgradeToUTF8`, the
  default, re-declares the scope `ISO_IR 192` and writes all its text in
  UTF-8, with a warning; `Replace` keeps the declaration and writes `?` for
  each such character; `Fail` refuses the data set.
- `FileMetaInformationVersion` defaults to `00 01`. How sequences, items and
  encapsulated pixel data are written is in
  [CONFORMANCE.md §8.3](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#83-writing).
- `NewDICOMFileWriter` takes a [`filebase.Writer`](filebase.md); wrap an
  `*os.File` with `filebase.NewFileWriter`. Close the file yourself after
  `Write`.

> [!NOTE]
> `DCMFileWriter` (preamble, prefix, meta and elements written step by step) and
> the `…WithCharset`, `…WithWaveforms` and `…WithValidation` wrappers are older
> layers. `DICOMFileWriter` with `ElementsFromDataset` covers what they do for
> a data set.

## See also

[filereader](filereader.md) · [dataset](dataset.md) · [filebase](filebase.md) ·
[fileset](fileset.md) · [Reading and writing](../guides/reading-and-writing.md) ·
[Examples](../examples.md)
