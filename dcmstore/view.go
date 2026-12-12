package dcmstore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/service"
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
// shall be converted as necessary to maintain referential integrity"). It is
// made from the instances' headers, their Pixel Data left in the files
// (multiframe.Options.WithoutPixelData), and kept until the store changes:
// the conversion is deterministic, so a C-FIND and the C-MOVE after it name
// the same instances, and C.4.1.2.2.2 allows "pre-computing or caching". A
// made instance's pixels are made only when a C-MOVE or C-GET sends it, from
// the full data sets of the instances it was made from. A patient none of
// whose instances the view converts is answered from the index alone.
//
// The work is bounded (ViewLimits): the headers one request reads, by count
// and by bytes, and the bytes the cache keeps. A request past them is
// refused as out of resources, with a comment that says to name a patient
// or a study.

// tagQueryRetrieveView is Query/Retrieve View (0008,0053).
var tagQueryRetrieveView = tag.New(0x0008, 0x0053)

// viewEquipment is the converting equipment C.3.5 has a converted instance
// name in Contributing Equipment Sequence.
var viewEquipment = multiframe.Equipment{Manufacturer: "go-dicom", ModelName: "dcmstore"}

// DefaultViewInstances and DefaultViewCacheBytes are the ViewLimits of a
// store that sets none.
const (
	DefaultViewInstances        = 2000
	DefaultViewCacheBytes int64 = 256 << 20
)

// ViewLimits bound what the Query/Retrieve View costs a store
// (Store.SetViewLimits).
type ViewLimits struct {
	// Instances is the most stored instances one C-FIND, C-MOVE or C-GET
	// in a view may read the headers of: every instance of each patient
	// it names whose view is not already made. Zero is
	// DefaultViewInstances; negative is no limit.
	Instances int
	// CacheBytes bounds the headers of the views the store keeps, and the
	// headers one request reads, counted as filereader.ReadOptions.
	// MaxHeaderBytes counts them; it also bounds the instances one
	// conversion makes, kept while a retrieval sends them. Zero is
	// DefaultViewCacheBytes; negative is no limit.
	CacheBytes int64
}

// resolved is the limits with the defaults filled in, negative for none.
func (l ViewLimits) resolved() ViewLimits {
	if l.Instances == 0 {
		l.Instances = DefaultViewInstances
	}
	if l.CacheBytes == 0 {
		l.CacheBytes = DefaultViewCacheBytes
	}
	return l
}

// SetViewLimits sets what a request in a Query/Retrieve View may cost: past
// a limit, a C-FIND is refused with A700 and a C-MOVE or C-GET with A701,
// Refused: Out of Resources (PS3.4 C.4.1.1.4, C.4.2.1.5, C.4.3.1.4), their
// Error Comment saying to name a Patient ID or Study Instance UID. Views
// already kept that the new bound cannot hold are dropped.
func (s *Store) SetViewLimits(limits ViewLimits) {
	s.views.mu.Lock()
	defer s.views.mu.Unlock()
	s.views.limits = limits
	s.views.trim(limits.resolved().CacheBytes)
}

// viewLimits is the limits in force.
func (s *Store) viewLimits() ViewLimits {
	s.views.mu.Lock()
	defer s.views.mu.Unlock()
	return s.views.limits.resolved()
}

// patientView is the view of one patient: the headers of the instances it
// was made from, the instances of the view, and how to make each one it
// made.
type patientView struct {
	view multiframe.View
	// members are the stored instances read, and headers their data sets
	// without Pixel Data, in the same order.
	members []*Instance
	headers []*dataset.Dataset
	// instances are the view's, and made each one the view made.
	instances []*Instance
	made      map[string]*madeInstance
	// bytes is what the headers kept cost.
	bytes int64
}

// madeInstance is how to make an instance a view made: from the full data
// sets of the members at sources, alone for an image conversion, or in the
// patient's headers for an instance whose references were updated.
type madeInstance struct {
	patient *patientView
	sources []int
	image   bool
}

// storeView is what one request is answered from: the instances of its
// patients' views, and the instances they made. last keeps the instances
// of the conversion a retrieval sent from most recently, so that the images
// one enhanced image becomes are made once.
type storeView struct {
	instances []*Instance
	made      map[string]*madeInstance
	limit     int64

	mu   sync.Mutex
	last struct {
		from *madeInstance
		made map[string]*dataset.Dataset
	}
}

