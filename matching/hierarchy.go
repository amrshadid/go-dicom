package matching

import (
	"fmt"
	"sort"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/tag"
)

// The hierarchy of a Query/Retrieve identifier (PS3.4 C.2.2, C.4.1.2.1,
// C.4.2.1.4.1, C.6.1 and C.6.2): the level it asks at, the unique keys of the
// levels above it, and nothing that belongs below it.

// Level is a Query/Retrieve level, the value of Query/Retrieve Level
// (0008,0052).
type Level string

// The levels, outermost first.
const (
	LevelPatient Level = "PATIENT"
	LevelStudy   Level = "STUDY"
	LevelSeries  Level = "SERIES"
	LevelImage   Level = "IMAGE"
)

// Model is a Query/Retrieve Information Model.
type Model int

const (
	// PatientRoot has the levels Patient, Study, Series and Image (PS3.4
	// C.6.1).
	PatientRoot Model = iota + 1
	// StudyRoot has Study, Series and Image (PS3.4 C.6.2).
	StudyRoot
	// PatientStudyOnly has Patient and Study (PS3.4 C.6.3, retired).
	PatientStudyOnly
)

// Operation says which service an identifier is for, since they ask different
// things of it.
type Operation int

const (
	// OperationFind is a C-FIND request (PS3.4 C.4.1.2.1).
	OperationFind Operation = iota + 1
	// OperationRetrieve is a C-MOVE or C-GET request (PS3.4 C.2.2.1.1 and
	// C.4.2.1.4.1).
	OperationRetrieve
)

// StatusIdentifierDoesNotMatchSOPClass is A900, Error: Data Set does not
// match SOP Class, the status of a C-FIND, C-MOVE or C-GET whose identifier is
// not one its Information Model allows (PS3.4 C.4.1.1.4, C.4.2.1.5, C.4.3.1.4).
const StatusIdentifierDoesNotMatchSOPClass uint16 = 0xA900

// HierarchyError is an identifier the Information Model does not allow. It is
// the answer A900, and a handler that returns it as its error has that sent,
// with Error as the Error Comment.
type HierarchyError struct {
	// Message says what is wrong, naming an attribute by its tag when one is.
	Message string
	// Tag is the attribute at fault, or the zero Tag when it is the identifier
	// as a whole.
	Tag tag.Tag
}

func (e *HierarchyError) Error() string { return e.Message }

// DIMSEStatus is A900. It is the method network.StatusError's lookup finds on
// an error that chooses the status of a response.
func (e *HierarchyError) DIMSEStatus() uint16 { return StatusIdentifierDoesNotMatchSOPClass }

func refuse(t tag.Tag, format string, args ...any) error {
	return &HierarchyError{Message: fmt.Sprintf(format, args...), Tag: t}
}

// StatusUnableToProcess is C000, Failed: Unable to process, the status a
// RelationalQueryError has sent (PS3.4 C.4.1.1.4).
const StatusUnableToProcess uint16 = 0xC000

// RelationalQueryError is a C-FIND identifier that CheckHierarchyWith, under
// HierarchyOptions.Lenient, still does not answer: one that asks a
// relational question, across levels the hierarchical model keeps apart,
// such as a SERIES query without its study's UID or a PATIENT query of the
// Study Root model. It is the answer C000, Unable to process, and a handler
// that returns it as its error has that sent, with Error as the Error
// Comment.
type RelationalQueryError struct {
	// Message says what is wrong, naming an attribute by its tag when one is.
	Message string
	// Tag is the attribute at fault, or the zero Tag when it is the identifier
	// as a whole.
	Tag tag.Tag
}

func (e *RelationalQueryError) Error() string { return e.Message }

// DIMSEStatus is C000.
func (e *RelationalQueryError) DIMSEStatus() uint16 { return StatusUnableToProcess }

