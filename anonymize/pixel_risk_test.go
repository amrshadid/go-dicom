package anonymize_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// TestBurnedInRiskReasonCodes: the kinds of image commonly drawn on beyond
// secondary capture and a few modalities (ultrasound by SOP class, the
// visible light classes, ophthalmic photography and tomography, the label and overview of a
// whole slide, and the modalities OP, OPT, SM, PX and IO), each with the code that
// says why; and an explicit NO clears them all.
func TestBurnedInRiskReasonCodes(t *testing.T) {
	const (
		ct         = "CT"
		wholeSlide = "1.2.840.10008.5.1.4.1.1.77.1.6"
	)
	for _, c := range []struct {
		name, modality, sopClass, imageType, burnedIn, specimenLabel string
		want                                                         anonymize.BurnedInReason
	}{
		{name: "ultrasound", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.6.1", want: anonymize.BurnedInSOPClass},
		{name: "multi-frame ultrasound", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.3.1", want: anonymize.BurnedInSOPClass},
		{name: "VL endoscopic", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.1", want: anonymize.BurnedInSOPClass},
		{name: "video endoscopic", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.1.1", want: anonymize.BurnedInSOPClass},
		{name: "VL microscopic", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.2", want: anonymize.BurnedInSOPClass},
		{name: "video microscopic", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.2.1", want: anonymize.BurnedInSOPClass},
		{name: "slide coordinates microscopic", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.3", want: anonymize.BurnedInSOPClass},
		{name: "VL photographic", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.4", want: anonymize.BurnedInSOPClass},
		{name: "video photographic", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.4.1", want: anonymize.BurnedInSOPClass},
		{name: "ophthalmic photography 8 bit", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.5.1", want: anonymize.BurnedInSOPClass},
		{name: "ophthalmic photography 16 bit", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.5.2", want: anonymize.BurnedInSOPClass},
		{name: "whole slide label", modality: ct, sopClass: wholeSlide, imageType: `DERIVED\PRIMARY\LABEL\NONE`, want: anonymize.BurnedInSlideLabel},
		{name: "whole slide overview", modality: "SM", sopClass: wholeSlide, imageType: `ORIGINAL\PRIMARY\OVERVIEW\NONE`, want: anonymize.BurnedInSlideLabel},
		{name: "whole slide volume", modality: "SM", sopClass: wholeSlide, imageType: `ORIGINAL\PRIMARY\VOLUME\NONE`, want: anonymize.BurnedInNone},
		{name: "ophthalmic tomography", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.5.4", want: anonymize.BurnedInSOPClass},
		{name: "OCT en face", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.5.7", want: anonymize.BurnedInSOPClass},
		{name: "OCT B-scan volume analysis", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.5.8", want: anonymize.BurnedInSOPClass},
		{name: "OP", modality: "OP", want: anonymize.BurnedInModality},
		{name: "OPT", modality: "OPT", want: anonymize.BurnedInModality},
		{name: "SM", modality: "SM", want: anonymize.BurnedInModality},
		{name: "PX", modality: "PX", want: anonymize.BurnedInModality},
		{name: "IO", modality: "IO", want: anonymize.BurnedInModality},
		{name: "CT", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.2", want: anonymize.BurnedInNone},
		{name: "declared", modality: ct, burnedIn: "YES", want: anonymize.BurnedInDeclared},
		{name: "secondary capture", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.7", want: anonymize.BurnedInSecondaryCapture},
		{name: "NO clears a class", modality: ct, sopClass: "1.2.840.10008.5.1.4.1.1.77.1.4", burnedIn: "NO", want: anonymize.BurnedInNone},
		// Burned In Annotation is Type 1 in a whole slide image, and a label says
		// NO while holding the specimen's identifier (PS3.3 C.8.12.4): NO does not
		// clear a LABEL or OVERVIEW image, or one with a Specimen Label in Image.
		{name: "NO does not clear a slide label", modality: "SM", sopClass: wholeSlide, imageType: `ORIGINAL\PRIMARY\LABEL\NONE`, burnedIn: "NO", want: anonymize.BurnedInSlideLabel},
		{name: "NO does not clear a slide overview", modality: "SM", sopClass: wholeSlide, imageType: `ORIGINAL\PRIMARY\OVERVIEW\NONE`, burnedIn: "NO", want: anonymize.BurnedInSlideLabel},
		{name: "a specimen label in the image", modality: "SM", sopClass: wholeSlide, imageType: `ORIGINAL\PRIMARY\VOLUME\NONE`, burnedIn: "NO", specimenLabel: "YES", want: anonymize.BurnedInSlideLabel},
		{name: "a volume with no label", modality: "SM", sopClass: wholeSlide, imageType: `ORIGINAL\PRIMARY\VOLUME\NONE`, burnedIn: "NO", specimenLabel: "NO", want: anonymize.BurnedInNone},
		{name: "a slide declared YES", modality: "SM", sopClass: wholeSlide, imageType: `ORIGINAL\PRIMARY\VOLUME\NONE`, burnedIn: "YES", want: anonymize.BurnedInDeclared},
		{name: "NO clears a modality", modality: "PX", burnedIn: "NO", want: anonymize.BurnedInNone},
	} {
		ds := ultrasound(t)
		withValue(t, ds, tagModality, dataelem.CS, c.modality)
		withValue(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, c.sopClass)
		if c.imageType != "" {
			withValue(t, ds, tag.New(0x0008, 0x0008), dataelem.CS, c.imageType)
		}
		if c.burnedIn != "" {
			withValue(t, ds, tagBurnedIn, dataelem.CS, c.burnedIn)
		}
		if c.specimenLabel != "" {
			withValue(t, ds, tag.New(0x0048, 0x0010), dataelem.CS, c.specimenLabel)
		}
		risk, code := anonymize.BurnedInRiskReason(ds)
		if code != c.want || risk != (c.want != anonymize.BurnedInNone) {
			t.Errorf("%s: risk %v, code %q; want code %q", c.name, risk, code, c.want)
		}
		old, reason := anonymize.BurnedInRisk(ds)
		if old != risk || (risk && reason == "") || (!risk && reason != "") {
			t.Errorf("%s: BurnedInRisk gave %v, %q, which does not match the code", c.name, old, reason)
		}
	}
}
