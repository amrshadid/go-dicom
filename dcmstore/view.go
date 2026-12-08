package dcmstore

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The Query/Retrieve View (PS3.4 C.4.1.2.2.2, C.4.2.2.2.2, C.4.3.2.2.2):
// an association that agreed Enhanced Multi-Frame Image Conversion may name
// CLASSIC or ENHANCED in a C-FIND, C-MOVE or C-GET identifier, and the
// archive then answers from the instances as that view presents them
// (multiframe.ApplyView): its enhanced CT, MR and PET images as Classic
// images, or its Classic ones as Legacy Converted Enhanced images, and every
// instance that refers to one updated to refer to what replaced it (C.3.5).
//
// The view of a patient is made from every instance of the patient the
// store holds, as C.3.5 asks ("All instances for a Patient known to the SCP
// shall be converted as necessary to maintain referential integrity"), and
// kept until the store changes: the conversion is deterministic, so a
// C-FIND and the C-MOVE after it name the same instances, and C.4.1.2.2.2
// allows "pre-computing or caching". A patient none of whose instances the
// view converts is answered from the index alone.

// tagQueryRetrieveView is Query/Retrieve View (0008,0053).
var tagQueryRetrieveView = tag.New(0x0008, 0x0053)

// maxCachedViews is how many patients' views a store keeps; past it the
// cache is emptied.
const maxCachedViews = 16

// viewEquipment is the converting equipment C.3.5 has a converted instance
// name in Contributing Equipment Sequence.
var viewEquipment = multiframe.Equipment{Manufacturer: "go-dicom", ModelName: "dcmstore"}

// storeView is the instances of a view: index entries for each, and the data
// set of each one the view made.
type storeView struct {
	instances []*Instance
	made      map[string]*dataset.Dataset
}

// viewCache keeps the views made, for the generation of the store they were
// made from.
type viewCache struct {
	mu         sync.Mutex
	generation uint64
	views      map[viewKey]*storeView
}

type viewKey struct {
	view    multiframe.View
	patient string
}

// requestView is the view a request's identifier names, when the
// association agreed Enhanced Multi-Frame Image Conversion. Not agreed, the
// attribute "shall not be included" (C.4.1.1.3.1); one included anyway is not
// a key and does not change the answer. A value other than CLASSIC or
// ENHANCED is A900.
func requestView(agreed bool, identifier *dataset.Dataset) (multiframe.View, error) {
	if identifier == nil {
		return multiframe.DefaultView, nil
	}
	value := strings.TrimRight(stringValue(identifier, tagQueryRetrieveView), "\x00 ")
	if value == "" {
		return multiframe.DefaultView, nil
	}
	if !agreed {
		storeLogger.Debug("dcmstore: Query/Retrieve View %q on an association that did not agree Enhanced "+
			"Multi-Frame Image Conversion; answered in the default view", value)
		return multiframe.DefaultView, nil
	}
	view, err := multiframe.ParseView(value)
	if err != nil {
		return multiframe.DefaultView, &network.StatusError{Status: network.StatusQRIdentifierNotMatch, Comment: err.Error()}
	}
	return view, nil
}

// converts reports whether the view converts instances of the class.
func converts(view multiframe.View, class string) bool {
	switch view {
	case multiframe.ClassicView:
		_, ok := multiframe.EnhancedKind(class)
		return ok
	case multiframe.EnhancedView:
		_, ok := multiframe.ClassicKind(class)
		return ok
	}
	return false
}

// population is what a request is answered from: the index, or in a view
// the instances of the view. A view is made only for the patients the
// identifier can name: those holding the Patient ID or the Study Instance
// UIDs it gives, or every patient when it gives neither.
func (s *Store) population(ctx context.Context, view multiframe.View, identifier *dataset.Dataset) (*storeView, error) {
	all := s.snapshot()
	if view == multiframe.DefaultView {
		return &storeView{instances: all}, nil
	}
	patients := map[string][]*Instance{}
	var order []string
	for _, inst := range all {
		p := inst.value(tagPatientID)
		if _, seen := patients[p]; !seen {
			order = append(order, p)
		}
		patients[p] = append(patients[p], inst)
	}
	wanted := s.patientsNamed(identifier, all)
	out := &storeView{made: map[string]*dataset.Dataset{}}
	for _, p := range order {
		members := patients[p]
		if wanted != nil && !wanted[p] {
			continue
		}
		needed := false
		for _, inst := range members {
			if converts(view, inst.SOPClassUID) {
				needed = true
				break
			}
		}
		if !needed {
			out.instances = append(out.instances, members...)
			continue
		}
		v, err := s.patientView(ctx, view, p, members)
		if err != nil {
			return nil, err
		}
		out.instances = append(out.instances, v.instances...)
		for k, ds := range v.made {
			out.made[k] = ds
		}
	}
	return out, nil
}

