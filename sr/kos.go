package sr

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// A Key Object Selection document (PS3.3 A.35.4, TID 2010) is how DICOM
// says "these instances, for this reason": a list of references under a
// coded title. The title is what matters. "Of Interest" flags images for a
// reader; "Rejected for Quality Reasons" and the other rejection titles of
// IHE Imaging Object Change Management tell an archive to hide or delete
// what the document names; "Rejection Withdrawn" takes such a rejection back;
// "Manifest" lists what was exported or shared.
//
// The references appear twice. The content tree holds one IMAGE, WAVEFORM or
// COMPOSITE item per instance, with frame and segment numbers where only part
// of it is meant. The Current Requested Procedure Evidence Sequence (0040,A375)
// holds the same instances arranged by study and series, with where to
// retrieve them. A reader acting on a rejection needs both: the content items
// say what, the evidence says where.

// KeyObjectSelectionSOPClassUID is the Key Object Selection Document Storage
// SOP Class, PS3.4 B.5.
const KeyObjectSelectionSOPClassUID = "1.2.840.10008.5.1.4.1.1.88.59"

// Codes of CID 7010 "Key Object Selection Document Title", scheme DCM, as
// PS3.16 (2026) lists them. The code value is the constant; its meaning is
// in the comment.
const (
	KOSTitleOfInterest                     = "113000" // Of Interest
	KOSTitleRejectedForQualityReasons      = "113001" // Rejected for Quality Reasons
	KOSTitleForReferringProvider           = "113002" // For Referring Provider
	KOSTitleForSurgery                     = "113003" // For Surgery
	KOSTitleForTeaching                    = "113004" // For Teaching
	KOSTitleForConference                  = "113005" // For Conference
	KOSTitleForTherapy                     = "113006" // For Therapy
	KOSTitleForPatient                     = "113007" // For Patient
	KOSTitleForPeerReview                  = "113008" // For Peer Review
	KOSTitleForResearch                    = "113009" // For Research
	KOSTitleQualityIssue                   = "113010" // Quality Issue
	KOSTitleBestInSet                      = "113013" // Best In Set
	KOSTitleForPrinting                    = "113018" // For Printing
	KOSTitleForReportAttachment            = "113020" // For Report Attachment
	KOSTitleForLitigation                  = "113021" // For Litigation
	KOSTitleCollectionOfPresentationStates = "113022" // Collection of Presentation States
	KOSTitleManifest                       = "113030" // Manifest
	KOSTitleSignedManifest                 = "113031" // Signed Manifest
	KOSTitleCompleteStudyContent           = "113032" // Complete Study Content
	KOSTitleSignedCompleteStudyContent     = "113033" // Signed Complete Study Content
	KOSTitleCompleteAcquisitionContent     = "113034" // Complete Acquisition Content
	KOSTitleSignedCompleteAcquisition      = "113035" // Signed Complete Acquisition Content
	KOSTitleGroupOfFramesForDisplay        = "113036" // Group of Frames for Display
	KOSTitleRejectedForPatientSafety       = "113037" // Rejected for Patient Safety Reasons
	KOSTitleIncorrectModalityWorklistEntry = "113038" // Incorrect Modality Worklist Entry
	KOSTitleDataRetentionPolicyExpired     = "113039" // Data Retention Policy Expired
	KOSTitleRejectionWithdrawn             = "131360" // Rejection Withdrawn
	KOSTitleManifestWithDescription        = "131560" // Manifest with Description
	KOSTitleDiagnosticSourceImages         = "128181" // Diagnostic Source Images
	KOSTitleSegmentationResult             = "128182" // Segmentation Result
	KOSTitleRegistrationResult             = "128183" // Registration Result
	KOSTitleForDiagnosis                   = "128195" // For Diagnosis
	KOSTitleForSegmentation                = "128196" // For Segmentation
	KOSTitleDiagnosisInputUsed             = "128218" // Diagnosis Input Used
)

