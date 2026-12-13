# sr/tid1500

The Imaging Measurement Report (TID 1500): a Structured Report that says, for
each lesion or region, what was measured, where, with what, and from which
image or segmentation. `Build` writes it; `Read` reads one written by any tool.

`import "github.com/amrshadid/go-dicom/sr/tid1500"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr/tid1500)

## When to use it

- A tool measured something (an area, a volume, a mean value) and the result
  should travel as a standard report that viewers and research tools read.
- You have a report and want its measurements, regions and findings as Go values
  rather than a content tree.

## Key types and functions

| Name | What it is for |
|---|---|
| `Report` | Title, language, observer, procedures and the groups below. |
| `PlanarROI`, `VolumetricROI` | A group whose region is a shape on one image (`SCoord`, a 3D shape, or a segmentation frame) or a volume (a segmentation segment or a 3D region). |
| `Group` | Tracking identifier and UID, finding, finding sites, algorithm, measurements and qualitative evaluations. |
| `Measurement`, `Qualitative`, `FindingSite`, `Algorithm` | The rows of a group, each with the codes TID 1500 names. |
| `SegmentRef` | A segment (volumetric) or a frame (planar) of a Segmentation, with the source images or series. |
| `Report.Check`, `Report.Build` | Check a report against the template's rows, cited by row, and build the SR data set from the series it describes. |
| `Read` | The reverse: planar, volumetric and image-level groups from a TID 1500 document, anything the model does not hold kept in `Unmodeled`. |

`Build` takes the sources (the images the report is about), places the study and
series of every instance it names, writes the evidence, the Image Library and
the groups, and chooses Enhanced SR or Comprehensive 3D SR by whether any
region is 3D.

## Notes

- A planar group names the frame of its segmentation and no segment number; a
  volumetric one names the segment and no frame (PS3.3 C.18.4).
- The reports are accepted by `dciodvfy`, read by DCMTK's `dsrdump` and
  `dsr2html`, by highdicom's `MeasurementReport` and by dcmqi's
  `tid1500reader`; tests run each when installed.
- `Read` finds the groups, tracking identifiers and UIDs, findings, finding
  sites, concepts, values and units of reports that highdicom 0.29 (a planar
  group on an image, a volumetric group on a segment, an image-level group) and
  dcmqi's `tid1500writer` write; tests compare them with what the tools wrote.
- [`sr.RenderHTML`](sr.md) shows a report as a page.

## See also

[sr](sr.md) · [seg](seg.md) · [derive](derive.md)
