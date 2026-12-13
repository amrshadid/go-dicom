package dataset

import (
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/internal/draw"
	"github.com/amrshadid/go-dicom/tag"
)

// Annotation says which text is burned into a rendered picture, as
// DICOMweb's annotation parameter asks (PS3.18 8.3.5.1.1): patient
// information, technique information, or both. The layout is the
// renderer's to choose, as the standard leaves it.
type Annotation uint8

const (
	// AnnotatePatient draws, top left, Patient's Name, Patient ID, and
	// Patient's Birth Date and Sex.
	AnnotatePatient Annotation = 1 << iota
	// AnnotateTechnique draws, top right, Modality, Study Date, and Series
	// and Instance Number; bottom left, the frame of how many and the window
	// or VOI LUT drawn through; bottom right, Slice Thickness and Slice
	// Location, and kVp and mAs for CR, DX and CT.
	AnnotateTechnique
)

// AnnotationReport says how an annotation was drawn.
type AnnotationReport struct {
	// Missing is the characters the font has no glyph for, drawn as boxes.
	Missing int
	// Dropped is the lines left out, from the bottom of each corner up,
	// because the picture is too short for them.
	Dropped int
	// TooSmall is set when the picture is less than 64 pixels on a side,
	// and nothing was drawn.
	TooSmall bool
}

// annotationMinSide is the smallest side of a picture that is annotated.
const annotationMinSide = 64

// The attributes an annotation shows.
var (
	tagPatientName      = tag.New(0x0010, 0x0010)
	tagPatientID        = tag.New(0x0010, 0x0020)
	tagPatientBirthDate = tag.New(0x0010, 0x0030)
	tagPatientSex       = tag.New(0x0010, 0x0040)
	tagStudyDate        = tag.New(0x0008, 0x0020)
	tagAnnotModality    = tag.New(0x0008, 0x0060)
	tagSeriesNumber     = tag.New(0x0020, 0x0011)
	tagInstanceNumber   = tag.New(0x0020, 0x0013)
	tagSliceThickness   = tag.New(0x0018, 0x0050)
	tagSliceLocation    = tag.New(0x0020, 0x1041)
	tagKVP              = tag.New(0x0018, 0x0060)
	tagExposure         = tag.New(0x0018, 0x1152)
	tagExposureInMicroA = tag.New(0x0018, 0x1153)
	tagPixelMeasures    = tag.New(0x0028, 0x9110)
	tagNumberOfFrames   = tag.New(0x0028, 0x0008)
)

// AnnotatePicture burns the text which asks for into img, a picture of
// frame f, counted from 0, of the image, rendered with opts: they say which
// window or VOI LUT the picture was drawn through, &RenderOptions{} for
// RenderFrame's default. Nil leaves that line out, for a picture drawn some
// other way, such as through a presentation state. The text is white with a black shadow, at a size that follows
// the picture: one font pixel a picture pixel up to 511 pixels on the
// shorter side, two from 512, and so on, at most four. So a picture fitted
// to a viewport gets text of its own size, which is why DICOMweb calls this
// after fitting. Text is decoded with the data set's Specific Character
// Set.
func (ds *Dataset) AnnotatePicture(img imagedraw.Image, f int, which Annotation, opts *RenderOptions) AnnotationReport {
	var report AnnotationReport
	if which == 0 {
		return report
	}
	b := img.Bounds()
	if b.Dx() < annotationMinSide || b.Dy() < annotationMinSide {
		report.TooSmall = true
		return report
	}
	scale := min(max(min(b.Dx(), b.Dy())/256, 1), 4)
	corners := ds.annotationText(f, which, opts)
	margin := 2 * scale
	lineHeight := draw.GlyphHeight * scale
	room := (b.Dy()/2 - margin) / lineHeight
	style := draw.TextStyle{Color: color.White, Scale: scale,
		Shadow: &draw.Shadow{DX: float64(scale), DY: float64(scale), Color: color.Black}}
	half := b.Dx()/2 - margin
	for corner, lines := range corners {
		if len(lines) > room {
			report.Dropped += len(lines) - room
			lines = lines[:room]
		}
		if len(lines) == 0 {
			continue
		}
		height := len(lines) * lineHeight
		box := image.Rect(b.Min.X+margin, b.Min.Y+margin, b.Min.X+margin+half, b.Min.Y+margin+height)
		style.Justify = "LEFT"
		if corner == 1 || corner == 3 {
			box = box.Add(image.Pt(b.Dx()-2*margin-half, 0))
			style.Justify = "RIGHT"
		}
		if corner >= 2 {
			box = box.Add(image.Pt(0, b.Dy()-2*margin-height))
		}
		report.Missing += draw.Text(img, box, strings.Join(lines, "\n"), style)
	}
	return report
}