// Concept names TID 2010 uses for the items below the title, scheme DCM.
const (
	KOSConceptDocumentTitleModifier = "113011" // Document Title Modifier
	KOSConceptKeyObjectDescription  = "113012" // Key Object Description
	KOSConceptProcedureCode         = "121023" // Procedure Code
	KOSConceptImageLibrary          = "111028" // Image Library
)

// IsRejection reports whether code is one of the four CID 7010 titles that
// reject the instances a document references: Rejected for Quality Reasons
// (113001), Rejected for Patient Safety Reasons (113037), Incorrect Modality
// Worklist Entry (113038) and Data Retention Policy Expired (113039), each in
// scheme DCM. These are the titles IHE Imaging Object Change Management acts
// on.
//
// Rejection Withdrawn (131360) is not one: it undoes a rejection rather than
// making one, and an archive that treated it as a rejection would hide the
// very instances it restores. IsRejectionWithdrawal reports it. Quality Issue
// (113010) flags instances without rejecting them, and is not one either.
func IsRejection(code *Code) bool {
	if code == nil || code.SchemeDesignator != "DCM" {
		return false
	}
	switch code.Value {
	case KOSTitleRejectedForQualityReasons, KOSTitleRejectedForPatientSafety,
		KOSTitleIncorrectModalityWorklistEntry, KOSTitleDataRetentionPolicyExpired:
		return true
	}
	return false
}

// IsRejectionWithdrawal reports whether code is Rejection Withdrawn
// (131360, DCM): the title of a document that reverses an earlier rejection
// of the instances it references.
func IsRejectionWithdrawal(code *Code) bool {
	return code != nil && code.SchemeDesignator == "DCM" && code.Value == KOSTitleRejectionWithdrawn
}

// Errors ReadKeyObjectSelection returns, each wrapped with the detail.
var (
	// ErrNotKeyObjectSelection: the SOP Class UID is not
	// KeyObjectSelectionSOPClassUID.
	ErrNotKeyObjectSelection = errors.New("sr: not a Key Object Selection document")

	// ErrTooManyReferences: a list of references is longer than
	// KeyObjectSelectionOptions.MaxReferences.
	ErrTooManyReferences = errors.New("sr: the Key Object Selection holds more references than allowed")

	// ErrMalformedKeyObjectSelection: the document does not have the shape
	// TID 2010 and the SR Document modules require — no title, a reference
	// without its UIDs, a value that cannot be read.
	ErrMalformedKeyObjectSelection = errors.New("sr: malformed Key Object Selection document")
)

// DefaultMaxKeyObjectReferences is the limit on each list of references
// when the caller gives none. Manifests of several thousand instances exist
// in public data; this is well above them and well below what would exhaust
// memory.
const DefaultMaxKeyObjectReferences = 1 << 17

// KeyObjectSelectionOptions bounds what ReadKeyObjectSelection reads.
type KeyObjectSelectionOptions struct {
	// MaxReferences is the most entries each of the three lists — content
	// item references, evidence instances and identical documents — may
	// have. Zero means DefaultMaxKeyObjectReferences.
	MaxReferences int
}

// KeyObjectSelection is what a Key Object Selection document says.
type KeyObjectSelection struct {
	// Title is the root's Concept Name: a CID 7010 code saying why the
	// instances were selected.
	Title *Code

	// TitleModifiers are the HAS CONCEPT MOD CODE items named Document Title
	// Modifier (113011, DCM): for a rejection for quality reasons, a CID 7011
	// reason; for Best In Set, a CID 7012 scope; otherwise whatever the
	// creator chose.
	TitleModifiers []Code

	// ProcedureCodes are the HAS CONCEPT MOD CODE items named Procedure Code
	// (121023, DCM).
	ProcedureCodes []Code

	// Description is the TEXT item Key Object Description (113012, DCM), or
	// "" when there is none.
	Description string

	// References are the IMAGE, WAVEFORM and COMPOSITE items of the content
	// tree, in document order, which TID 2010 notes may be significant.
	References []KeyObjectReference

	// Evidence is the Current Requested Procedure Evidence Sequence
	// (0040,A375) flattened to one entry per instance.
	Evidence []HierarchicalReference

	// IdenticalDocuments is the Identical Documents Sequence (0040,A525)
	// flattened the same way: copies of this document stored elsewhere,
	// which a rejection or its withdrawal must reach as well.
	IdenticalDocuments []HierarchicalReference

	// ImageLibrary is the Image Library container (TID 1600) of a Manifest
	// with Description (TID 2010 row 11), read as the content tree it is, with
	// the typed values of its items; nil when the document has none. It
	// describes instances the references name, and ToDataset writes it back.
	ImageLibrary *ContentItem
}

