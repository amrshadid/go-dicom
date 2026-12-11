# pmap

Parametric Map objects: images whose pixels are quantities (an ADC, a Ktrans, a
SUV) with the mapping that says what the stored values mean. It writes float32,
float64, uint16 and int16 maps from planes that say which source image each lies
on, and reads them back with the real world values.

`import "github.com/amrshadid/go-dicom/pmap"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap)

## When to use it

- You computed a quantity per voxel and want an object any viewer places on the
  series: [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#New).
- You have a parametric map and want its values in real units:
  [`Read`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Read), then
  [`Map.RealWorld`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Map.RealWorld).

## Key types and functions

| Name | What it is for |
|---|---|
| [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#New), [`WriteOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#WriteOptions), [`Plane`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Plane) | Writes the map. A plane has a source (or a `Geometry`) and one of `Float32`, `Float64`, `Uint16`, `Int16`; frames are sorted along the stack. |
| [`Read`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Read), [`Map`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Map), [`Frame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Frame) | The typed model: frames with geometry, mappings and sources; `Issues` for what was wrong. |
| [`Map.Stored`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Map.Stored), [`Map.RealWorld`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#Map.RealWorld) | A frame's stored values, and the values after its first Real World Value Mapping (NaN outside the mapped range): [`dataset.StoredValues`](dataset.md) and [`dataset.RealWorldValues`](dataset.md), which take any item and any image, a map or not. A map is drawn by `Dataset.RenderFrame` like any image. |
| [`RWVM`](https://pkg.go.dev/github.com/amrshadid/go-dicom/pmap#RWVM) | The mapping item: label, units, quantity, range, slope and intercept (or a LUT). It is [`dataset.RealWorldValueMapping`](dataset.md). |

## Example

```go
planes := []pmap.Plane{{Source: series[0], Float32: adc0}, {Source: series[1], Float32: adc1}}
ds, err := pmap.New(series, planes, pmap.WriteOptions{
	Options: derive.Options{
		Equipment: derive.Equipment{Manufacturer: "Example", ModelName: "ADC", SoftwareVersions: "1", DeviceSerialNumber: "1"},
		Series:    derive.SeriesInfo{Number: 902, Description: "ADC"},
	},
	ContentLabel: "ADC",
	Derivation:   codes.Code{Value: "113041", SchemeDesignator: "DCM", Meaning: "Apparent Diffusion Coefficient"},
	Mapping: pmap.RWVM{Label: "ADC", Explanation: "ADC", Units: units, Quantity: quantity, First: 0, Last: 0.01, Slope: 1},
})
```

## Notes

- **Float maps are Explicit VR Little Endian only.** Float Pixel Data and Double
  Float Pixel Data have no encapsulated form (PS3.5 8.2), so every compressed
  syntax is refused for them, Deflated Image Frame Compression included. Integer
  maps accept Deflated Image Frame, RLE, JPEG-LS Lossless and JPEG 2000 Lossless.
- **Non-finite values are refused** unless `AllowNonFinite` is set; a NaN is the
  way to say "no value" and the reader passes it through.
- **Checked against** David Clunie's `dciodvfy` (no error), pydicom and
  highdicom (pixels equal exactly, mapping equal). dcmqi 1.5.7 `paramap2itkimage`
  crashes on every Parametric Map, highdicom's too, so that check skips itself.
