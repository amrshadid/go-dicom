package derive

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/validate"
	"github.com/amrshadid/go-dicom/valuerep"
)

// Equipment is the equipment that makes the new object (General Equipment,
// PS3.3 C.7.5.1, and Enhanced General Equipment, C.7.5.2). It is never
// copied from a source: the source's equipment made the source, and this one
// made the derived object.
//
// Manufacturer, ModelName, SoftwareVersions and DeviceSerialNumber are
// Type 1 in Enhanced General Equipment, so New refuses an Equipment that
// leaves one empty. InstitutionName is Type 3.
type Equipment struct {
	Manufacturer       string // (0008,0070)
	ModelName          string // (0008,1090) Manufacturer's Model Name
	SoftwareVersions   string // (0018,1020), several joined by a backslash
	DeviceSerialNumber string // (0018,1000)
	InstitutionName    string // (0008,0080)
}

// SeriesInfo is what the caller says about the series of the new object
// (General Series, PS3.3 C.7.3.1).
type SeriesInfo struct {
	// Number is Series Number (0020,0011). Zero leaves it empty, as a Type 2
	// attribute with no value.
	Number int
	// Description is Series Description (0008,103E).
	Description string
	// SeriesInstanceUID names an existing series to append the new object to.
	// Empty makes a new series.
	SeriesInstanceUID string
}

// Options say what New makes.
type Options struct {
	// SOPClassUID is the SOP Class of the new object. Required.
	SOPClassUID string
	// Modality is Modality (0008,0060): "SEG", "SR", "PR", "RTSTRUCT", "OT",
	// "DOC", ... Required.
	Modality string
	// UIDRoot is the UID root the new Series and SOP Instance UIDs are made
	// under, when the caller owns one (PS3.5 B.1). Empty makes them under the
	// UUID-derived arc, 2.25 (uid.Generate).
	UIDRoot string
	// Series is the series of the new object.
	Series SeriesInfo
	// Equipment is what made the new object. Required, see Equipment.
	Equipment Equipment
	// CopyFrameOfReference copies the Frame of Reference module (PS3.3
	// C.7.4.1) from the sources, which must agree on it and have one. It is
	// for an object that lies in the sources' space (a segmentation, a
	// parametric map, a structure set, a presentation state of an image); a
	// report or a key object selection does not have the module.
	CopyFrameOfReference bool
	// Now is the clock, for the creation and content dates. Nil is time.Now.
	Now func() time.Time
}

// ConflictError is returned by New when the sources disagree about an
// attribute that says who or what they are about: the patient, the study or
// the frame of reference. Values are the two values found, the first and the
// first that differs from it, as text decoded from each source's character
// set.
type ConflictError struct {
	Tag    tag.Tag
	Name   string
	Values []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("derive: the sources disagree on %s %s (%s): %q and %q; objects of different %s are not merged",
		e.Tag, e.Name, e.Tag.Hex(), e.Values[0], e.Values[1], e.what())
}

func (e *ConflictError) what() string {
	switch e.Tag {
	case studyInstanceUID, accessionNumber, studyID:
		return "studies"
	case frameOfReferenceUID:
		return "frames of reference"
	}
	return "patients"
}

var (
	patientName         = tag.New(0x0010, 0x0010)
	patientID           = tag.New(0x0010, 0x0020)
	issuerOfPatientID   = tag.New(0x0010, 0x0021)
	patientBirthDate    = tag.New(0x0010, 0x0030)
	patientSex          = tag.New(0x0010, 0x0040)
	studyInstanceUID    = tag.New(0x0020, 0x000D)
	accessionNumber     = tag.New(0x0008, 0x0050)
	studyID             = tag.New(0x0020, 0x0010)
	frameOfReferenceUID = tag.New(0x0020, 0x0052)
	seriesInstanceUID   = tag.New(0x0020, 0x000E)
	seriesNumber        = tag.New(0x0020, 0x0011)
	seriesDescription   = tag.New(0x0008, 0x103E)
	modality            = tag.New(0x0008, 0x0060)
	sopClassUID         = tag.New(0x0008, 0x0016)
	sopInstanceUID      = tag.New(0x0008, 0x0018)
	specificCharacter   = dataset.SpecificCharacterSetTag
	instanceCreation    = [2]tag.Tag{tag.New(0x0008, 0x0012), tag.New(0x0008, 0x0013)}
	contentDateTime     = [2]tag.Tag{tag.New(0x0008, 0x0023), tag.New(0x0008, 0x0033)}
	manufacturer        = tag.New(0x0008, 0x0070)
	institutionName     = tag.New(0x0008, 0x0080)
	modelName           = tag.New(0x0008, 0x1090)
	deviceSerialNumber  = tag.New(0x0018, 0x1000)
	softwareVersions    = tag.New(0x0018, 0x1020)
)

// identity are the attributes whose values must agree between the sources:
// they say whose study this is. Every other attribute of the modules is
// taken from the first source that has a value, since two images of one
// study legitimately differ in, for instance, Patient's Age.
var identity = []tag.Tag{
	patientName, patientID, issuerOfPatientID, patientBirthDate, patientSex,
	studyInstanceUID, accessionNumber, studyID,
}

