package validate

import "strings"

// The conditions below are prose that the generator cannot read, decided
// here by hand, as dciodvfy decides its own. Each is matched by its exact
// text in the tables of PS3.3 the package was generated from, so a new
// edition that rewords one leaves it prose again rather than misread; the
// tests fail for an entry that no longer matches anything.

// recordedOnlyHere are conditions about a fact that the data set records
// only in the module, functional group macro or attribute the condition is
// for: whether cardiac synchronization was applied is said by the Cardiac
// Synchronization module (PS3.3 C.7.6.18.1) and by nothing else, and
// whether an attribute was consistent in the images a legacy converted
// image was made from (A.70, A.71, A.72) by the attribute being there. Such
// a condition holds when what it is for is there (RecordedOnlyHere): its
// absence is not reported, nor its presence.
var recordedOnlyHere = []string{
	// Modules.
	"Required if the SOP Instance was created in response to a Frame-Level retrieve request", // Frame Extraction, C.12.3
	"Required if time synchronization was applied.",                                          // Synchronization, C.7.4.2
	"Required if time synchronization was applied",
	"shall be present if system time is synchronized to an external reference. May be present otherwise.",
	"Required if annotation is present.", // Waveform Annotation, C.10.10
	"Required if annotation is present",
	"Required if cardiac synchronization was applied.", // Cardiac Synchronization, C.7.6.18.1
	"Required if cardiac synchronization was used",
	"Required if respiratory synchronization was applied.", // Respiratory Synchronization, C.7.6.18.2
	"Required if respiratory synchronization was applied for image acquisition.",
	"Required if bulk motion synchronization was applied.", // Bulk Motion Synchronization, C.7.6.18.3
	"Required if contrast media was used in this image",    // Contrast/Bolus, C.7.6.4
	"Required if contrast media was used in this Image",
	"Required if contrast media was used in this image.",
	"Required if contrast media was applied.", // Enhanced Contrast/Bolus, C.7.6.4b
	"Required if contrast media were applied.",
	"Required if contrast media was used",
	"Required if contrast media was applied and the system is able to register contrast usage.",
	"Required if the Imaging Subject is a Specimen", // Specimen, C.7.6.22
	"Required if Imaging Subject is a specimen",
	"Required if Graphic Annotations are to be applied to referenced image(s)", // Graphic Annotation, C.10.5
	"Required if Graphic Annotations are to be applied",
	"Required if Graphic Annotations or Overlays are to be applied to referenced image(s)", // Graphic Layer, C.10.7
	"Required if rotation or flipping are to be applied to referenced image(s)",            // Spatial Transformation, C.10.6
	"Required if rotation or flipping are to be applied",
	"Required if rotation, flipping or magnification are to be applied to referenced image(s)",
	"Required if a VOI LUT is to be applied to referenced image(s)",              // Softcopy VOI LUT, C.11.8
	"Required if a Modality LUT is to be applied to referenced image(s)",         // Modality LUT, C.11.1
	"Required if the VOI LUT stage is not an identity transformation",            // VOI LUT, C.11.2
	"Required if there is a sequential temporal relationship between all Frames", // Cine, C.7.6.5
	"Required if pixel data is Multi-frame Cine data",
	"Required if pixel data is Multi-frame Cine Data",
	"Required if Multi-frame Image is a cine image.",
	"Required if the referenced image(s) are multi-frame and are to be subtracted", // Mask, C.7.6.10
	"Required if the referenced image(s) are to be subtracted",
	"Required if the Image may be subtracted",
	"Required if the referenced image(s) are to be displayed with a prescribed preference", // XA/XRF Presentation State Presentation, C.11.15
	"Required if a quality rating value exists for this SOP Instance",
	"Required if the dose delivered is tracked.",
	"Required if Overlay data contains multiple Frames.", // Multi-frame Overlay, C.9.3
	"Required if Overlay Data contains multiple Frames",

	// Functional Group Macros.
	"Required if the image or Frame has been derived from another SOP Instance.", // Derivation Image, C.7.6.16.2.6
	"Required if the image or Frame has been planned on another image or Frame. May be present otherwise",
	"Required if the image or Frame has been planned on another image or Frame, may be present otherwise.",
	"Required if the image or Frame has been planned on another image or Frame. May be present otherwise.",
	"Required if Referenced Image Sequence (0008,1140) was present in any of the Classic Images that were converted.",
	"Required if Source Image Sequence (0008,2112) was present in any of the Classic Images that were converted.",
	"Required if Irradiation Event UID (0008,3010) was present in any of the Classic Images that were converted.",
	"Required if created by conversion from a DICOM source",

	// Attributes.
	"Required if present and consistent in the contributing SOP Instances.",
	"Required if present and have an equal value in the contributing SOP Instances.",
	"Required if a Performed Procedure Step SOP Class was involved in the creation of this Series.",
	"Required if the right eye is measured.",
	"Required if the left eye is measured.",
}

