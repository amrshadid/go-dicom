package anonymize

import (
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The profiles work on attributes. A name drawn into the image is not one,
// and it is what ultrasound machines, screen captures and secondary captures
// routinely carry. PS3.15 E.3.1 gives it an option of its own, Clean Pixel
// Data, and until this the library could neither apply it nor tell a caller
// that an image might need it (#233).

var (
	tagBurnedInAnnotation = tag.New(0x0028, 0x0301)
	cleanPixelDataCode    = MethodCleanPixelData.Code()
)

// CleanPixelData fills the regions with black in every frame, sets Burned In
// Annotation to NO, and records the Clean Pixel Data Option as a method used.
//
// The regions are the caller's: this does not find text. It makes the claim
// that the image holds none once they are filled, so they have to cover all
// of it.
//
// Compressed pixel data in a lossless transfer syntax keeps it: each frame
// is decoded, filled and coded again in that syntax, losslessly, a frame at
// a time ([dataset.Dataset.RecompressRedactingRegionsWith]), so memory is
// the stored image, the result and a frame's work. Pixel data in a lossy
// syntax, or one the library has no coder for, is decompressed and stays
// native: coding it again would add a loss of its own, and the data set
// grows. The images that carry burned-in text are mostly stored compressed
// (#240). See [dataset.Dataset.RedactPixelRegions] for the layouts that are
// refused. On an error the data set is left as it was, compressed if it
// was.
//
// Pixel data that was left in the file the data set was read from
// (filereader.DICOMFile.GetDatasetWithValuesInFile) is not read here at all:
// the regions are filled, and a compressed image decoded and, in a lossless
// syntax, coded in it again, as filewriter copies the pixels into the
// output, a frame at a time, so a multi-gigabyte image is redacted while it
// is written and never held. The file written is the same either way. An
// image whose frames will not decode is then refused when it is written,
// and not here.
//
// It is independent of Anonymize and may run before or after it. Alone it
// does not set Patient Identity Removed, which is the profile's to say.
func (a *Anonymizer) CleanPixelData(ds *dataset.Dataset, regions ...dataset.PixelRegion) error {
	if ds == nil {
		return fmt.Errorf("dataset is nil")
	}
	if err := redactRegions(ds, regions); err != nil {
		return err
	}

	// Patient Identity Removed is the profile's to say: it is rewritten only
	// where it is already there. A method already recorded is not rewritten,
	// which would drop the words of an automatic redaction beside it.
	_, identityRemoved := ds.Get(tagIdentityRemoved)
	codes := recordedMethodCodes(ds)
	if hasMethodCode(ds, cleanPixelDataCode) {
		codes = nil
	} else {
		codes = append(codes, cleanPixelDataCode)
	}
	if codes == nil {
		ds.Remove(tagBurnedInAnnotation)
		if err := ds.Add(dataelem.NewDataElement(tagBurnedInAnnotation, dataelem.CS, "NO")); err != nil {
			return fmt.Errorf("setting Burned In Annotation: %w", err)
		}
		return nil
	}
	return RecordDeidentificationMethod(ds, codes, MethodRecord{
		IdentityRemoved:    identityRemoved,
		BurnedInAnnotation: "NO",
	})
}

// redactRegions fills the regions with black in every frame of ds, one
// frame at a time, keeping a lossless transfer syntax and decompressing any
// other (dataset.Dataset.RecompressRedactingRegionsWith). A data set that
// does not change on an error.
func redactRegions(ds *dataset.Dataset, regions []dataset.PixelRegion) error {
	if len(regions) == 0 {
		// No region: answered as it always was.
		return ds.DecompressRedactingRegions()
	}
	_, err := ds.RecompressRedactingRegionsWith(dataset.RedactOptions{}, regions...)
	return err
}

// AutomaticRedactionNote is what De-identification Method (0012,0063) says
// of an image whose text was found by a detector and not by a person.
const AutomaticRedactionNote = "Burned-in text redacted where detected, unverified"

// RedactDetectedText fills with black, in every frame, the regions in which
// detector finds lettering, and returns them. A nil detector is the one
// NewTextDetector returns.
//
// It is CleanPixelData without CleanPixelData's claim. That one is told
// where the text is by someone who looked, so it sets Burned In Annotation
// to NO and records the Clean Pixel Data Option. A detector can miss, so
// this sets neither: Burned In Annotation is left as it was, and what was
// done is said in De-identification Method (0012,0063) with
// AutomaticRedactionNote, which Anonymize keeps when it runs afterwards.
// An image is clean when a person has looked at it.
//
// When nothing is found, nothing is changed and no regions are returned.
// When what is found covers more of the picture than text does, nothing is
// changed either, and the error wraps ErrImplausibleRedaction: see
// CheckDetectedShare.
func (a *Anonymizer) RedactDetectedText(ds *dataset.Dataset, detector TextDetector) ([]dataset.PixelRegion, error) {
	if ds == nil {
		return nil, fmt.Errorf("dataset is nil")
	}
	regions, err := DetectBurnedInText(ds, detector)
	return a.redactDetected(ds, regions, err)
}

// RedactDetectedTextFrom is RedactDetectedText for a data set that does not
// hold its Pixel Data: it was read with filereader.ReadOptions.SkipBulkData
// and filereader.DICOMFile.GetDatasetWithValuesInFile, and frames
// (filereader.DICOMFile.FrameReader) reads the pixels from the file, a frame
// at a time, to look for text. What it finds is filled when the data set is
// written, with filewriter given the file: see CleanPixelData. It finds, and
// refuses, what RedactDetectedText does.
func (a *Anonymizer) RedactDetectedTextFrom(ds *dataset.Dataset, frames dataset.FrameReader,
	detector TextDetector) ([]dataset.PixelRegion, error) {
	if ds == nil {
		return nil, fmt.Errorf("dataset is nil")
	}
	regions, err := DetectBurnedInTextFrom(ds, frames, detector)
	return a.redactDetected(ds, regions, err)
}

// redactDetected fills what a detector found, as RedactDetectedText says.
func (a *Anonymizer) redactDetected(ds *dataset.Dataset, regions []dataset.PixelRegion, err error) ([]dataset.PixelRegion, error) {
	if err != nil || len(regions) == 0 {
		return nil, err
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}
	if err := CheckDetectedShare(regions, info.Columns, info.Rows); err != nil {
		return nil, err
	}
	if err := redactRegions(ds, regions); err != nil {
		return nil, err
	}
	return regions, noteAutomaticRedaction(ds)
}

// hasAutomaticNote reports whether ds says its text was redacted
// automatically.
func hasAutomaticNote(ds *dataset.Dataset) bool {
	for _, value := range strings.Split(ds.TextOrEmpty(tagMethod), `\`) {
		if strings.TrimSpace(value) == AutomaticRedactionNote {
			return true
		}
	}
	return false
}

// noteAutomaticRedaction adds AutomaticRedactionNote to De-identification
// Method, beside whatever it already says.
func noteAutomaticRedaction(ds *dataset.Dataset) error {
	if hasAutomaticNote(ds) {
		return nil
	}
	value := AutomaticRedactionNote
	if existing := ds.TextOrEmpty(tagMethod); existing != "" {
		value = existing + `\` + value
	}
	ds.Remove(tagMethod)
	if err := ds.Add(dataelem.NewDataElement(tagMethod, dataelem.LO, value)); err != nil {
		return fmt.Errorf("recording the automatic redaction: %w", err)
	}
	return nil
}

// recordedMethodCodes returns the methods ds already records.
func recordedMethodCodes(ds *dataset.Dataset) []MethodCode {
	elem, ok := ds.Get(tagMethodCodes)
	if !ok {
		return nil
	}
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	var codes []MethodCode
	for _, item := range seq.Items() {
		if recorded, ok := item.(*dataset.Dataset); ok {
			codes = append(codes, MethodCode{
				Value:   recorded.TextOrEmpty(tag.New(0x0008, 0x0100)),
				Scheme:  recorded.TextOrEmpty(tag.New(0x0008, 0x0102)),
				Meaning: recorded.TextOrEmpty(tag.New(0x0008, 0x0104)),
			})
		}
	}
	return codes
}

// drawnOnModalities are the kinds of image whose equipment commonly draws
// the patient's name into the pixels: ultrasound, endoscopy and other
// captured video, and images that are pictures of a screen or a document.
var drawnOnModalities = map[string]string{
	"US":   "ultrasound",
	"IVUS": "intravascular ultrasound",
	"ES":   "endoscopy",
	"GM":   "general microscopy",
	"XC":   "external-camera photography",
	"SC":   "secondary capture",
	"OT":   "other",
	"XA":   "X-ray angiography",
	"RF":   "radiofluoroscopy",
	"OP":   "ophthalmic photography",
	"OPT":  "ophthalmic tomography",
	"SM":   "slide microscopy",
	"PX":   "panoramic X-ray",
	"IO":   "intra-oral radiography",
}

// secondaryCaptureClasses is the prefix of the Secondary Capture Image
// Storage SOP classes, single and multi-frame.
const secondaryCaptureClasses = "1.2.840.10008.5.1.4.1.1.7"

// drawnOnClasses are the SOP classes, from PS3.6, of images that are
// commonly drawn on whatever their modality says: ultrasound, single and
// multi-frame, the visible light classes (endoscopic, microscopic, slide
// coordinates microscopic, photographic, still and video), ophthalmic
// photography, and ophthalmic tomography, whose B-scans and en face images
// are commonly exported with the patient's details drawn on.
var drawnOnClasses = map[string]string{
	"1.2.840.10008.5.1.4.1.1.6.1":      "Ultrasound Image Storage",
	"1.2.840.10008.5.1.4.1.1.6":        "Ultrasound Image Storage (retired)",
	"1.2.840.10008.5.1.4.1.1.3.1":      "Ultrasound Multi-frame Image Storage",
	"1.2.840.10008.5.1.4.1.1.3":        "Ultrasound Multi-frame Image Storage (retired)",
	"1.2.840.10008.5.1.4.1.1.77.1.1":   "VL Endoscopic Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.1.1": "Video Endoscopic Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.2":   "VL Microscopic Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.2.1": "Video Microscopic Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.3":   "VL Slide-Coordinates Microscopic Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.4":   "VL Photographic Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.4.1": "Video Photographic Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.5.1": "Ophthalmic Photography 8 Bit Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.5.2": "Ophthalmic Photography 16 Bit Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.5.4": "Ophthalmic Tomography Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.5.5": "Wide Field Ophthalmic Photography Stereographic Projection Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.5.6": "Wide Field Ophthalmic Photography 3D Coordinates Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.5.7": "Ophthalmic Optical Coherence Tomography En Face Image Storage",
	"1.2.840.10008.5.1.4.1.1.77.1.5.8": "Ophthalmic Optical Coherence Tomography B-scan Volume Analysis Storage",
}

// wholeSlideClass is VL Whole Slide Microscopy Image Storage. Its pyramid
// of VOLUME images is the specimen; the LABEL and OVERVIEW images are
// photographs of the slide, whose label often carries a name or an accession
// number.
const wholeSlideClass = "1.2.840.10008.5.1.4.1.1.77.1.6"

// BurnedInReason is why BurnedInRisk reports a risk, as a fixed code a
// program can act on; the words BurnedInRisk gives may change.
type BurnedInReason string

const (
	// BurnedInNone is no risk found.
	BurnedInNone BurnedInReason = ""
	// BurnedInDeclared is Burned In Annotation (0028,0301) saying YES.
	BurnedInDeclared BurnedInReason = "declared"
	// BurnedInSecondaryCapture is a Secondary Capture SOP class.
	BurnedInSecondaryCapture BurnedInReason = "secondary-capture"
	// BurnedInSOPClass is a SOP class of images commonly drawn on: ultrasound,
	// visible light photography and microscopy, ophthalmic photography and
	// tomography.
	BurnedInSOPClass BurnedInReason = "sop-class"
	// BurnedInSlideLabel is a whole slide image whose Image Type says LABEL
	// or OVERVIEW, or whose Specimen Label in Image (0048,0010) is YES,
	// whatever Burned In Annotation says.
	BurnedInSlideLabel BurnedInReason = "slide-label"
	// BurnedInModality is a modality of images commonly drawn on.
	BurnedInModality BurnedInReason = "modality"
)

// BurnedInRiskReason is BurnedInRisk with the cause as a code, which is
// BurnedInNone when nothing suggests burned-in text. An explicit Burned In
// Annotation NO clears every risk.
func BurnedInRiskReason(ds *dataset.Dataset) (risk bool, code BurnedInReason) {
	if ds == nil {
		return false, BurnedInNone
	}
	if _, ok := ds.Get(tag.New(0x7FE0, 0x0010)); !ok {
		return false, BurnedInNone
	}
	declared := strings.ToUpper(ds.TextOrEmpty(tagBurnedInAnnotation))
	if declared == "YES" {
		return true, BurnedInDeclared
	}

	sopClass := ds.TextOrEmpty(tag.New(0x0008, 0x0016))
	if sopClass == wholeSlideClass {
		// Burned In Annotation is Type 1 in a whole slide image, so it is
		// always there and "NO" always an answer; but a label says NO and
		// holds the specimen's identifier, which can be an accession number
		// (PS3.3 C.8.12.4). A LABEL or OVERVIEW image, or one that says its
		// Specimen Label in Image (0048,0010) is YES, is a risk whatever
		// Burned In Annotation says. The pyramid of a slide is the specimen,
		// whatever the modality says; only its label and overview are
		// photographs of the glass.
		for _, value := range strings.Split(ds.TextOrEmpty(tag.New(0x0008, 0x0008)), `\`) {
			switch strings.ToUpper(strings.TrimSpace(value)) {
			case "LABEL", "OVERVIEW":
				return true, BurnedInSlideLabel
			}
		}
		if strings.ToUpper(ds.TextOrEmpty(tag.New(0x0048, 0x0010))) == "YES" {
			return true, BurnedInSlideLabel
		}
		return false, BurnedInNone
	}
	if declared == "NO" {
		return false, BurnedInNone
	}

	if sopClass == secondaryCaptureClasses || strings.HasPrefix(sopClass, secondaryCaptureClasses+".") {
		return true, BurnedInSecondaryCapture
	}
	if _, ok := drawnOnModalities[strings.ToUpper(ds.TextOrEmpty(tag.New(0x0008, 0x0060)))]; ok {
		return true, BurnedInModality
	}
	if _, ok := drawnOnClasses[sopClass]; ok {
		return true, BurnedInSOPClass
	}
	return false, BurnedInNone
}

// BurnedInRisk reports whether an image may hold identifying text drawn into
// its pixels, and why.
//
// Burned In Annotation (0028,0301) decides when it is present. When it is
// not, the SOP class, Image Type and modality do: this answers for the kinds
// of image that are commonly drawn on, and is no finding about this one.
// False means nothing suggests text, not that the pixels were examined. A
// data set with no Pixel Data is no risk. BurnedInRiskReason gives the cause
// as a code.
func BurnedInRisk(ds *dataset.Dataset) (risk bool, reason string) {
	_, code := BurnedInRiskReason(ds)
	const unsaid = "and Burned In Annotation (0028,0301) does not say there is none"
	switch code {
	case BurnedInNone:
		return false, ""
	case BurnedInDeclared:
		return true, "Burned In Annotation (0028,0301) is YES"
	case BurnedInSecondaryCapture:
		return true, "it is a secondary capture, " + unsaid
	case BurnedInSOPClass:
		return true, fmt.Sprintf("its SOP class is %s, %s", drawnOnClasses[ds.TextOrEmpty(tag.New(0x0008, 0x0016))], unsaid)
	case BurnedInSlideLabel:
		return true, "it is a whole slide LABEL or OVERVIEW image, which photographs the slide's label, " + unsaid
	}
	modality := strings.ToUpper(ds.TextOrEmpty(tag.New(0x0008, 0x0060)))
	return true, fmt.Sprintf("its modality is %s (%s), %s", modality, drawnOnModalities[modality], unsaid)
}
