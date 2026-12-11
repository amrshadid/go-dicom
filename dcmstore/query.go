package dcmstore

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/service"
	"github.com/amrshadid/go-dicom/tag"
)

// The attributes a query can match on, and the hierarchy it walks.
//
// PS3.4 C.6.1.1 and C.6.2.1 define the keys for each level of the Patient Root
// and Study Root information models, and PS3.18 10.6.3.3 the attributes a
// DICOMweb search returns for each. Only these are indexed: an archive that
// indexed every attribute of every instance would hold the whole data set in
// memory, which is what storing the files was meant to avoid.

// Tags used throughout. Declared here rather than inline so that a query key and
// the attribute it matches cannot drift apart.
var (
	tagQueryRetrieveLevel = matching.QueryRetrieveLevel

	tagSOPClassUID    = tag.New(0x0008, 0x0016)
	tagSOPInstanceUID = tag.New(0x0008, 0x0018)

	tagPatientName      = tag.New(0x0010, 0x0010)
	tagPatientID        = tag.New(0x0010, 0x0020)
	tagPatientBirthDate = tag.New(0x0010, 0x0030)
	tagPatientSex       = tag.New(0x0010, 0x0040)

	tagStudyDate              = tag.New(0x0008, 0x0020)
	tagStudyTime              = tag.New(0x0008, 0x0030)
	tagAccessionNumber        = tag.New(0x0008, 0x0050)
	tagModalitiesInStudy      = tag.New(0x0008, 0x0061)
	tagReferringPhysicianName = tag.New(0x0008, 0x0090)
	tagStudyDescription       = tag.New(0x0008, 0x1030)
	tagStudyInstanceUID       = tag.New(0x0020, 0x000D)
	tagStudyID                = tag.New(0x0020, 0x0010)

	tagModality          = tag.New(0x0008, 0x0060)
	tagSeriesDescription = tag.New(0x0008, 0x103E)
	tagSeriesInstanceUID = tag.New(0x0020, 0x000E)
	tagSeriesNumber      = tag.New(0x0020, 0x0011)

	tagInstanceNumber = tag.New(0x0020, 0x0013)

	// Returned by a DICOMweb search and not keys of PS3.4 (PS3.18 10.6.3.3).
	tagInstanceAvailability            = tag.New(0x0008, 0x0056)
	tagTimezoneOffsetFromUTC           = tag.New(0x0008, 0x0201)
	tagPerformedProcedureStepStartDate = tag.New(0x0040, 0x0244)
	tagPerformedProcedureStepStartTime = tag.New(0x0040, 0x0245)
	tagNumberOfFrames                  = tag.New(0x0028, 0x0008)
	tagRows                            = tag.New(0x0028, 0x0010)
	tagColumns                         = tag.New(0x0028, 0x0011)
	tagBitsAllocated                   = tag.New(0x0028, 0x0100)

	tagNumberOfStudyRelatedSeries     = tag.New(0x0020, 0x1206)
	tagNumberOfStudyRelatedInstances  = tag.New(0x0020, 0x1208)
	tagNumberOfSeriesRelatedInstances = tag.New(0x0020, 0x1209)
)

// Level is a query/retrieve level, the value of QueryRetrieveLevel (0008,0052).
type Level string

const (
	LevelPatient Level = "PATIENT"
	LevelStudy   Level = "STUDY"
	LevelSeries  Level = "SERIES"
	LevelImage   Level = "IMAGE"
)

// levelOrder is the hierarchy, outermost first. A query at one level returns the
// keys of every level above it as well, since those identify what was found.
var levelOrder = []Level{LevelPatient, LevelStudy, LevelSeries, LevelImage}

// uniqueKey is the attribute that identifies one entity at a level. Grouping
// matched instances by it is what turns a set of instances into a set of
// patients, studies or series.
var uniqueKey = map[Level]tag.Tag{
	LevelPatient: tagPatientID,
	LevelStudy:   tagStudyInstanceUID,
	LevelSeries:  tagSeriesInstanceUID,
	LevelImage:   tagSOPInstanceUID,
}