// carriedModules are the tables of PS3.3 whose attributes are carried from
// the sources, by the label of package validate: Patient, Clinical Trial
// Subject, General Study, Patient Study, Clinical Trial Study and Clinical
// Trial Series.
var carriedModules = []string{"C.7-1", "C.7-2b", "C.7-3", "C.7-4a", "C.7-4b", "C.7-5b"}

// filledModules are the tables whose Type 2 attributes the new object has
// when nothing gave them a value: Patient, General Study, General Series and
// General Equipment.
var filledModules = []string{"C.7-1", "C.7-3", "C.7-5a", "C.7-8"}

// New returns the data set of a new object derived from sources: the
// modules the package documentation lists, with the SOP Class and Modality
// of opts. It has no pixels, no content and no IOD-specific attributes; the
// writer of the object adds them. The sources are not changed.
//
// Every source must be non-nil, and at least one must have a Study Instance
// UID. Sources that disagree about the patient, the study or (with
// CopyFrameOfReference) the frame of reference are refused with a
// *ConflictError; an attribute that is empty in one source and has a value in
// another is not a disagreement.
func New(sources []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	if err := checkOptions(opts); err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("derive: no source to derive from")
	}
	for i, s := range sources {
		if s == nil {
			return nil, fmt.Errorf("derive: source %d is nil", i)
		}
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}

	// The new object's own text: what the caller gave, in Go text, which the
	// writer encodes in the declared set. It decides, with the sources' sets,
	// the set of the new object before any text is copied.
	own := []string{opts.Series.Description, opts.Equipment.Manufacturer, opts.Equipment.ModelName,
		opts.Equipment.SoftwareVersions, opts.Equipment.DeviceSerialNumber, opts.Equipment.InstitutionName}
	c := &copier{ctx: context.Background(), sources: sources}
	c.decide(own)
	out := dataset.NewDataset()
	for _, label := range carriedModules {
		if err := c.module(out, label); err != nil {
			return nil, err
		}
	}
	if !out.Contains(studyInstanceUID) || out.TextOrEmpty(studyInstanceUID) == "" {
		return nil, fmt.Errorf("derive: no source has a Study Instance UID (PS3.3 C.7.2.1)")
	}
	if opts.CopyFrameOfReference {
		if err := c.module(out, "C.7-6"); err != nil {
			return nil, err
		}
		if out.TextOrEmpty(frameOfReferenceUID) == "" {
			return nil, fmt.Errorf("derive: a Frame of Reference was asked for and no source has one (PS3.3 C.7.4.1)")
		}
	}

	c.declare(out)

	seriesUID := opts.Series.SeriesInstanceUID
	if seriesUID == "" {
		seriesUID = newUID(opts.UIDRoot)
	}
	date, clock := now().Format("20060102"), now().Format("150405")
	add := func(t tag.Tag, vr dataelem.VR, v any) {
		out.Remove(t)
		_ = out.Add(dataelem.NewDataElement(t, vr, v))
	}
	add(sopClassUID, dataelem.UI, opts.SOPClassUID)
	add(sopInstanceUID, dataelem.UI, newUID(opts.UIDRoot))
	add(modality, dataelem.CS, opts.Modality)
	add(seriesInstanceUID, dataelem.UI, seriesUID)
	if opts.Series.Number != 0 {
		add(seriesNumber, dataelem.IS, opts.Series.Number)
	}
	if opts.Series.Description != "" {
		add(seriesDescription, dataelem.LO, opts.Series.Description)
	}
	add(instanceCreation[0], dataelem.DA, date)
	add(instanceCreation[1], dataelem.TM, clock)
	add(contentDateTime[0], dataelem.DA, date)
	add(contentDateTime[1], dataelem.TM, clock)
	eq := opts.Equipment
	add(manufacturer, dataelem.LO, eq.Manufacturer)
	add(modelName, dataelem.LO, eq.ModelName)
	add(softwareVersions, dataelem.LO, eq.SoftwareVersions)
	add(deviceSerialNumber, dataelem.LO, eq.DeviceSerialNumber)
	if eq.InstitutionName != "" {
		add(institutionName, dataelem.LO, eq.InstitutionName)
	}

	labels := filledModules
	if opts.CopyFrameOfReference {
		labels = append(slices.Clone(labels), "C.7-6")
	}
	for _, label := range labels {
		attrs, _ := validate.ModuleAttributes(label)
		for _, a := range attrs {
			if a.Type == validate.Type2 && !out.Contains(a.Tag) {
				addEmpty(out, a.Tag)
			}
		}
	}
	return out, nil
}