// HierarchyOptions changes what CheckHierarchyWith allows.
type HierarchyOptions struct {
	// Lenient answers the C-FIND identifiers that viewers send and archives
	// such as dcmqrscp and Orthanc answer, though PS3.4 C.4.1.2.1 does not
	// allow them:
	//
	//   - a key of a level above the query level that is not its unique key,
	//     such as Patient Name in a SERIES query or Referring Physician's
	//     Name in a SERIES query; it is listed in Hierarchy.ParentKeys, to be
	//     matched against and answered from that level, instead of refused;
	//   - an IMAGE query with its study's UID and a universal (absent or
	//     empty) Series Instance UID; SERIES is listed in
	//     Hierarchy.UniversalLevels.
	//
	// What remains refused is refused with a different error for the
	// relational questions: a level the model does not have, or a unique
	// key missing above the query level otherwise, is a
	// *RelationalQueryError (C000). A key below the query level, or a unique
	// key above it given as a list or a wildcard, is still a
	// *HierarchyError (A900). Lenient changes nothing for OperationRetrieve.
	Lenient bool
}

// Hierarchy is what CheckHierarchyWith found in an identifier.
type Hierarchy struct {
	// Level is the level the identifier asks at.
	Level Level
	// ParentKeys are the keys of levels above Level, other than their
	// unique keys, that HierarchyOptions.Lenient allowed, in tag order. Only
	// the attributes whose level CheckHierarchy knows are judged; others are
	// not listed. Empty when not lenient.
	ParentKeys []tag.Tag
	// UniversalLevels are the levels above Level whose unique key was
	// universal and allowed by HierarchyOptions.Lenient. Empty when not
	// lenient.
	UniversalLevels []Level
	// ChildKeys are the keys of levels below Level that relational queries
	// allowed (Plan with QueryModel.Relational), in tag order. A candidate
	// at Level matches one when any entity below it does; what to answer
	// for it is the SCP's choice. Empty otherwise: CheckHierarchyWith refuses
	// them.
	ChildKeys []tag.Tag
}

func relational(t tag.Tag, format string, args ...any) error {
	return &RelationalQueryError{Message: fmt.Sprintf(format, args...), Tag: t}
}

// QueryRetrieveLevel is the tag of Query/Retrieve Level (0008,0052), which
// names the level of a query in the models that have levels.
const QueryRetrieveLevel tag.Tag = 0x00080052

var (
	hierPatientID         = tag.New(0x0010, 0x0020)
	hierStudyInstanceUID  = tag.New(0x0020, 0x000D)
	hierSeriesInstanceUID = tag.New(0x0020, 0x000E)
	hierSOPInstanceUID    = tag.New(0x0008, 0x0018)
)

// levelsOf are the levels of a model, outermost first.
func levelsOf(model Model) []Level {
	switch model {
	case StudyRoot:
		return []Level{LevelStudy, LevelSeries, LevelImage}
	case PatientStudyOnly:
		return []Level{LevelPatient, LevelStudy}
	}
	return []Level{LevelPatient, LevelStudy, LevelSeries, LevelImage}
}

// String names the model as PS3.4 C.6 does.
func (m Model) String() string {
	switch m {
	case PatientRoot:
		return "Patient Root"
	case StudyRoot:
		return "Study Root"
	case PatientStudyOnly:
		return "Patient/Study Only"
	}
	return fmt.Sprintf("Model(%d)", int(m))
}

// levelNames is the levels of a model, for a message.
func levelNames(model Model) string {
	levels := levelsOf(model)
	names := make([]string, len(levels))
	for i, l := range levels {
		names[i] = string(l)
	}
	return strings.Join(names, ", ")
}

// UniqueKey is the unique key of a level (PS3.4 C.3): Patient ID (0010,0020)
// at PATIENT, Study Instance UID (0020,000D) at STUDY, Series Instance UID
// (0020,000E) at SERIES, and SOP Instance UID (0008,0018) at IMAGE and
// FRAME.
func UniqueKey(level Level) tag.Tag { return uniqueKeyOf(level) }

// uniqueKeyOf is the unique key of a level.
func uniqueKeyOf(level Level) tag.Tag {
	switch level {
	case LevelPatient:
		return hierPatientID
	case LevelStudy:
		return hierStudyInstanceUID
	case LevelSeries:
		return hierSeriesInstanceUID
	}
	return hierSOPInstanceUID
}

