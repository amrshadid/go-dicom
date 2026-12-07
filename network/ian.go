package network

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The values of Instance Availability (0008,0056), PS3.3 C.4.23.1.1.
const (
	AvailabilityOnline      = "ONLINE"
	AvailabilityNearline    = "NEARLINE"
	AvailabilityOffline     = "OFFLINE"
	AvailabilityUnavailable = "UNAVAILABLE"
)

var (
	tagStudyInstanceUID         = tag.New(0x0020, 0x000D)
	tagSeriesInstanceUID        = tag.New(0x0020, 0x000E)
	tagReferencedPPSSequence    = tag.New(0x0008, 0x1111)
	tagReferencedSeriesSequence = tag.New(0x0008, 0x1115)
	tagInstanceAvailability     = tag.New(0x0008, 0x0056)
	tagRetrieveAETitle          = tag.New(0x0008, 0x0054)
	tagRetrieveLocationUID      = tag.New(0x0040, 0xE011)
	tagStorageMediaFileSetID    = tag.New(0x0088, 0x0130)
	tagStorageMediaFileSetUID   = tag.New(0x0088, 0x0140)
)

// InstanceAvailability is an Instance Availability Notification (PS3.4
// Annex R, Table R.3-1): which instances of a study are now available, and
// where to retrieve them from. The application decides when to send one;
// IHE workflows send it once a study is stored.
type InstanceAvailability struct {
	// StudyInstanceUID is the study the instances belong to.
	StudyInstanceUID string
	// PerformedProcedureSteps are the procedure steps (MPPS, or UPS) that
	// made the instances; none is allowed.
	PerformedProcedureSteps []SOPInstanceReference
	// Series lists the instances, series by series; at least one, each with
	// at least one instance.
	Series []AvailableSeries
}

// AvailableSeries is one series of an InstanceAvailability.
type AvailableSeries struct {
	SeriesInstanceUID string
	Instances         []AvailableInstance
}

// AvailableInstance is one instance of an InstanceAvailability.
type AvailableInstance struct {
	SOPInstanceReference
	// Availability is AvailabilityOnline, AvailabilityNearline,
	// AvailabilityOffline or AvailabilityUnavailable.
	Availability string
	// RetrieveAETitles are the AE titles the instance can be retrieved
	// from. They, RetrieveLocationUID or StorageMediaFileSetID and
	// StorageMediaFileSetUID say where it is: one of them is required.
	RetrieveAETitles    []string
	RetrieveLocationUID string
	// StorageMediaFileSetID and StorageMediaFileSetUID name the media an
	// offline instance is on.
	StorageMediaFileSetID  string
	StorageMediaFileSetUID string
}

// InstanceAvailabilityReceiver is implemented by a handler that takes
// Instance Availability Notifications. An SCP accepts the SOP class by
// default only when its handler implements it, and gives it each N-CREATE of
// the class parsed; a notification that lacks a Type 1 attribute is answered
// 0120H, or 0106H for an availability that is none of the four, without the
// handler being asked. The status returned is the N-CREATE-RSP's.
// sopInstanceUID is the one the SCU made for the notification.
type InstanceAvailabilityReceiver interface {
	HandleInstanceAvailability(ctx context.Context, sopInstanceUID string, n *InstanceAvailability) uint16
}

// BuildInstanceAvailability makes the data set of an N-CREATE of Instance
// Availability Notification. A Type 1 attribute missing, an availability
// that is none of the four, or an instance with nowhere to retrieve it from
// is an error.
func BuildInstanceAvailability(n *InstanceAvailability) (*dataset.Dataset, error) {
	if err := checkInstanceAvailability(n); err != nil {
		return nil, err
	}
	ds := dataset.NewDataset()
	steps := make([]*dataset.Dataset, 0, len(n.PerformedProcedureSteps))
	for _, ref := range n.PerformedProcedureSteps {
		item := dataset.NewDataset()
		if err := addReference(item, ref); err != nil {
			return nil, err
		}
		steps = append(steps, item)
	}
	if err := ds.SetSequence(tagReferencedPPSSequence, steps...); err != nil {
		return nil, err
	}
	if err := addUIDElement(ds, tagStudyInstanceUID, n.StudyInstanceUID); err != nil {
		return nil, err
	}
	series := make([]*dataset.Dataset, 0, len(n.Series))
	for _, s := range n.Series {
		item := dataset.NewDataset()
		if err := addUIDElement(item, tagSeriesInstanceUID, s.SeriesInstanceUID); err != nil {
			return nil, err
		}
		instances := make([]*dataset.Dataset, 0, len(s.Instances))
		for _, in := range s.Instances {
			ref := dataset.NewDataset()
			if err := addInstance(ref, in); err != nil {
				return nil, err
			}
			instances = append(instances, ref)
		}
		if err := item.SetSequence(tagReferencedSOPSequence, instances...); err != nil {
			return nil, err
		}
		series = append(series, item)
	}
	if err := ds.SetSequence(tagReferencedSeriesSequence, series...); err != nil {
		return nil, err
	}
	return ds, nil
}