// viewCache keeps the views made, for the generation of the store they were
// made from, within limits.CacheBytes, the oldest dropped first.
type viewCache struct {
	mu         sync.Mutex
	limits     ViewLimits
	generation uint64
	views      map[viewKey]*patientView
	order      []viewKey
	bytes      int64
}

type viewKey struct {
	view    multiframe.View
	patient string
}

// get is a kept view of the generation.
func (c *viewCache) get(generation uint64, key viewKey) *patientView {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != generation {
		return nil
	}
	return c.views[key]
}

// put keeps a view of the generation, dropping the oldest to stay within
// the bound; one larger than the bound is not kept.
func (c *viewCache) put(generation uint64, key viewKey, v *patientView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != generation {
		if generation < c.generation {
			return
		}
		c.views, c.order, c.bytes, c.generation = nil, nil, 0, generation
	}
	bound := c.limits.resolved().CacheBytes
	if bound >= 0 && v.bytes > bound {
		return
	}
	if old, ok := c.views[key]; ok {
		c.bytes -= old.bytes
		c.order = removeKey(c.order, key)
	}
	if c.views == nil {
		c.views = map[viewKey]*patientView{}
	}
	c.views[key] = v
	c.order = append(c.order, key)
	c.bytes += v.bytes
	c.trim(bound)
}

// trim drops the oldest views until what is kept is within bound.
func (c *viewCache) trim(bound int64) {
	for bound >= 0 && c.bytes > bound && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		c.bytes -= c.views[oldest].bytes
		delete(c.views, oldest)
	}
}

func removeKey(keys []viewKey, key viewKey) []viewKey {
	for i, k := range keys {
		if k == key {
			return append(keys[:i], keys[i+1:]...)
		}
	}
	return keys
}