// indexedTags is every attribute the index holds, with the VR to store it under
// when the element does not state one.
var indexedTags = func() map[tag.Tag]dataelem.VR {
	vrs := map[tag.Tag]dataelem.VR{
		tagPatientName:            dataelem.PN,
		tagPatientID:              dataelem.LO,
		tagPatientBirthDate:       dataelem.DA,
		tagPatientSex:             dataelem.CS,
		tagStudyDate:              dataelem.DA,
		tagStudyTime:              dataelem.TM,
		tagAccessionNumber:        dataelem.SH,
		tagModalitiesInStudy:      dataelem.CS,
		tagReferringPhysicianName: dataelem.PN,
		tagStudyDescription:       dataelem.LO,
		tagStudyInstanceUID:       dataelem.UI,
		tagStudyID:                dataelem.SH,
		tagModality:               dataelem.CS,
		tagSeriesDescription:      dataelem.LO,
		tagSeriesInstanceUID:      dataelem.UI,
		tagSeriesNumber:           dataelem.IS,
		tagSOPClassUID:            dataelem.UI,
		tagSOPInstanceUID:         dataelem.UI,
		tagInstanceNumber:         dataelem.IS,

		tagTimezoneOffsetFromUTC:           dataelem.SH,
		tagPerformedProcedureStepStartDate: dataelem.DA,
		tagPerformedProcedureStepStartTime: dataelem.TM,
		tagNumberOfFrames:                  dataelem.IS,
		tagRows:                            dataelem.US,
		tagColumns:                         dataelem.US,
		tagBitsAllocated:                   dataelem.US,
	}
	return vrs
}()

// computedKeys are returned from the index rather than read from an instance:
// they count what the store holds, or say how it holds it, so no single
// instance carries them.
var computedKeys = map[tag.Tag]bool{
	tagInstanceAvailability:           true,
	tagNumberOfStudyRelatedSeries:     true,
	tagNumberOfStudyRelatedInstances:  true,
	tagNumberOfSeriesRelatedInstances: true,
	tagModalitiesInStudy:              true,
}

// indexKeys pulls the query attributes out of a data set.
//
// The VR is taken from the element where it has one, and from indexedTags
// otherwise. That order matters: an implicit VR file carries no VR at all, and a
// non-conformant one may carry the wrong VR — matching by what the element says
// keeps a query against this store consistent with a query against the file.
func indexKeys(ds *dataset.Dataset) map[string]IndexedValue {
	keys := make(map[string]IndexedValue, len(indexedTags))
	encodings := textEncodings(ds, nil)

	for t, fallback := range indexedTags {
		elem, ok := ds.Get(t)
		if !ok {
			continue
		}

		vr := elem.GetVR()
		if vr == "" || !dataelem.IsValidVR(vr) {
			vr = fallback
		}

		keys[t.String()] = IndexedValue{VR: string(vr), Value: elementText(elem, vr, encodings)}
	}

	return keys
}

// QueryLevel reads the level a query asks for.
func QueryLevel(query *dataset.Dataset) (Level, error) {
	// The reading is package matching's, so that the archive and anything
	// else built on it ask one question; its messages are the ones this has
	// always given.
	level, err := matching.QueryLevel(query)
	if err != nil {
		return "", err
	}
	return Level(level), nil
}

// Query answers a C-FIND, returning one data set per matching entity at the
// level the query names.
//
// Matching follows PS3.4 C.2.2, by package matching: every attribute the query
// carries a value for must match, and an attribute with a zero-length value
// matches anything and is returned. Attributes this store does not index are
// treated as unsupported optional keys — returned with a zero-length value, as
// C.2.2.1.2 allows — rather than matched, since matching on an attribute that
// was never indexed would silently return nothing.
//
// It matches as with nothing agreed by Extended Negotiation; QueryWith
// applies what was.
//
// The answer is held whole: one data set for each matching entity, built
// from the in-memory index, so a universal query over a large archive holds
// one for every patient, study, series or instance at once. QueryWith with
// QueryOptions.Limit bounds it.
func (s *Store) Query(ctx context.Context, query *dataset.Dataset) ([]*dataset.Dataset, error) {
	return s.QueryWith(ctx, query, QueryOptions{})
}

