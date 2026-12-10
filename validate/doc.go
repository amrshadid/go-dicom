// Package validate checks a data set against what its SOP class requires.
//
// PS3.4 Table B.5-1 names the IOD of each Storage SOP class. PS3.3 Annex A
// gives each IOD its modules, each Mandatory (M), Conditional (C) or a User
// Option (U), and Annex C gives each module its attributes, each of Type 1
// (present, with a value), 1C, 2 (present), 2C or 3 (optional), nested into
// sequences, with macros included by reference (PS3.5 7.4). Those tables are
// the rules here. They are generated from the standard's DocBook XML by
// scripts/gen/iod-tables.py, not written by hand, and Edition says which edition
// of PS3.3 they come from.
//
//	report, err := validate.Dataset(ds)
//	for _, f := range report.Findings {
//		fmt.Println(f.Severity, f.Path, f.Name, f.Rule, f.Message, f.Reference)
//	}
//
// # What is checked
//
// Every module the IOD makes Mandatory, and every Conditional or User Option
// module that is present: one an attribute only that module names is in the
// data set. In each module, into sequences at any depth:
//
//   - a Type 1 attribute is present and has a value, a Type 2 attribute is
//     present, and a Type 1C attribute that is present has a value;
//   - the number of values is the value multiplicity the dictionary gives
//     (PS3.6);
//   - a value is one of the Enumerated Values (an Error otherwise) or of the
//     Defined Terms (a Warning otherwise), where the table lists them, or
//     the section its description names for the attribute's specialization
//     does: the CT Image Module allows Bits Stored of 12 to 16 (C.8.2.1.1.5);
//   - a sequence holds as many items as its description says, "Only a
//     single Item shall be included", "One or more Items".
//
// Each Finding gives the attribute's tag, its path through the sequences
// above it, the module, the section and table of PS3.3 the rule is in, the
// rule, and a Severity.
//
// No bulk value's bytes are needed. A data set read with
// filereader.ReadOptions.SkipBulkData and built with
// GetDatasetWithValuesInFile, its Pixel Data a dataelem.ValueInFile, is
// checked as if it had been read whole; the value's length says whether it is
// empty. go-dicom validate reads files that way.
//
// # Repeating groups
//
// The attributes of an overlay, (60xx,eeee), are in a repeating group: the
// even groups 6000 to 601E each hold an overlay of their own (PS3.5 7.6). Each
// such group the data set holds is checked against the Overlay Plane module
// (PS3.3 C.9.2) as an attribute of a single tag is, and what it lacks is
// reported by its tag in that group: an overlay with no Overlay Rows is an
// Error for (6002,0010). The other modules with attributes in these groups,
// Multi-frame Overlay (C.9.3), Overlay Activation (C.11.7) and the Overlay
// Subtype of the US Image module, apply in full to the groups holding one of
// their attributes; in the other groups only their Type 1C and 2C attributes
// are looked at. An odd group 60xx is private (PS3.5 7.8), not an overlay.
//
// # Conditions
//
// PS3.3 states a share of its conditions in fixed sentence forms that name
// attributes by their tags, and the generator reads those as a Condition:
// "Required if Pixel Data Provider URL (0028,7FE0) is not present", "... is
// present", "... has a Value of YES", "Image Type (0008,0008) Value 1 is
// ORIGINAL or MIXED", "... is not TILED_FULL", "... has a Value other than
// NONE", "... is greater than 1", "... contains an Item with the value
// (392012008, SCT, ...)", "Frame Increment Pointer (0028,0009) points to
// Frame Time (0018,1063)", "Required for first Item of ...", an attribute
// "of this Frame", and several of these joined by "and" or by "or", each
// optionally followed by "May be present otherwise". A few that the forms do
// not reach are read by hand in conditions_manual.go, each with its section:
// Laterality, required for a paired structure (PS3.16 Tables L-1 and L-5,
// see the codes package), and the conditions on something the data set
// records only in what the condition is for ("Required if cardiac
// synchronization was applied"), which hold when that is there
// (RecordedOnlyHere).
//
// Of the 1891 Type 1C and 2C attributes in the tables of PS3.3 2026d, 1426
// have a Condition, 160 of them RecordedOnlyHere; of the 323 Conditional
// modules of the IODs, 233 do, 188 of them RecordedOnlyHere; of the 171
// Conditional Functional Group Macros, 108 do, 32 of them RecordedOnlyHere.
// ConditionCoverage gives these numbers. Such a condition is evaluated:
//
//   - a Type 1C or 2C attribute, or a Conditional module, whose condition
//     holds and that is absent is an Error;
//   - one whose condition does not hold and that is present is an Error,
//     unless PS3.3 says it may be present otherwise (PS3.5 7.4.2 and 7.4.4,
//     PS3.3 A.1.3.2);
//   - a Conditional module whose condition holds is checked as a Mandatory
//     one is.
//
// A condition in a sequence item is evaluated in that item, and only when it
// names an attribute of the item's own table; one naming any other is not
// evaluated, as which data set it means is not said. A condition that cannot
// be decided, such as a paired structure with no body part recorded, is
// treated as a prose one: an absent attribute is reported as not checked.
//
// A Conditional or User Option module is present when an attribute of it
// that no Mandatory module of the IOD names is in the data set. A row whose
// description says "This type definition shall override the definition in
// the" other module (Row.OverridesType, SC Equipment's Modality, PS3.3
// C.8.6.1) sets the attribute's Type in that IOD.
//
// # Beyond the module tables
//
// DatasetWithOptions makes, unless Options leaves them out, the checks that
// are not in the module tables: the value representation of every value
// (RuleVR, PS3.5 6.2), the codes of each code sequence against the context
// group PS3.3 names for it (RuleContextGroup, PS3.16), the rules between
// attributes (RuleConsistency: Bits Allocated, Bits Stored and High Bit
// (PS3.5 8.1.1), Samples per Pixel for the Photometric Interpretation
// (PS3.3 C.7.6.3.1.2), the length of native Pixel Data, the Basic Offset
// Table (PS3.5 A.4), the File Meta Information against the data set (PS3.10
// 7.1) and each of its elements against PS3.10 Table 7.1-1, one UID for two
// things (PS3.5 9), the evidence of an SR document (PS3.3 C.17.2.3), the
// LUT Data of each Modality, VOI and Presentation LUT against its LUT
// Descriptor (PS3.3 C.11.1.1.1, C.11.2.1.1, C.11.6.1.1), a Referenced Frame
// Number of an instance whose IOD is not multi-frame (PS3.3 Table 10-3), a
// Referenced Series Sequence that references no instance (PS3.3 C.12.2)),
// retired attributes (RuleRetired), and private data elements and their
// Private Creators (RulePrivate, PS3.5 7.8.1). Attributes no
// module of the IOD names are reported when Options.NotInIOD asks
// (RuleNotInIOD).
//
// # Functional groups
//
// An enhanced multi-frame IOD lists in its Functional Group Macros table
// (PS3.3 A.38-2 for Enhanced CT; 29 IODs) the macros its Shared and
// Per-Frame Functional Groups Sequences hold, each Mandatory, Conditional or
// a User Option, and some only shared or only per-frame. Each macro the IOD
// requires is in the shared item or in the item of every frame; none is in
// both (Table C.7.6.16-1); none is where the IOD's table says it may not be;
// the Per-Frame Functional Groups Sequence holds one item for each frame; and
// each macro that is there is checked attribute by attribute, as a module
// is. What is wrong in many frames is one Finding saying in how many.
//
// # What is not checked
//
// A condition of any other form is prose, and is not evaluated. A
// Conditional module, present or not, and an absent Type 1C or 2C
// attribute, whose condition is prose, and a macro included under a
// condition ("if and only if Value Type (0040,A040) is NUM") with none of
// its attributes present, are each reported as NotChecked, with the
// condition as PS3.3 states it: never passed in silence. Also reported as
// not checked: the functional groups of an enhanced IOD whose Functional
// Group Macros table is not its own (Enhanced MR Color Image), and items of
// an SR content tree nested deeper than twelve levels of one table. Not
// checked, and not reported per instance: the instances a reference names,
// and whether the second arc of a UID under joint-iso-itu-t is allocated
// (that needs the OID registry; under iso and itu-t a UID is held to the
// arcs ITU-T X.660 Annex A assigns).
package validate
