package validate

// The rules are data: the IOD module tables and the module attribute tables of
// PS3.3, generated into tables.go by scripts/gen/iod-tables.py. Nothing here states
// a rule of its own; the checker reads these and nothing else.

// Usage is how an IOD uses a module (PS3.3 A.1.3).
type Usage int

const (
	// Mandatory (M): the module is always present.
	Mandatory Usage = iota
	// Conditional (C): the module is present when its condition holds, and
	// not otherwise unless PS3.3 says it may be (A.1.3.2). The condition is
	// kept as text, and as data when it is in a form that can be read so.
	Conditional
	// UserOption (U): the module may be present.
	UserOption
)

// String is the letter PS3.3 uses.
func (u Usage) String() string {
	switch u {
	case Mandatory:
		return "M"
	case Conditional:
		return "C"
	}
	return "U"
}

// AttributeType is an attribute's Type in a module (PS3.5 7.4).
type AttributeType int

const (
	// Type1 is present with a value.
	Type1 AttributeType = iota
	// Type1C is Type 1 when its condition holds, and absent otherwise.
	Type1C
	// Type2 is present, with a value or empty.
	Type2
	// Type2C is Type 2 when its condition holds, and absent otherwise.
	Type2C
	// Type3 is optional.
	Type3
)

// String is the Type as PS3.3 writes it.
func (t AttributeType) String() string {
	return [...]string{"1", "1C", "2", "2C", "3"}[t]
}

// IOD is one Information Object Definition of PS3.3 Annex A: the modules an
// instance of it holds.
type IOD struct {
	Name    string // "CT Image"
	Section string // "A.3"
	Table   string // the IOD module table, "A.3-1"
	Modules []ModuleUsage

	// FunctionalGroupsTable and FunctionalGroups are, for an enhanced
	// multi-frame IOD, its Functional Group Macros table ("A.38-2") and the
	// macros it lists: what the Shared and Per-Frame Functional Groups
	// Sequences hold (PS3.3 C.7.6.16).
	FunctionalGroupsTable string
	FunctionalGroups      []FunctionalGroup
}

// FunctionalGroup is one row of an IOD's Functional Group Macros table.
type FunctionalGroup struct {
	Macro     string // "Pixel Measures"
	Table     string // the macro's attribute table, "C.7.6.16-2"
	Usage     Usage
	Condition string     // for a Conditional macro, the condition as PS3.3 states it
	When      *Condition // that condition read as data, or nil when it is prose
	Placement Placement
}

// Placement is where a Functional Group Macro may be: in the item of the
// Shared Functional Groups Sequence, which applies to every frame, or in the
// item of each frame in the Per-Frame Functional Groups Sequence.
type Placement int

const (
	// SharedOrPerFrame: either, as the IOD's table says nothing.
	SharedOrPerFrame Placement = iota
	// SharedOnly: "May not be used as a Per-Frame Functional Group".
	SharedOnly
	// PerFrameOnly: "May not be used as a Shared Functional Group".
	PerFrameOnly
)

// ModuleUsage is one row of an IOD module table.
type ModuleUsage struct {
	Module    string // "General Series"
	Table     string // the module's attribute table, "C.7-5a"
	Usage     Usage
	Condition string // for a Conditional module, the condition as PS3.3 states it
	// When is the condition read as data, when PS3.3 states it in a form
	// that can be (see Condition); nil when it is prose.
	When *Condition
}

// ConditionTest is what a condition asks of the attribute it names.
type ConditionTest int