// patientsNamed are the patients an identifier names by Patient ID or Study
// Instance UID, or nil for every patient.
func (s *Store) patientsNamed(identifier *dataset.Dataset, all []*Instance) map[string]bool {
	if identifier == nil {
		return nil
	}
	patientID := trimPadding(stringValue(identifier, tagPatientID))
	if strings.ContainsAny(patientID, `*?\`) {
		patientID = ""
	}
	studies := map[string]bool{}
	for _, v := range strings.Split(stringValue(identifier, tagStudyInstanceUID), `\`) {
		if v = trimPadding(v); v != "" {
			studies[v] = true
		}
	}
	if patientID == "" && len(studies) == 0 {
		return nil
	}
	wanted := map[string]bool{}
	for _, inst := range all {
		if (patientID != "" && inst.value(tagPatientID) == patientID) ||
			studies[inst.value(tagStudyInstanceUID)] {
			wanted[inst.value(tagPatientID)] = true
		}
	}
	return wanted
}

// patientView is the view of one patient's instances, from the cache or
// made now.
func (s *Store) patientView(ctx context.Context, view multiframe.View, patient string,
	members []*Instance) (*storeView, error) {
	generation := s.generation.Load()
	key := viewKey{view, patient}
	s.views.mu.Lock()
	if s.views.generation == generation {
		if v, ok := s.views.views[key]; ok {
			s.views.mu.Unlock()
			return v, nil
		}
	}
	s.views.mu.Unlock()

	sets := make([]*dataset.Dataset, 0, len(members))
	stored := map[*dataset.Dataset]*Instance{}
	for _, inst := range members {
		ds, err := s.Load(ctx, inst)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Unreadable, it is in the view as the index has it.
			storeLogger.Warn("dcmstore: %s could not be read for the %s view: %v", inst.SOPInstanceUID, view, err)
			continue
		}
		sets = append(sets, ds)
		stored[ds] = inst
	}
	result, err := multiframe.ApplyView(sets, view, multiframe.Options{Equipment: &viewEquipment})
	if err != nil {
		return nil, fmt.Errorf("dcmstore: the %s view of a patient: %w", view, err)
	}
	for _, u := range result.Unconverted {
		storeLogger.Warn("dcmstore: in the %s view, %v as received: %v", view, u.SOPInstanceUIDs, u.Reason)
	}
	v := &storeView{made: map[string]*dataset.Dataset{}}
	read := map[*Instance]bool{}
	for _, ds := range result.Instances {
		if inst, ok := stored[ds]; ok {
			v.instances = append(v.instances, inst)
			read[inst] = true
			continue
		}
		sop := ds.TextOrEmpty(tagSOPInstanceUID)
		syntax := ds.TransferSyntaxUID()
		if syntax == "" {
			syntax = uid.ExplicitVRLittleEndian().String()
		}
		v.instances = append(v.instances, &Instance{
			SOPClassUID:       ds.TextOrEmpty(tagSOPClassUID),
			SOPInstanceUID:    sop,
			TransferSyntaxUID: syntax,
			Keys:              indexKeys(ds),
			Sequences:         indexSequences(ds),
		})
		v.made[sop] = ds
	}
	for _, inst := range members {
		if _, loaded := read[inst]; !loaded && !madeFrom(result, inst.SOPInstanceUID) {
			v.instances = append(v.instances, inst)
		}
	}

	s.views.mu.Lock()
	if s.views.generation != generation || len(s.views.views) >= maxCachedViews {
		s.views.views = map[viewKey]*storeView{}
		s.views.generation = generation
	}
	s.views.views[key] = v
	s.views.mu.Unlock()
	return v, nil
}

// madeFrom reports whether the view replaced the instance.
func madeFrom(result *multiframe.ViewResult, sop string) bool {
	for _, c := range result.Conversions {
		for _, source := range c.Sources {
			if source == sop {
				return true
			}
		}
	}
	return false
}

// snapshot is the index's instances.
func (s *Store) snapshot() []*Instance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Instance, 0, len(s.instances))
	for _, inst := range s.instances {
		out = append(out, inst)
	}
	return out
}