// checkOptions refuses what New cannot make anything of.
func checkOptions(o Options) error {
	if !uid.New(o.SOPClassUID).IsValid() {
		return fmt.Errorf("derive: SOPClassUID %q is not a UID", o.SOPClassUID)
	}
	if o.Modality == "" {
		return fmt.Errorf("derive: Modality is required (PS3.3 C.7.3.1)")
	}
	if err := valuerep.ValidateValue("CS", o.Modality); err != nil {
		return fmt.Errorf("derive: Modality %q: %w", o.Modality, err)
	}
	if o.UIDRoot != "" {
		if _, err := uid.GenerateUnder(o.UIDRoot); err != nil {
			return fmt.Errorf("derive: %w", err)
		}
	}
	if s := o.Series.SeriesInstanceUID; s != "" && !uid.New(s).IsValid() {
		return fmt.Errorf("derive: Series.SeriesInstanceUID %q is not a UID", s)
	}
	if o.Series.Number < 0 {
		return fmt.Errorf("derive: Series.Number %d is negative", o.Series.Number)
	}
	eq := o.Equipment
	for _, f := range []struct{ name, value string }{
		{"Manufacturer", eq.Manufacturer}, {"ModelName", eq.ModelName},
		{"SoftwareVersions", eq.SoftwareVersions}, {"DeviceSerialNumber", eq.DeviceSerialNumber},
	} {
		if strings.TrimSpace(f.value) == "" {
			return fmt.Errorf("derive: Equipment.%s is required: Enhanced General Equipment makes it Type 1 (PS3.3 C.7.5.2), and an object that does not say what made it cannot be traced", f.name)
		}
	}
	return nil
}

// newUID makes a UID under root, or under 2.25 when there is none. The root
// was checked by checkOptions.
func newUID(root string) string {
	if root == "" {
		return uid.Generate()
	}
	u, err := uid.GenerateUnder(root)
	if err != nil {
		panic("derive: " + err.Error()) // checked by checkOptions
	}
	return u
}

// addEmpty adds the attribute at t with no value, under the VR the
// dictionary gives it: an empty sequence for an SQ, which is how a Type 2
// sequence is written without a value.
func addEmpty(ds *dataset.Dataset, t tag.Tag) {
	vr := tag.GlobalDictionary().GetVR(t)
	switch {
	case vr == "SQ":
		_ = ds.SetSequence(t)
	case len(vr) == 2:
		_ = ds.Add(dataelem.NewDataElement(t, dataelem.VR(vr), []byte{}))
	}
}

// copier carries attributes from the sources to the new data set.
type copier struct {
	ctx     context.Context
	sources []*dataset.Dataset
	// promoted is set when the new object is in ISO_IR 192 and what is
	// copied is decoded from each source's set and held as text.
	promoted bool
	// terms are the sources' Specific Character Set terms, when they agree.
	terms []string
}

// module carries the attributes of a module's table, the top level of it,
// from the sources into out. For each attribute the first source that has a
// value is the one carried (the first source that has it at all when none
// has a value, so a Type 2 attribute stays present and empty); for the
// identity attributes and the Frame of Reference UID every source with a
// value must agree with it.
func (c *copier) module(out *dataset.Dataset, label string) error {
	attrs, ok := validate.ModuleAttributes(label)
	if !ok {
		return fmt.Errorf("derive: no table %s", label)
	}
	for _, a := range attrs {
		if a.Tag == specificCharacter {
			continue
		}
		type candidate struct {
			src  *dataset.Dataset
			elem *dataelem.DataElement
		}
		var all []candidate
		for _, src := range c.sources {
			if elem, ok := src.Get(a.Tag); ok {
				all = append(all, candidate{src, elem})
			}
		}
		if len(all) == 0 {
			continue
		}
		pick := all[0]
		for _, cand := range all {
			if !isEmpty(cand.elem) {
				pick = cand
				break
			}
		}
		if a.Tag == frameOfReferenceUID || slices.Contains(identity, a.Tag) {
			want, err := c.text(pick.src, pick.elem)
			if err != nil {
				return fmt.Errorf("derive: %s %s: %w", a.Tag, a.Name, err)
			}
			for _, cand := range all {
				if isEmpty(cand.elem) {
					continue
				}
				got, err := c.text(cand.src, cand.elem)
				if err != nil {
					return fmt.Errorf("derive: %s %s: %w", a.Tag, a.Name, err)
				}
				if got != want {
					return &ConflictError{Tag: a.Tag, Name: a.Name, Values: []string{want, got}}
				}
			}
		}
		copied, err := c.element(pick.src, pick.elem)
		if err != nil {
			return fmt.Errorf("derive: %s %s: %w", a.Tag, a.Name, err)
		}
		out.Remove(a.Tag)
		if err := out.Add(copied); err != nil {
			return fmt.Errorf("derive: %s %s: %w", a.Tag, a.Name, err)
		}
	}
	return nil
}

// isEmpty reports whether an element has no value: no bytes, or a sequence
// with no items.
func isEmpty(e *dataelem.DataElement) bool {
	if seq, ok := e.GetValue().(*sequence.Sequence); ok {
		return seq.Length() == 0
	}
	b, ok := e.Bytes()
	return ok && len(strings.TrimRight(string(b), " \x00")) == 0
}
