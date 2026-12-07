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
//     graphics, cleaned. In this version descriptive text is replaced with
//     "CLEANED", and graphics are removed as the Basic Profile says, which
//     the option permits; remove burned-in text with
//     [Anonymizer.CleanPixelData].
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
// would change its date against the others (E.3.6 Note 4). Dates inside
// free text, in private attributes and in the pixels are not shifted; the
// day of the week changes unless [PreserveWeekday] is given, and the season
// moves with the shift. The data set records MODIFIED in Longitudinal
// Temporal Information Modified (0028,0303); under Full Dates, UNMODIFIED.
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
//   - [ActionClean] — replace while retaining meaning where possible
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
// The file meta is not part of the data set, so give it the same UID before
// writing it back. [Anonymizer.AnonymizeFileMeta] does that for the meta that
// was read, and [Anonymizer.RemapUID] for one built by hand:
//
//	ds := df.GetDataset()
//	if err := a.Anonymize(ds); err != nil {
//		return err
//	}
//	a.AnonymizeFileMeta(df.FileMetaInfo)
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
//     reads those segments of every frame of Baseline, Extended, Lossless and
//     JPEG-LS data and gives their text; [RemoveJPEGText], or
//     [Anonymizer.SetRemoveJPEGText] for Anonymize, removes them without
//     decoding or encoding the image, keeping the JFIF and Adobe headers and
//     the JPEG-LS mrfx extension that decide how the samples are read. The
//     frames decode to the same samples afterwards. JPEG 2000 is not
//     searched, and says so with [ErrJPEGSegmentsNotSearched].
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