// KeyObjectReference is one IMAGE, WAVEFORM or COMPOSITE content item.
type KeyObjectReference struct {
	// ValueType is IMAGE, WAVEFORM or COMPOSITE.
	ValueType string

	SOPClassUID    string // Referenced SOP Class UID (0008,1150)
	SOPInstanceUID string // Referenced SOP Instance UID (0008,1155)

	// FrameNumbers is Referenced Frame Number (0008,1160): the frames meant,
	// when not the whole instance.
	FrameNumbers []int

	// SegmentNumbers is Referenced Segment Number (0062,000B), for a
	// segmentation.
	SegmentNumbers []int

	// PresentationState is the Referenced SOP Sequence item inside an IMAGE
	// reference that names a presentation state to show the image with, and
	// RealWorldValueMappings the Referenced Real World Value Mapping Instance
	// Sequence (0008,114B) of the reference (PS3.3 C.18.3). Both are nil
	// when the reference has none.
	PresentationState      *Reference
	RealWorldValueMappings []Reference
}

// HierarchicalReference is one instance of a Hierarchical SOP Instance
// Reference Macro (PS3.3 Table C.17-3), with its study and series.
type HierarchicalReference struct {
	StudyInstanceUID  string
	SeriesInstanceUID string
	SOPClassUID       string
	SOPInstanceUID    string

	// RetrieveAETitles is Retrieve AE Title (0008,0054) of the series, every
	// value of it.
	RetrieveAETitles []string

	// RetrieveLocationUID (0040,E011) and RetrieveURL (0008,1190) are the
	// series' other ways of saying where it can be retrieved.
	RetrieveLocationUID string
	RetrieveURL         string
}

var (
	tagSOPClassUID           = tag.New(0x0008, 0x0016)
	tagEvidenceSequence      = tag.New(0x0040, 0xA375)
	tagIdenticalDocuments    = tag.New(0x0040, 0xA525)
	tagStudyInstanceUID      = tag.New(0x0020, 0x000D)
	tagSeriesInstanceUID     = tag.New(0x0020, 0x000E)
	tagReferencedSeriesSeq   = tag.New(0x0008, 0x1115)
	tagRetrieveAETitle       = tag.New(0x0008, 0x0054)
	tagRetrieveLocationUID   = tag.New(0x0040, 0xE011)
	tagRetrieveURL           = tag.New(0x0008, 0x1190)
	tagReferencedFrameNumber = tag.New(0x0008, 0x1160)
	tagReferencedSegmentNum  = tag.New(0x0062, 0x000B)
)

