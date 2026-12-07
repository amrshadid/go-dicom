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

	// Attributes whose condition is a choice or a fact of the acquisition
	// that no other attribute records: the attribute being there is the
	// record. Each names its section; one table may use it several times.
	"Required if needed to fully specify the orientation of the Patient with respect to gravity.",                                 // 10.12
	"Required if needed to fully specify the orientation of the patient with respect to gravity.",                                 // C.8.4.6, C.8.19.2
	"Required if needed to fully specify the View.",                                                                               // 10.20, C.8.4.11
	"Required if this differs from the natural interpretation.",                                                                   // C.8.12.5, C.8.17.3
	"Required if a related Performed Procedure Protocol SOP Instance was created.",                                                // 10.41
	"Required if Presentation State is created together with the images.",                                                         // 10.42
	"Required if acquisition equipment inserts padding.",                                                                          // C.10.9
	"Required if presentation controls are to be applied to the image or image Frame before rendering in the Structured Display.", // C.11.17
	"Required if synchronized display is specified between Image Boxes.",                                                          // C.11.17
	"Required if the geometry of this input is to be used as the geometry for the blending operation.",                            // C.11.33
	"Required if application level confidentiality is needed and certain recipients are allowed to decrypt all or portions " +
		"of the Encrypted Attributes Data Set.", // C.12.1
	"Required if this document includes content from other documents.",                                       // C.17.2
	"Required if this document is stored with different SOP Instance UIDs in one or more other Studies.",     // C.17.2
	"Required if pertinent evidence from other Requested Procedures needs to be recorded.",                   // C.17.2
	"Required if deformation is performed.",                                                                  // C.20.3
	"Required if a matrix transformation is to be applied prior to deformation.",                             // C.20.3
	"Required if matrix transformation is to be performed after application of the deformation.",             // C.20.3
	"Required if the assessor used comparison SOP Instances.",                                                // C.33.1
	"Required if dose is calculated at a point.",                                                             // C.36.11
	"Required if the Meterset to dose mapping is defined.",                                                   // C.36.11
	"Required if expected values are calculated for in-vivo measurement for this RT Radiation SOP Instance.", // C.36.11
	"Required if a fraction pattern has been defined.",                                                       // C.36.2.1.1
	"Required if beam shall be limited.",                                                                     // C.36.2.2.6
	"Required if the Frame is related to a specific Fraction.",                                               // C.36.2.4.11
	"Required if the image was acquired while therapeutic radiation was applied.",                            // C.36.2.4.8, C.36.27
	"Required if additional RT Accessory Devices are to be used during patient position acquisition.",        // C.36.29
	"Required if this RT Physician Intent replaces a previous version.",                                      // C.36.5
	"Required if the Dosimetric Objective applies to a specific anatomy.",                                    // C.36.6
	"Required if a high-pass filter is used.",                                                                // C.39.7
	"Required if a low-pass filter is used.",                                                                 // C.39.7
	"Required if pixel padding is to be defined as a range rather than a single Value.",                      // C.7.6.3
	"Required if treatment technique requires a dose that would normally require overriding of treatment machine safety " +
		"controls.", // C.8.8.14, C.8.8.21
	"Required if there are multiple devices in the treatment delivery device that can trigger the beam hold.", // C.8.8.21
	"Required if required by law or regulations.",                                                             // C.8.13.5.2
	"Required if segmentation is used to select the en face data volume or surface.",                          // C.8.17.14
	"Required if detector binning was applied to the projection images.",                                      // C.8.21.3.4
	"Required if secondary positioner was used during acquisition.",                                           // C.8.21.3.4
	"Required if the transducer position and/or orientation relative to the volume is not constant.",          // C.8.24.2
	"Required if one or more intervals was excluded.",                                                         // C.8.24.5
	"Required if near point refraction is done.",                                                              // C.8.25.11
	"Required if intermediate point refraction is done.",                                                      // C.8.25.11
	"Required if the device calculated intraocular lens power for the right eye.",                             // C.8.25.16
	"Required if the device calculated intraocular lens power for the left eye.",                              // C.8.25.16
	"Required if astigmatic correction or astigmatism is measured.",                                           // C.8.25.6.1
	"Required if the right lens is measured.",                                                                 // C.8.25.8
	"Required if the left lens is measured.",                                                                  // C.8.25.8
	"Required if Add Near is measured in the lens.",                                                           // C.8.25.8.1
	"Required if Add intermediate is measured in the lens.",                                                   // C.8.25.8.1
	"Required if rotational catheter is used.",                                                                // C.8.27.5
	"Required if Ophthalmic Photography Reference Image available.",                                           // C.8.28.2
	"Required if a quality rating value exists for the corneal topography map.",                               // C.8.30.3
	"Required if a normative data base was used.",                                                             // C.8.30.3
	"Required if X-Ray source can be moved in the coronal anatomical plane.",                                  // C.8.31.2
	"Required if the X-Ray source can be moved in the sagittal anatomical plane.",                             // C.8.31.2
	"Required if the detector can be moved in the row direction.",                                             // C.8.31.3
	"Required if the detector can be moved in the column direction.",                                          // C.8.31.3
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

	// PS3.3 C.7.6.1 (General Image Module): Patient Orientation. Read as
	// the earlier wording of the sentence said it, and as dciodvfy reads
	// it: required unless the image requires Image Orientation (Patient)
	// and Image Position (Patient), or requires Image Orientation (Slide).
	// Read word for word, the second "does not require" would hold of
	// almost every image, a CT among them, which the first clause shows is
	// not meant. It is not taken as forbidding the attribute where it is
	// not required: images that need none often carry it (a CT's "L\P"),
	// and dciodvfy allows it there too.
	"Required if image does not require Image Orientation (Patient) (0020,0037) and Image Position (Patient) " +
		"(0020,0032) or if image does not require Image Orientation (Slide) (0048,0102).": {Test: NotRequiredByIOD,
		Tag: 0x00480102, Otherwise: true, And: []Condition{{Test: NotRequiredByIOD, Tag: 0x00200037,
			Or: []Condition{{Test: NotRequiredByIOD, Tag: 0x00200032}}}}},

	// PS3.3 C.7.6.3 (Image Pixel Description Macro, and the two floating
	// point Image Pixel modules): Pixel Aspect Ratio "Required if the aspect
	// ratio values do not have a ratio of 1:1 and the physical pixel spacing
	// is not specified by Pixel Spacing, or Imager Pixel Spacing or Nominal
	// Scanned Pixel Spacing, either for the entire Image or per-frame in a
	// Functional Group Macro." Read as its second half, no physical pixel
	// spacing at the top level, which is what dciodvfy reads of it ("Shall
	// not be present when ImagerPixelSpacing is present"), so a Pixel Aspect
	// Ratio beside a spacing is present where its condition does not hold
	// (PS3.5 7.4.2). The first half, a ratio other than 1:1, is not read:
	// it is left undecided (RecordedOnlyHere with no attribute), so a ratio
	// with no spacing is not judged, and none is not required. A spacing in
	// a functional group is not looked for, which only misses an error.
	"Required if the aspect ratio values do not have a ratio of 1:1 and the physical pixel spacing is not " +
		"specified by Pixel Spacing (0028,0030), or Imager Pixel Spacing (0018,1164) or Nominal Scanned Pixel " +
		"Spacing (0018,2010), either for the entire Image or per-frame in a Functional Group Macro.": {Test: IsAbsent,
		Tag: 0x00280030, And: []Condition{{Test: IsAbsent, Tag: 0x00181164}, {Test: IsAbsent, Tag: 0x00182010},
			{Test: RecordedOnlyHere}}},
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
