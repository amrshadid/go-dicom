package matching

import (
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// QueryModel is how an SCP reads the identifiers of one SOP class on one
// association: the Information Model of the class, and whether relational
// queries or relational retrieval were agreed by Extended Negotiation (PS3.4
// C.5.1.1.1 byte 1, C.5.3.1 byte 1).
type QueryModel struct {
	// Model is the Information Model, as ModelOf gives it for the SOP class.
	Model Model
	// Relational is relational queries for a C-FIND (C.4.1.2.2.1,
	// C.4.1.3.2.1) or relational retrieval for a C-MOVE or C-GET
	// (C.4.2.2.2.1, C.4.3.2.2.1), agreed.
	Relational bool
	// Lenient, when Relational is not set, is HierarchyOptions.Lenient.
	Lenient bool
}

// Plan reads an identifier as the model says: the level it asks at, the keys
// it holds of other levels, and whether the model allows it. A level the
// model does not have is a *HierarchyError (A900) under every reading.
//
// Without Relational, Plan is CheckHierarchyWith, Lenient as given.
//
// With Relational, a C-FIND identifier may hold keys of any level of the
// model, and needs no unique key above its level (C.4.1.2.2.1): ParentKeys
// lists the keys of levels above, ChildKeys those below, and UniversalLevels
// the levels above whose unique key was not given or was universal. A C-MOVE
// or C-GET identifier needs the unique key of its level, and may leave out
// those above (C.4.2.2.2.1, C.4.3.2.2.1): SOP Instance UID alone is an IMAGE
// level retrieval. Any unique key above the level that is given is one value,
// and no other key is allowed, as without it.
func Plan(identifier *dataset.Dataset, m QueryModel, op Operation) (Hierarchy, error) {
	var h Hierarchy
	level, err := QueryLevel(identifier)
	if err != nil {
		return h, err
	}
	levels := levelsOf(m.Model)
	depth := -1
	for i, l := range levels {
		if l == level {
			depth = i
		}
	}
	if depth < 0 {
		return h, refuse(hierQueryRetrieveLevel, "the level %s is not one of the %s model, which has %s",
			level, m.Model, levelNames(m.Model))
	}
	if !m.Relational {
		return CheckHierarchyWith(identifier, m.Model, op, HierarchyOptions{Lenient: m.Lenient})
	}

	for _, l := range levels[:depth] {
		key := uniqueKeyOf(l)
		value, present := valueOf(identifier, key)
		switch {
		case !present || value == "":
			h.UniversalLevels = append(h.UniversalLevels, l)
		case op == OperationRetrieve && (strings.Contains(value, `\`) || strings.ContainsAny(value, "*?")):
			return h, refuse(key, "the %s key %s of a %s level retrieval is one value, not a list or a wildcard",
				l, key, level)
		}
	}
	if op == OperationRetrieve {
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
		if _, present := identifier.Get(t); !present {
			continue
		}
		owner := levelAttributes[t]
		if m.Model == StudyRoot && owner == LevelPatient {
			owner = LevelStudy
		}
		position := -1
		for i, l := range levels {
			if l == owner {
				position = i
			}
		}
		switch {
		case op == OperationRetrieve && t != uniqueKeyOf(owner):
			return h, refuse(t, "%s is not a unique key, and a retrieval identifier holds unique keys only", t)
		case op == OperationRetrieve && (position > depth || position < 0):
			return h, refuse(t, "%s belongs to the %s level, below the %s level of this retrieval", t, owner, level)
		case op == OperationRetrieve:
		case position > depth || (position < 0 && owner != level):
			// A key of a level below, or of one the model does not have
			// (Series in Patient/Study Only): of what is below.
			h.ChildKeys = append(h.ChildKeys, t)
		case position < depth && t != uniqueKeyOf(owner):
			h.ParentKeys = append(h.ParentKeys, t)
		}
	}
	h.Level = level
	return h, nil
}

// ModelOf names the Information Model of a Query/Retrieve SOP class: the
// FIND, MOVE and GET classes of Patient Root, Study Root and Patient/Study
// Only (PS3.4 C.6, Table B.5-1). ok is false for any other class.
func ModelOf(sopClassUID string) (Model, bool) {
	const prefix = "1.2.840.10008.5.1.4.1.2."
	rest, found := strings.CutPrefix(sopClassUID, prefix)
	if !found || len(rest) != 3 || rest[1] != '.' || rest[2] < '1' || rest[2] > '3' {
		return 0, false
	}
	switch rest[0] {
	case '1':
		return PatientRoot, true
	case '2':
		return StudyRoot, true
	case '3':
		return PatientStudyOnly, true
	}
	return 0, false
}
