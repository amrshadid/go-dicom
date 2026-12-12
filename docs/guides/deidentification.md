# De-identification

How go-dicom removes identifying information from DICOM files: the PS3.15
Annex E profiles and what each one changes, per-attribute overrides and
templates, UID remapping, recording the method, and text burned into the
pixels. It is for anyone preparing data to leave the place it was made, and it
says plainly what is not removed.

## Overview

`anonymize.Anonymizer` applies the Basic Application Level Confidentiality
Profile of PS3.15 Table E.1-1, with any of its options on top. The pixels are a
separate step: an attribute profile does nothing for a name drawn into the
image.

```mermaid
flowchart TD
  R[read the file] --> B{"BurnedInRisk?"}
  B -->|no| A
  B -->|yes| P{where is the text?}
  P -->|you know| C["CleanPixelData(regions)"]
  P -->|detector| D["RedactDetectedText, then look at it"]
  C --> A["Anonymize: Table E.1-1, private tags, UIDs"]
  D --> A
  A --> M["AnonymizeFileMeta"]
  M --> W[write the file]
```

`Anonymize` changes the data set in place; clone it first if you still need
the original.

## De-identify a data set

```go
a := anonymize.NewAnonymizer(anonymize.BasicProfile)
for _, df := range study { // one Anonymizer for the whole study
	ds := df.GetDataset()
	if err := a.Anonymize(ds); err != nil {
		return err
	}
	a.AnonymizeFileMeta(df.FileMetaInfo) // the meta's SOP Instance UID gets the same new UID
	// ... write ds with df.FileMetaInfo, as in Reading and writing
}
```

What `Anonymize` does, in order:

1. **With `SetRemoveJPEGText(true)`**, removes text segments from JPEG frames
   ([below](#text-inside-the-jpeg-stream)).
2. **Walks every element of the data set**, into every sequence item to a
   depth of 64, and applies the action Table E.1-1 gives it. A sequence marked
   for removal is removed; one marked to be emptied loses its items. One
   marked D keeps its items, and every value in them takes the dummy of its
   VR; a code string of terms PS3.3 lists for it there, an attribute tag
   and Specific Character Set are kept, and private attributes go.
3. **Curve and overlay data**, which the table names by a range of groups, are
   removed: every element of a curve group (50xx), and every element of an
   overlay group (6000 to 601E) whose Overlay Data goes. An overlay embedded
   in native Pixel Data (no Overlay Data, or an empty one, and an Overlay Bit
   Position outside the stored bits that High Bit and Bits Stored place) has
   that bit set to zero in every sample, also when the pixels are left in the
   file.
4. **Removes every private element**, except those Retain Safe Private keeps
   and those you keep with `SetPrivateAction` or `SetCustomAction`. Under
   Clean Descriptors a text value Retain Safe Private keeps goes through the
   text cleaner: the table says the attribute is safe to keep, not what a
   site wrote in it.
5. **Records the method**: Patient Identity Removed (0012,0062) YES,
   De-identification Method (0012,0063) and its code sequence (0012,0064).

An attribute the table does not name is kept. The profile is a floor; it
does not discard data it says nothing about.

The actions, with the PS3.15 code each corresponds to:

| Action | Code | What it does here |
|---|---|---|
| `ActionRemove` | X | Removes the element |
| `ActionEmpty` | Z | Keeps the element with an empty value |
| `ActionDummy` | D | A non-empty value of the VR from `DummyValue`: `ANONYMIZED` for text, `ANONYMOUS` for PN, `19000101`, `000000` and `19000101000000` for dates and times, `DEIDENTIFIED` for AE, `UNKNOWN` for CS, `0` for DS and IS, two zero bytes for OB, OW and UN, a zero of the VR for a binary number and for OL, OF, OD and OV; a number takes as many zeros as it held values; a UID gets the new UID its original maps to; an attribute tag is kept. An element with no value stays empty. On a sequence: keeps the items and gives every value in them its D |
| `ActionReplace` | | `ANONYMOUS` for Patient's Name, a random 12-character ID for Patient ID, `ANONYMIZED` otherwise |
| `ActionClean` | C | Text goes to the text cleaner (`CLEANED` by default); an AE title becomes `DEIDENTIFIED` or a keyed pseudonym; a UID is replaced; any other value gets the dummy; a sequence is kept and walked |
| `ActionUID` | U | A new `2.25.` UID, the same for the same original within one `Anonymizer` |
| `ActionKeep` | K | Leaves it |

On `CT_small.dcm`, for instance, Patient's Name, Patient's Sex and Study Date
are emptied, Patient ID and Institution Name become `ANONYMIZED`, Series and
Content Date become `19000101`, Study Description and every private element are removed, and every
UID is replaced. Where the table gives a choice (`X/Z/D` and the like), the
library resolves it; `BasicProfileTemplate()` shows the action chosen for each
attribute.

### UIDs

UIDs are remapped consistently within one `Anonymizer`, so a study stays one
study and references inside it still resolve. Use one `Anonymizer` for every
file of a study; a new one per file breaks the links. The file meta group is
not part of the data set: `AnonymizeFileMeta` gives it the same new SOP
Instance UID, and `RemapUID` does the same for a meta built by hand.

An attribute holding several UIDs keeps them all, each replaced as it would
be alone.

Where the new UIDs come from is the `UIDMapper` in `Config.UIDs`:

- **A `UIDMap`** (the default, a new one per `Anonymizer`): a random `2.25`
  UID for each original, kept in memory. Share one `UIDMap` between
  `Anonymizer`s to keep their UIDs consistent, `Seed` it or `Load` a map an
  earlier run `Save`d (the file `go-dicom anonymize -uid-map` writes) to
  continue that run's UIDs.
- **`NewKeyedUIDs(key)`**: the UID is derived from the original with
  HMAC-SHA256 under a key of at least 16 bytes, as a version 8 UUID under
  `2.25`. The same key gives the same UIDs in any process and any run, with
  no map to keep; without the key the originals cannot be found from them.

```go
key, _ := os.ReadFile("uid.key")
uids, err := anonymize.NewKeyedUIDs(key)
if err != nil {
	return err
}
a, err := anonymize.New(anonymize.Config{UIDs: uids})
```

> [!CAUTION]
> `GetUIDMapping()` and a saved `UIDMap` hold every original UID with its
> replacement, and a key re-links every output to any original UID known to
> whoever holds it. Each links the output back to the patient: keep it apart
> from the de-identified data, or do not keep it. A new key gives new UIDs.
> `ResetUIDMapping()` clears the default map between unrelated batches.

## Profiles and options

The options of PS3.15 Table E.1-1 combine. Each one applies its own column
of the table, every row of it, on top of the Basic Profile:

```go
a, err := anonymize.New(anonymize.Config{Options: anonymize.Options{
	RetainUIDs:           true,
	RetainDeviceIdentity: true,
	Dates:                anonymize.DatesFull,
}})
```

| Option | `Options` field | CLI `-profile` | In this version |
|---|---|---|---|
| Retain Safe Private | `RetainSafePrivate` | `retain-safe-private` | keeps the private attributes Table E.3.10-1 lists as safe, looked up by creator; removes the rest |
| Retain UIDs | `RetainUIDs` | `retain-uids` | keeps the 60 attributes of its column, sequences with their items |
| Retain Device Identity | `RetainDeviceIdentity` | `retain-device-identity` | keeps 48 attributes; its 11 AE rows (C) become `DEIDENTIFIED`, or a keyed pseudonym with `Pseudonyms.Key` |
| Retain Institution Identity | `RetainInstitutionIdentity` | `retain-institution-identity` | keeps 10 attributes |
| Retain Patient Characteristics | `RetainPatientCharacteristics` | `retain-patient-characteristics` | keeps 14 attributes; its 5 C rows go to the text cleaner |
| Retain Longitudinal Temporal Information, Full Dates | `Dates: DatesFull` | `retain-dates` | keeps the 169 dates and times of its column |
| Retain Longitudinal Temporal Information, Modified Dates | `Dates: DatesModified`, with `Config.Dates` | `retain-dates-modified` | moves the dates of its column by one shift per patient (see [Shifted dates](#shifted-dates)) |
| Clean Descriptors | `CleanDescriptors` | `clean-descriptors` | its text attributes go to the text cleaner, other C rows get the dummy; its 9 sequences are kept and their items de-identified |
| Clean Structured Content | `CleanStructuredContent` | `clean-structured-content` | keeps Content, Acquisition Context, Specimen Preparation and Waveform Annotation Sequences and decides each content item, at any depth, by its concept name and value type from Table E.3.4-1 (X removes the item and what is under it, D a dummy, K keeps, C cleans text or shifts dates); concepts the table does not list: CODE, NUM, CONTAINER and coordinates kept, TEXT through the text cleaner, PNAME a dummy, dates by the date option, UIDREF and references replaced. A value the item's Value Type does not name, a Text Value in a NUM or CODE item or in one with no Value Type, is decided by its own kind as an unlisted concept's would be. Without the option, Content Sequence keeps its tree with dummy values (Value and Relationship Types kept) |
| Clean Graphics | `CleanGraphics` | `clean-graphics` | keeps Graphic Annotation Sequence with its text through the text cleaner and its geometry as it was; keeps an overlay you cleaned with `CleanOverlay` or a detector looked at, removes the others; removes curves (see [Graphics and overlays](#graphics-and-overlays)) |

On the command line the options go in one list: `-profile
retain-uids,retain-device-identity,retain-dates`.

Which code wins, for each attribute:

1. An action set with `SetCustomAction` or a template.
2. The selected options' codes. Where Retain Device Identity keeps (K) and
   Modified Dates cleans (C), C wins.
3. `SetRetainPatientName` and `SetRetainPatientID`.
4. The Basic Profile.
5. An attribute the table does not list is kept.

Where the table gives a choice (X/Z, X/D, X/Z/D, Z/D, X/Z/U*), the default
takes the part that keeps the attribute, so the output stays valid for any
IOD. `Config.Choices: anonymize.ChoicesByIOD` takes the first part the
instance's IOD allows instead (PS3.15 E.1.1): an attribute the IOD does not
have, or has as Type 3, is removed; Type 2 is emptied; Type 1 gets a dummy
or a new UID. The Type comes from the same PS3.3 tables `validate` uses
(`validate.LookupAttributeType`), the strictest where several modules name
the attribute, and an unknown SOP class or an attribute inside a sequence
the tables do not describe falls back to the default. On pydicom's test
files it removes about one attribute in ten more, with no new validation
error. `Explain` reports the default; `ExplainIn(ds, tag)` reports what
the data set would get.

A sequence an option keeps or cleans keeps its items, and the attributes
inside are de-identified with the same options. `Explain(tag)` reports the
code applied, the column it came from and the action:

```go
d := a.Explain(tag.New(0x0018, 0x1000)) // Device Serial Number
// d.Code "K", d.Column ColumnRetainDeviceIdentity, d.Action ActionKeep
```

The `Profile` constants and `NewAnonymizer` still work: a `Profile` is the
Basic Profile with at most one option, and `NewAnonymizer(p)` is
`New(Config{Options: p.Options()})`. The De-identification Method Code
Sequence records the code of every option selected.

### Cleaned text

C never removes or empties an attribute. A text value goes to the
`TextCleaner` of `Config.TextCleaner`. By default that is
`ReplaceText("CLEANED")`, which keeps nothing of the text: safe whatever the
text holds. `ScrubKnownIdentifiers` keeps the text and replaces with `*`
every name, ID, date and place the same data set carries in an attribute
the profile removes or replaces:

```go
a, err := anonymize.New(anonymize.Config{
	Options:     anonymize.Options{CleanDescriptors: true},
	TextCleaner: anonymize.ScrubKnownIdentifiers,
})
// Study Description "Pt SMITH JOHN 01/02/1960 ID 12345", with that name,
// birth date and Patient ID in the file, becomes "Pt * * * ID *".
```

Under Modified Dates a date found in the text is shifted with the others.
Words are matched whole and without regard to case; dates in the forms
YYYYMMDD, YYYY-MM-DD, DD/MM/YYYY, MM/DD/YYYY and DD.MM.YYYY.

> [!WARNING]
> `ScrubKnownIdentifiers` removes only what the data set names elsewhere.
> It keeps a name misspelled, abbreviated to initials or written in another
> script, a two-digit year, and anything about a person the file does not
> otherwise name. Use it where the text is worth that risk, and look at
> what it keeps.

### Graphics and overlays

Under Clean Graphics the annotation of a presentation state stays: each
Text Object's Unformatted Text Value goes to the text cleaner, and the
graphic objects are kept as they are. An overlay is kept only once someone,
or something, has looked at it:

```go
// Regions in the overlay's own rows and columns, filled with zero bits in
// every frame; no regions says it holds nothing to remove.
err := a.CleanOverlay(ds, 0x6000, dataset.PixelRegion{X: 0, Y: 0, Width: 200, Height: 40})
err = a.Anonymize(ds)
```

With `Config.OverlayDetector` (such as `NewTextDetector()`), an overlay not
cleaned by hand is searched for lettering and what is found filled; as with
pixels, that is recorded as automatic and unverified, the Clean Graphics
code is not recorded, and an overlay where the detector finds more than a
quarter of the plane is removed. Every other overlay group is removed, an
overlay held in the pixels' unused bits is cleared, and curves are removed.
Overlay Comments, Description and Label of a kept overlay go to the text
cleaner. A kept overlay holds Overlay Rows x Overlay Columns x Number of
Frames in Overlay bits; bytes of Overlay Data past them belong to no frame,
nobody has looked at them, and they are dropped.

## Shifted dates

The Modified Dates option keeps the intervals between dates and drops the
dates themselves: every date of a patient is moved by the same number of
days. The shift comes from a `DateShifter` given in `Config.Dates`:

```go
shifter, err := anonymize.KeyedDateShift(key, -3650, -365) // one to ten years earlier
a, err := anonymize.New(anonymize.Config{
	Options: anonymize.Options{Dates: anonymize.DatesModified},
	Dates:   shifter,
})
```

`KeyedDateShift` derives each patient's shift from the key and Issuer of
Patient ID and Patient ID, so studies of one patient de-identified in
different runs keep their intervals with nothing stored between the runs.
`PreserveWeekday()` shifts by whole weeks. `FixedDateShift(days)` moves
every data set by the same days, which links every patient to one shift:
use it only for data that stays with you.

| Value | What happens |
|---|---|
| DA | moved with the calendar at its own precision: `YYYY`, `YYYYMM`, ranges, several values, `YYYY.MM.DD` (written `YYYYMMDD`) |
| DT | its date moved; time, fraction and UTC offset kept |
| TM, Timezone Offset From UTC | kept: a whole-day shift moves no time of day |
| Frame Origin Timestamp | moved by the shift's seconds |
| Certified Timestamp | removed: a signed token cannot be re-signed |
| anything else | the Basic Profile's action: it may be free text |

Without a shifter, `Anonymize` returns `ErrNoDateShifter` and changes
nothing. Dates inside free text, private attributes and the pixels are not
shifted. Anyone with the key and a Patient ID can work out that patient's
shift: keep the key as you would a UID map.

## Pseudonyms

The Basic Profile empties Patient ID and Patient's Name, so files of
different patients can no longer be told apart. With a key, they can be
replaced by keyed pseudonyms instead: the same patient gets the same
pseudonym in every file and every run with that key, and without the key it
cannot be traced back.

```go
a, err := anonymize.New(anonymize.Config{Pseudonyms: anonymize.Pseudonyms{
	Key:       key, // at least 16 bytes
	PatientID: true, // from Issuer of Patient ID and Patient ID
	AccessionNumber: true,
}})
```

`PatientName` writes `ANON^` and a code, which is a value where the Basic
Profile writes none: a choice of the site, not of the standard. Each
pseudonym is 16 base32 characters (80 bits) of HMAC-SHA256 under the key,
with a different domain for each attribute, so a Patient ID pseudonym cannot
be matched to a name pseudonym or a UID. Pseudonyms made with one key link
every release made with it; that is their purpose, and the key must be
guarded like the originals.

`SetReplaceFunc` writes a site's own replacement for one tag:

```go
a.SetReplaceFunc(tag.New(0x0010, 0x1010), func(original []byte, ds *dataset.Dataset) ([]byte, error) {
	return capAge(original), nil // Patient's Age
})
```

## Keep the originals for re-identification

PS3.15 E.1.1 lets a de-identifier keep what it changed, encrypted for named
recipients, inside the file itself. Give the recipients' certificates:

```go
a, err := anonymize.New(anonymize.Config{
	Options:    anonymize.Options{RetainUIDs: true},
	Recipients: []*x509.Certificate{registryCert},
})
```

`Anonymize` then copies every top-level attribute it removes or changes, as
it was (a sequence whole; never Pixel Data or the file meta), into one item
of Modified Attributes Sequence, encodes it in Explicit VR Little Endian and
encrypts it as CMS EnvelopedData for each certificate: RSA key transport,
PKCS#1 v1.5 by default (`KeyTransport: KeyTransportOAEP` for OAEP), and
AES-128-CBC (`Cipher: CipherAES256CBC` for AES-256). The result is an item of
Encrypted Attributes Sequence (0400,0500). OpenSSL's `openssl cms -decrypt`
opens it.

A holder of the private key restores the originals:

```go
err := anonymize.Reidentify(ds, privateKey, registryCert)
```

`Reidentify` puts back every removed attribute and the original of every
changed one, and leaves the Encrypted Attributes Sequence and the
de-identification record in place. `ErrNoEncryptedAttributes` says the data
set holds nothing for that certificate. Anyone with the key re-identifies
every file made for it: keep it as you would the patient list.

Without a certificate (`nil`), each item is tried with the key and one that
does not open is passed over, so a file de-identified for two recipients in
turn opens for either; an item encrypted for several recipients at once
needs the certificate to pick the key's own. `ReidentifyWithCertificates`
takes every certificate of the key, as a PEM file can hold several, and
leaves out one whose public key is not the key's.

What an item holds is not authenticated: whoever has a recipient's
certificate can write one. `Reidentify` never restores an element of group
0000, 0001 or 0002 from it, which is a command or file meta element and not
an attribute of the data set, and the data set keeps its own Specific
Character Set; the restored text is written in it where it can be.

## Override attributes

`SetCustomAction` sets the action for one tag, ahead of the profile and its
option. `SetRetainPatientName` and `SetRetainPatientID` are shorthands:

```go
a := anonymize.NewAnonymizer(anonymize.BasicProfile)
a.SetCustomAction(tag.New(0x0008, 0x0050), anonymize.ActionKeep)  // Accession Number
a.SetCustomAction(tag.New(0x0008, 0x0021), anonymize.ActionKeep)  // Series Date
a.SetCustomAction(tag.New(0x0029, 0x1010), anonymize.ActionRemove)
if err := a.Anonymize(ds); err != nil {
	return err
}
```

A custom action applies to the tag wherever it is, in sequence items too.

A private attribute's tag depends on the block its creator reserved in that
file (PS3.5 7.8.1), so `SetCustomAction` on a private tag names one block.
`SetPrivateAction` names the attribute as Table E.3.10-1 does, by group,
creator and element, and applies in whichever block the creator sits:

```go
a.SetPrivateAction(0x0029, "SIEMENS CSA HEADER", 0x08, anonymize.ActionKeep)
```

A kept private element keeps its Private Creator element. A removal set
this way removes an attribute even when Retain Safe Private would keep it.

### Templates

A `Template` is a named set of actions by tag, to keep and reuse a policy:

```go
tmpl := anonymize.NewTemplate("research", "basic profile, series dates kept")
tmpl.SetAction(tag.New(0x0008, 0x0021), anonymize.ActionKeep) // Series Date
tmpl.SetAction(tag.New(0x0008, 0x0031), anonymize.ActionKeep) // Series Time

a := anonymize.NewAnonymizer(anonymize.BasicProfile)
a.ApplyTemplate(tmpl) // replaces any custom actions; SetTemplate adds to them
if err := a.Anonymize(ds); err != nil {
	return err
}
```

A template's actions become custom actions, so they win over the profile and
its option. `BasicProfileTemplate()` holds the action for every attribute of
Table E.1-1, and `CleanDescriptorsTemplate()`, `RetainDatesTemplate()` and
`RetainDeviceTemplate()` start from it. `Merge` combines two templates, the
other's actions winning; `Clone` copies one.

## The standard's tables as data

Table E.1-1 and the safe private table are in the package, for a program that
builds its own policy:

```go
e, ok := anonymize.LookupProfileEntry(tag.New(0x0010, 0x0040)) // Patient's Sex
if ok {
	fmt.Println(e.Name, e.Basic(), e.Code(anonymize.ColumnRetainPatientCharacteristics)) // Patient's Sex Z K
}
vr, safe := anonymize.LookupSafePrivate(0x0019, "GEMS_ACQU_01", 0x23)
fmt.Println(vr, safe, anonymize.ProfileTableEdition) // DS true 2026d
```

`ProfileTable()` returns every row and `ProfileEntries()` iterates them; codes
are as the standard writes them, `X/Z/D` unresolved. The `Column…` constants
name the option columns. `SafePrivateEntries()` iterates Table E.3.10-1, and
`SafePrivateEdition` names its edition.

## Record the method

A program that de-identifies by its own rules records what it did as
`Anonymize` does:

```go
err := anonymize.RecordDeidentificationMethod(ds,
	[]anonymize.MethodCode{anonymize.MethodBasicProfile.Code(), anonymize.MethodCleanPixelData.Code()},
	anonymize.MethodRecord{IdentityRemoved: true, BurnedInAnnotation: "NO"})
if err != nil {
	return err
}
```

The codes are PS3.16 CID 7050 (`MethodBasicProfile` 113100 to
`MethodRetainInstitutionIdentity` 113112). `MethodRecord` also sets
Longitudinal Temporal Information Modified when asked. A method recorded by an
earlier pass is replaced, so pass its codes again to keep them. (`Anonymize`
itself keeps the Clean Pixel Data code and the automatic-redaction note when
they are there.)

## Burned-in text

Ultrasound, endoscopy, secondary captures and screen captures often have the
patient's name drawn into the image. No attribute holds it, and no attribute
profile removes it.

### Is there a risk?

```go
risk, reason := anonymize.BurnedInRisk(ds)
_, code := anonymize.BurnedInRiskReason(ds)
fmt.Println(risk, code, reason)
// true modality its modality is US (ultrasound), and Burned In Annotation (0028,0301) does not say there is none
```

Burned In Annotation (0028,0301) decides when present. Otherwise the SOP
class, Image Type and modality do. The answer is about the kind of image, not
this image: `false` means nothing suggests text, not that the pixels were
examined. The codes are `BurnedInDeclared`, `BurnedInSecondaryCapture`,
`BurnedInSOPClass`, `BurnedInSlideLabel` and `BurnedInModality`.

### Fill regions you know

```go
a := anonymize.NewAnonymizer(anonymize.BasicProfile)
if err := a.CleanPixelData(ds, dataset.PixelRegion{X: 0, Y: 0, Width: 320, Height: 56}); err != nil {
	return err
}
```

`CleanPixelData` fills each rectangle with black in every frame, sets Burned
In Annotation to NO and records the Clean Pixel Data option. Setting NO is a
claim that the image now holds no text, so the regions have to cover all of
it.

A compressed image in a lossless transfer syntax keeps it: each frame is
decoded, filled and coded again in that syntax, losslessly, one frame at a
time (RLE, JPEG-LS, JPEG Lossless, JPEG 2000 and HTJ2K reversible, JPEG XL
and Deflated Image Frame Compression). A 200-frame RLE image holds under two
frames' work beside the stored and coded images, where decoding it whole
holds all 200. An image in a lossy syntax (JPEG Baseline, JPEG 2000
irreversible) is decoded and stays native: coding it again would add a
second loss, and the file grows. A data set read with its pixels left in the
file (`GetDatasetWithValuesInFile`) is redacted frame by frame as it is
written: each frame is read, decoded, filled and, in a lossless syntax,
coded again as the writer reaches it, about one frame's work in memory and
neither the stored image nor the result. The file is the same bytes as when
the image is held. The coded image has an empty Basic Offset Table either
way, since a frame's offset is not known before it is coded; with one
fragment a frame, readers find the frames without it (PS3.5 A.4).
`RedactDetectedText` fills what it finds the same way.

The fill alone, with no record, is the data set's own method:
`ds.RecompressRedactingRegionsWith(dataset.RedactOptions{}, regions...)`,
which reports whether the syntax was kept.

### Let a detector find it

```go
regions, err := a.RedactDetectedText(ds, nil) // nil: anonymize.NewTextDetector()
if errors.Is(err, anonymize.ErrImplausibleRedaction) {
	return err // what was found covers more of the picture than text does
}
if err != nil {
	return err
}
fmt.Println(len(regions), "regions filled") // 10 for examples_rgb_color.dcm
```

`DetectBurnedInText` finds the regions without filling them. The detector is
an interface (`TextDetector`), so a better one can be put in its place.

> [!WARNING]
> A detector misses text that is faint, very small, hand-written or drawn
> over a busy part of the picture. `RedactDetectedText` therefore leaves Burned
> In Annotation as it was and records "Burned-in text redacted where detected,
> unverified" in De-identification Method. An image is clean when a person has
> looked at it.

When the regions found cover more than a quarter of the picture
(`MaxDetectedShare`), nothing is filled and the error wraps
`ErrImplausibleRedaction`.

### Text inside the JPEG stream

A compressed frame can carry text that is neither an attribute nor a pixel:
the comment and application segments of JPEG (Exif, XMP, notes), the COM
segments of JPEG 2000 and HTJ2K, and the metadata boxes of a JPEG XL
container. `JPEGSegmentText(ds)` lists them for JPEG Baseline, Extended,
Lossless, JPEG-LS, JPEG 2000, HTJ2K and JPEG XL data; `RemoveJPEGText(ds)`
removes them without decoding the image, so the samples are unchanged.
`Anonymizer.SetRemoveJPEGText(true)` does it inside `Anonymize`:

```go
segments, err := anonymize.JPEGSegmentText(ds)
if err != nil {
	return err // ErrJPEGSegmentsNotSearched for video and a JP2 container
}
for _, s := range segments {
	fmt.Printf("frame %d %s: %q\n", s.Frame, s.Name(), s.Text) // frame 0 APP0: "JFIF"
}
```

The JFIF and Adobe headers and the JPEG-LS `mrfx` segment are kept, because
they decide how the samples are read; a JFIF thumbnail is dropped.

A JPEG 2000 COM is cut out and the tile-part's Psot rewritten; when the
codestream has a TLM, PLM or PLT marker, which index lengths, the COM stays
at its length with its bytes zeroed. A JPEG XL container keeps its
signature, `ftyp`, `jxll`, `jxli` and codestream boxes and loses the rest
(`Exif`, `xml `, `jumb`, `brob`, `jbrd`, unknown boxes). `jbrd` holds the
original JPEG's own segments, so a JPEG Recompression (`.111`) frame keeps
its samples but can no longer be turned back into the original JPEG file
bit for bit. Run-length and deflated frames have no place for text. Video
(MPEG-2, H.264, HEVC) and a JPEG 2000 codestream inside a JP2 container are
not searched: `ErrJPEGSegmentsNotSearched`.

## On the command line

```console
$ go-dicom anonymize ct.dcm ct-anon.dcm
De-identified 1 file(s)
$ go-dicom anonymize -profile retain-dates -uid-map map.json study/ study-anon/
De-identified 2 file(s)
$ go-dicom show study-anon/ct.dcm::StudyDate
0008,0020    DA  8       20040119
$ go-dicom show study-anon/ct.dcm::SeriesDate
0008,0021    DA  8       19000101
```

A directory is walked and written under the output at the same relative
paths; one run shares one UID mapping, so a study stays one study.
`-uid-map` writes the mapping as JSON, with the same caution as above. Unless
`-redact` is given, the pixels are copied from input to output as it is written
and never held in memory. With `-redact`, a compressed image is decoded,
filled and, in a lossless syntax, coded again a frame at a time as it is
written, so it keeps that syntax; a lossy one comes out native. The output is
what `CleanPixelData` gives the image held in memory.

An image that may hold burned-in text is refused until you say where the text
is, or that there is none:

```console
$ go-dicom anonymize examples_rgb_color.dcm us-anon.dcm
Error: anonymize: examples_rgb_color.dcm: it may hold text burned into the pixels: its modality is US (ultrasound), and Burned In Annotation (0028,0301) does not say there is none. Give -redact x,y,width,height for where the text is, -redact auto to fill what a detector finds, or -allow-burned-in if there is none
$ go-dicom anonymize -detect examples_rgb_color.dcm
248,10,63,43
8,11,78,42
…
241,227,70,10
$ go-dicom anonymize -redact auto examples_rgb_color.dcm us-anon.dcm
  examples_rgb_color.dcm: 10 region(s) detected and filled
De-identified 1 file(s)
$ go-dicom show us-anon.dcm::DeidentificationMethod
0012,0063    LO  92      Basic Application Confidentiality Profile\Burned-in text redacted where detected, unverified
$ go-dicom anonymize -redact 0,0,320,56 examples_rgb_color.dcm us-anon2.dcm
De-identified 1 file(s)
$ go-dicom show us-anon2.dcm::BurnedInAnnotation
0028,0301    CS  2       NO
```

`share` writes a PNG or JPEG instead of a DICOM file, with the same
`-redact`, `-redact auto`, `-detect` and `-allow-burned-in`, and `-preview`
to see what the detector would fill:

```console
$ go-dicom share -preview examples_rgb_color.dcm check.png
Wrote check.png
The picture holds pixels only: no name, date or identifier from the file is in it.
This is a preview: 10 region(s) a detector found are outlined and nothing is redacted. Do not hand it on.
$ go-dicom share -redact 0,0,320,56 examples_rgb_color.dcm us.png
Wrote us.png
The picture holds pixels only: no name, date or identifier from the file is in it.
Nothing looked at the picture itself. Text drawn into it is still there unless you redacted it.
```

## Limits and gotchas

What is **not** removed:

- **Text burned into the pixels**, unless you redact it. The attribute profile
  never reads the pixels.
- **Attributes Table E.1-1 does not name**, which are kept.
- **File names**. `anonymize` keeps them, so a name that identifies the
  patient still does.
- **Overlay Data is removed, not inspected**, with the rest of its group.
  Overlay bits a file does not declare, and overlays in compressed Pixel
  Data, are not found. An encapsulated image's JPEG segments stay unless you
  remove them.
- **The SOP Instance UID in a file meta group you build yourself**: call
  `AnonymizeFileMeta` or `RemapUID`.

Also:

- **`CleanOverlay` runs before `Anonymize`**, on the same data set: the
  mark it leaves does not follow a `Clone`. `Explain` cannot see the data
  set, so it reports Overlay Data as C even where an overlay no one cleaned
  will be removed.
- **Custom actions and templates win over the options**, so a template built
  from `BasicProfileTemplate()` given to a Retain UIDs anonymizer removes the
  UIDs again.
- **Non-DICOM files and DICOMDIRs** are left out of an `anonymize` directory
  run; the DICOMDIR is reported, not written.

## See also

- [Rendering](rendering.md): `share` and the picture it writes
- [Pixel data](pixel-data.md): what redacting a compressed image does to its syntax
- [Examples: de-identify](../examples.md#de-identify)
- [anonymize](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize) on pkg.go.dev
