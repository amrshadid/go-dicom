# encaps

Parses encapsulated Pixel Data (PS3.5 A.4), the item sequence compressed frames
are stored in, and groups its fragments into frames.

`import "github.com/amrshadid/go-dicom/encaps"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps)

## When to use it

- You hold the value of an encapsulated Pixel Data element and want its
  frames as codestreams: `NewParser(...).ParseEncapsulatedData`, then `Frames`.
- You know where the items lie in a file and want each frame's byte ranges
  without reading the value: `FrameRanges`.

Most programs need neither. `filereader.DICOMFile.FrameReader` reads one frame
from a file, and the [dataset](dataset.md) methods decode frames. Building an
encapsulated value from frames is [compress](compress.md)'s
`EncapsulateFrames`.

## Key types and functions

| Name | What it is for |
|---|---|
| [`NewParser`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#NewParser), [`Parser`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Parser) | Read an encapsulated value: offset table and fragments. |
| [`Frames`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Frames) | Group fragments into frames: by the offset table, one each, all in one, or by end-of-image markers. |
| [`FrameRanges`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#FrameRanges), [`Range`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Range) | The same grouping as byte ranges in a file, using the Extended Offset Table when there is one. |
| [`ItemRanges`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#ItemRanges) | The items of a value left in a file, each as a byte range, read item header by item header. |
| [`Join`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Join), [`Joined`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Joined) | Several ranges read as one `io.ReaderAt`, nothing copied: the fragments of a video read as its one stream. |
| [`GetStatistics`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#GetStatistics), [`Statistics`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Statistics) | Fragment and frame counts, sizes, whether there is an offset table. |
| [`NewExtractor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#NewExtractor), [`Extractor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Extractor) | One frame by index. |
| [`NewValidator`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#NewValidator), [`Validator`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#Validator) | Check the structure of parsed data. |
| [`NewReframer`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps#NewReframer) | Regroup fragments to a different frame count. |

## Example

```go
// Split the encapsulated Pixel Data of a compressed file into its frames.
package main

import (
	"bytes"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

func main() {
	f, err := os.Open(os.Args[1]) // a file in a compressed transfer syntax
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()
	value, err := ds.RawPixelData() // the items, as stored
	if err != nil {
		log.Fatal(err)
	}

	encData, err := encaps.NewParser(bytes.NewReader(value), true).ParseEncapsulatedData()
	if err != nil {
		log.Fatal(err)
	}
	stats := encaps.GetStatistics(encData)
	fmt.Println("fragments:", stats.FragmentCount, "offset table:", stats.HasBasicOffsetTable)

	info, err := ds.GetPixelDataInfo()
	if err != nil {
		log.Fatal(err)
	}
	frames, err := encaps.Frames(encData, info.NumberOfFrames)
	if err != nil {
		log.Fatal(err)
	}
	for i, fr := range frames {
		fmt.Printf("frame %d: %d bytes, starts % X\n", i+1, len(fr), fr[:4])
	}
}
```

On `SC_rgb_rle_2frame.dcm` it prints `fragments: 2 offset table: true` and two
RLE frames of 664 bytes; on `JPEG2000.dcm` one frame that starts `FF 4F FF 51`.

## Notes

- `Frames` refuses a layout it cannot split by its rules rather than guessing:
  a decoder given half a frame fails later with nothing to say why.
- A `Parser` is for one value and one goroutine. Extractors and validators
  keep no state.
- Errors from the parser are `*errors.EncapsulationError`; see
  [errors](errors.md).

> [!TIP]
> `NewParser`'s second argument is the byte order. Encapsulated Pixel Data is
> only defined for little endian transfer syntaxes, so it is `true`.

## See also

[compress](compress.md) · [filereader](filereader.md) · [dataset](dataset.md) ·
[Pixel data](../guides/pixel-data.md)