const (
	// IsPresent: "Required if Extended Offset Table (7FE0,0001) is
	// present."
	IsPresent ConditionTest = iota + 1
	// IsAbsent: "... is absent.", "... is not present." Two attributes
	// that each name the other this way are a pair of which one is
	// required.
	IsAbsent
	// HasValue: "... has a Value of YES.", "... is ORIGINAL or MIXED.",
	// "... equals FULL.", or of one value, "Image Type (0008,0008) Value 1
	// is ORIGINAL." An attribute that is absent does not have the value.
	HasValue
	// IsPresentWithValue: "... is present and has a Value of YES.", "...
	// is present with a Value of TILED_FULL." Evaluated as HasValue; kept
	// apart because PS3.3 words it so.
	IsPresentWithValue
	// IsNotValue: "... is not TILED_FULL." An attribute that is absent, or
	// empty, is not the value, and the condition holds.
	IsNotValue
	// HasValueOtherThan: "... equals other than NONE.", "... has a Value
	// other than ...". The attribute has a value, and it is none of Values.
	HasValueOtherThan
	// IsGreaterThan: "... is greater than 1.", "... is present and has a
	// non-zero value." The attribute's value is a number greater than
	// Values[0]. An attribute that is absent is not.
	IsGreaterThan
	// IsNotEmpty: "... has a Value.", "... is present and has a Value."
	IsNotEmpty
	// IncludesValue: one of the attribute's values is one of Values: "a
	// Value of Image Type (0008,0008) is ...", or for an AT, "Frame
	// Increment Pointer (0028,0009) points to Frame Time (0018,1063)",
	// with the tag written as PS3.3 lists one, "00181063".
	IncludesValue
	// ContainsCode: "... contains an Item with the value (392012008, SCT,
	// "Optical Coherence Tomography Scanner")". An item of the code
	// sequence has Code Value Values[0] in the scheme Values[1].
	ContainsCode
	// IsFirstItem: "Required for first Item of Control Point Sequence, or
	// if Gantry Angle changes during Beam." Holds in the first item of the
	// sequence the attribute is in. In a later one the attribute is there
	// when it changes, which nothing else says, so the condition comes with
	// Otherwise set. It names no attribute.
	IsFirstItem
	// IsPairedStructure: "the body part examined is a paired structure".
	// Body Part Examined (0018,0015) is read as the SNOMED CT concept
	// PS3.16 Table L-1 gives it, or else the code of Anatomic Region
	// Sequence (0008,2218) is taken, and Table L-5 says whether it is
	// paired. Not decided when neither is there or the table does not say.
	// It names no attribute.
	IsPairedStructure
	// RecordedOnlyHere: a condition about something that the data set
	// records only in what the condition is for: "Required if cardiac
	// synchronization was applied" of the Cardiac Synchronization module,
	// "Required if present and consistent in the contributing SOP
	// Instances" of an attribute of a legacy converted image. It holds when
	// the module, macro or attribute is there, so its absence is never
	// reported and neither is its presence; validate/conditions_manual.go
	// lists the conditions read so, each with the section that states it.
	// For an attribute, Tag is the attribute's own.
	RecordedOnlyHere
	// NotRequiredByIOD: "Required if image does not require Image
	// Orientation (Patient) (0020,0037)". Holds when no module or
	// Functional Group Macro the instance uses names the attribute Tag as
	// Type 1, 1C, 2 or 2C, at any depth: the IOD, as this instance uses it,
	// does not ask for it. Read by hand (validate/conditions_manual.go).
	NotRequiredByIOD
)

// String is the test as PS3.3 words it.
func (t ConditionTest) String() string {
	switch t {
	case IsPresent:
		return "is present"
	case IsAbsent:
		return "is absent"
	case HasValue:
		return "has a value of"
	case IsPresentWithValue:
		return "is present and has a value of"
	case IsNotValue:
		return "is not"
	case HasValueOtherThan:
		return "has a value other than"
	case IsGreaterThan:
		return "is greater than"
	case IsNotEmpty:
		return "has a value"
	case IncludesValue:
		return "includes"
	case ContainsCode:
		return "contains the code"
	case IsFirstItem:
		return "is in the first item"
	case IsPairedStructure:
		return "the body part is a paired structure"
	case RecordedOnlyHere:
		return "is recorded only here"
	case NotRequiredByIOD:
		return "the IOD does not require"
	}
	return "?"
}

