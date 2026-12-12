# dataset

A data set in memory: the elements of one DICOM object, keyed by tag, with
sequences of nested data sets, and the operations that work on the whole object:
reading and changing attributes, decoding, rendering and compressing its pixels,
transcoding, and the DICOM JSON and XML forms.

`import "github.com/amrshadid/go-dicom/dataset"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset)

## When to use it

- You have read a file with [filereader](filereader.md) and want its attributes
  or its pixels: `df.GetDataset()` returns a `*dataset.Dataset`.
- You build an object in code to write with [filewriter](filewriter.md) or send
  with [network](network.md) or [dicomweb](dicomweb.md). Every one of those
  takes and returns a `*Dataset`.
- You want pixels as numbers (`PixelArrayInterpreted`), as a picture
  (`RenderFrame`), decompressed (`DecompressInPlace`), compressed
  (`Compress…InPlace`, `PixelEncoderFor`) or in another transfer syntax
  (`Transcode`).

Use [filereader/attributes](filereader-attributes.md) instead when a program only
lists attributes and should not link the pixel codecs. The element type itself
is in [dataelem](dataelem.md); a sequence's container is
[sequence](sequence.md).

```mermaid
flowchart LR
    FR["filereader: DICOMFile"] -- "GetDataset()" --> DS
    subgraph dataset
      DS["Dataset"] -- "Get(tag)" --> DE["dataelem.DataElement"]
      DE -- "VR SQ: Value" --> SEQ["sequence.Sequence"]
      SEQ -- "items" --> ITEM["*Dataset (item)"]
    end
    DS -- "ElementsFromDataset()" --> FW["filewriter: DICOMFileWriter"]
    DS -- "Store(ctx, ds)" --> NET["network: SCU"]
    DS -- "RenderFrame()" --> IMG["image.Image"]
    DS -- "Compress…InPlace / DecompressInPlace" --> CMP["compress codecs"]