// manualConditions are prose conditions that can be decided from the data
// set, each read here as data.
var manualConditions = map[string]*Condition{
	// PS3.3 C.7.3.1 (General Series Module): Laterality "Required if the
	// body part examined is a paired structure and ... are not present";
	// whether a part is paired is PS3.16 Table L-5.
	"Required if the body part examined is a paired structure and Image Laterality (0020,0062) or Frame " +
		"Laterality (0020,9072) or Measurement Laterality (0024,0113) are not present.": {Test: IsPairedStructure,
		And: []Condition{{Test: IsAbsent, Tag: 0x00200062}, {Test: IsAbsent, Tag: 0x00209072}, {Test: IsAbsent, Tag: 0x00240113}}},
}

// holdsForAnInstance are the beginnings of conditions on an inclusion that
// hold of every instance checked here: the Image Pixel Description Macro is
// in the Image Pixel module (PS3.3 C.7.6.3) "if the IOD is not being
// transferred in a STOW-RS Request and is not encoded as metadata and
// compressed bulk pixel data", and a data set or file checked is neither.
var holdsForAnInstance = []string{
	"Required if the IOD is not being transferred in a STOW-RS Request and is not encoded as metadata",
}

// includedUnconditionally reports whether an inclusion's condition holds of
// every instance (holdsForAnInstance).
func includedUnconditionally(condition string) bool {
	for _, p := range holdsForAnInstance {
		if strings.HasPrefix(condition, p) {
			return true
		}
	}
	return false
}

// manualUses counts, for the tests, how many rows each manual entry was
// applied to.
var manualUses = map[string]int{}

func init() {
	only := map[string]bool{}
	for _, s := range recordedOnlyHere {
		only[s] = true
	}
	read := func(text string, own uint32) *Condition {
		if only[text] {
			manualUses[text]++
			return &Condition{Test: RecordedOnlyHere, Tag: own}
		}
		if c, ok := manualConditions[text]; ok {
			manualUses[text]++
			return c
		}
		return nil
	}
	for _, t := range tables {
		for i := range t.Rows {
			r := &t.Rows[i]
			if r.Include != "" && includedUnconditionally(r.Condition) {
				manualUses[r.Condition]++
				continue
			}
			if r.Include == "" && r.When == nil && r.Condition != "" && r.Mask == 0 {
				r.When = read(r.Condition, r.Tag)
			}
		}
	}
	for _, iod := range iods {
		for i := range iod.Modules {
			if m := &iod.Modules[i]; m.Usage == Conditional && m.When == nil {
				m.When = read(m.Condition, 0)
			}
		}
		for i := range iod.FunctionalGroups {
			if fg := &iod.FunctionalGroups[i]; fg.Usage == Conditional && fg.When == nil {
				fg.When = read(fg.Condition, 0)
			}
		}
	}
}