// ReadKeyObjectSelection reads a Key Object Selection document.
//
// The data set's SOP Class UID must be KeyObjectSelectionSOPClassUID, or the
// error wraps ErrNotKeyObjectSelection. A list longer than the limit returns
// an error wrapping ErrTooManyReferences, and a document without the shape
// TID 2010 requires one wrapping ErrMalformedKeyObjectSelection. It reads the
// root's own items, and the Image Library of a Manifest with Description as a
// content tree (ImageLibrary).
func ReadKeyObjectSelection(ds *dataset.Dataset, opts ...KeyObjectSelectionOptions) (kos *KeyObjectSelection, err error) {
	if ds == nil {
		return nil, fmt.Errorf("%w: no data set", ErrMalformedKeyObjectSelection)
	}
	// A crafted data set can hold values no reader here expects. Each read
	// is checked, and this is the backstop that keeps a missed case an error.
	defer func() {
		if r := recover(); r != nil {
			kos, err = nil, fmt.Errorf("%w: recovered from %v", ErrMalformedKeyObjectSelection, r)
		}
	}()

	limit := DefaultMaxKeyObjectReferences
	if len(opts) > 0 && opts[0].MaxReferences > 0 {
		limit = opts[0].MaxReferences
	}

	if class := srString(ds, tagSOPClassUID); class != KeyObjectSelectionSOPClassUID {
		return nil, fmt.Errorf("%w: its SOP Class UID is %q, not %s", ErrNotKeyObjectSelection,
			class, KeyObjectSelectionSOPClassUID)
	}
	if vt := srString(ds, tagValueType); vt != ValueTypeContainer {
		return nil, fmt.Errorf("%w: the root's Value Type is %q, not CONTAINER", ErrMalformedKeyObjectSelection, vt)
	}

	out := &KeyObjectSelection{Title: readCode(ds, tagConceptNameCodeSeq)}
	if out.Title == nil || out.Title.Value == "" {
		return nil, fmt.Errorf("%w: the root has no Concept Name Code Sequence, so no document title",
			ErrMalformedKeyObjectSelection)
	}

	children, err := boundedItems(ds, tagContentSequence, -1)
	if err != nil {
		return nil, err
	}
	for i, child := range children {
		if err := out.readContentItem(child, i+1, limit); err != nil {
			return nil, err
		}
	}

	if out.Evidence, err = readHierarchical(ds, tagEvidenceSequence, "Current Requested Procedure Evidence", limit); err != nil {
		return nil, err
	}
	if out.IdenticalDocuments, err = readHierarchical(ds, tagIdenticalDocuments, "Identical Documents", limit); err != nil {
		return nil, err
	}
	return out, nil
}

// readContentItem reads one item of the root's Content Sequence.
func (k *KeyObjectSelection) readContentItem(item *dataset.Dataset, ordinal, limit int) error {
	valueType := srString(item, tagValueType)
	concept := readCode(item, tagConceptNameCodeSeq)
	isDCM := func(value string) bool {
		return concept != nil && concept.SchemeDesignator == "DCM" && concept.Value == value
	}

	switch valueType {
	case ValueTypeImage, ValueTypeWaveform, ValueTypeComposite:
		if len(k.References) >= limit {
			return fmt.Errorf("%w: more than %d content item references", ErrTooManyReferences, limit)
		}
		ref, err := readKeyObjectReference(item, valueType, ordinal)
		if err != nil {
			return err
		}
		k.References = append(k.References, ref)

	case ValueTypeCode:
		code := readCode(item, tagConceptCodeSeq)
		switch {
		case code == nil:
			// Not one TID 2010 models; an observer context item, say.
		case isDCM(KOSConceptDocumentTitleModifier):
			if len(k.TitleModifiers) >= limit {
				return fmt.Errorf("%w: more than %d title modifiers", ErrTooManyReferences, limit)
			}
			k.TitleModifiers = append(k.TitleModifiers, *code)
		case isDCM(KOSConceptProcedureCode):
			if len(k.ProcedureCodes) >= limit {
				return fmt.Errorf("%w: more than %d procedure codes", ErrTooManyReferences, limit)
			}
			k.ProcedureCodes = append(k.ProcedureCodes, *code)
		}

	case ValueTypeText:
		if isDCM(KOSConceptKeyObjectDescription) && k.Description == "" {
			k.Description = srString(item, tagTextValue)
		}

	case ValueTypeContainer:
		if concept != nil && concept.SchemeDesignator == "DCM" && concept.Value == KOSConceptImageLibrary && k.ImageLibrary == nil {
			library, err := readContentItem(item, 1)
			if err != nil {
				return fmt.Errorf("%w: the Image Library: %v", ErrMalformedKeyObjectSelection, err)
			}
			k.ImageLibrary = library
		}
	}
	return nil
}