```

## Key types and functions

| Name | What it is for |
|---|---|
| **Attributes** | |
| [`Dataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset) | The elements of one object (or one sequence item), in insertion order, indexed by tag. |
| [`NewDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#NewDataset) | An empty data set to fill in code. |
| [`Dataset.GetStringByKeyword`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.GetStringByKeyword) | A text value by keyword, padding trimmed; `""` when absent. |
| [`Dataset.Get`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Get) | The element for a tag, and whether it is there. |
| [`Dataset.Text`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Text), [`TextOrEmpty`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.TextOrEmpty) | A text value by tag, padding removed, whatever Go form it is held in; `Text` also says whether there is one. |
| [`Dataset.Values`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Values) | The values of a multi-valued text element, split at the backslash: `["ORIGINAL" "PRIMARY" "AXIAL"]`. |
| [`Dataset.Uint`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Uint) | An unsigned number: a US, a UL, or the number an IS gives. |
| [`Dataset.Floats`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Floats), [`Ints`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Ints) | The numbers of an element of any numeric VR, text (DS, IS) or binary (FL, FD, US, UL, SS, SL); nil for no value or one that is not a number. |
| [`Dataset.Items`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Items), [`FirstItem`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.FirstItem) | The items of a sequence as `*Dataset`, or the first one. |
| [`FrameGroup`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#FrameGroup) | The functional group macro of a frame of an enhanced image: the frame's own item, else the shared one (PS3.3 C.7.6.16). |
| [`Dataset.Add`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Add), [`AddByKeyword`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.AddByKeyword) | Add or replace an element with the VR you give. |
| [`Dataset.SetStringByKeyword`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.SetStringByKeyword) | Change the value of an element that is already there. |
| [`Dataset.RemoveByKeyword`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RemoveByKeyword), [`Remove`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Remove) | Delete an element. |
| [`Dataset.GetSequence`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.GetSequence), [`AddSequence`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.AddSequence) | Read or add a sequence; its items are `*Dataset`. |
| [`Dataset.SetSequence`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.SetSequence), [`CodeItem`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#CodeItem) | Set a sequence from items you built, replacing one that is there; the item of a Code Sequence for a [`codes.Code`](codes.md), with the value in Code Value, Long Code Value or URN Code Value as PS3.3 8.8 says. |
| [`CodeValueOf`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#CodeValueOf) | The code value of a Code Sequence item, from whichever of the three attributes holds it. |
| [`CodeOf`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#CodeOf) | The [`codes.Code`](codes.md) a Code Sequence item holds: the inverse of `CodeItem`. |
| [`Dataset.ForEach`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.ForEach), [`IterAll`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.IterAll) | Visit the top-level elements, or every element at every depth. |
| [`Dataset.Clone`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Clone) | A deep copy, sequences included. |
| [`CloneElement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#CloneElement) | A deep copy of one element, items and all, for a writer that carries attributes between data sets. |
| [`Diff`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Diff), [`Difference`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Difference) | Where two data sets differ, into sequences and items, values left in the file included; what `go-dicom diff` prints. |
| [`Dataset.SourceEncoding`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.SourceEncoding), [`IsModified`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.IsModified) | The transfer syntax and character set the data set was read in, and whether an element changed since; what preserve mode writes from ([filewriter](filewriter.md#preserve-mode)). |
| [`ParsePath`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#ParsePath), [`FormatPath`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#FormatPath) | The path syntax of `go-dicom modify`: `ReferencedSeriesSequence[0].SeriesInstanceUID`. |
| **Pixels** | |
| [`Dataset.GetPixelDataInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.GetPixelDataInfo) | Rows, Columns, bits, samples, frames, rescale, as one struct. |
| [`Dataset.PixelArrayInterpreted`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.PixelArrayInterpreted) | Samples as `[frame][row][column]`, signed when Pixel Representation says so. |
| [`Dataset.RenderFrame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RenderFrame), [`RenderOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#RenderOptions) | One frame as an 8-bit `image.Image`, through the Modality, VOI and Presentation LUTs. Float and Double Float Pixel Data are drawn too: with no window over the range one Real World Value Mapping declares, else over their values' range; NaN, infinities and padding values are left out of it and drawn at `RenderOptions.NotANumber`. `RenderOptions.Range` gives the range for an image with no window. Samples of any whole number of bytes up to 8 are read, the retired photometrics of PS 3.3-1998 (HSV, ARGB, CMYK, YBR_PARTIAL_422) are drawn by that edition, a Presentation LUT Shape of LIN OD through the Grayscale Standard Display Function, and `RenderOptions.ICCAbstract` and `ICCDeviceLink` apply abstract and device link profiles; `RenderOptions.Warn` is told what was drawn otherwise than the data set says. |
| [`Dataset.ValueRange`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.ValueRange) | The range a grayscale image with no window is drawn over, from its own pixels or a `FrameReader`: give it as `RenderOptions.Range` to draw an image a frame at a time on one scale. |
| [`Dataset.VOIChoices`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.VOIChoices), [`VOIChoice`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#VOIChoice), [`Dataset.WindowingParameters`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.WindowingParameters) | Every window and VOI LUT a frame offers (PS3.3 C.11.2), with its explanation, to render with one through `RenderOptions.VOI`; the first window with its fraction and function, and whether there is one at all (`GetWindowingParameters` answers 40/400 when there is none). |
| [`Dataset.DecompressInPlace`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.DecompressInPlace) | Replace encapsulated Pixel Data with native samples, and fix the attributes that describe them. |
| [`Dataset.RecompressRedactingRegionsWith`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RecompressRedactingRegionsWith) | Fill regions in every frame and code each frame again in its own lossless syntax, a frame at a time, so the image keeps its compression; a lossy or uncoded syntax is left native and `false` returned. Pixels left in the file are coded as they are written, to the same bytes. |
| [`Dataset.FloatFrame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.FloatFrame), [`SetFloatPixelData32`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.SetFloatPixelData32), [`SetFloatPixelData64`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.SetFloatPixelData64), [`FloatPixelBits`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.FloatPixelBits) | Float Pixel Data (7FE0,0008) and Double Float Pixel Data (7FE0,0009), native only: one frame as float64, or the frames set from float32 or float64 values with Bits Allocated and Number of Frames (Bits Stored, High Bit and Pixel Representation, which describe Pixel Data, are removed). NaN, infinities and denormals survive exactly. `PixelArray` and `PixelArrayBySample` give them as `float32` and `float64` arrays. |
| [`Dataset.StoredValues`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.StoredValues), [`RealWorldValues`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RealWorldValues) | A frame's stored values as numbers (integers with Bits Stored and their sign, floats as they are), and the real world values one of its mapping items gives them, NaN where a value has none; integer and floating point images alike. |
| [`Dataset.Overlays`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Overlays), [`OverlayPlane`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.OverlayPlane), [`Overlay`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Overlay), [`OverlayOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#OverlayOptions) | The overlay planes (PS3.3 C.9, groups 6000 to 601E), embedded ones included: each listed with its origin and frames, one frame's plane as an `*image.Alpha` mask, and `RenderOptions.Overlays` to burn them into a rendered picture. The bits are pydicom's `overlay_array` and the drawn pixels DCMTK's. |
| [`MaskSubtraction`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#MaskSubtraction), [`MaskShiftRegion`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#MaskShiftRegion) | The mask subtraction of an XA or XRF image (PS3.3 C.7.6.10): AVG_SUB, TID or REV_TID, with contrast frame averaging and a sub-pixel shift, whole or by region, through `RenderOptions.Subtraction`. The mask is subtracted after the Modality LUT and before the VOI LUT. |
| [`Dataset.AnnotatePicture`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.AnnotatePicture), [`Annotation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Annotation), [`AnnotationReport`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#AnnotationReport) | Patient and technique text burned into the corners of a picture, as DICOMweb's annotation parameter asks (PS3.18 8.3.5.1.1): through `RenderOptions.Annotate`, or into a picture already resized. The report says what did not fit and which characters had no glyph. |
| [`RealWorldValueMapping`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#RealWorldValueMapping), [`Dataset.RealWorldValueMappings`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RealWorldValueMappings), [`ReferencedRealWorldValueMappings`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.ReferencedRealWorldValueMappings), [`MappingItem`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#RealWorldValueMapping.MappingItem) | The Real World Value Mapping macro (PS3.3 C.7.6.16.2.11) read from a frame (its own group, the shared one, the top level) and written back; `Apply` gives the real world value of a stored one. |
| [`PackBits`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#PackBits), [`UnpackFrameBits`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#UnpackFrameBits) | 1-bit frames (segmentations, overlays) packed into native Pixel Data as one run of bits across frames (PS3.5 8.1.1), and one frame read back. |
| [`PixelEncoderFor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#PixelEncoderFor), [`PixelEncoders`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#PixelEncoders) | The coder for a target transfer syntax, and the list of syntaxes written here. |
| [`Dataset.Transcode`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Transcode), [`TranscodeOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#TranscodeOptions) | A copy in another transfer syntax; lossy only when the options allow it. Pixels decoded from a lossy syntax are marked lossy. |
| [`Dataset.MarkLossyCompression`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.MarkLossyCompression) | Lossy Image Compression `01` and the syntax's method, for pixel data that has been through a lossy syntax (PS3.3 C.7.6.1.1.5). |
| [`FrameReader`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#FrameReader), [`Dataset.RenderFramesFrom`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RenderFramesFrom) | Render frames read one at a time from the file, without the Pixel Data in memory. |
| [`Dataset.TranscodeContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.TranscodeContext), [`DecompressInPlaceContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.DecompressInPlaceContext), [`PixelEncoder.EncodeInPlaceContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#PixelEncoder.EncodeInPlaceContext) | The same under a context: a decode or coding stops when it is done, inside the frame at its codec's grain, the data set unchanged. |
| [`Dataset.DecodeFrameContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.DecodeFrameContext), [`DecodedPixelDataContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.DecodedPixelDataContext), [`RenderFrameContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RenderFrameContext), [`RenderEachFrameContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RenderEachFrameContext), [`RenderFramesFromContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RenderFramesFromContext) | Decoding and rendering under a context, given to each frame's decoder: a server passes the request's, so a client that goes away stops a large frame's decode. |
| **Waveforms** | |
| [`Dataset.VideoStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.VideoStream), [`VideoStreamIn`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.VideoStreamIn), [`ErrNotVideo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#ErrNotVideo) | The video bitstream of an MPEG-2, H.264 or H.265 instance, its fragments joined as one reader, for [video](video.md). |
| [`Dataset.DecodeVideo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.DecodeVideo), [`OpenVideoFrames`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.OpenVideoFrames), [`VideoFrames`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#VideoFrames) | The decoded frames of a video, one at a time: RGB for YBR_PARTIAL_420, as the data set says once decoded (PS3.5 8.2.7, note), or luma for MONOCHROME2. `VideoFrames` is a `FrameReader` that decodes the stream once for frames read in order, with `Dataset` describing them; `DecodedPixelData`, `DecompressInPlace` and the renderer use the same decoder. MPEG-2, H.264 and HEVC are decoded here, or through a decoder `compress.RegisterVideoDecoder` registers; a frame the decoder leaves undecoded, such as one predicted from a frame the stream does not hold, reads as an error that is `video.ErrInterFrame`, and the frames after it still read. |
| [`Dataset.ReadWaveforms`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.ReadWaveforms), [`SetWaveforms`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.SetWaveforms) | The Waveform Sequence as [waveforms](waveforms.md) multiplex groups, every sample format. |
| [`NewWaveformInstance`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#NewWaveformInstance) | An instance of one of the 16 Waveform Storage IODs, held to the IOD's limits. |
| **Other forms** | |
| [`Dataset.ToDICOMJSON`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.ToDICOMJSON), [`FromDICOMJSON`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.FromDICOMJSON) | The DICOM JSON Model of PS3.18 Annex F. |
| [`Dataset.ToDICOMXML`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.ToDICOMXML), [`FromDICOMXML`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.FromDICOMXML) | The Native DICOM Model of PS3.19. |

## Example

```go
// Read attributes, walk a sequence, change a value and look at the pixels.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

func main() {
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()

	// Text by keyword; a missing attribute reads as "".
	fmt.Println("Patient:", ds.GetStringByKeyword("PatientName"))
	// By tag: the element, its VR and its value as bytes.
	if elem, ok := ds.Get(tag.New(0x0028, 0x0010)); ok {
		b, _ := elem.Bytes()
		fmt.Println("Rows element:", elem.GetVR(), b)
	}

	// A sequence holds *dataset.Dataset items.
	if seq, err := ds.GetSequence(ds.KeywordToTag("ProcedureCodeSequence")); err == nil && seq != nil {
		for i := 0; i < seq.Length(); i++ {
			item, _ := seq.Get(i)
			fmt.Println("Procedure:", item.(*dataset.Dataset).GetStringByKeyword("CodeMeaning"))
		}
	}

	if err := ds.SetStringByKeyword("PatientName", "Roe^Richard"); err != nil {
		log.Fatal(err)
	}
	ds.RemoveByKeyword("PatientBirthDate")

	info, err := ds.GetPixelDataInfo()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%dx%d, %d bits, rescale %g/%g\n", info.Columns, info.Rows,
		info.BitsAllocated, info.RescaleSlope, info.RescaleIntercept)

	arr, err := ds.PixelArrayInterpreted() // [frame][row][column], decoded first if compressed
	if err != nil {
		log.Fatal(err)
	}
	if samples, ok := arr.([][][]int16); ok {
		fmt.Println("First sample:", samples[0][0][0])
	}
}
```

Run on pydicom's `CT_small.dcm` it prints the patient name, `Rows element: US
[128 0]`, `128x128, 16 bits, rescale 1/-1024` and the first sample.

## Notes

- Text values are held as the file's bytes with their padding; read them with
  `Text` or `GetStringByKeyword`, which trim it. `Text` reads a value held as
  bytes, a string, a list of strings or a number alike. Numbers stored in binary (US, SS, UL,
  FL, FD) are read with `elem.Bytes()` or through a type that knows them, such
  as `GetPixelDataInfo`.
- `GetDataset` decodes text to UTF-8, and the data set it builds then declares
  `ISO_IR 192`; see [charset](charset.md).
- Methods take a lock, so concurrent calls do not corrupt the data set. A
  read followed by a write is two calls, not one transaction.
- `PixelArray` refuses an image with Rows, Columns or Samples per Pixel of 0,
  and a Number of Frames the Pixel Data cannot hold, before it allocates.
- Pixel decoding refuses rather than guesses: a syntax with no decoder is
  `ErrUndecodedSyntax`, a frame whose header disagrees with Rows, Columns or
  Samples per Pixel is refused before it is decoded, and decoded sizes are
  bounded (`compress.MaxDecompressedSize`). What rendering does and does not
  apply is in [CONFORMANCE.md §8.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#81-pixel-data).
- `Transcode` changes no UID. A lossy copy that will be kept as an instance of
  its own needs a new SOP Instance UID from the caller.

> [!WARNING]
> `SetValue`, and so `SetStringByKeyword` and `SetValueByKeyword`, create an
> element that is not yet in the data set with the dictionary's VR, and with
> `OB` for a tag the dictionary does not know. To add one with a VR of your
> choosing, use `AddByKeyword(keyword, vr, value)` or
> `Add(dataelem.NewDataElement(...))`.

## Which accessor to use

Several getters read the same thing; use the first one named in each row.
Those marked *redundant* do what the preferred one does with less, and stay
only because programs use them; their documentation marks them Deprecated.

| To read | Use | Also there |
|---|---|---|
| An element | `Get(t)`; by keyword `GetByKeyword(kw)` | `GetByTag(groupHex, elemHex)` *redundant*: `Get(tag.New(g, e))` |
| Whether it is there | `Contains(t)`; by keyword `HasKeyword(kw)` | `HasTag(groupHex, elemHex)` *redundant* |
| One text value, padding trimmed | `Text(t)` (and whether it is there), `TextOrEmpty(t)`; by keyword `GetStringByKeyword(kw)` | `GetStringByKeywordWithDefault` *redundant*: test `Text`'s second result |
| Text in its Specific Character Set | `GetTextValue(t)`, `GetPersonName(t)` | `GetAllTextValues`, `GetAllPersonNames` for every element |
| Several values (VM > 1) | `Values(t)` | |
| Numbers, of any numeric VR | `Floats(t)`, `Ints(t)` | |
| The bytes of a value | `GetValue(t)`; by keyword `GetValueByKeyword(kw)` | `GetByKeywordWithDefault` *redundant* |
| An item of a sequence | `GetSequenceDataset(t, i)` | `GetSequenceItem(t, i)` *redundant*: returns `interface{}` |
| A private element | `GetPrivateItem(group, offset, creator)`, `GetPrivateValue` | |
| The image's attributes | `GetPixelDataInfo()` | |

`Text`, `Values`, `Floats` and `Ints` read a value held as the bytes of a
file, a string, a list of strings or a Go number alike; they do not decode a
character set, which `GetTextValue` does for the VRs that need it.

## See also

[dataelem](dataelem.md) · [sequence](sequence.md) · [filereader](filereader.md) ·
[filewriter](filewriter.md) · [compress](compress.md) · [validate](validate.md) ·
[Reading and writing](../guides/reading-and-writing.md) ·
[Pixel data](../guides/pixel-data.md) · [Rendering](../guides/rendering.md) ·
[Coming from pydicom](../coming-from-pydicom.md)
