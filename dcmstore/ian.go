package dcmstore

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/network"
)

// InstanceAvailability is the Instance Availability Notification for a study
// the store holds: every instance of it, series by series in the order a
// query returns them, ONLINE and retrievable from retrieveAE. The store does
// not index the procedure steps that made the instances, so
// PerformedProcedureSteps is left for the caller to fill. A study the store
// does not hold is an error.
func (s *Store) InstanceAvailability(study, retrieveAE string) (*network.InstanceAvailability, error) {
	if retrieveAE == "" {
		return nil, fmt.Errorf("dcmstore: no Retrieve AE Title given")
	}
	uids, err := s.Locate(context.Background(), study, "", "")
	if err != nil {
		return nil, err
	}
	if len(uids) == 0 {
		return nil, fmt.Errorf("dcmstore: no study %s in the store", study)
	}
	n := &network.InstanceAvailability{StudyInstanceUID: study}
	index := map[string]int{}
	for _, uid := range uids {
		inst, ok := s.Instance(uid)
		if !ok {
			continue // removed since it was located
		}
		series := inst.value(tagSeriesInstanceUID)
		i, ok := index[series]
		if !ok {
			i = len(n.Series)
			index[series] = i
			n.Series = append(n.Series, network.AvailableSeries{SeriesInstanceUID: series})
		}
		n.Series[i].Instances = append(n.Series[i].Instances, network.AvailableInstance{
			SOPInstanceReference: network.SOPInstanceReference{SOPClassUID: inst.SOPClassUID, SOPInstanceUID: inst.SOPInstanceUID},
			Availability:         network.AvailabilityOnline,
			RetrieveAETitles:     []string{retrieveAE},
		})
	}
	if len(n.Series) == 0 {
		return nil, fmt.Errorf("dcmstore: no study %s in the store", study)
	}
	return n, nil
}
