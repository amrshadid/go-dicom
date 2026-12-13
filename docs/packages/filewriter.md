# filewriter

Writes DICOM Part 10 files: the preamble, the File Meta group and the data set,
encoded in the transfer syntax the meta group names.

`import "github.com/amrshadid/go-dicom/filewriter"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter)

## When to use it

- Save a [`dataset.Dataset`](dataset.md): `WriteFile`, or
  `ElementsFromDataset` then `DICOMFileWriter`.
- Edit a file and write it back with everything you did not change as it was
  read, byte for byte: `WriteOptions.Preserve` and `MetaFromFile` (see
  [Preserve mode](#preserve-mode)).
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
| [`Write`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#Write), [`WriteFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#WriteFile) | A data set and its meta in one call, under a context; `WriteFile` replaces the file whole, through a temporary file renamed over it. |
| [`WriteOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#WriteOptions) | `Preserve`, `UnencodableText`, and `Source` for the values a data set left in its file. |
| [`MetaFromFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filewriter#MetaFromFile) | The meta to write a file back with: every element of its meta (`FileMetaInfo.OtherElements` for those with no field) and its preamble (`FileMetaInfo.Preamble`). |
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

## Preserve mode

`WriteOptions{Preserve: true}` writes a data set read from a file as the file
had it, except where it was changed: an element unchanged since it was read
([`dataelem.DataElement.Original`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.Original))
is written from the bytes read, under the VR the file wrote; each sequence and
item keeps its length form; text keeps the file's character set. Group lengths
are counted again, and a value of odd length is padded. `MetaFromFile` keeps
the file's meta and preamble. This is how `go-dicom modify` and `anonymize`
write.

```go
// Change one attribute of a file and write the rest as it was read.
package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

func main() {
	ctx := context.Background()
	in, out := os.Args[1], os.Args[2]
	df, err := filereader.ReadFile(ctx, in, filereader.ReadOptions{})
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()
	opts := filewriter.WriteOptions{Preserve: true}

	// Nothing changed: the same bytes.
	var same bytes.Buffer
	if err := filewriter.Write(ctx, &same, filewriter.MetaFromFile(df), ds, opts); err != nil {
		log.Fatal(err)
	}
	orig, _ := os.ReadFile(in)
	fmt.Println("unchanged, byte-identical:", bytes.Equal(same.Bytes(), orig))

	// One attribute changed: the meta names this writer, the rest is kept.
	if err := ds.SetStringByKeyword("PatientName", "Doe^Jane"); err != nil {
		log.Fatal(err)
	}
	meta := filewriter.MetaFromFile(df)
	meta.ImplementationClassUID, meta.ImplementationVersionName = "", ""
	if err := filewriter.WriteFile(ctx, out, meta, ds, opts); err != nil {
		log.Fatal(err)
	}
	cs, _ := ds.SourceEncoding()
	fmt.Println("read as", cs.TransferSyntaxUID, cs.CharacterSet)
}
```

On `CT_small.dcm` it prints `unchanged, byte-identical: true` and
`read as 1.2.840.10008.1.2.1 [ISO_IR 100]`, and `go-dicom diff` finds the
output differs from the input only in Patient's Name and the two
implementation elements of the meta. Clearing them lets the writer name
itself, as PS3.10 7.1 asks of a file a program changed.

Bytes are kept only in the transfer syntax the data set was read in
(`Dataset.SourceEncoding`): written in another syntax, or built in memory, a
data set is written as without `Preserve`. A structure the reader had to
repair (implicit VR elements in an explicit VR data set, an element cut short)
is written conformant. Over pydicom's 78 corpus files, written back with
nothing changed, 66 are byte-identical;
[CONFORMANCE.md §8.3](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#83-writing)
gives the reason for each of the other 12.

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
- `WriteFile` writes to a temporary file in the same directory and renames it
  over the path once it is complete and synced: a failed or canceled write
  leaves the file that was there and no temporary file. A file written over
  keeps its permission; a new one is 0644, less the umask. `Write` and
  `WriteFile` stop when their context is done, and stream a value held as a
  `dataelem.ValueSource`, so a value larger than memory can be written.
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
