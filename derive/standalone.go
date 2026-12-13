package derive

import (
	"fmt"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// NewStandalone returns the data set of a new object that is derived from
// nothing: a picture, a document, a mesh with no study behind it. It is what
// New is for a caller that has no source data set, and the identity it makes
// is made the same way.
//
// patient holds the Patient and General Study attributes the caller knows (a
// template file's, or the values of flags); it may be nil. Its elements are
// copied as they are. The Study Instance UID is the one patient holds, or a
// new study is started, with today's Study Date and Study Time unless patient
// gives them. A new series, a new SOP Instance UID and the dates of the
// making are always made, the Type 2 attributes of the Patient and General
// Study modules are present and empty when nothing gave them a value (PS3.5
// 7.4.3), and the Modality is opts.Modality unless patient has one.
//
// Of opts, SOPClassUID and Modality are required; UIDRoot, Series and Now are
// as for New. Equipment is written when it names a manufacturer, and is not
// required: an object with no source is not traced to one. CopyFrameOfReference
// is ignored, there is nothing to copy it from.
func NewStandalone(patient *dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	if !uid.New(opts.SOPClassUID).IsValid() {
		return nil, fmt.Errorf("derive: SOPClassUID %q is not a UID", opts.SOPClassUID)
	}
	if opts.Modality == "" {
		return nil, fmt.Errorf("derive: Modality is required (PS3.3 C.7.3.1)")
	}
	if opts.UIDRoot != "" {
		if _, err := uid.GenerateUnder(opts.UIDRoot); err != nil {
			return nil, fmt.Errorf("derive: %w", err)
		}
	}
	if s := opts.Series.SeriesInstanceUID; s != "" && !uid.New(s).IsValid() {
		return nil, fmt.Errorf("derive: Series.SeriesInstanceUID %q is not a UID", s)
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	out := dataset.NewDataset()
	if patient != nil {
		for _, e := range patient.GetAll() {
			_ = out.Add(dataset.CloneElement(e))
		}
	}
	t := now()
	date, clock := t.Format("20060102"), t.Format("150405")
	set := func(tg tag.Tag, vr dataelem.VR, v any) {
		out.Remove(tg)
		_ = out.Add(dataelem.NewDataElement(tg, vr, v))
	}
	if !out.Contains(studyInstanceUID) || out.TextOrEmpty(studyInstanceUID) == "" {
		set(studyInstanceUID, dataelem.UI, newUID(opts.UIDRoot))
		if !out.Contains(tag.New(0x0008, 0x0020)) {
			set(tag.New(0x0008, 0x0020), dataelem.DA, date)
		}
		if !out.Contains(tag.New(0x0008, 0x0030)) {
			set(tag.New(0x0008, 0x0030), dataelem.TM, clock)
		}
	}
	seriesUID := opts.Series.SeriesInstanceUID
	if seriesUID == "" {
		seriesUID = newUID(opts.UIDRoot)
	}
	set(seriesInstanceUID, dataelem.UI, seriesUID)
	set(sopClassUID, dataelem.UI, opts.SOPClassUID)
	set(sopInstanceUID, dataelem.UI, newUID(opts.UIDRoot))
	if !out.Contains(modality) {
		set(modality, dataelem.CS, opts.Modality)
	}
	if opts.Series.Number != 0 {
		set(seriesNumber, dataelem.IS, opts.Series.Number)
	}
	if opts.Series.Description != "" {
		set(seriesDescription, dataelem.LO, opts.Series.Description)
	}
	set(instanceCreation[0], dataelem.DA, date)
	set(instanceCreation[1], dataelem.TM, clock)
	set(contentDateTime[0], dataelem.DA, date)
	set(contentDateTime[1], dataelem.TM, clock)
	if eq := opts.Equipment; eq.Manufacturer != "" {
		set(manufacturer, dataelem.LO, eq.Manufacturer)
		set(modelName, dataelem.LO, eq.ModelName)
		set(softwareVersions, dataelem.LO, eq.SoftwareVersions)
		set(deviceSerialNumber, dataelem.LO, eq.DeviceSerialNumber)
		if eq.InstitutionName != "" {
			set(institutionName, dataelem.LO, eq.InstitutionName)
		}
	}
	for _, empty := range []struct {
		t  tag.Tag
		vr dataelem.VR
	}{
		{patientName, dataelem.PN}, {patientID, dataelem.LO},
		{patientBirthDate, dataelem.DA}, {patientSex, dataelem.CS},
		{tag.New(0x0008, 0x0020), dataelem.DA}, {tag.New(0x0008, 0x0030), dataelem.TM},
		{tag.New(0x0008, 0x0090), dataelem.PN}, {studyID, dataelem.SH},
		{accessionNumber, dataelem.SH},
	} {
		if !out.Contains(empty.t) {
			_ = out.Add(dataelem.NewDataElement(empty.t, empty.vr, []byte{}))
		}
	}
	return out, nil
}