// QueryOptions say how Store.QueryWith reads a query.
type QueryOptions struct {
	// Negotiated is what the association the query came on agreed by SOP
	// Class Extended Negotiation (PS3.4 C.5.1.1.1); the zero value is
	// nothing, which is how Query matches. Combined datetime matching, fuzzy
	// semantic matching of person names, timezone query adjustment and
	// multiple value matching are applied as agreed, by package matching's
	// rules (QueryExtendedNegotiation.MatchingOptions). Under multiple value
	// matching, Modalities in Study CT\PT finds the studies holding both.
	//
	// Under relational queries, a key of a level below the query level, such
	// as Modality in a STUDY query, is matched (a study matches when any of
	// its instances does) and answered with no value, since the entities
	// below one study hold many. Without them it is matched the same way and
	// answered from one instance of the entity, as before.
	Negotiated service.QueryExtendedNegotiation

	// Model is the Information Model of the query's SOP class
	// (matching.ModelOf). A query at a level the model does not have, such
	// as PATIENT in Study Root, is refused with a *matching.HierarchyError,
	// A900. Nothing else of the hierarchy is enforced: a query without a
	// unique key above its level is answered whether or not relational
	// queries, as viewers expect. The zero value checks nothing,
	// which is how Query reads a query.
	Model matching.Model

	// View is the Query/Retrieve View the query is answered in (PS3.4
	// C.4.1.2.2.2): the instances as received (the zero value), or the
	// CLASSIC or ENHANCED view of them, multiframe.ApplyView's, each
	// patient's made from the headers of all of its instances and kept
	// until the store changes, within the store's ViewLimits; past them
	// the query is refused with a *service.StatusError of A700. The
	// Handler sets it from the identifier when the association agreed
	// Enhanced Multi-Frame Image Conversion.
	View multiframe.View

	// Limit bounds the responses: the first Limit, in the order the store
	// answers in (the same as the head of the unbounded answer), and no
	// more built. Zero is no bound. Matching still reads the whole index,
	// which is in memory; what Limit saves is the response data sets, which
	// are most of what a query over a large archive holds.
	Limit int
}

// QueryWith is Query, with the model checked and what the association
// agreed applied.
func (s *Store) QueryWith(ctx context.Context, query *dataset.Dataset, opts QueryOptions) ([]*dataset.Dataset, error) {
	if opts.Model == 0 {
		return s.query(ctx, query, opts.Negotiated.MatchingOptions(), nil, opts.View, opts.Limit)
	}
	// Read relationally whatever was agreed: it checks only the level, and
	// lists the keys below it.
	plan, err := matching.Plan(query, matching.QueryModel{Model: opts.Model, Relational: true}, matching.OperationFind)
	if err != nil {
		return nil, err
	}
	var below map[tag.Tag]bool
	if len(plan.ChildKeys) > 0 {
		if opts.Negotiated.RelationalQueries {
			below = make(map[tag.Tag]bool, len(plan.ChildKeys))
			for _, t := range plan.ChildKeys {
				below[t] = true
			}
		} else {
			logf(ctx, slog.LevelDebug, "dcmstore: a %s query holds keys of a level below it, %v, without relational "+
				"queries; they are matched and answered from one instance", plan.Level, plan.ChildKeys)
		}
	}
	return s.query(ctx, query, opts.Negotiated.MatchingOptions(), below, opts.View, opts.Limit)
}

// QueryMatching is Query with the matching options given: those a DICOMweb
// search asks for with its parameters (fuzzymatching, multiplevaluematching),
// which makes a Store a dicomweb.MatchingBackend. Skip is this store's own,
// and is replaced.
func (s *Store) QueryMatching(ctx context.Context, query *dataset.Dataset,
	opts matching.Options) ([]*dataset.Dataset, error) {

	return s.query(ctx, query, opts, nil, multiframe.DefaultView, 0)
}

// query matches and answers a query in a view; the keys in below are
// answered with no value, and limit, when above zero, bounds the responses.
func (s *Store) query(ctx context.Context, query *dataset.Dataset, opts matching.Options,
	below map[tag.Tag]bool, view multiframe.View, limit int) ([]*dataset.Dataset, error) {

	level, err := QueryLevel(query)
	if err != nil {
		return nil, err
	}
	population, err := s.population(ctx, view, query, service.StatusQRRefusedOutOfResourcesFind)
	if err != nil {
		return nil, err
	}

	matched, id, err := s.match(ctx, query, opts, population.instances)
	if err != nil {
		return nil, err
	}

	return s.buildResponses(query, level, matched, id, below, population.instances, limit), nil
}

// MatchingInstances answers a C-GET or C-MOVE: the instances to transfer, rather
// than one response per entity.
//
// A retrieval at STUDY level transfers every instance in the matching studies, so
// this returns instances whatever level the query names.
func (s *Store) MatchingInstances(ctx context.Context, query *dataset.Dataset) ([]*Instance, error) {
	level, err := QueryLevel(query)
	if err != nil {
		return nil, err
	}
	return s.matchInstances(ctx, query, level)
}

