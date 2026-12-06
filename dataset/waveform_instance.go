package dataset

import (
	"fmt"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/waveforms"
)

// NewWaveformInstance builds a data set of one of the Waveform Storage IODs
// (PS3.3 A.34) from the multiplex groups and the caller's patient, study,
// series and equipment data in base.
//
// The groups are checked for the IOD with WaveformIOD.Check first. The data
// set holds the modules every waveform IOD requires: Patient, General Study,
// General Series, General Equipment (Enhanced General Equipment for the IODs
// that take it), Waveform Identification, Waveform, Acquisition Context and
// SOP Common, and for the IODs that require it, Synchronization. What base holds
// is kept: SOP Class UID and the Waveform Sequence are always set from the
// arguments, and every other attribute the modules need is added only when
// base lacks it, with the value the standard calls for or, for a Type 2
// attribute, empty. UIDs are generated where absent, dates and times are
// now. base is not changed; nil means an empty data set.
//
// Annotations are added with SetWaveformAnnotations.
func NewWaveformInstance(iod waveforms.WaveformIOD, groups []*waveforms.MultiplexGroup, base *Dataset) (*Dataset, error) {
	if err := iod.Check(groups); err != nil {
		return nil, err
	}
	ds := NewDataset()
	if base != nil {
		ds = base.Clone()
	}
	now := time.Now()
	date, clock := now.Format("20060102"), now.Format("150405")

	set := func(t tag.Tag, vr dataelem.VR, value string) {
		if len(value)%2 == 1 {
			if vr == dataelem.UI {
				value += "\x00"
			} else {
				value += " "
			}
		}
		_ = ds.Add(dataelem.NewDataElement(t, vr, []byte(value)))
	}
	// missing adds an attribute base does not have.
	missing := func(t tag.Tag, vr dataelem.VR, value string) {
		if !ds.Contains(t) {
			set(t, vr, value)
		}
	}

	// SOP Common
	set(tag.New(0x0008, 0x0016), dataelem.UI, iod.UID())
	missing(tag.New(0x0008, 0x0018), dataelem.UI, uid.Generate())
	missing(tag.New(0x0008, 0x0012), dataelem.DA, date)
	missing(tag.New(0x0008, 0x0013), dataelem.TM, clock)
	// Patient
	missing(tag.New(0x0010, 0x0010), dataelem.PN, "")
	missing(tag.New(0x0010, 0x0020), dataelem.LO, "")
	missing(tag.New(0x0010, 0x0030), dataelem.DA, "")
	missing(tag.New(0x0010, 0x0040), dataelem.CS, "")
	// General Study
	missing(tag.New(0x0020, 0x000D), dataelem.UI, uid.Generate())
	missing(tag.New(0x0008, 0x0020), dataelem.DA, date)
	missing(tag.New(0x0008, 0x0030), dataelem.TM, clock)
	missing(tag.New(0x0008, 0x0090), dataelem.PN, "")
	missing(tag.New(0x0020, 0x0010), dataelem.SH, "")
	missing(tag.New(0x0008, 0x0050), dataelem.SH, "")
	// General Series
	missing(tag.New(0x0008, 0x0060), dataelem.CS, iod.Modality())
	missing(tag.New(0x0020, 0x000E), dataelem.UI, uid.Generate())
	missing(tag.New(0x0020, 0x0011), dataelem.IS, "1")
	if iod.Modality() == "HD" {
		// Laterality is Type 2C: required where the body part is paired, which
		// the cardiac, respiratory and voice IODs are taken not to be and a
		// hemodynamic measurement may be (PS3.3 C.7.3.1).
		missing(tag.New(0x0020, 0x0060), dataelem.CS, "")
	}
	// General Equipment, or Enhanced General Equipment, whose attributes are
	// all Type 1: a value is made for what base does not give.
	if iod.UsesEnhancedEquipment() {
		for _, a := range []struct {
			t tag.Tag
			v string
		}{
			{tag.New(0x0008, 0x0070), "go-dicom"},
			{tag.New(0x0008, 0x1090), "go-dicom"},
			{tag.New(0x0018, 0x1000), "UNKNOWN"},
			{tag.New(0x0018, 0x1020), "go-dicom"},
		} {
			if b := ds.GetValue(a.t); len(strings.TrimSpace(string(b))) == 0 {
				set(a.t, dataelem.LO, a.v)
			}
		}
	} else {
		missing(tag.New(0x0008, 0x0070), dataelem.LO, "")
	}
	// Waveform Identification
	missing(tag.New(0x0020, 0x0013), dataelem.IS, "1")
	missing(tag.New(0x0008, 0x0023), dataelem.DA, date)
	missing(tag.New(0x0008, 0x0033), dataelem.TM, clock)
	missing(tag.New(0x0008, 0x002A), dataelem.DT, now.Format("20060102150405"))
	// Acquisition Context
	if !ds.Contains(tag.New(0x0040, 0x0555)) {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0x0555), dataelem.SQ, sequence.New()))
	}
	// Synchronization, required by the Hemodynamic and Cardiac
	// Electrophysiology IODs and by every one added after them, which is what
	// go-dicom validate expects.
	if iod == waveforms.Hemodynamic || iod == waveforms.CardiacElectrophysiology || iod.UsesEnhancedEquipment() {
		missing(tag.New(0x0020, 0x0200), dataelem.UI, uid.Generate())
		missing(tag.New(0x0018, 0x106A), dataelem.CS, "NO TRIGGER")
		missing(tag.New(0x0018, 0x1800), dataelem.CS, "N")
	}

	if err := ds.SetWaveforms(groups); err != nil {
		return nil, fmt.Errorf("waveform instance: %w", err)
	}
	return ds, nil
}