// Condition is a condition PS3.3 states in one of a few fixed sentence forms,
// read as data by the generator: the attribute it names, the test, the values
// it is tested for, and whether PS3.3 says the attribute or module "May be
// present otherwise", or several such clauses joined by "and" (And). The
// generator reads a condition so only when the whole
// of what the description says about presence is that sentence; one that
// matches a form in part, or names an attribute whose name and tag disagree,
// stays prose and has no Condition.
type Condition struct {
	Test ConditionTest
	Tag  uint32
	// InFrame is set for a condition on an attribute "of this Frame": the
	// attribute is looked for in the frame's functional groups (its item of
	// the Per-Frame Functional Groups Sequence, then the shared item), and
	// then at the top level of the data set.
	InFrame bool
	// Value is the value tested, counted from 1, for a condition on one
	// value of several ("Value 3 is VOLUME"); 0 for the attribute's value.
	Value int
	// Values are the values the attribute is tested for, any of which
	// satisfies the condition.
	Values []string
	// Otherwise is set when PS3.3 says "May be present otherwise". When it
	// is not, an attribute or module whose condition does not hold shall
	// not be present (PS3.5 7.4.2 and 7.4.4, PS3.3 A.1.3.2).
	Otherwise bool
	// And are further clauses PS3.3 joins to this one with "and", each of
	// one of the forms above, every one of which must hold too: "Required
	// if Patient Identity Removed (0012,0062) is present and has a Value of
	// YES and De-identification Method Code Sequence (0012,0064) is not
	// present." Their Otherwise is unused.
	And []Condition
	// Or are further clauses PS3.3 joins to this one with "or", any one of
	// which holding is enough: "Required if Field of View Rotation
	// (0018,7032) or Field of View Horizontal Flip (0018,7034) is present."
	// A condition has And or Or, not both. Their Otherwise is unused. A
	// clause of And may have Or of its own: "Required if A is present and
	// B contains an Item of Coded Entry Value (x) or (y)".
	Or []Condition
}

// Table is a module or macro attribute table of PS3.3.
type Table struct {
	Name    string // "General Series Module Attributes"
	Section string // "C.7.3.1"
	Rows    []Row
}

// Row is one row of an attribute table: an attribute, or the inclusion of a
// macro's table at a depth.
//
// Depth is the nesting PS3.3 writes as ">": 0 for an attribute of the data
// set, 1 for an attribute of an item of the sequence above it, and so on.
type Row struct {
	Depth int

	// Include, when set, names the table this row includes at Depth, and the
	// other fields are empty.
	Include string

	// Tag is the attribute's tag. Mask is 0 for an attribute with one tag,
	// and otherwise the bits of Tag that are fixed: an attribute of a
	// repeating group, such as (60xx,3000), has the others free.
	Tag  uint32
	Mask uint32
	Name string
	Type AttributeType

	// Condition is the condition of a Type 1C or 2C attribute, as PS3.3
	// states it, when its description has one. When is that condition read
	// as data, or nil when it is prose.
	Condition string
	When      *Condition

	// Values are the Enumerated Values and Defined Terms the table lists.
	// ValuesFrom, when set, is the section they were taken from, which the
	// description names for the attribute's specialization.
	Values     []ValueList
	ValuesFrom string

	// Items is how many items a sequence may hold, when its description
	// says.
	Items *ItemCount

	// ContextGroup is, for a code sequence, the context group of PS3.16 its
	// items' codes are taken from, as PS3.3 names it beside the Code
	// Sequence Macro the sequence includes; 0 when it names none.
	// ContextGroupDefined is set for a defined group ("DCID"), whose codes
	// are the ones to use, and unset for a baseline ("BCID"), whose codes
	// are suggested.
	ContextGroup        int
	ContextGroupDefined bool

	// OverridesType is set when the description says "This type definition
	// shall override the definition in the" module that names the attribute
	// too: SC Equipment's Modality, Type 3, over General Series's Type 1
	// (PS3.3 C.8.6.1). In an IOD with this row in a Mandatory module, the
	// other module's Type does not apply.
	OverridesType bool
}

// ValueList is a list of Enumerated Values (the only values allowed) or
// Defined Terms (the values defined, which may be extended), for every value
// of an attribute (Value 0) or for one of them, counted from 1.
type ValueList struct {
	Value      int
	Enumerated bool
	Terms      []string
}

// ItemCount is how many items a sequence holds. Max 0 is no limit.
type ItemCount struct {
	Min, Max int
}

// Edition is the edition of PS3.3 the rules are generated from, "2026d".
func Edition() string { return standardEdition }

// IODForSOPClass returns the IOD an instance of a SOP class is, by PS3.4
// Table B.5-1, and whether this package has its rules.
func IODForSOPClass(sopClassUID string) (*IOD, bool) {
	section, ok := sopClassIODs[sopClassUID]
	if !ok {
		return nil, false
	}
	iod, ok := iods[section]
	return iod, ok
}

// LookupTable returns an attribute table of PS3.3 by its label, "C.7-5a".
func LookupTable(label string) (*Table, bool) {
	t, ok := tables[label]
	return t, ok
}