// levelAttributes are the attributes whose level is not in doubt: the keys of
// the Patient, Study, Series and Image levels of PS3.4 C.6.1 and C.6.2 that an
// identifier names most. An identifier with one of a level below its own is
// asking for what the level it names cannot hold. An attribute not here is
// not judged: the table is no list of every attribute at every level.
var levelAttributes = func() map[tag.Tag]Level {
	m := map[tag.Tag]Level{}
	for _, t := range []tag.Tag{
		tag.New(0x0010, 0x0010), hierPatientID, tag.New(0x0010, 0x0021), tag.New(0x0010, 0x0030),
		tag.New(0x0010, 0x0032), tag.New(0x0010, 0x0040), tag.New(0x0010, 0x1001), tag.New(0x0010, 0x1002),
		tag.New(0x0010, 0x2160), tag.New(0x0010, 0x4000),
		tag.New(0x0020, 0x1200), tag.New(0x0020, 0x1202), tag.New(0x0020, 0x1204),
	} {
		m[t] = LevelPatient
	}
	for _, t := range []tag.Tag{
		hierStudyInstanceUID, tag.New(0x0008, 0x0020), tag.New(0x0008, 0x0030), tag.New(0x0008, 0x0050),
		tag.New(0x0020, 0x0010), tag.New(0x0008, 0x1030), tag.New(0x0008, 0x0061), tag.New(0x0008, 0x0090),
		tag.New(0x0020, 0x1206), tag.New(0x0020, 0x1208),
	} {
		m[t] = LevelStudy
	}
	for _, t := range []tag.Tag{
		hierSeriesInstanceUID, tag.New(0x0008, 0x0060), tag.New(0x0020, 0x0011), tag.New(0x0008, 0x103E),
		tag.New(0x0020, 0x1209),
	} {
		m[t] = LevelSeries
	}
	for _, t := range []tag.Tag{hierSOPInstanceUID, tag.New(0x0020, 0x0013), tag.New(0x0008, 0x0016)} {
		m[t] = LevelImage
	}
	return m
}()

// levelAttributeOrder is levelAttributes in tag order, so that an identifier
// with more than one fault is refused naming the same one every time.
var levelAttributeOrder = func() []tag.Tag {
	order := make([]tag.Tag, 0, len(levelAttributes))
	for t := range levelAttributes {
		order = append(order, t)
	}
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	return order
}()

// QueryLevel reads the level an identifier asks at, from Query/Retrieve Level
// (0008,0052): one of PATIENT, STUDY, SERIES or IMAGE, as any model has it.
// An identifier with none, or with another, is an error.
func QueryLevel(query *dataset.Dataset) (Level, error) {
	value := strings.ToUpper(strings.TrimSpace(textOf(query, QueryRetrieveLevel)))
	if value == "" {
		return "", refuse(QueryRetrieveLevel, "the query has no QueryRetrieveLevel (0008,0052), "+
			"so there is no way to tell what it is asking for")
	}
	level := Level(value)
	for _, known := range levelsOf(PatientRoot) {
		if level == known {
			return level, nil
		}
	}
	return "", refuse(QueryRetrieveLevel, "QueryRetrieveLevel %q is not one of PATIENT, STUDY, SERIES or IMAGE", value)
}

// CheckHierarchy reads the level of an identifier and checks it against the
// model: that the level is one the model has, that every level from the top to
// the one asked at has its unique key, that those above the level hold a
// single value, and that nothing belongs to a level below. It returns the
// level, or a *HierarchyError, which is the status A900.
//
// What the rules are depends on the operation:
//
//   - A C-FIND identifier has the unique key of each level above the query
//     level with a single value, and no Required or Optional Key of those levels
//     (PS3.4 C.4.1.2.1); the unique key of the query level may be absent, a
//     single value, universal or a list. A key of the levels above that is not
//     the unique key is not allowed.
//   - A C-MOVE or C-GET identifier has the unique key of the retrieval level
//     and of every level above it (PS3.4 C.2.2.1.1). Above the level each is
//     a single value, and so is Patient ID; the key of the retrieval level may
//     be a list of UIDs, except Patient ID (C.4.2.1.4.1). It holds no Required
//     or Optional Key (C.2.2.1.2).
//
// Under either, an attribute that belongs to a level below the one asked at is
// refused. An identifier a model does not have a level for, such as PATIENT in
// Study Root, is refused.
func CheckHierarchy(identifier *dataset.Dataset, model Model, operation Operation) (Level, error) {
	h, err := CheckHierarchyWith(identifier, model, operation, HierarchyOptions{})
	if err != nil {
		return "", err
	}
	return h.Level, nil
}