// matchInstances returns the instances satisfying a query.
func (s *Store) matchInstances(ctx context.Context, query *dataset.Dataset, _ Level) ([]*Instance, error) {
	matched, _, err := s.match(ctx, query, matching.Options{}, s.snapshot())
	return matched, err
}

// match returns the instances satisfying a query, and the query as matching
// read it, which the answers choose their sequence items by.
//
// The matching is package matching's, run against the index through
// instanceAttributes, so the archive answers a query as anything else built on
// that package does. What is this store's is which keys it can match on:
// skipUnindexed passes over the rest.
//
// opts are the matching the association agreed; Skip is this store's.
// population is what is matched: the index, or the instances of a view.
func (s *Store) match(ctx context.Context, query *dataset.Dataset,
	opts matching.Options, population []*Instance) ([]*Instance, *matching.Identifier, error) {
	if query == nil {
		return nil, nil, fmt.Errorf("the query is nil")
	}

	// Modalities in Study is computed, so no instance carries it to compare,
	// but it is still a matching key (PS3.4 C.6.2.1): a study matches when any
	// value asked for names a modality the study holds.
	var modalitiesWanted []string
	if elem, ok := query.Get(tagModalitiesInStudy); ok {
		for _, value := range strings.Split(elementString(elem), `\`) {
			if value = trimPadding(value); value != "" {
				modalitiesWanted = append(modalitiesWanted, value)
			}
		}
	}

	// The query's text is read in the character set the query declares, which
	// need not be the one any instance arrived in.
	opts.Skip = func(parent tag.Tag, elem *dataelem.DataElement) bool { return skipUnindexed(ctx, parent, elem) }
	id, err := matching.Compile(query, opts)
	if err != nil {
		return nil, nil, err
	}

	candidates := population
	studyModalities := map[string]map[string]bool{}
	for _, inst := range population {
		if len(modalitiesWanted) > 0 {
			study := inst.value(tagStudyInstanceUID)
			if studyModalities[study] == nil {
				studyModalities[study] = map[string]bool{}
			}
			if modality := trimPadding(inst.value(tagModality)); modality != "" {
				studyModalities[study][modality] = true
			}
		}
	}

	var matched []*Instance
	for _, inst := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}

		if len(modalitiesWanted) > 0 &&
			!studyHolds(studyModalities[inst.value(tagStudyInstanceUID)], modalitiesWanted,
				opts.MultipleValueMatching) {
			continue
		}
		if id.Match(instanceAttributes{inst}) {
			matched = append(matched, inst)
		}
	}

	// A stable order, so that repeating a query gives the same answer in the same
	// sequence — which a requestor paging through results depends on.
	sort.Slice(matched, func(i, j int) bool {
		return instanceOrder(matched[i]) < instanceOrder(matched[j])
	})

	return matched, id, nil
}

// skipUnindexed is this store's matching.Options.Skip: the elements of a
// query it does not match on.
//
// QueryRetrieveLevel says what to return, not what to match. The computed
// keys are counted rather than stored, and Modalities in Study is matched by
// match itself. An attribute the index does not hold is an unsupported
// optional key: matching on it would return nothing at all, which is a worse
// answer than ignoring it — C.2.2.1.2 permits an SCP to ignore optional keys
// it does not support. A key with no value is kept whatever it is: it selects
// nothing, and says only that the attribute is to be returned.
func skipUnindexed(ctx context.Context, parent tag.Tag, elem *dataelem.DataElement) bool {
	t, ok := elem.Tag()
	if !ok {
		return true
	}

	if parent != 0 {
		// Inside a sequence item: the attributes indexed for that sequence.
		if trimPadding(elementString(elem)) == "" {
			return false
		}
		if _, indexed := indexedSequences[parent][t]; !indexed {
			logf(ctx, slog.LevelDebug, "dcmstore: ignoring %s inside %s in a query; it is not indexed",
				t.String(), parent.String())
			return true
		}
		return false
	}

	// Query/Retrieve View says which instances to match, not what to match
	// in them (PS3.4 C.4.1.2.2.2).
	if t == tagQueryRetrieveLevel || t == tagQueryRetrieveView || computedKeys[t] {
		return true
	}

	// PS3.4 C.2.2.2.6. Only the sequences this store indexes can be matched
	// on; any other is an unsupported optional key like a flat one.
	if elem.GetVR() == dataelem.SQ {
		if !isIndexedSequence(t) {
			logf(ctx, slog.LevelDebug, "dcmstore: ignoring the sequence %s in a query; it is not indexed",
				t.String())
			return true
		}
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok && seq != nil && seq.Length() > 1 {
			// The first is used, since refusing the query outright would answer
			// a peer's minor error with no results at all.
			logf(ctx, slog.LevelWarn, "dcmstore: the query sequence %s carries %d items and "+
				"PS3.4 C.2.2.2.6 allows one; matching on the first",
				t.String(), seq.Length())
		}
		return false
	}

	if trimPadding(elementString(elem)) == "" {
		return false
	}
	if _, indexed := indexedTags[t]; !indexed {
		logf(ctx, slog.LevelDebug, "dcmstore: ignoring %s in a query; it is not indexed", t.String())
		return true
	}
	return false
}

// studyHolds reports whether the modalities asked for, which may carry
// wildcards, match ones the study holds: any one of them, or with all, which
// is multiple value matching (PS3.4 C.2.2.2.8), every one.
func studyHolds(held map[string]bool, wanted []string, all bool) bool {
	if all {
		for _, want := range wanted {
			if !studyHolds(held, []string{want}, false) {
				return false
			}
		}
		return true
	}
	for _, want := range wanted {
		for modality := range held {
			if matchValue(dataelem.CS, want, modality) {
				return true
			}
		}
	}
	return false
}

// instanceOrder is the sort key giving results a stable, hierarchical order.
func instanceOrder(inst *Instance) string {
	return strings.Join([]string{
		inst.value(tagPatientID),
		inst.value(tagStudyInstanceUID),
		inst.value(tagSeriesInstanceUID),
		padNumeric(inst.value(tagInstanceNumber)),
		inst.SOPInstanceUID,
	}, "\x00")
}

// padNumeric left-pads an integer string so that it sorts numerically.
//
// InstanceNumber is IS, so "10" sorts before "9" as a string. Frames come back
// in the wrong order without this, which looks like a data problem rather than a
// sorting one.
func padNumeric(value string) string {
	value = trimPadding(value)
	if value == "" {
		return value
	}
	if _, err := strconv.Atoi(value); err != nil {
		return value
	}
	if len(value) >= 12 {
		return value
	}
	return strings.Repeat("0", 12-len(value)) + value
}

// buildResponses groups matched instances by the level's unique key and builds one
// response data set for each.
//
// limit, when above zero, stops after that many: grouping reads the whole
// match, which is index entries already in memory, and only the responses
// it builds cost more.
func (s *Store) buildResponses(query *dataset.Dataset, level Level, matched []*Instance,
	identifier *matching.Identifier, below map[tag.Tag]bool, population []*Instance, limit int) []*dataset.Dataset {
	unique := uniqueKey[level]

	// Group, preserving the order matched arrived in so responses stay stable.
	var order []string
	groups := make(map[string][]*Instance)
	for _, inst := range matched {
		id := inst.value(unique)
		if _, seen := groups[id]; !seen {
			order = append(order, id)
		}
		groups[id] = append(groups[id], inst)
	}

	if limit > 0 && limit < len(order) {
		order = order[:limit]
	}
	responses := make([]*dataset.Dataset, 0, len(order))
	for _, id := range order {
		response := s.buildResponse(query, level, groups[id], identifier, below, population)
		declareCharacterSet(response)
		responses = append(responses, response)
	}
	return responses
}

// buildResponse builds one C-FIND response.
//
// It carries QueryRetrieveLevel, the unique key of every level down to this one —
// which is what lets the requestor use the result as the query for the next level
// down — and every attribute the query asked for. matched is the query as
// matching read it, which picks the sequence item to answer with.
//
// Specific Character Set is not among them: in a query it says how the query
// is written, and the answer's own is declareCharacterSet's to give. Treated
// as a key it came back empty, which tells a peer there is a character set to
// apply and does not name it.
//
// A key in below, of a level below this one under relational queries, is
// answered with no value.
func (s *Store) buildResponse(query *dataset.Dataset, level Level, group []*Instance,
	matched *matching.Identifier, below map[tag.Tag]bool, population []*Instance) *dataset.Dataset {
	response := dataset.NewDataset()
	representative := group[0]

	_ = response.Add(dataelem.NewDataElement(tagQueryRetrieveLevel, dataelem.CS, string(level)))

	// The unique keys down the hierarchy. Type 1 in a response: without them the
	// requestor cannot address what was returned.
	for _, l := range levelOrder {
		key := uniqueKey[l]
		if value := representative.value(key); value != "" {
			vr := indexedTags[key]
			_ = response.Add(dataelem.NewDataElement(key, vr, value))
		}
		if l == level {
			break
		}
	}

	// Then everything the query asked for.
	for _, elem := range query.GetAll() {
		t, ok := elem.Tag()
		if !ok || t == tagQueryRetrieveLevel || t == tagQueryRetrieveView || t == tagSpecificCharacterSet || response.Contains(t) {
			continue
		}

		if below[t] {
			vr := elem.GetVR()
			if vr == "" || !dataelem.IsValidVR(vr) {
				vr = dataelem.UN
			}
			_ = response.Add(dataelem.NewDataElement(t, vr, ""))
			continue
		}

		if computedKeys[t] {
			if value := computed(t, group, population); value != "" {
				_ = response.Add(dataelem.NewDataElement(t, computedVR(t), value))
			}
			continue
		}

		// An indexed sequence comes back carrying the item that matched, so the
		// response describes the step the query was about rather than whichever
		// item happened to be first.
		if elem.GetVR() == dataelem.SQ && isIndexedSequence(t) {
			_ = response.Add(buildSequenceResponse(matched.Item(t), representative, t))
			continue
		}

		vr, indexed := indexedTags[t]
		if !indexed {
			// An unsupported optional key is returned with a zero-length value, so
			// the requestor can see it was understood as a key and not matched on.
			vr = elem.GetVR()
			if vr == "" || !dataelem.IsValidVR(vr) {
				vr = dataelem.UN
			}
			_ = response.Add(dataelem.NewDataElement(t, vr, ""))
			continue
		}

		_ = response.Add(indexedElement(t, vr, representative.value(t)))
	}

	return response
}

// computed returns the value of an attribute derived from the population a
// query was answered from.
func computed(t tag.Tag, group, population []*Instance) string {
	switch t {
	case tagNumberOfSeriesRelatedInstances:
		// Every instance in the group is in one series only when the query was at
		// SERIES level or below; count the group's own series to be safe.
		return strconv.Itoa(countInstancesInSeries(population, group))

	case tagNumberOfStudyRelatedInstances:
		return strconv.Itoa(countInstancesInStudy(population, group))

	case tagNumberOfStudyRelatedSeries:
		return strconv.Itoa(countSeriesInStudy(population, group))

	case tagModalitiesInStudy:
		return strings.Join(modalitiesInStudy(population, group), `\`)

	case tagInstanceAvailability:
		// What the index lists is a file in the store, which can be sent at
		// once (PS3.3 C.4.23.1.1).
		return "ONLINE"

	default:
		return ""
	}
}

// computedVR is the VR each computed attribute is returned with.
func computedVR(t tag.Tag) dataelem.VR {
	if t == tagModalitiesInStudy || t == tagInstanceAvailability {
		return dataelem.CS
	}
	return dataelem.IS
}

// The counts are over the whole store, not the matched set: PS3.4 C.6.2.2 defines
// NumberOfStudyRelatedInstances as the number of instances in the study, and
// answering with the number that matched the query would understate it whenever
// the query narrowed by anything.

func countInstancesInStudy(population, group []*Instance) int {
	studyUID := group[0].value(tagStudyInstanceUID)
	count := 0
	for _, inst := range population {
		if inst.value(tagStudyInstanceUID) == studyUID {
			count++
		}
	}
	return count
}

func countSeriesInStudy(population, group []*Instance) int {
	studyUID := group[0].value(tagStudyInstanceUID)
	series := make(map[string]bool)
	for _, inst := range population {
		if inst.value(tagStudyInstanceUID) == studyUID {
			series[inst.value(tagSeriesInstanceUID)] = true
		}
	}
	return len(series)
}

func countInstancesInSeries(population, group []*Instance) int {
	seriesUID := group[0].value(tagSeriesInstanceUID)
	count := 0
	for _, inst := range population {
		if inst.value(tagSeriesInstanceUID) == seriesUID {
			count++
		}
	}
	return count
}

func modalitiesInStudy(population, group []*Instance) []string {
	studyUID := group[0].value(tagStudyInstanceUID)
	seen := make(map[string]bool)
	for _, inst := range population {
		if inst.value(tagStudyInstanceUID) != studyUID {
			continue
		}
		if modality := inst.value(tagModality); modality != "" {
			seen[modality] = true
		}
	}

	out := make([]string, 0, len(seen))
	for modality := range seen {
		out = append(out, modality)
	}
	sort.Strings(out)
	return out
}