// readKeyObjectReference reads an IMAGE, WAVEFORM or COMPOSITE item.
func readKeyObjectReference(item *dataset.Dataset, valueType string, ordinal int) (KeyObjectReference, error) {
	refs, err := boundedItems(item, tagReferencedSOPSeq, 1)
	if err != nil {
		return KeyObjectReference{}, err
	}
	if len(refs) != 1 {
		return KeyObjectReference{}, fmt.Errorf("%w: content item %d (%s) has %d items in its "+
			"Referenced SOP Sequence, and must have one", ErrMalformedKeyObjectSelection, ordinal, valueType, len(refs))
	}
	ref := refs[0]
	out := KeyObjectReference{
		ValueType:      valueType,
		SOPClassUID:    srString(ref, tagReferencedSOPClass),
		SOPInstanceUID: srString(ref, tagReferencedSOPInst),
	}
	if out.SOPClassUID == "" || out.SOPInstanceUID == "" {
		return KeyObjectReference{}, fmt.Errorf("%w: content item %d (%s) references no SOP Class "+
			"or SOP Instance UID", ErrMalformedKeyObjectSelection, ordinal, valueType)
	}
	if valueType == ValueTypeImage {
		var ignored []Issue
		if d := readReferenceDetails(ref, valueType, &ignored); d != nil {
			out.PresentationState, out.RealWorldValueMappings = d.PresentationState, d.RealWorldValueMappings
		}
	}
	if out.FrameNumbers, err = readISList(ref, tagReferencedFrameNumber); err != nil {
		return KeyObjectReference{}, fmt.Errorf("%w: content item %d: %v", ErrMalformedKeyObjectSelection, ordinal, err)
	}
	if out.SegmentNumbers, err = readUSList(ref, tagReferencedSegmentNum); err != nil {
		return KeyObjectReference{}, fmt.Errorf("%w: content item %d: %v", ErrMalformedKeyObjectSelection, ordinal, err)
	}
	return out, nil
}

// readHierarchical flattens a sequence of Hierarchical SOP Instance
// Reference Macro items: study, then Referenced Series Sequence, then
// Referenced SOP Sequence.
func readHierarchical(ds *dataset.Dataset, t tag.Tag, name string, limit int) ([]HierarchicalReference, error) {
	studies, err := boundedItems(ds, t, -1)
	if err != nil {
		return nil, err
	}
	var out []HierarchicalReference
	for si, study := range studies {
		studyUID := srString(study, tagStudyInstanceUID)
		if studyUID == "" {
			return nil, fmt.Errorf("%w: %s item %d has no Study Instance UID", ErrMalformedKeyObjectSelection, name, si+1)
		}
		seriesItems, err := boundedItems(study, tagReferencedSeriesSeq, -1)
		if err != nil {
			return nil, err
		}
		for ri, series := range seriesItems {
			seriesUID := srString(series, tagSeriesInstanceUID)
			if seriesUID == "" {
				return nil, fmt.Errorf("%w: %s study %d, series %d has no Series Instance UID",
					ErrMalformedKeyObjectSelection, name, si+1, ri+1)
			}
			var aeTitles []string
			if ae := srString(series, tagRetrieveAETitle); ae != "" {
				for _, v := range strings.Split(ae, "\\") {
					if v = strings.TrimSpace(v); v != "" {
						aeTitles = append(aeTitles, v)
					}
				}
			}
			location := srString(series, tagRetrieveLocationUID)
			url := srString(series, tagRetrieveURL)

			instances, err := boundedItems(series, tagReferencedSOPSeq, -1)
			if err != nil {
				return nil, err
			}
			for ii, inst := range instances {
				if len(out) >= limit {
					return nil, fmt.Errorf("%w: more than %d instances in the %s Sequence", ErrTooManyReferences, limit, name)
				}
				ref := HierarchicalReference{
					StudyInstanceUID:    studyUID,
					SeriesInstanceUID:   seriesUID,
					SOPClassUID:         srString(inst, tagReferencedSOPClass),
					SOPInstanceUID:      srString(inst, tagReferencedSOPInst),
					RetrieveAETitles:    aeTitles,
					RetrieveLocationUID: location,
					RetrieveURL:         url,
				}
				if ref.SOPClassUID == "" || ref.SOPInstanceUID == "" {
					return nil, fmt.Errorf("%w: %s study %d, series %d, instance %d has no SOP Class "+
						"or SOP Instance UID", ErrMalformedKeyObjectSelection, name, si+1, ri+1, ii+1)
				}
				out = append(out, ref)
			}
		}
	}
	return out, nil
}