// CheckHierarchyWith is CheckHierarchy with options. With the zero
// HierarchyOptions it checks exactly what CheckHierarchy does, and returns
// the level in Hierarchy.Level.
func CheckHierarchyWith(identifier *dataset.Dataset, model Model, operation Operation,
	opts HierarchyOptions) (Hierarchy, error) {

	lenient := opts.Lenient && operation == OperationFind
	var h Hierarchy
	level, err := QueryLevel(identifier)
	if err != nil {
		return h, err
	}
	levels := levelsOf(model)
	depth := -1
	for i, l := range levels {
		if l == level {
			depth = i
		}
	}
	if depth < 0 {
		const format = "the level %s is not one of the %s model, which has %s"
		if lenient {
			return h, relational(QueryRetrieveLevel, format, level, model, levelNames(model))
		}
		return h, refuse(QueryRetrieveLevel, format, level, model, levelNames(model))
	}

	for _, l := range levels[:depth] {
		key := uniqueKeyOf(l)
		value, present := valueOf(identifier, key)
		switch {
		case (!present || value == "") && lenient && level == LevelImage && l == LevelSeries:
			// The study's UID, above it, was given: the loop goes outermost
			// first and has not refused.
			h.UniversalLevels = append(h.UniversalLevels, l)
		case (!present || value == "") && lenient:
			return h, relational(key, "a %s level query needs the %s key %s, a single value; "+
				"without it the query is relational", level, l, key)
		case !present || value == "":
			return h, refuse(key, "a %s level query needs the %s key %s, a single value", level, l, key)
		case strings.Contains(value, `\`) || strings.ContainsAny(value, "*?"):
			return h, refuse(key, "the %s key %s of a %s level query is one value, not a list or a wildcard", l, key, level)
		}
	}
	if operation == OperationRetrieve {
		key := uniqueKeyOf(level)
		value, present := valueOf(identifier, key)
		switch {
		case !present || value == "":
			return h, refuse(key, "a %s level retrieval needs its unique key %s", level, key)
		case level == LevelPatient && strings.Contains(value, `\`):
			return h, refuse(key, "Patient ID %s of a retrieval is one value, not a list", key)
		}
	}

	for _, t := range levelAttributeOrder {
		owner := levelAttributes[t]
		if _, present := identifier.Get(t); !present {
			continue
		}
		if model == StudyRoot && owner == LevelPatient {
			// Study Root has no Patient level: the patient's attributes are
			// keys of the Study level (PS3.4 C.6.2.1.2).
			owner = LevelStudy
		}
		position := -1
		for i, l := range levels {
			if l == owner {
				position = i
			}
		}
		switch {
		case position > depth:
			return h, refuse(t, "%s belongs to the %s level, below the %s level this identifier asks at", t, owner, level)
		case position >= 0 && position < depth && t != uniqueKeyOf(owner) && lenient:
			h.ParentKeys = append(h.ParentKeys, t)
		case position >= 0 && position < depth && t != uniqueKeyOf(owner) && operation == OperationFind:
			return h, refuse(t, "%s is a key of the %s level, above the %s level this query asks at; "+
				"only its unique key may be given", t, owner, level)
		case position >= 0 && position < depth && t != uniqueKeyOf(owner) && operation == OperationRetrieve:
			return h, refuse(t, "%s is a key of the %s level; a retrieval identifier holds unique keys only", t, owner)
		case position == depth && operation == OperationRetrieve && t != uniqueKeyOf(owner):
			return h, refuse(t, "%s is not a unique key, and a retrieval identifier holds unique keys only", t)
		}
	}
	h.Level = level
	return h, nil
}

// valueOf is the text of an attribute, and whether it is there.
func valueOf(ds *dataset.Dataset, t tag.Tag) (string, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(attrmatch.TrimPadding(attrmatch.ElementString(elem))), true
}

func textOf(ds *dataset.Dataset, t tag.Tag) string {
	if ds == nil {
		return ""
	}
	value, _ := valueOf(ds, t)
	return value
}