// requestView is the view a request's identifier names, when the
// association agreed Enhanced Multi-Frame Image Conversion. Not agreed, the
// attribute "shall not be included" (C.4.1.1.3.1); one included anyway is not
// a key and does not change the answer. A value other than CLASSIC or
// ENHANCED is A900.
func requestView(ctx context.Context, agreed bool, identifier *dataset.Dataset) (multiframe.View, error) {
	if identifier == nil {
		return multiframe.DefaultView, nil
	}
	value := strings.TrimRight(stringValue(identifier, tagQueryRetrieveView), "\x00 ")
	if value == "" {
		return multiframe.DefaultView, nil
	}
	if !agreed {
		logf(ctx, slog.LevelDebug, "dcmstore: Query/Retrieve View %q on an association that did not agree Enhanced "+
			"Multi-Frame Image Conversion; answered in the default view", value)
		return multiframe.DefaultView, nil
	}
	view, err := multiframe.ParseView(value)
	if err != nil {
		return multiframe.DefaultView, &service.StatusError{Status: service.StatusQRIdentifierNotMatch, Comment: err.Error()}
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

// viewRefusal is the comment of a request refused for the cost of its view;
// an Error Comment holds 64 characters.
const viewRefusal = "View too large: name a Patient ID or Study Instance UID"

// population is what a request is answered from: the index, or in a view
// the instances of the view. A view is made only for the patients the
// identifier can name: those holding the Patient ID or the Study Instance
// UIDs it gives, or every patient when it gives neither. A request whose
// views would cost more than the ViewLimits is refused with the status
// given, A700 for a C-FIND and A701 for a C-MOVE or C-GET.
func (s *Store) population(ctx context.Context, view multiframe.View, identifier *dataset.Dataset,
	refused uint16) (*storeView, error) {
	all := s.snapshot()
	if view == multiframe.DefaultView {
		return &storeView{instances: all}, nil
	}
	limits := s.viewLimits()
	generation := s.generation.Load()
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

	// The views to make, and what reading them costs.
	kept := map[string]*patientView{}
	var toRead int
	for _, p := range order {
		if wanted != nil && !wanted[p] || !needsView(view, patients[p]) {
			continue
		}
		if v := s.views.get(generation, viewKey{view, p}); v != nil {
			kept[p] = v
			continue
		}
		toRead += len(patients[p])
	}
	if limits.Instances >= 0 && toRead > limits.Instances {
		logf(ctx, slog.LevelWarn, "dcmstore: a request in the %s view would read %d instances, more than the %d allowed; refused",
			view, toRead, limits.Instances)
		return nil, &service.StatusError{Status: refused, Comment: viewRefusal}
	}

	out := &storeView{made: map[string]*madeInstance{}, limit: limits.CacheBytes}
	budget := limits.CacheBytes
	for _, p := range order {
		members := patients[p]
		if wanted != nil && !wanted[p] {
			continue
		}
		if !needsView(view, members) {
			out.instances = append(out.instances, members...)
			continue
		}
		v := kept[p]
		if v == nil {
			var err error
			if v, err = s.patientView(ctx, view, members, budget); err != nil {
				if errors.Is(err, errViewBudget) {
					logf(ctx, slog.LevelWarn, "dcmstore: a request in the %s view would read more than %d bytes of headers; refused",
						view, limits.CacheBytes)
					return nil, &service.StatusError{Status: refused, Comment: viewRefusal}
				}
				return nil, err
			}
			if budget >= 0 {
				budget -= v.bytes
			}
			s.views.put(generation, viewKey{view, p}, v)
		}
		out.instances = append(out.instances, v.instances...)
		for k, m := range v.made {
			out.made[k] = m
		}
	}
	return out, nil
}

// needsView reports whether the view converts any of the instances.
func needsView(view multiframe.View, members []*Instance) bool {
	for _, inst := range members {
		if converts(view, inst.SOPClassUID) {
			return true
		}
	}
	return false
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

// errViewBudget is a view whose headers would pass the bytes a request may
// read.
var errViewBudget = errors.New("dcmstore: the headers of the view are more than the bound")

// patientView makes the view of one patient's instances from their
// headers, reading no more than budget bytes of them (negative for no
// bound).
func (s *Store) patientView(ctx context.Context, view multiframe.View, members []*Instance,
	budget int64) (*patientView, error) {
	v := &patientView{view: view, made: map[string]*madeInstance{}}
	stored := map[*dataset.Dataset]*Instance{}
	index := map[string]int{}
	for _, inst := range members {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		limit := int64(-1)
		if budget >= 0 {
			limit = budget - v.bytes
			if limit <= 0 {
				return nil, errViewBudget
			}
		}
		ds, cost, err := s.loadHeader(inst, limit)
		if errors.Is(err, errViewBudget) {
			return nil, err
		}
		if err != nil {
			// Unreadable, it is in the view as the index has it.
			logf(ctx, slog.LevelWarn, "dcmstore: %s could not be read for the %s view: %v", inst.SOPInstanceUID, view, err)
			continue
		}
		index[inst.SOPInstanceUID] = len(v.members)
		v.members = append(v.members, inst)
		v.headers = append(v.headers, ds)
		v.bytes += cost
		stored[ds] = inst
	}
	if budget >= 0 && v.bytes > budget {
		return nil, errViewBudget
	}
	result, err := multiframe.ApplyView(v.headers, view,
		multiframe.Options{Equipment: &viewEquipment, WithoutPixelData: true})
	if err != nil {
		return nil, fmt.Errorf("dcmstore: the %s view of a patient: %w", view, err)
	}
	for _, u := range result.Unconverted {
		logf(ctx, slog.LevelWarn, "dcmstore: in the %s view, %v as received: %v", view, u.SOPInstanceUIDs, u.Reason)
	}
	madeBy := map[string]*madeInstance{}
	replaced := map[string]bool{}
	for _, c := range result.Conversions {
		m := &madeInstance{patient: v, image: true}
		for _, source := range c.Sources {
			replaced[source] = true
			i, ok := index[source]
			if !ok {
				continue
			}
			m.sources = append(m.sources, i)
			if !converts(view, v.members[i].SOPClassUID) {
				m.image = false
			}
		}
		for _, r := range c.Results {
			madeBy[r] = m
		}
	}
	read := map[*Instance]bool{}
	for _, ds := range result.Instances {
		if inst, ok := stored[ds]; ok {
			v.instances = append(v.instances, inst)
			read[inst] = true
			continue
		}
		sop := ds.TextOrEmpty(tagSOPInstanceUID)
		m := madeBy[sop]
		if m == nil {
			return nil, fmt.Errorf("dcmstore: the %s view made %s from nothing it names", view, sop)
		}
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
		v.made[sop] = m
	}
	for _, inst := range members {
		if !read[inst] && !replaced[inst.SOPInstanceUID] {
			v.instances = append(v.instances, inst)
		}
	}
	// What the view made is indexed; only the headers it is made from again
	// are kept.
	return v, nil
}

// loadHeader reads an instance's data set without its Pixel Data and long
// binary values, which stay in the file (dataelem.ValueInFile), within
// limit bytes as filereader.ReadOptions.MaxHeaderBytes counts them
// (negative for maxHeaderBytes), and what it costs.
func (s *Store) loadHeader(inst *Instance, limit int64) (*dataset.Dataset, int64, error) {
	file, err := os.Open(filepath.Join(s.root, filepath.FromSlash(inst.Path)))
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = file.Close() }()
	bound := int64(maxHeaderBytes)
	if limit >= 0 && limit < bound {
		bound = limit
	}
	df, err := readHeaderWithin(file, bound)
	if err != nil {
		if bound < maxHeaderBytes && errors.Is(err, filereader.ErrHeaderTooLarge) {
			return nil, 0, errViewBudget
		}
		return nil, 0, err
	}
	ds, _, err := df.GetDatasetWithValuesIn(file)
	if err != nil {
		return nil, 0, err
	}
	return ds, heldBytes(ds), nil
}

// heldBytes is what a data set holds, counted as filereader.ReadOptions.
// MaxHeaderBytes counts a parsed tree: each element's value and
// filereader.ElementCost, and filereader.ItemCost for each sequence item.
func heldBytes(ds *dataset.Dataset) int64 {
	var n int64
	for _, e := range ds.GetAll() {
		n += filereader.ElementCost
		switch v := e.GetValue().(type) {
		case *sequence.Sequence:
			for _, item := range v.Items() {
				n += filereader.ItemCost
				if child, ok := item.(*dataset.Dataset); ok {
					n += heldBytes(child)
				}
			}
		case []string:
			for _, s := range v {
				n += int64(len(s)) + 1
			}
		case dataelem.ValueInFile:
		default:
			n += int64(e.GetValueLength())
		}
	}
	return n
}

// fullDataSet makes what a retrieval sends of an instance a view made: its
// pixels made from the full data sets of the instances it was made from.
func (s *Store) fullDataSet(ctx context.Context, sv *storeView, m *madeInstance, sop string) (*dataset.Dataset, error) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.last.from == m {
		if ds, ok := sv.last.made[sop]; ok {
			return ds.Clone(), nil
		}
	}
	p := m.patient
	full := map[int]*dataset.Dataset{}
	for _, i := range m.sources {
		ds, err := s.Load(ctx, p.members[i])
		if err != nil {
			return nil, err
		}
		full[i] = ds
	}
	var inputs []*dataset.Dataset
	opts := multiframe.Options{Equipment: &viewEquipment}
	if m.image {
		// A converted image is made from what it converts alone.
		for _, i := range m.sources {
			inputs = append(inputs, full[i])
		}
	} else {
		// An instance whose references were updated is made among the
		// patient's headers, which say what its references became.
		inputs = append(inputs, p.headers...)
		for i, ds := range full {
			inputs[i] = ds
		}
		opts.WithoutPixelData = true
	}
	result, err := multiframe.ApplyView(inputs, p.view, opts)
	if err != nil {
		return nil, err
	}
	made := map[string]*dataset.Dataset{}
	var bytes int64
	var found *dataset.Dataset
	for _, ds := range result.Instances {
		u := ds.TextOrEmpty(tagSOPInstanceUID)
		if u == sop {
			found = ds
		}
		if m.image {
			made[u] = ds
			bytes += heldBytes(ds)
		}
	}
	if found == nil {
		return nil, fmt.Errorf("dcmstore: the %s view no longer makes %s", p.view, sop)
	}
	sv.last.from, sv.last.made = nil, nil
	if m.image && (sv.limit < 0 || bytes <= sv.limit) {
		sv.last.from, sv.last.made = m, made
		return found.Clone(), nil
	}
	return found, nil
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
