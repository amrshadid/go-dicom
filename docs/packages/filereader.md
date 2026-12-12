# filereader

Reads DICOM files: the preamble, the File Meta group and the data set, in any
of the native transfer syntaxes or a compressed one, from a file or a stream.
It returns the elements as the file holds them, and builds a
[`dataset.Dataset`](dataset.md) from them on request.

`import "github.com/amrshadid/go-dicom/filereader"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader)

## When to use it

- Open a file and get a data set: `ReadDICOMFile`, then `GetDataset`.
- Read files you do not trust, with bounds: `ReadDICOMFileWithOptions` and
  `ReadOptions` (`MaxValueLength`, `MaxHeaderBytes`, `SkipBulkData`).
- Read the header of a large image and leave its pixels on disk, then read one
  frame at a time (`FrameRanges`, `FrameReader`), or change attributes and write
  the file back without loading the pixels (`GetDatasetWithValuesInFile` with
  [filewriter](filewriter.md)'s `SetValueSource`).
- Read a header of a million per-frame items element by element (`Visit`).

A program that only indexes or lists attributes can use
[filereader/attributes](filereader-attributes.md): the same parser and types,
without linking the codecs. Writing is [filewriter](filewriter.md).

```mermaid
flowchart LR
    SRC["os.File or any io.ReadSeeker"] --> FB["filebase.NewFileReader"]
    FB --> RD["ReadDICOMFile / ReadDICOMFileWithOptions"]
    RD --> DF["DICOMFile: FileMetaInfo, DataElements, Warnings"]
    DF -- "GetDataset()" --> DS["dataset.Dataset"]
    DF -- "FrameReader(file)" --> FRM["one frame at a time"]
    DF -- "GetDatasetWithValuesInFile()" --> DSV["Dataset with ValueInFile"] --> FW["filewriter + SetValueSource"]
```

## Key types and functions

| Name | What it is for |
|---|---|
| [`ReadDICOMFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ReadDICOMFile) | Read a whole file into a `DICOMFile`. |
| [`ReadDICOMFileWithOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ReadDICOMFileWithOptions), [`ReadOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ReadOptions) | The same, with bulk data skipped, values and header bounded, a logger of its own, or a `Visit` callback. |
| [`DICOMFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile) | What was read: `FileMetaInfo`, `DataElements`, `Warnings`, `Truncated`, `Overrun`, `TagOrderViolations`. |
| [`DICOMFile.GetDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile.GetDataset) | Build a `dataset.Dataset`, sequences included, text decoded to UTF-8. |
| [`DICOMFile.GetDatasetWithValuesInFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile.GetDatasetWithValuesInFile), [`GetDatasetWithValuesIn`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile.GetDatasetWithValuesIn) | A data set whose skipped values are references into the file, for writing back without loading them. |
| [`DICOMFile.FrameRanges`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile.FrameRanges) | Where each frame of Pixel Data lies in the file. |
| [`DICOMFile.FrameReader`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile.FrameReader), [`FrameReader`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#FrameReader) | Read one frame, or a band of rows, from the file; a `dataset.FrameReader`. |
| [`DICOMFile.LayoutOf`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile.LayoutOf), [`NativeFrame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#NativeFrame), [`FrameLayout`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#FrameLayout) | For an archive with its own index of byte ranges: what to read for a native frame and how to turn it into what `ReadFrame` gives (big endian reversed, a packed 1-bit frame moved to bit 0, deflated offsets counted in the inflated data set). `FrameReader` is built on them. |
| [`FileMetaInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#FileMetaInfo) | The File Meta group: SOP Class and Instance UID, transfer syntax, implementation. |
| [`DataElementValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DataElementValue) | One element as read: tag, VR, bytes, position in the file. |
| [`Visit`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#Visit), [`VisitAction`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#VisitAction), [`ErrStopVisit`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ErrStopVisit) | See each element as it is read and keep or discard it. |
| [`DICOMFile.VideoStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DICOMFile.VideoStream) | The video bitstream of a file read with `SkipBulkData`, read where it lies; see [video](video.md). |
| [`ErrValueTooLong`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ErrValueTooLong), [`ErrHeaderTooLarge`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ErrHeaderTooLarge), [`ErrTruncated`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ErrTruncated) | Errors to test with `errors.Is`. |
| [`ErrorKind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ErrorKind), [`ReadErrorKind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#ReadErrorKind) | What went wrong, as one of a fixed set, without parsing an error's text. |
| [`TextEncodings`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#TextEncodings), [`DecodeText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/filereader#DecodeText) | Decode the text of raw elements, as `GetDataset` does. |

## Example

```go
// Read a file's header without its pixel data, then find where each frame lies.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

func main() {
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()

	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{
		SkipBulkData:   true,    // leave Pixel Data in the file
		MaxValueLength: 1 << 20, // refuse any other value over 1 MiB
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Transfer syntax:", df.FileMetaInfo.TransferSyntaxUID)
	fmt.Println("Elements:", len(df.DataElements), "warnings:", len(df.Warnings))

	ds := df.GetDataset() // text decoded to UTF-8; skipped values are absent
	fmt.Println("Patient:", ds.GetStringByKeyword("PatientName"))

	frames, err := df.FrameRanges(f) // byte ranges of each frame in the file
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Frames:", len(frames), "first at offset", frames[0][0].Offset)
}
```

On `CT_small.dcm` it prints the transfer syntax `1.2.840.10008.1.2.1`, 258
elements, the patient name and `Frames: 1 first at offset 6300`.

## Notes

- A file without the preamble and meta group is read as a raw data set
  (`DICOMFile.HasPreamble` is false), its encoding judged from its first
  element: Implicit VR Little Endian, or Explicit VR in either byte order. A deflated data
  set is inflated, bounded by `MaxInflatedDatasetSize` (256 MiB) and 1000 times
  its compressed size; from a source that can seek it is counted before it
  is held, so one past the bound costs no memory to refuse.
- Problems that do not stop the read are collected, not returned:
  `Warnings`, and the flags `Truncated` and `Overrun`. Check them when the input
  matters.
- `ReadOptions.Logger` sends everything a read logs, including the validation
  `GetDataset` runs later, to that logger alone; `slog.New(slog.DiscardHandler)`
  silences it. Log lines name tags and offsets, never values.
- A `DICOMFile` is not safe for concurrent use while it is being read; read
  each file on its own goroutine.
- The enforced limits are listed in [CONFORMANCE.md §7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#7-security-and-enforced-limits);
  truncated files in [§8.4](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#84-truncated-files).

> [!WARNING]
> Without `MaxValueLength` or `MaxHeaderBytes` a read holds whatever the file
> declares, up to the bytes it actually has. Set them when the file comes from a
> peer or an upload.

> [!NOTE]
> `DCMFileReader`, `NewDCMFileReader` and its `RegisterHook` are the older,
> step-by-step reader. `ReadDICOMFile` does not go through them; new code has
> no reason to.

## See also

[filereader/attributes](filereader-attributes.md) · [dataset](dataset.md) ·
[filewriter](filewriter.md) · [filebase](filebase.md) · [charset](charset.md) ·
[Reading and writing](../guides/reading-and-writing.md) ·
[Pixel data](../guides/pixel-data.md) · [Examples](../examples.md)
