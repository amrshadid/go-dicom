# video

Reads the video DICOM holds as Pixel Data (MPEG-2, MPEG-4 AVC/H.264,
HEVC/H.265; PS3.5 8.2.5 to 8.2.11): what the stream holds, and the stream
rewritten as MP4 or a bare elementary stream, without decoding a picture.

`import "github.com/amrshadid/go-dicom/video"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/video)

## When to use it

- You have a video instance and want to know what its stream is: codec,
  profile and level, size, frame rate, frames, random-access points, audio.
  `Probe` the stream `dataset.Dataset.VideoStream` gives.
- You want to hand the stream to a player or a browser: `RemuxMP4` for
  `video/mp4`, `WriteElementaryStream` for `video/H265` or an MPEG-2
  elementary stream. [dicomweb](dicomweb.md) does this for you when a client
  asks for a video media type.
- You want to know whether the attributes of an instance agree with its
  stream: [validate](validate.md) checks that by itself (`validate.Video`).

The Pixel Data of a video is one stream for all frames, cut into fragments
with no regard to frames (PS3.5 A.4.5 to A.4.10). A single frame cannot be
read from it; the stream is read whole, as one `io.ReaderAt` that joins the
fragments where they lie.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Probe`](https://pkg.go.dev/github.com/amrshadid/go-dicom/video#Probe), [`Info`](https://pkg.go.dev/github.com/amrshadid/go-dicom/video#Info) | Read the whole stream and say what it holds. |
| [`MediaType`](https://pkg.go.dev/github.com/amrshadid/go-dicom/video#MediaType) | The media type PS3.18 Table 8.7.3-5 gives a video syntax: `video/mpeg`, `video/mp4`, `video/H265`. |
| [`RemuxMP4`](https://pkg.go.dev/github.com/amrshadid/go-dicom/video#RemuxMP4) | H.264 or H.265 from a transport stream, program stream or bare stream into a fragmented MP4, every NAL unit byte for byte. |
| [`WriteElementaryStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/video#WriteElementaryStream) | The bare stream: Annex B for H.264 and H.265, start codes for MPEG-2. |
| `dataset.Dataset.VideoStream`, `VideoStreamIn`, `filereader.DICOMFile.VideoStream` | The stream of an instance, held or left in its file. |

## Example

```go
// Print what the video of an instance holds, and write it out as MP4.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/video"
)

func main() {
	f, err := os.Open(os.Args[1]) // an instance in an H.264 or H.265 syntax
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
		filereader.ReadOptions{SkipBulkData: true}) // the stream stays in the file
	if err != nil {
		log.Fatal(err)
	}
	src, size, err := df.VideoStream(f)
	if err != nil {
		log.Fatal(err)
	}
	info, err := video.Probe(src, size)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(info) // H.264 High 4.1, 1920x1080, 25 fps, 250 frames (TS)

	out, err := os.Create("video.mp4")
	if err != nil {
		log.Fatal(err)
	}
	defer out.Close()
	if err := video.RemuxMP4(out, src, size); err != nil {
		log.Fatal(err)
	}
}
```

## Notes

- Frames are counted as a decoder outputs them: two fields of a pair are
  one frame, as Number of Frames and Frame Time count them (PS3.5 Table
  8-5). The counts, sizes, rates and frame types agree with ffprobe on a
  matrix of streams ffmpeg writes (MPEG-1, MPEG-2 progressive and
  interlaced, H.264 progressive, MBAFF and intra, H.265 Main and Main 10,
  in ES, PS, TS and MP4).
- A stereo H.264 stream (MVC, .105 and .106) is read for its base view; the
  NAL units of the second view are counted (`DependentViewUnits`) and kept
  byte for byte by the remux.
- MPEG-2 has no MP4 form here: `RemuxMP4` returns `ErrNoRemux`, and the
  stream is served as `video/mpeg`, as PS3.18 says.
- Memory is bounded by the largest NAL unit, sample or table, not by the
  stream; every length a stream declares is checked against what remains.
- This package decodes no picture. MPEG-2 frames and the intra frames of
  H.264 and HEVC are decoded by `dataset.DecodeVideo` and
  `dataset.VideoFrames` through `compress.VideoDecoderFor`; H.264 and HEVC
  inter frames only through a decoder registered with
  `compress.RegisterVideoDecoder`. An H.264 or HEVC frame that is not
  decoded is told by `ErrInterFrame`, an
  `*InterFrameError` naming the nearest frames that decode: the frames whose
  every picture is intra coded, so not the pair of an IDR field and a P
  field, which `Info.IntraFrames` lists since it decodes without other
  frames. Its `Coding` says "a P", "a B" or "an SP": an SP picture of the
  Extended profile is predicted like a P picture, and `Switching` marks
  it.

## See also

[dataset](dataset.md) · [filereader](filereader.md) · [dicomweb](dicomweb.md) ·
[validate](validate.md) · [encaps](encaps.md)