// annotationText is the lines of each corner: top left, top right, bottom
// left, bottom right.
func (ds *Dataset) annotationText(f int, which Annotation, opts *RenderOptions) [4][]string {
	var corners [4][]string
	add := func(corner int, line string) {
		if line = strings.TrimSpace(line); line != "" {
			corners[corner] = append(corners[corner], line)
		}
	}
	if which&AnnotatePatient != 0 {
		add(0, ds.annotationName())
		if id := ds.annotationValue(tagPatientID); id != "" {
			add(0, "ID "+id)
		}
		add(0, strings.TrimSpace(annotationDate(ds.annotationValue(tagPatientBirthDate))+" "+ds.annotationValue(tagPatientSex)))
	}
	if which&AnnotateTechnique != 0 {
		modality := strings.ToUpper(ds.annotationValue(tagAnnotModality))
		add(1, modality)
		add(1, annotationDate(ds.annotationValue(tagStudyDate)))
		var numbers []string
		if v := ds.annotationValue(tagSeriesNumber); v != "" {
			numbers = append(numbers, "Se "+v)
		}
		if v := ds.annotationValue(tagInstanceNumber); v != "" {
			numbers = append(numbers, "Im "+v)
		}
		add(1, strings.Join(numbers, " "))

		if n := ds.Ints(tagNumberOfFrames); len(n) == 1 && n[0] > 1 {
			add(2, fmt.Sprintf("Frame %d/%d", f+1, n[0]))
		}
		add(2, ds.annotationVOI(f, opts))

		thickness := ds.annotationValue(tagSliceThickness)
		if thickness == "" {
			if src := frameHolder(ds, f, tagPixelMeasures, tagSliceThickness); src != nil {
				thickness = src.annotationValue(tagSliceThickness)
			}
		}
		if thickness != "" {
			add(3, "Thk "+thickness+" mm")
		}
		if v := ds.annotationValue(tagSliceLocation); v != "" {
			add(3, "Loc "+v)
		}
		if modality == "CR" || modality == "DX" || modality == "CT" {
			var exposure []string
			if v := ds.annotationValue(tagKVP); v != "" {
				exposure = append(exposure, v+" kV")
			}
			if v := ds.annotationValue(tagExposure); v != "" {
				exposure = append(exposure, v+" mAs")
			} else if v, err := strconv.ParseFloat(ds.annotationValue(tagExposureInMicroA), 64); err == nil {
				exposure = append(exposure, strconv.FormatFloat(v/1000, 'g', 4, 64)+" mAs")
			}
			add(3, strings.Join(exposure, " "))
		}
	}
	return corners
}

// annotationValue is the first value of the attribute at t, decoded with
// the Specific Character Set where it can be, "" when absent.
func (ds *Dataset) annotationValue(t tag.Tag) string {
	text, err := ds.GetTextValue(t)
	if err != nil {
		text = ds.TextOrEmpty(t)
	}
	if first, _, ok := strings.Cut(text, `\`); ok {
		text = first
	}
	return strings.TrimSpace(text)
}

// annotationName is Patient's Name as a reader writes it: "Family, Given
// Middle" from its alphabetic group, else its ideographic or phonetic one
// with the separators as spaces.
func (ds *Dataset) annotationName() string {
	pn, err := ds.GetPersonName(tagPatientName)
	if err != nil || pn == nil {
		return strings.ReplaceAll(ds.annotationValue(tagPatientName), "^", " ")
	}
	if pn.Alphabetic != "" {
		family := strings.TrimSpace(pn.FamilyName())
		rest := strings.Join(strings.Fields(pn.GivenName()+" "+pn.MiddleName()), " ")
		name := strings.TrimSpace(strings.Join(strings.Fields(pn.Prefix()+" "+family), " "))
		if rest != "" {
			name += ", " + rest
		}
		if suffix := strings.TrimSpace(pn.Suffix()); suffix != "" {
			name += " " + suffix
		}
		return strings.TrimSpace(name)
	}
	for _, group := range []string{pn.Ideographic, pn.Phonetic} {
		if group != "" {
			return strings.Join(strings.Fields(strings.ReplaceAll(group, "^", " ")), " ")
		}
	}
	return ""
}

// annotationDate writes a DA value YYYYMMDD as YYYY-MM-DD, and any other as
// it is.
func annotationDate(v string) string {
	if len(v) == 8 {
		if _, err := strconv.Atoi(v); err == nil {
			return v[:4] + "-" + v[4:6] + "-" + v[6:]
		}
	}
	return v
}

// annotationVOI names the VOI LUT stage frame f is drawn through with opts:
// "W width L center" for a window, with its function when not LINEAR, or
// "VOI LUT" and the table's explanation; "" for none.
func (ds *Dataset) annotationVOI(f int, opts *RenderOptions) string {
	if opts == nil {
		return ""
	}
	pick, err := pickVOI(ds, f, opts)
	if err != nil {
		return ""
	}
	if w := pick.window; w != nil {
		text := "W " + strconv.FormatFloat(w.Width, 'g', 6, 64) + " L " + strconv.FormatFloat(w.Center, 'g', 6, 64)
		if pick.function != "" && pick.function != "LINEAR" {
			text += " " + pick.function
		}
		return text
	}
	if pick.table >= 0 {
		text := "VOI LUT"
		if item := nthItem(pick.src, tagVOILUTSequence, pick.table); item != nil {
			if e := item.annotationValue(tagLUTExplanation); e != "" {
				text += " " + e
			}
		}
		return text
	}
	return ""
}
