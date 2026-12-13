// Package anonymize removes protected health information from DICOM data sets,
// implementing the de-identification profiles defined in DICOM PS3.15 Annex E.
//
// De-identification is not one operation. PS3.15 defines a Basic Application
// Level Confidentiality Profile that removes or replaces the attributes known
// to carry identity, plus option profiles that retain specific categories a
// study still needs — longitudinal dates, patient characteristics, device
// identity. This package models both.
//
// # Quick start
//
//	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
//	if err := a.Anonymize(ds); err != nil {
//		log.Fatal(err)
//	}
//
// Anonymize mutates the data set in place. Clone it first if the original is
// still needed. It also sets Patient Identity Removed (0012,0062) to YES and
// records the profile in (0012,0063) and (0012,0064), as PS3.15 E.1.1
// requires.
//
// # Options
//
// The Basic Profile removes or replaces every attribute PS3.15 Table E.1-1
// names. Each option is a column of that table, applied row by row on top
// of it, and [Options] selects any combination of them:
//
//	a, err := anonymize.New(anonymize.Config{Options: anonymize.Options{
//		RetainDeviceIdentity:      true,
//		RetainInstitutionIdentity: true,
//		Dates:                     anonymize.DatesFull,
//	}})
//
// The options are:
//
//   - RetainSafePrivate keeps the private attributes Table E.3.10-1 lists as
//     safe.
//   - RetainUIDs keeps the UIDs, and the sequences of references holding
//     them, instead of remapping them.
//   - RetainDeviceIdentity, RetainInstitutionIdentity and
//     RetainPatientCharacteristics keep what identifies the equipment, the
//     institution, and the patient's characteristics (sex, age, size,
//     weight and the rest of the column).
//   - Dates selects Full Dates, which keeps every date and time of its
//     column, or Modified Dates, which moves every date of its column by a
//     number of days that [Config.Dates] gives (see Modified Dates below);
//     without a shifter it is refused with [ErrNoDateShifter].
//   - CleanDescriptors, CleanStructuredContent and CleanGraphics keep
//     descriptive text, the content tree of a structured report, and
//     graphics, cleaned. Descriptive text is cleaned by the [TextCleaner]
//     of [Config.TextCleaner] (see Cleaned text below). Graphic annotation
//     keeps its geometry and has its text cleaned; an overlay is kept only
//     once [Anonymizer.CleanOverlay] or [Config.OverlayDetector] has looked
//     at it, and removed otherwise; curves are removed. Remove burned-in
//     text with [Anonymizer.CleanPixelData].
//
// Where an option's code differs from the Basic Profile's, the option wins,
// and a custom action wins over both. [Anonymizer.Explain] says what is
// done to any one attribute and which column decided it.
//
// A [Profile] names the Basic Profile alone or with one option, and
// [NewAnonymizer] with it is New with [Profile.Options]:
// [BasicProfile], [CleanDescriptorsProfile], [CleanGraphicsProfile],
// [CleanStructuredContentProfile], [RetainLongFullDatesProfile],
// [RetainLongModifiedDatesProfile], [RetainPatientCharsProfile],
// [RetainDeviceIdentProfile], [RetainInstitutionIdentityProfile],
// [RetainUIDsProfile] and [RetainSafePrivateProfile].
//
// # Modified Dates
//
// The Retain Longitudinal Temporal Information with Modified Dates Option
// (PS3.15 E.3.6) keeps the dates of its column of Table E.1-1, modified so
// that "gross longitudinal temporal relationships" and "fine temporal
// relationships" hold and the real dates are gone:
//
//	shifter, err := anonymize.KeyedDateShift(key, -3650, -365)
//	...
//	a, err := anonymize.New(anonymize.Config{
//		Options: anonymize.Options{Dates: anonymize.DatesModified},
//		Dates:   shifter,
//	})
//
// The manner of modification, which E.3.6 asks a Conformance Statement to
// describe:
//
//   - One shift per data set, a whole number of days that is never zero,
//     given by a [DateShifter] from the original data set before anything
//     in it is changed. [KeyedDateShift] gives every data set of a patient
//     the same shift, in every run and process, from a secret key, and
//     with [PreserveWeekday] only multiples of seven; [FixedDateShift]
//     gives every data set the same one.
//   - DA: the date is moved with the calendar, leap days counted. A value
//     of a year or of a year and month (YYYY, YYYYMM) is moved from its
//     first day and written back at its own precision. A range (A-B, -B,
//     A-) has each end moved, and each value of several (VM > 1) is moved.
//     A date in the ACR-NEMA form YYYY.MM.DD is moved and written YYYYMMDD.
//   - DT: its date part is moved as a DA; the time, the fraction and the
//     UTC offset (&ZZXX) are kept as they are.
//   - TM, and Timezone Offset From UTC (0008,0201): kept. A whole-day shift
//     moves no time of day, so every interval between two times, and a
//     date and time pair that spans midnight (E.3.6 Note 3), is unchanged.
//   - Frame Origin Timestamp (0034,0007), ten bytes of IEEE 1588 seconds
//     and nanoseconds (PS3.3 C.7.6.27.1): moved by the shift's seconds.
//   - Certified Timestamp (0400,0310): a signed token, which cannot be
//     changed and signed again, takes the Basic Profile's action (removed).
//   - A value that is not one of these forms, or that the shift would move
//     out of the years 0000 to 9999, takes the Basic Profile's action: it
//     may be free text, and is never kept.
//
// Nothing is shifted by less than a day: a lone time moved across midnight
// would change its date against the others (E.3.6 Note 4). A date inside a
// cleaned text is shifted by [ScrubKnownIdentifiers] when an attribute the
// profile removes or shifts held it (see Cleaned text below); other dates
// inside free text, in private attributes and in the pixels are not; the
// day of the week changes unless [PreserveWeekday] is given, and the season
// moves with the shift. The data set records MODIFIED in Longitudinal
// Temporal Information Modified (0028,0303); under Full Dates, UNMODIFIED.
//
// # Cleaned text
//
// An option's C (PS3.15 Table E.1-1) is carried out by the value
// representation of the attribute. A text (LO, SH, ST, LT, UT, UC, PN) is
// given to the [TextCleaner] of [Config.TextCleaner]. An AE title, which
// Retain Device Identity cleans, is written as its keyed pseudonym when
// [Pseudonyms.Key] is given, so one device keeps one title, and as
// "DEIDENTIFIED" otherwise. A UID is replaced as U replaces it. A sequence
// is kept and its items de-identified by the same rules, so a code sequence
// keeps its codes. Any other value, such as the OB of Maker Note, takes the
// D dummy of [DummyValue]. No C is carried out by removing or emptying.
//
// The default cleaner replaces the text with "CLEANED" ([ReplaceText]),
// which keeps nothing of it. [ScrubKnownIdentifiers] keeps the text and
// removes from it what E.3.5 asks: "any information ... corresponding to
// attributes the profile removes". The manner of cleaning, which E.3.5 asks
// a Conformance Statement to describe:
//
//   - Before anything changes, the values of the attributes whose decision
//     removes or replaces them are collected from the whole data set, at
//     every depth ([KnownIdentifiers]): the family, given and middle name
//     words of every PN, of two letters or more, in all three component
//     groups; identifiers (Patient ID, Other Patient IDs, Accession Number,
//     Study ID, issuers and the other attributes whose keyword names an ID,
//     a number or an identifier); full dates of DA and DT; institution
//     names, addresses, departments, residences and locations.
//   - In the cleaned text each one found as whole words, in any case and
//     with any separators between the words of an ID or place, is replaced
//     with "*". A date is found as YYYYMMDD, YYYY-MM-DD, DD/MM/YYYY,
//     MM/DD/YYYY and DD.MM.YYYY, a day or month with or without its
//     leading zero; under Modified Dates it is replaced with the shifted
//     date, written the same way.
//   - Text is matched as it decodes from the Specific Character Set, and
//     written back in it.
//
// What it cannot find, it keeps: a name misspelled, abbreviated to an
// initial, a nickname, a transliteration or the same name in another
// script, a name in a script written without spaces between words, a
// two-digit year, and identifying text about anyone the data set does not
// name elsewhere. A cleaner that detects more is plugged in through the
// [TextCleaner] interface.
//
// # Dummy values in sequences
//
// PS3.15 Table E.1-1a: "These action codes are applicable to both Sequence
// and non-Sequence Attributes; in the case of Sequences, the action is
// applicable to the Sequence and all of its contents." Z on a sequence
// leaves it no items, its zero length value. D, "a non-zero length value",
// keeps the sequence and every item, and every attribute in them, at any
// depth, takes the D of its VR from [DummyValue]: "ANONYMOUS" for a name,
// "ANONYMIZED" for a text, the date and time dummies, "UNKNOWN" for a code
// string, a zero for each number it held, and for a UID the new UID it maps
// to, the same as anywhere else in the data set. An attribute with no value
// stays empty.
//
// D is a value that "may be a dummy value", and some values are kept
// because they name no one. A code string whose every value is one of the
// Enumerated Values or Defined Terms PS3.3 lists for it at that place in the
// instance's IOD ([validate.LookupAttributeTerms]) is kept: the Value Type,
// Relationship Type and Continuity Of Content of an SR content item, for
// one. A SOP class or place the tables do not know, or a value outside the
// list, takes the dummy. An attribute tag is kept: it names a data element,
// and has no dummy that would point at one. Specific Character Set is kept,
// since it says how the dummies are encoded. Private attributes in the
// items are removed, unless Retain Safe Private or the caller keeps them, as
// at the top level; a private sequence given D with
// [Anonymizer.SetPrivateAction] is carried out the same way. A custom
// action for an attribute inside wins over the D. The items are not
// de-identified by their attributes' own rows, which would keep whatever
// the table does not name, such as the text of an SR TEXT item.
//
// Nine sequences take D in the Basic Profile of the 2026d table: Institution
// Code, Operator Identification, Referenced Performed Procedure Step, Flow
// Identifier, Person Identification Code, Verifying Observer, Content,
// Waveform Annotation and Graphic Annotation Sequence. An option that keeps
// or cleans one of them (Retain Institution Identity, Retain UIDs, Clean
// Structured Content, Clean Graphics) overrides the D, and its items are
// then de-identified by the rules.
//
// # Structured content
//
// The Basic Profile gives Content Sequence (0040,A730) D, which PS3.15
// Table E.1-1a applies "to the Sequence and all of its contents": the tree
// of a structured report keeps its shape, every item and attribute where it
// was, its Value Types and Relationship Types kept, and every other value
// in it is a dummy (its concept names and texts "ANONYMIZED", its UIDs
// replaced, its numbers zero), which no longer reads as the report it was.
// It empties or removes Acquisition Context
// Sequence and Specimen Preparation Sequence, and Waveform Annotation
// Sequence takes D as Content Sequence does (see Dummy values in
// sequences). The Clean Structured Content Option (PS3.15 E.3.4) keeps the
// four, and decides each content item in them, at any depth, by its concept
// name (the Code Value, Long Code Value or URN Code Value and the Coding
// Scheme Designator of Concept Name Code Sequence) and its value type, from
// PS3.15 Table E.3.4-1 ([ContentItemTable]). The options in force override
// the table's Basic Profile code as they do for an attribute, C over K
// where two disagree; the Basic Profile's X/D is D, as its choices are
// everywhere. The item's code is carried out as follows:
//
//   - X removes the content item and everything under it.
//   - D replaces its value with a dummy of its value type: PNAME
//     "ANONYMOUS", TEXT "ANONYMIZED", DATE, TIME and DATETIME the dummies
//     of [DummyValue], and a UIDREF, IMAGE, COMPOSITE or WAVEFORM
//     reference the UID the referenced instance is given, from the one map
//     the instance UIDs use.
//   - K keeps the value.
//   - C cleans it: a text by the [TextCleaner], a date shifted by the
//     Modified Dates Option.
//
// A concept the table does not list, such as one of a private template, is
// decided by its value type: CODE, NUM, CONTAINER, SCOORD, SCOORD3D and
// TCOORD are kept; TEXT is cleaned by the TextCleaner; PNAME takes the
// dummy; DATE, TIME and DATETIME are kept under Full Dates, shifted under
// Modified Dates and replaced by the dummy otherwise; a UIDREF and a
// reference take the UID their instance is given, and keep it under Retain
// UIDs. No UID is emptied. The rest of an item, its Observation DateTime
// and the sequences in it, is de-identified by Table E.1-1 as any data set
// is.
//
// What it cannot do: a removed item is not replaced, so a report whose
// template (PS3.16) requires an item the table removes no longer conforms
// to that template; and a text is only as clean as the TextCleaner makes
// it (see Cleaned text).
//
// # Choices
//
// Where Table E.1-1 offers a choice (X/Z, X/D, X/Z/D, Z/D, X/Z/U*),
// [ChoicesKeepAttribute], the default, takes the part that keeps the
// attribute, so the output is valid for any IOD. [Config.Choices] set to
// [ChoicesByIOD] takes the first part the instance's IOD allows, as E.1.1
// describes: removed where the IOD does not have the attribute or has it
// as Type 3, emptied where Type 2, a dummy or a new UID where Type 1. The
// Type comes from the PS3.3 tables of package validate. [Anonymizer.Explain]
// reports the default; [Anonymizer.ExplainIn] what a given data set gets.
//
// # Pseudonyms
//
// [Config.Pseudonyms] writes Patient ID, Patient's Name, Accession Number
// and Study ID as keyed pseudonyms ([Pseudonym]), so one patient keeps one
// identifier in every file and every run that uses the key, and without
// the key it leads back to no one. Each attribute has its own domain, so a
// pseudonym of one cannot be matched to another.
//
// # Private attributes
//
// Every private attribute is removed unless Retain Safe Private keeps it
// or an action names it. [Anonymizer.SetPrivateAction] names one as Table
// E.3.10-1 does, by group, private creator and element, and applies in
// whichever block the creator reserved (PS3.5 7.8.1); a kept element keeps
// its Private Creator.
//
// # Re-identification
//
// With [Config.Recipients], Anonymize copies every top-level attribute it
// removes or changes into Modified Attributes Sequence and stores it,
// encrypted as CMS EnvelopedData for each recipient certificate, in
// Encrypted Attributes Sequence (0400,0500), as PS3.15 E.1.1 describes:
// RSA key transport ([KeyTransportPKCS1v15] by default, or
// [KeyTransportOAEP]) and AES-CBC ([CipherAES128CBC] by default, or
// [CipherAES256CBC]). Pixel Data and the file meta are not copied.
// [Reidentify] decrypts it with a recipient's private key and puts the
// originals back; OpenSSL's cms -decrypt opens it too. Whoever holds the
// key can re-identify every file made for it.
//
// # Actions
//
// Each attribute is handled by one action, corresponding to the codes in the
// PS3.15 tables:
//
//   - [ActionRemove] — delete the attribute entirely
//   - [ActionEmpty] — keep the attribute, replace the value with zero length
//   - [ActionReplace] — replace with a non-identifying value of the same type
//   - [ActionKeep] — leave unchanged
//   - [ActionClean] — clean by the value representation (see Cleaned text)
//   - [ActionUID] — replace with a consistently remapped UID
//   - [ActionDummy] — replace with a fixed dummy value
//
// Most actions replace rather than delete, so the attribute stays present for
// readers that require it. The basic profile leaves PatientName and PatientID
// in place with an empty value rather than removing them.
//
// Override any single tag with [Anonymizer.SetCustomAction], which is how site
// policy is expressed on top of the standard profile:
//
//	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
//	// This site treats the accession number as non-identifying.
//	a.SetCustomAction(tag.New(0x0008, 0x0050), anonymize.ActionKeep)
//	// A vendor private tag known to carry an operator name.
//	a.SetCustomAction(tag.New(0x0029, 0x1010), anonymize.ActionRemove)
//
// [Anonymizer.SetRetainPatientName] and [Anonymizer.SetRetainPatientID] are
// shorthands for the two most commonly overridden attributes.
//
// # The standard's table as data
//
// [ProfileTable] returns PS3.15 Table E.1-1 for a program that builds its own
// profiles: every attribute with its name and its code in the Basic Profile
// column and in each option column, left as the standard writes them, so a
// combined code such as X/Z/D is not resolved for the caller. [ProfileEntries]
// iterates the rows, [LookupProfileEntry] finds one, and [ProfileTableEdition]
// names the edition of the standard the table came from. What they return is
// a copy. [BasicProfileTemplate] and the templates built on it hold the action
// this package applies for each of those attributes, so an [Anonymizer] given
// one de-identifies as strongly as one built with [BasicProfile].
//
// The private attributes that [RetainSafePrivateProfile] keeps are PS3.15
// Table E.3.10-1, and [LookupSafePrivate] reads it: given the group, the private
// creator and the element within the creator's block, it says whether the
// table lists the attribute as safe and gives its value representation.
// [SafePrivateEntries] iterates the whole table.
//
// # Recording the method
//
// A program that de-identifies by its own rules records what it did the same
// way [Anonymizer.Anonymize] does, with [RecordDeidentificationMethod]: it
// writes Patient Identity Removed (0012,0062), De-identification Method
// (0012,0063), De-identification Method Code Sequence (0012,0064), Burned In
// Annotation (0028,0301) and Longitudinal Temporal Information Modified
// (0028,0303) for a list of PS3.16 CID 7050 codes, the [MethodCodeValue]
// constants. The library's own path calls that function.
//
// # UID remapping
//
// Study, series, and SOP Instance UIDs identify a patient across data sets even
// after names are gone, so [ActionUID] replaces them. The replacement is
// consistent within an Anonymizer: the same input UID always maps to the same
// output, which preserves the study/series/instance hierarchy across every file
// in a study.
//
// That mapping lives in the Anonymizer, so use one instance for a whole study:
//
//	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
//	for _, ds := range studyDatasets {
//		if err := a.Anonymize(ds); err != nil {
//			return err
//		}
//	}
//	// The relationships between the data sets are intact.
//
// Creating a new Anonymizer per file breaks those relationships, because each
// one generates a fresh mapping.
//
// The file meta is not part of the data set: write the de-identified data
// set with the meta [Anonymizer.FileMeta] gives, which names the instance by
// its new UID and leaves out the preamble, the AE titles and Private
// Information, as PS3.15 E.1.1 asks ([Anonymizer.RemapUID] gives the new UID
// for a meta built by hand):
//
//	ds := df.GetDataset()
//	if err := a.Anonymize(ds); err != nil {
//		return err
//	}
//	meta := a.FileMeta(df, ds)
//	err := filewriter.WriteFile(ctx, out, meta, ds, filewriter.WriteOptions{})
//
// [Anonymizer.GetUIDMapping] returns the accumulated mapping. It is the link
// back to the original identities: treat it as sensitive, store it apart from
// the anonymized data, or discard it. [Anonymizer.ResetUIDMapping] clears it
// when starting an unrelated batch.
//
// A value of several UIDs has each replaced on its own, so a list keeps its
// values and each is the UID the instance it names was given.
//
// The replacements come from the [UIDMapper] in [Config.UIDs]. By default it
// is a [UIDMap] of random UIDs, as above; a map can be shared by several
// Anonymizers, seeded with an earlier run's pairs ([UIDMap.Seed],
// [UIDMap.Load], [Anonymizer.SeedUIDMapping]) and saved ([UIDMap.Save]).
// [NewKeyedUIDs] instead derives each UID from a secret key and the
// original, and keeps nothing: the parts of a study de-identified by
// different processes, or on different days, get the same UIDs with no map
// passed between them.
//
//	uids, err := anonymize.NewKeyedUIDs(key) // at least 16 secret bytes
//	if err != nil {
//		return err
//	}
//	a, err := anonymize.New(anonymize.Config{UIDs: uids})
//
// # Templates
//
// A [Template] is a named set of per-tag actions, kept to reuse a
// configuration. It holds actions, not values: [ActionReplace] writes
// "ANONYMOUS" for Patient's Name, a random ID for Patient ID and "ANONYMIZED"
// elsewhere, and [ActionDummy] a fixed value for the VR (19000101 for a date).
// [Anonymizer.SetTemplate] adds a template's actions under those already set
// with [Anonymizer.SetCustomAction]; [Anonymizer.ApplyTemplate] replaces them.
//
//	tmpl := anonymize.NewTemplate("research", "keep the study date")
//	tmpl.SetAction(tag.New(0x0008, 0x0020), anonymize.ActionKeep) // Study Date
//	a.SetTemplate(tmpl)
//
// # What this package cannot reach
//
// De-identification is a property of the whole data set, not of a tag list.
// This package operates on DICOM attributes; identity that lives elsewhere
// survives it:
//
//   - Burned-in annotation in pixel data. Text rendered into the image is not
//     an attribute, and Anonymize does not look for it. [BurnedInRisk] says
//     whether an image is of a kind that commonly carries it, and
//     [Anonymizer.CleanPixelData] fills the rectangles the caller names and
//     records the Clean Pixel Data Option. It works a frame at a time: a
//     data set read with filereader.ReadOptions.SkipBulkData keeps its
//     pixels in the file, and the regions are filled, and a compressed image
//     decoded, as filewriter copies them to the output, so a multi-gigabyte
//     image is redacted holding about one frame ([DetectBurnedInTextFrom] and
//     [Anonymizer.RedactDetectedTextFrom] look for text the same way).
//
//     [NewTextDetector] finds lettering in the pixels, and
//     [Anonymizer.RedactDetectedText] fills what it finds. It is detection,
//     not recognition, in pure Go, and it can miss: text that is faint, very
//     small, hand written, or drawn over a busy part of the picture, and
//     blurred lettering whose characters run together into one shape. Soft
//     lettering of a fixed-pitch font whose characters stay apart, a clock
//     or a short label on a screen, is found by the grid its characters
//     stand on, from three characters up. So an automatic
//     redaction is recorded as automatic and unverified, Burned In
//     Annotation is not set to NO, and an image is clean when a person has
//     looked at it. A program with a better detector supplies it through
//     the [TextDetector] interface.
//
//     It can also be wrong the other way: on a smoothed scan, anatomy taken
//     at a reduced scale can line up like large lettering. When it is wrong
//     so, it is wrong by a great deal, so an automatic redaction whose
//     regions cover more than [MaxDetectedShare] of the picture is refused
//     with [ErrImplausibleRedaction] and nothing is filled.
//
//   - Text in the JPEG stream itself. A comment (COM) or application (APPn)
//     segment inside the fragments of encapsulated Pixel Data is neither an
//     attribute nor a pixel, and it travels with the image. [JPEGSegmentText]
//     reads those segments of every frame of Baseline, Extended, Lossless,
//     JPEG-LS, JPEG 2000, HTJ2K and JPEG XL data and gives their text;
//     [RemoveJPEGText], or [Anonymizer.SetRemoveJPEGText] for Anonymize,
//     removes them without decoding or encoding the image, keeping the JFIF
//     and Adobe headers and the JPEG-LS mrfx extension that decide how the
//     samples are read. A JPEG 2000 COM marker is cut out, or zeroed in
//     place when a TLM, PLM or PLT marker indexes the lengths; a JPEG XL
//     container keeps only its signature, ftyp, jxll, jxli and codestream
//     boxes, so a JPEG Recompression frame, whose jbrd box goes, can no
//     longer be turned back into its original JPEG bit for bit. The frames
//     decode to the same samples afterwards. Video and a JP2 container are
//     not searched, and say so with [ErrJPEGSegmentsNotSearched].
//
//   - Private tags that were deliberately retained. The basic profile removes
//     private attributes outside the safe list, but one kept on purpose may
//     carry identity.
//
//   - Free text in reports and comments, unless a cleaning profile is used —
//     and cleaning is heuristic.
//
//   - Identity inferable from the data itself: a facial reconstruction from a
//     head CT, or a rare diagnosis in a small cohort.
//
// Removing attributes reduces risk; it does not by itself make data
// non-identifiable under HIPAA, GDPR, or any other regime. Validate output
// against your own policy before release. See SECURITY.md in the repository
// root for the project's guidance on handling protected health information.
package anonymize