func addReference(item *dataset.Dataset, ref SOPInstanceReference) error {
	if err := addUIDElement(item, tagReferencedSOPClass, ref.SOPClassUID); err != nil {
		return err
	}
	return addUIDElement(item, tagReferencedSOPInstance, ref.SOPInstanceUID)
}

func addInstance(item *dataset.Dataset, in AvailableInstance) error {
	if err := addReference(item, in.SOPInstanceReference); err != nil {
		return err
	}
	if err := item.SetTextValue(tagInstanceAvailability, dataelem.CS, in.Availability); err != nil {
		return err
	}
	if len(in.RetrieveAETitles) > 0 {
		if err := item.SetTextValue(tagRetrieveAETitle, dataelem.AE, strings.Join(in.RetrieveAETitles, `\`)); err != nil {
			return err
		}
	}
	if in.RetrieveLocationUID != "" {
		if err := addUIDElement(item, tagRetrieveLocationUID, in.RetrieveLocationUID); err != nil {
			return err
		}
	}
	if in.StorageMediaFileSetID != "" || in.StorageMediaFileSetUID != "" {
		// Type 2C: both go when either does.
		if err := item.SetTextValue(tagStorageMediaFileSetID, dataelem.SH, in.StorageMediaFileSetID); err != nil {
			return err
		}
		if err := addUIDElement(item, tagStorageMediaFileSetUID, in.StorageMediaFileSetUID); err != nil {
			return err
		}
	}
	return nil
}

// checkInstanceAvailability reports what Table R.3-1 requires that n lacks,
// as a StatusError with the status an SCP answers it with.
func checkInstanceAvailability(n *InstanceAvailability) error {
	missing := func(format string, args ...any) error {
		return &StatusError{Status: StatusMissingAttribute, Comment: fmt.Sprintf(format, args...)}
	}
	if n == nil {
		return errors.New("network: no instance availability")
	}
	if n.StudyInstanceUID == "" {
		return missing("no Study Instance UID (0020,000D)")
	}
	if len(n.Series) == 0 {
		return missing("no Referenced Series Sequence (0008,1115)")
	}
	for i, s := range n.Series {
		if s.SeriesInstanceUID == "" {
			return missing("series %d has no Series Instance UID", i+1)
		}
		if len(s.Instances) == 0 {
			return missing("series %d has no Referenced SOP Sequence", i+1)
		}
		for j, in := range s.Instances {
			switch {
			case in.SOPClassUID == "" || in.SOPInstanceUID == "":
				return missing("instance %d of series %d lacks its SOP Class or Instance UID", j+1, i+1)
			case in.Availability == "":
				return missing("instance %d of series %d has no Instance Availability", j+1, i+1)
			case !knownAvailability(in.Availability):
				return &StatusError{Status: StatusInvalidAttributeValue,
					Comment: fmt.Sprintf("instance %d of series %d: Instance Availability %.16q", j+1, i+1, in.Availability)}
			case len(in.RetrieveAETitles) == 0 && in.RetrieveLocationUID == "" &&
				in.StorageMediaFileSetID == "" && in.StorageMediaFileSetUID == "":
				return missing("instance %d of series %d names no Retrieve AE Title, Retrieve Location UID or storage media", j+1, i+1)
			}
		}
	}
	return nil
}

func knownAvailability(v string) bool {
	switch v {
	case AvailabilityOnline, AvailabilityNearline, AvailabilityOffline, AvailabilityUnavailable:
		return true
	}
	return false
}

// ParseInstanceAvailability reads the data set of an N-CREATE of Instance
// Availability Notification. It is strict about the Type 1 attributes, and
// an error is a StatusError carrying the status to answer with, 0120H or
// 0106H; it is lenient about the Type 2 ones, so an absent Referenced
// Performed Procedure Step Sequence is no procedure step.
func ParseInstanceAvailability(ds *dataset.Dataset) (*InstanceAvailability, error) {
	if ds == nil {
		return nil, &StatusError{Status: StatusMissingAttribute, Comment: "the N-CREATE carries no data set"}
	}
	n := &InstanceAvailability{StudyInstanceUID: uidValue(ds, tagStudyInstanceUID)}
	steps, err := sequenceItems(ds, tagReferencedPPSSequence)
	if err != nil {
		return nil, err
	}
	for _, item := range steps {
		n.PerformedProcedureSteps = append(n.PerformedProcedureSteps, SOPInstanceReference{
			SOPClassUID: uidValue(item, tagReferencedSOPClass), SOPInstanceUID: uidValue(item, tagReferencedSOPInstance)})
	}
	series, err := sequenceItems(ds, tagReferencedSeriesSequence)
	if err != nil {
		return nil, err
	}
	for _, item := range series {
		s := AvailableSeries{SeriesInstanceUID: uidValue(item, tagSeriesInstanceUID)}
		instances, err := sequenceItems(item, tagReferencedSOPSequence)
		if err != nil {
			return nil, err
		}
		for _, ref := range instances {
			in := AvailableInstance{
				SOPInstanceReference: SOPInstanceReference{
					SOPClassUID: uidValue(ref, tagReferencedSOPClass), SOPInstanceUID: uidValue(ref, tagReferencedSOPInstance)},
				Availability:           textValue(ref, tagInstanceAvailability),
				RetrieveLocationUID:    uidValue(ref, tagRetrieveLocationUID),
				StorageMediaFileSetID:  textValue(ref, tagStorageMediaFileSetID),
				StorageMediaFileSetUID: uidValue(ref, tagStorageMediaFileSetUID),
			}
			if aets := textValue(ref, tagRetrieveAETitle); aets != "" {
				for _, aet := range strings.Split(aets, `\`) {
					if aet = strings.TrimSpace(aet); aet != "" {
						in.RetrieveAETitles = append(in.RetrieveAETitles, aet)
					}
				}
			}
			s.Instances = append(s.Instances, in)
		}
		n.Series = append(n.Series, s)
	}
	if err := checkInstanceAvailability(n); err != nil {
		return nil, err
	}
	return n, nil
}

// sequenceItems returns the items of the sequence at t, none when it is
// absent or empty, and an error, 0106H, for an item that is not a data set.
func sequenceItems(ds *dataset.Dataset, t tag.Tag) ([]*dataset.Dataset, error) {
	seq, err := ds.GetSequence(t)
	if err != nil {
		return nil, nil
	}
	items := make([]*dataset.Dataset, 0, seq.Length())
	for i := 0; i < seq.Length(); i++ {
		raw, err := seq.Get(i)
		item, ok := raw.(*dataset.Dataset)
		if err != nil || !ok || item == nil {
			return nil, &StatusError{Status: StatusInvalidAttributeValue,
				Comment: fmt.Sprintf("item %d of %s is not a data set", i+1, t)}
		}
		items = append(items, item)
	}
	return items, nil
}

// textValue is a text attribute's value without its padding, or "".
func textValue(ds *dataset.Dataset, t tag.Tag) string {
	v, err := ds.GetTextValue(t)
	if err != nil {
		return ""
	}
	return strings.TrimRight(strings.TrimLeft(v, " "), " \x00")
}

// NotifyInstanceAvailability sends an Instance Availability Notification:
// an N-CREATE of the class, with an SOP Instance UID it makes (PS3.4 R.3.1).
// The association needs a context for InstanceAvailabilityNotificationUID
// (InstanceAvailabilityPresentationContexts). n is checked as
// BuildInstanceAvailability checks it before anything is sent.
func (s *SCU) NotifyInstanceAvailability(ctx context.Context, n *InstanceAvailability) (*NCreateResponse, error) {
	ds, err := BuildInstanceAvailability(n)
	if err != nil {
		return nil, err
	}
	return s.NCreate(ctx, InstanceAvailabilityNotificationUID, GenerateUID(), ds)
}

// instanceAvailability answers an N-CREATE of Instance Availability
// Notification for a receiver, or reports false for a handler that is none.
func instanceAvailability(ctx context.Context, handler Handler, req *NCreateRequest) (*NCreateResponse, bool) {
	receiver, ok := handler.(InstanceAvailabilityReceiver)
	if !ok || req.AffectedSOPClass != InstanceAvailabilityNotificationUID {
		return nil, false
	}
	n, err := ParseInstanceAvailability(req.DataSet)
	if err != nil {
		status, detail := nStatusOf(err)
		return &NCreateResponse{Status: status, Detail: detail}, true
	}
	return &NCreateResponse{Status: receiver.HandleInstanceAvailability(ctx, req.AffectedSOPInstance, n),
		AffectedSOPInstance: req.AffectedSOPInstance}, true
}