// boundedItems returns the data sets of a sequence. An element present but
// not a sequence, or an item that is not a data set, is malformed. max < 0
// means no limit; otherwise a longer sequence returns max+1 items so the
// caller can say how it differs.
func boundedItems(ds *dataset.Dataset, t tag.Tag, max int) ([]*dataset.Dataset, error) {
	elem, ok := ds.Get(t)
	if !ok {
		return nil, nil
	}
	value := elem.GetValue()
	if value == nil {
		return nil, nil
	}
	seq, ok := value.(*sequence.Sequence)
	if !ok {
		if raw, isBytes := value.([]byte); isBytes && len(raw) == 0 {
			return nil, nil // an empty sequence read without its VR
		}
		return nil, fmt.Errorf("%w: %s is not a sequence (%T)", ErrMalformedKeyObjectSelection, t, value)
	}
	n := seq.Length()
	if max >= 0 && n > max+1 {
		n = max + 1
	}
	out := make([]*dataset.Dataset, 0, n)
	for i := 0; i < n; i++ {
		item, err := seq.Get(i)
		if err != nil {
			return nil, fmt.Errorf("%w: %s item %d: %v", ErrMalformedKeyObjectSelection, t, i+1, err)
		}
		inner, ok := item.(*dataset.Dataset)
		if !ok || inner == nil {
			return nil, fmt.Errorf("%w: %s item %d is not a data set (%T)", ErrMalformedKeyObjectSelection, t, i+1, item)
		}
		out = append(out, inner)
	}
	return out, nil
}

// parseISList reads an IS value of one or more integers, leniently: the
// integers it holds, in order, and the pieces that are not one.
func parseISList(ds *dataset.Dataset, t tag.Tag) (out []int, bad []string) {
	text := srString(ds, t)
	if text == "" {
		return nil, nil
	}
	for _, p := range strings.Split(text, "\\") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			bad = append(bad, p)
			continue
		}
		out = append(out, n)
	}
	return out, bad
}

// readISList reads an IS value of one or more integers, and refuses one that is
// not an integer.
func readISList(ds *dataset.Dataset, t tag.Tag) ([]int, error) {
	out, bad := parseISList(ds, t)
	if len(bad) > 0 {
		return nil, fmt.Errorf("%s holds %q, which is not an integer", t, bad[0])
	}
	return out, nil
}

// parseUSList reads a US value of one or more 16-bit numbers, which Bytes
// gives little-endian: the whole values it holds, and whether bytes were left
// over after them.
func parseUSList(ds *dataset.Dataset, t tag.Tag) (out []int, odd bool) {
	raw := dsRaw(ds, t)
	for i := 0; i+2 <= len(raw); i += 2 {
		out = append(out, int(binary.LittleEndian.Uint16(raw[i:])))
	}
	return out, len(raw)%2 != 0
}

// readUSList reads a US value of one or more 16-bit numbers, which Bytes
// gives little-endian, and refuses one that is not a whole number of them.
func readUSList(ds *dataset.Dataset, t tag.Tag) ([]int, error) {
	elem, ok := ds.Get(t)
	if !ok {
		return nil, nil
	}
	raw, ok := elem.Bytes()
	if !ok {
		return nil, fmt.Errorf("%s cannot be read as US", t)
	}
	if len(raw)%2 != 0 {
		return nil, fmt.Errorf("%s is %d bytes, not a whole number of US values", t, len(raw))
	}
	out, _ := parseUSList(ds, t)
	if out == nil {
		out = make([]int, 0)
	}
	return out, nil
}
