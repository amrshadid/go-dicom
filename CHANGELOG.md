# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.13.0] - 2026-12-13

A minor release: much more of the standard is read, written, decoded and
served, and nothing exported is removed or renamed (the exported API of
v1.12.1 is a subset of this one). Among it: video decoded in pure Go
(MPEG-2, H.264 and HEVC); Segmentation, Parametric Map, RT Structure Set,
TID 1500 reports, presentation states drawn whole, overlays and float pixel
data; DICOMweb's rendered resources, WADO-URI, UPS-RS and STOW-RS streaming;
access control for every SCP (several AE titles, a policy, TLS profiles of
PS3.15 Annex B); and the tables generated from DICOM 2026e. It was frozen
and reviewed against the standard before it shipped, and each finding is
fixed. Behaviour that changed is listed under "Changed": read it before
upgrading, above all the privacy entries for rendered pictures, the
servers that refuse to start open, `tag.Tag.IsPrivate`, and the stricter
DICOM JSON reader.

### Added
- **`network.IsTransportError`.** Whether an error of `Store`,
  `StoreStream`, `Move` or `Get` means no status was obtained (the
  association, the connection or the context failed), as opposed to a
  `*DIMSEError` carrying the peer's Failure or Cancel status.
- **`dicomweb.WithRenderedAnnotation` and `Render.SetAnnotation`.** Which
  text the annotation parameter of rendered pictures, thumbnails and
  WADO-URI pictures may burn in: patient, technique (the default), both or
  none. A keyword held back is named in a `Warning: 299` and the picture is
  sent without it. With `WithRenderedOverlays(false)` this keeps patient
  identity out of the pixels a server sends.
- **`PixelDataInfo.FreeBit` and `Dataset.HasOverlayData`.** Whether a bit
  of a sample is outside the stored bits that High Bit and Bits Stored
  place (PS3.5 8.1.2), and so may hold an embedded overlay; and whether an
  overlay group has an Overlay Data with a value. Reading overlays and
  clearing them under the Basic Profile share both, so an overlay group with
  an empty Overlay Data, or an image stored in the high bits, has its
  embedded bit found and cleared.
- **`matching.UniqueKey`.** The unique key of a Query/Retrieve level:
  Patient ID, Study, Series or SOP Instance UID (PS3.4 C.3).
- **`charset.SplitValues`.** Splits the bytes of a text value at the
  backslash as its character set writes it: under GBK and GB18030 a
  backslash byte that is the second byte of a character is not a delimiter
  (PS3.5 6.1.3). `Dataset.Values` and the validator split through it.
- **`anonymize.Anonymizer.FileMeta`.** The file meta to write a
  de-identified data set with: the meta of the file it was read from, named
  by the data set's new UIDs, with the preamble, the AE titles, Private
  Information and the other unmodelled group 0002 elements left out
  (`filewriter.FileMetaInfo.StripOrigin`), as PS3.15 E.1.1 asks. The
  package documentation's example writes through it.
- **`Dataset.Item`, `Dataset.Rescale`.** `Item` reads one item of a
  sequence without building the list of them, so a loop over the frames of
  an Enhanced image reads each frame's functional groups once
  (`FirstItem`, `volume.PlaneOf` and the renderer use it). `Rescale` is a
  frame's Rescale Slope and Intercept as rendering applies them, from its
  functional groups or the data set.
- **An access policy for every SCP** (`SCPConfig.Access`, `network.AccessPolicy`).
  Rules grant services (verification, storage, find, move, get, worklist,
  commitment, mpps, ian, the UPS classes, or single SOP classes, all taken
  from the UID registry) to the callers they match. A rule matches by
  calling AE title, address or CIDR range (`AddressRange`), called title
  (`CalledAE`), verified TLS certificate (`CertificateSubject`,
  `CertificateDNSName`) and verified user (`Identity`, `IdentityTypes`,
  `IdentityClaims`). The policy is enforced twice: a caller no rule takes
  is refused before negotiation (PS3.8 Table 9-21), a context it is not
  granted is rejected (result 3), and each request is checked again before
  its handler (0124H Refused: Not Authorized, PS3.7 C.5.25, or 0211H where
  the service's table has no 0124H).
  - `MoveDestinations`: where a rule's callers may send a C-MOVE (their own
    title unless it says more). Any other destination gets A801 (PS3.4
    Table C.4-2).
  - `MaxAssociations` and `AccessPolicy.Limits` (per calling title, per
    address): a caller over a limit is refused rejected-transient, source 3,
    reason 2.
  - `ReadAccessPolicy` reads the JSON form (unknown fields refused).
    `Check` and `CheckAgainst` report rules that can never match.
    `Refusal` and `AccessRule.MoveScope` are also new.
  - `EVTAccessGranted` and `EVTAccessRefused` carry an `AccessDecision`
    (stage, reason, rules, rejection, certificate and user).
- **Several AE titles per SCP** (`SCPConfig.AETitles`). The CLI servers' `-aet`
  takes a list (`-aet ARCHIVE,ARCHIVE_QR`).
- **The CLI servers take `-access policy.json`**, joined with `-allow`. The
  new `access-check` command prints what each rule admits and tries a
  caller. `-events` writes an `access` object. echoscp gains `-allow` and
  `-access`. See docs/guides/access-control.md.
- `Dataset.VOIChoices`, `RenderOptions.VOI` and `RenderOptions.PreferWindow`:
  render with any of an image's windows or VOI LUTs (PS3.3 C.11.2, "multiple
  alternative views"). `Dataset.WindowingParameters` returns the first window
  unrounded with its VOI LUT Function. `convert --voi N|window:N|table:N`
  chooses one; checked against pydicom and DCMTK `dcm2img +Wi`.
- `filereader.DICOMFile.LayoutOf` and `filereader.NativeFrame`: a native
  frame from stored bytes and its layout alone. This covers big-endian OW
  frames of odd length, packed 1-bit frames and deflated files, for an
  archive that keeps its own byte ranges. `ReadFrame` is built on them.
- Every bundled codec's decode and encode stops with its context
  (`compress.ContextFrameDecompressor`, `ContextDecompressor` and the
  coders' Context variants).
- **Video:**
  - Package `video`: `Probe` (container, codec, profile and level, size,
    chroma, depth, rate, frames, random-access and intra frames; checked
    against ffprobe), `MediaType`, `RemuxMP4` and `WriteElementaryStream`,
    with nothing decoded.
  - `Dataset.VideoStream`, `Dataset.VideoStreamIn` and
    `filereader.DICOMFile.VideoStream` return the stream of an MPEG-2, H.264
    or HEVC instance as one reader.
  - `encaps.ItemRanges` and `encaps.Join`.
  - `validate` checks a video instance against its syntax and its stream
    (PS3.5 8.2.5 to 8.2.11, `RuleVideo`; `Options.SkipVideo`).
  - On the command line, `show`, `info` and `validate` describe the video,
    and `convert --format mp4|mpg|h264|h265` writes the stream out.
- `DataElement.BulkDataURI`: an element read by reference from DICOM JSON
  (BulkDataURI, PS3.18 F.2.6) or DICOM XML (BulkData uri, PS3.19 A.1.5)
  keeps the reference, and the JSON and XML writers write it back while the
  element has no value. The Part 10 writer writes such an element empty,
  with a warning.
- `dicomweb.Client.RetrieveMetadataJSON` returns a server's metadata as the
  JSON it sent.
- `CLI.RegisterAll` registers every command; the binary and its tests use
  the same list, so a command can no longer be left out of the tests.
- `NDeleteResponse.MessageIDRespondedTo`.
- A runtime dictionary in `tag`: `RegisterPrivate`, `RegisterPublic`,
  `OverridePublic` and `LoadDictionary`, which reads DCMTK's `.dic` format
  (its own `private.dic` loads whole) and a JSON format. Every lookup sees
  registered entries: VR resolution of implicit private elements, names,
  and the anonymizer, which keeps a registered entry marked `Safe` under
  Retain Safe Private (PS3.15 E.3.10). Reads take no lock. The CLI loads
  extra dictionaries with a global, repeatable `-dict <file>` and the
  `GO_DICOM_DICT` variable. Also `FindPrivateTagVendors`, `LookupPrivateVR`
  and `RegisteredPrivate`.
- Every generated table names the edition of the Standard it comes from
  (2026e) in a `// DICOM edition:` line and a constant: `tag.Edition`,
  `uid.Edition`, `anonymize.Edition`, `charset.Edition`, and
  `tag.PrivateDictionarySource` for the private dictionary. A test fails
  when two tables come from different editions, and `scripts/gen/standard.sh
  <edition>` downloads the Standard (checked against recorded SHA-256s) and
  regenerates every table. `anonymize.SafePrivateEdition` is now generated
  from PS3.15 Table E.3.10-1 as well.
- `go-dicom version -v` prints the edition and the private dictionary's
  source.
- Character sets: ISO_IR 203 and ISO 2022 IR 203 (Latin-9) are read and
  written, and ISO 2022 IR 159 (JIS X 0212) is written. `charset.Terms`
  lists every defined term of PS3.3 C.12.1.1.2, and `charset.CanEncode`
  says whether text fits the sets a data set declares.
- `filewriter.WriteOptions` with `UnencodableText`: when text cannot be
  written in the character set its scope declares, the writer re-declares
  that scope ISO_IR 192 and writes all its text as UTF-8 (the default),
  replaces each such character with "?" (`Replace`), or fails (`Fail`).
  `create` and `modify` take `-unencodable upgrade|replace|fail`.
- Preserve mode: `filewriter.WriteOptions.Preserve` writes a data set read
  from a file as the file had it, except where it was changed. An unchanged
  element is written from the bytes read, under the VR the file wrote (a UN
  stays UN, PS3.5 6.2.2); each sequence and item keeps its length form
  (PS3.5 7.5); text keeps the character set the file declared. Nothing
  changed, the file is written back byte for byte. What makes it possible:
  `DataElement.Original` (the bytes, VR and length form an element was read
  with), `Dataset.SourceEncoding`, `SetSourceEncoding` and `IsModified`,
  `DICOMFile.Preamble` and `DataSetTransferSyntax`, the reader's
  `WrittenVR`, and on the writer's side `DataElement.UndefinedLength` and
  `SequenceItem.UndefinedLength` (a UN element with items is written in
  Implicit VR Little Endian, PS3.5 6.2.2 Note 2).
- `filewriter.MetaFromFile` gives the File Meta Information to write a file
  back with: every element of the file's meta, those it has no field for in
  the new `FileMetaInfo.OtherElements` (Private Information (0002,0100) and
  (0002,0102), Source Application Entity Title), and the file's preamble in
  `FileMetaInfo.Preamble`. A preamble that is not 128 bytes writes zeros.
- `scripts/check/roundtrip -preserve` writes each file in preserve mode and
  counts those written back byte-identical.
- `show --json` names the private creator and the private dictionary's name
  of a private element (`privateCreator`, `privateName`), and says why an
  element has no VR (`vrSource`); see [show --json](docs/show-json.md).
- Package `multiframe` converts between Classic single-frame images and the
  enhanced multi-frame form. `ToEnhanced` makes one Legacy Converted
  Enhanced CT, MR or PET image of a series (PS3.3 A.70, A.71, A.72): what
  every frame shares in the Shared Functional Groups, what differs per
  frame, and what no macro holds in the Unassigned Converted Attributes
  (C.7.6.16.2.25), each attribute placed by the IOD tables `validate`
  generates. `ToClassic` makes a Classic image of each frame of an enhanced
  or Legacy Converted image. `ApplyView` and `ParseView` present a stored
  set in the Classic or Enhanced Query/Retrieve View (0008,0053) of PS3.4
  C.4.1.2.2.2, deterministically, as PS3.4 C.3.5 requires: the same images
  give the same UIDs and attributes. `go-dicom convert-multiframe -to
  enhanced|classic` is the command for it; it keeps the source's Specific
  Character Set and the bytes of its text.
- `uid.Derive` makes a UID that is a function of its inputs (a name-based
  UUID under `2.25`), for a result that must get the same UID every time.
- `Dataset.Text`, `TextOrEmpty`, `Values`, `Uint`, `Items`, `FirstItem` and
  `dataset.FrameGroup` read text, numbers, sequence items and the functional
  group of a frame (PS3.3 C.7.6.16) from a data set. `DataElement.Text` is
  the one reader of a text attribute, for every Go form a value is held in.
- `go-dicom waveform <file>` lists the multiplex groups and channels of a
  waveform file, or of an image that holds a Waveform Sequence; `-json`
  prints them as JSON, `-csv <group>` writes one group's samples in
  physical units (the values pydicom's `waveform_array` gives), and `-raw`
  writes them as stored.
- `go-dicom create` makes a Waveform Storage instance (PS3.3 A.34) from a CSV
  of physical values, `go-dicom waveform -csv`'s form: `-iod` names the
  SOP class and `-units` the UCUM unit; `-frequency`, `-interpretation` and
  `-sensitivity` are optional. The group is held to the limits generated
  for its IOD.
- The waveform model in package `waveforms`: `MultiplexGroup` and `Channel`
  hold the whole Waveform Module (PS3.3 C.10.9), every sample format (SB,
  UB, MB, AB, SS, US, SL, UL, SV, UV; MB and AB expanded from G.711),
  `Physical` gives a channel in physical units, and annotations (C.10.10) and
  waveform presentation states (A.92) are read. `Dataset.ReadWaveforms`,
  `SetWaveforms` and `dataset.NewWaveformInstance` read, write and make an
  instance of any of the 16 Waveform Storage IODs, whose limits (`WaveformIOD`)
  are generated from PS3.3 A.34.
- Waveform Annotation SR (PS3.3 A.35.23, TID 3750) is read:
  `sr.ReadWaveformAnnotations` gives each annotation as a
  `sr.WaveformAnnotation` (a `waveforms.Annotation` and the waveform instance
  it refers to), and `sr.ResolveWaveformAnnotations` looks them up in that
  instance by channel and time (`waveforms.ResolveAnnotations`,
  `ResolvedAnnotation`, `ResolvedChannel`; a channel the waveform does not
  have is an error wrapping `waveforms.ErrAnnotationReference`).
  `dataelem.ReadWaveformAnnotation` reads the annotation attributes of a
  Waveform Annotation Sequence item and of an SR's WAVEFORM and TCOORD items
  alike. `go-dicom waveform -annotations <sr file>` lists them against the
  file's channels, and `-json` gives them as an `annotations` field
  (`schemaVersion` stays 1).
- Package `codes`: one `Code` type for a Code Sequence item (PS3.3 Table
  8.8-1), the context groups of PS3.16 Annex B and its coding schemes
  (Table 8-1), generated from the standard (`ContextGroup`, `Scheme`),
  `BodyPart` for the code of a Body Part Examined term (PS3.16 Table L-1),
  `Paired` (Table L-5), and `LocalScheme`, the private designator go-dicom
  writes its own codes in.
- `validate` checks beyond the module tables, each on unless turned off: the
  form of every value against its VR (`RuleVR`, PS3.5 6.2), codes against
  the context group PS3.3 names for them (`RuleContextGroup`, PS3.16), rules
  between attributes (`RuleConsistency`: Bits Allocated, Stored and High
  Bit, Pixel Data's length, the Basic Offset Table, the File Meta
  Information against the data set and each of its elements against PS3.10
  Table 7.1-1, one UID for two things, LUT Data against its LUT Descriptor
  (PS3.3 C.11), a Referenced Frame Number of a single-frame IOD), retired
  attributes (`RuleRetired`), and private data elements and their creators
  (`RulePrivate`, PS3.5 7.8.1). Attributes no module of the IOD names are
  reported when asked (`RuleNotInIOD`). `DatasetWithOptions` and `Options`
  choose them (`Options.FileMeta` and `FileMetaElement` carry the file meta,
  `Options.Values` the file); `Coverage` says how many of PS3.3's conditions
  are evaluated. More condition forms are read (`Condition.Or`, `InFrame`,
  and new `ConditionTest`s), so 75% of the 1891 Type 1C and 2C conditions of
  2026d are evaluated, where 36% were; `Row.OverridesType` is a row that sets
  an attribute's Type for its IOD.
- `go-dicom validate` takes `-vr=false`, `-cid=false`, `-consistency=false`,
  `-retired=false` and `-private=false` to leave a check out, `-not-in-iod`
  to warn of attributes the IOD does not name, and `-coverage` to print how
  many conditions are evaluated. It is compared with dciodvfy over 169 files
  in CI, every disagreement of severity Error explained
  (CONFORMANCE.md §8.7).
- `uid.TransferSyntaxFacts`, `GetTransferSyntaxFacts` and
  `AllTransferSyntaxFacts`: what PS3.5 says of each transfer syntax
  (encapsulated, compressed, lossless, multi-frame, video), in one table that
  `uid` and `compress` answer from. `uid.MustTransferSyntaxUID`,
  `TransferSyntaxByKeyword` and `InTransferSyntaxRoot` give a syntax's UID
  from its PS3.6 keyword.
- `dataset.Diff` lists where two data sets differ, into sequences and items,
  values left in the file included; `go-dicom diff` prints what it finds.
  `dataset.ParsePath` and `FormatPath` are the path syntax of `modify`.
- `go-dicom show -format dcmdump` prints dcmdump's line format, and `-long`
  prints long values whole, as dcmdump's `+L` does.
- `go-dicom show --private` writes, after each private element's value, the
  creator of its block and the private dictionary's name for it, as
  `--json` gives them in `privateCreator` and `privateName`. It is refused
  with `--json` and with `-format dcmdump`.
- Reads, writes and decodes that stop when a context is done:
  `filereader.ReadContext` and `ReadFile`, `filewriter.Write` and
  `WriteFile` (which also stream a `dataelem.ValueSource`, a value larger
  than memory), `DICOMFileWriter.WriteContext`,
  `Dataset.TranscodeContext`, `DecompressInPlaceContext` and
  `PixelEncoder.EncodeInPlaceContext`, and the optional codec interfaces
  `compress.ContextDecompressor`, `ContextFrameDecompressor` and
  `ContextCompressor`, which RLE implements. Ctrl-C stops a file command's
  read or write and leaves no partial file.
- `dataelem.IsBinaryVR`, `dataelem.PadToEven`, `dataelem.CompareValues`,
  `valuerep.CheckValue`, `sr.ReadCode`, `sr.SRCodeFrom` and `SRCode.Code`.
- `multiframe.Options.MaxCopiedElements` bounds the elements `ToClassic`
  copies into its images; negative is no limit.
- `anonymize.Options`, `DateOption`, `Config`, `New`, `Anonymizer.Explain`
  and `Decision`: the options of PS3.15 Table E.1-1 combine, each applied
  from its own column of the table, with a stated precedence (a custom
  action, then the options, C over K where Retain Device Identity and Retain
  Longitudinal Temporal Information with Modified Dates disagree, then
  `SetRetainPatientName` / `SetRetainPatientID`, then the Basic Profile; an
  attribute the table does not list is kept). `Explain` reports the code, the
  column that decided it and the action for any tag. `Profile.Options`,
  `Options.Columns` and `Options.MethodCodes` (the CID 7050 codes recorded in
  De-identification Method Code Sequence, Basic first). The new profiles
  `RetainInstitutionIdentityProfile` and `RetainLongModifiedDatesProfile` are
  appended. `DatesModified` takes a `DateShifter` in `Config.Dates`;
  without one, `Anonymize` returns `ErrNoDateShifter` and changes nothing.
- `Anonymizer.SetPrivateAction(group, creator, element, action)` keeps,
  removes or changes a private attribute named by its creator, in whichever
  block the file reserved for it (PS3.5 7.8.1); a kept element keeps its
  Private Creator element.
- `Dataset.PrivateCreators` returns a data set's private creators by the tag
  of their creator elements; `Dataset.ClearPixelBits` sets bits of native
  Pixel Data to zero, also for pixels left in the file.
- `anonymize.UIDMapper` and `Config.UIDs` choose where new UIDs come from:
  `UIDMap` (the default random map, with `Seed`, `Load` and `Save`, which
  can be shared between Anonymizers) or `NewKeyedUIDs(key)`, which derives
  each UID from the original with HMAC-SHA256 as a version 8 UUID under
  2.25, the same in every process. `Anonymizer.SeedUIDMapping`.
  `uid.FromHash` is the encoding `uid.Derive` uses, for a hash of the
  caller's own.
- `anonymize.Pseudonyms` in `Config`: with a key of at least 16 bytes,
  Patient ID (with its issuer), Patient's Name (`ANON^` and a code, in place
  of the Basic Profile's empty value), Accession Number and Study ID are
  each replaced with a keyed pseudonym, the same for one value in every run
  with the key. `Pseudonym(key, domain, value)` gives one: 16 base32
  characters of HMAC-SHA256. `Anonymizer.SetReplaceFunc` sets a function
  that writes the replacement for one tag, for a site's own rule.
- The Retain Longitudinal Temporal Information with Modified Dates Option
  (PS3.15 E.3.6): `KeyedDateShift(key, minDays, maxDays)` gives each
  patient one shift, never zero, derived with HMAC-SHA256 from the key and
  Issuer of Patient ID and Patient ID, the same in every run;
  `PreserveWeekday()` keeps the day of the week; `FixedDateShift(days)`
  moves every data set alike. Every DA and DT of the column is moved with
  the calendar at its own precision (ranges, several values and
  `YYYY.MM.DD` included), Frame Origin Timestamp is moved, times and UTC
  offsets are kept, and a value that cannot be moved takes the Basic
  Profile's action. Longitudinal Temporal Information Modified (0028,0303)
  is recorded, `MODIFIED` or, under Full Dates, `UNMODIFIED`.
- PS3.15 Table E.3.4-1, the content items of Clean Structured Content, as
  data: `ContentItemTable`, `ContentItemEntries`, `LookupContentItem(code,
  scheme, valueType)`, `ContentItemEntry` (with `Code(column)` and
  `Basic()`) and `ContentItemTableEdition`, generated with the other tables.
- `anonymize.TextCleaner` and `Config.TextCleaner`: how C cleans text.
  `ReplaceText(s)` (the default is `ReplaceText("CLEANED")`) or
  `ScrubKnownIdentifiers`, which keeps the text and replaces with `*` the
  names, IDs, dates and places the data set carries in attributes the
  profile removes or replaces (`KnownIdentifiers`), shifting dates under
  Modified Dates.
- The Encrypted Attributes Data Set (PS3.15 E.1.1): with
  `Config.Recipients`, `Anonymize` keeps the original of every top-level
  attribute it removes or changes in a Modified Attributes Sequence,
  encrypted as CMS EnvelopedData for each certificate (`KeyTransport`:
  PKCS#1 v1.5 by default or OAEP; `Cipher`: AES-128-CBC by default or
  AES-256-CBC) in Encrypted Attributes Sequence (0400,0500). `Reidentify`
  restores them, and `ReidentifyWithCertificates` for a key with several
  certificates; `ErrNoEncryptedAttributes`. An element of group 0000, 0001
  or 0002 in an item is never restored, and the data set keeps its own
  Specific Character Set.
- Clean Graphics (PS3.15 E.3.3): `Anonymizer.CleanOverlay(ds, group,
  regions...)` fills regions of an overlay and keeps it;
  `Config.OverlayDetector` searches the overlays no one cleaned;
  `ErrNoOverlay`.
- `anonymize.Config.Choices` with `ChoicesByIOD` resolves the choice codes
  of Table E.1-1 by the Type of the attribute in the instance's IOD (PS3.15
  E.1.1): not in the IOD or Type 3 removed, Type 2 emptied, Type 1 a dummy
  or new UID; `ChoicesKeepAttribute`, the zero value, is the old output.
  `Anonymizer.ExplainIn(ds, tag)`. `validate.LookupAttributeType(sopClass,
  path)` gives the Type of an attribute at a path in an IOD. A program
  using `anonymize` now links the IOD tables.
  `validate.LookupAttributeTerms(sopClass, path)` gives the Enumerated
  Values and Defined Terms listed for it there, as `validate.AttributeTerms`.
- `jpeg2000.Codestream` reports its COM segments (`Comments`, `Comment`),
  whether it has a length index (`LengthIndex`), `InJP2` and `End`;
  `jpegxl.Boxes` lists a container's boxes. `anonymize.JPEGSegment` has
  `J2K` and `Box`.
- `go-dicom anonymize` takes every option of the engine: `-clean-text
  replace|scrub`, `-choices keep|iod`, `-explain` (what is done to each
  attribute, writing nothing), `-encrypt-for cert.pem` with `-key-transport
  pkcs1|oaep` and `-cipher aes128|aes256`, and `-overlay-redact
  group:x,y,w,h` or `-overlay-redact auto` with `clean-graphics`.
  `-key-file` also keys the AE titles `retain-device-identity` cleans. The
  new command `go-dicom reidentify -key key.pem [-cert cert.pem]` restores
  what `-encrypt-for` kept, for a file or a directory.
- `go-dicom anonymize -profile` takes several options separated by commas,
  and `retain-institution-identity`; `retain-dates-full` is another name for
  `retain-dates`. `-uids keyed` with `-key-file` derives the new UIDs from a
  key; `-seed-uid-map` starts from a map an earlier `-uid-map` wrote.
  `-pseudonymize id,name,accession,study-id` writes keyed pseudonyms.
  `-profile retain-dates-modified` shifts dates by a keyed shift from
  `-key-file` (`-date-shift min:max`, default `-3650:-365`;
  `-preserve-weekday`) or by `-date-shift-fixed N` days.

- `tag.IsRepeatingGroup(group)`: whether a group is one a repeating-group
  pattern such as (60xx,3000) stands for, xx00 to xx1E, even only (PS3.5
  7.6); the dictionary, the anonymizer and the module checks ask it.
- `uid.TransferSyntaxEncoding(ts)` gives a syntax's VR form and byte order,
  from the new `ImplicitVR` and `BigEndian` of `uid.TransferSyntaxFacts`;
  the file reader and writer both ask it. `dataset.SourceEncoding` has
  `Encoding`, the uncompressed syntax whose encoding the data set was read
  in.
- **Segmentation (`seg`).** Every kind of Segmentation is read (BINARY,
  FRACTIONAL, LABELMAP), and written from planes that name their source
  frames, from single-frame or enhanced sources, or from planes with a
  geometry of their own. `seg.FromVolume` and `MaskVolume` write on the stack
  order of `volume.Assemble`, tilted CT and unevenly spaced series included.
  Checked against highdicom (bit for bit), dcmqi, dciodvfy and a
  patient-space script. `seg.ReadSurfaces` reads Surface Segmentation
  (read-only). CLI: `seg info`, `seg export` (masks, NIfTI-1) and
  `seg create` (from a NIfTI-1 mask on the series' grid).
- **Parametric Map (`pmap`).** Reader and writer; float and double float
  pixel data and the Real World Value Mapping macro are read and written in
  one place in `dataset`.
- **RT Structure Set (`rtstruct`).** Reader, rasterizer (to a mask on a
  volume, with the reason for every contour left out) and writer from masks;
  the `rtstruct` command. 28 public structure sets give the names and counts
  pydicom and dicompyler-core give; masks agree with rt-utils (Dice
  0.95-0.99, center-in-contour convention, documented).
- **Measurement reports (`sr/tid1500`).** TID 1500 Imaging Measurement
  Report built from planar (TID 1410), volumetric (TID 1411) and image-level
  groups and read back; `Report.Check` names the template row of each
  condition. Read by highdicom, dcmqi, dsrdump and dciodvfy, and reads the
  reports highdicom and dcmqi write. `sr.SetEvidence`, `sr.ReadEvidence`,
  `sr.SetContentTemplate`.
- **SR (`sr`).** Typed SCOORD, SCOORD3D and TCOORD values and the frames,
  segments, presentation state, value mappings and channels of a reference,
  read leniently with their issues and written strictly. `Validate` checks a
  content tree against the relationship constraints of its IOD, generated
  from PS3.3 A.35 (Rendition Selection Document included). Key Object
  Selection writer and IHE IOCM rejection notes, with the evidence built
  from the references. `sr.RenderText` and `sr.RenderHTML` write a content
  tree for a person to read (escaped, no I/O beyond the writer), checked
  against dsr2html.
- **Presentation states (`pstate`).** Grayscale, Color and Pseudo-Color
  Softcopy Presentation States are written; those and Blending, XA/XRF and
  Variable Modality LUT states are read; `pstate.Render` applies a state to
  a frame (LUTs, shutters, displayed area, rotation and flip, annotations),
  equal to DCMTK's dcmp2pgm where it applies the same steps.
- **Read-only objects.** Package `registration` (Spatial Registration,
  Deformable Spatial Registration, Spatial Fiducials) and package
  `tractography` (Tractography Results), checked against pydicom.
- **Secondary Capture (`capture`)** writers for one frame and several, JPEG
  pass-through, and a reader. **Encapsulated documents (`encapdoc`)**: PDF,
  CDA, STL, OBJ and MTL written and extracted byte for byte; `create` makes
  each and `extract` writes the document back.
- **Derived objects.** Package `derive`: one place that makes the identity
  of a derived object (`derive.New`) or of one with no source
  (`derive.NewStandalone`). `uid.GenerateUnder` makes a UID under a root
  the caller owns. `dataset.PackBits` and `UnpackFrameBits`;
  `dataset.CodeOf`, the inverse of `CodeItem`; `dataset.Floats` and `Ints`;
  `values.DecodeNumbers`, the one decoder of the numbers of an element;
  `volume.PlaneOf`; `validate.ModuleAttributes`; `multiframe.ExtractFrames`
  and `FrameRangeOf`.
- **Network.** User Identity negotiation verified and answered by an SCP
  (`UsernamePasswordVerifier`, `JWTIdentity` and the other constructors,
  `VerifiedIdentity`), the credential kept out of events. Instance
  Availability Notification SCU and SCP (`SCU.NotifyInstanceAvailability`,
  `InstanceAvailabilityReceiver`) and the `ianscu` command.
  `CommitmentWaiter` waits for a storage commitment result on either
  association; `commitscu -port`. `ContextsForFiles` proposes exactly what a
  set of files needs. C-STORE can accept unknown SOP classes and transfer
  syntaxes (`storescp -accept-unknown-classes`, `-accept-unknown-syntaxes`).
  UPS: C-FIND on Pull, Watch and Query (PS3.4 CC.2.8), memory and file UPS
  stores (`UPSMemoryStore`, `UPSFileStore`).
- **Query/Retrieve.** `matching.Plan`, `QueryModel`, `ModelOf` and
  `ResponseFrom`: relational queries and retrieval, fuzzy person names,
  timezone adjustment and multiple value matching when negotiated, applied
  in `dcmstore` and DICOMweb searches. The non-patient models (Composite
  Instance Root at IMAGE and FRAME level, Without Bulk Data;
  `network.NonPatientStorageSOPClasses`) in `dcmstore`, and `-model` on
  `findscu`, `movescu` and `getscu`. `dcmstore` keeps each C-STORE as it was
  received and retrieves the stored bytes.
- **DICOMweb.** The Non-Patient Instance service; `application/dicom+xml`
  for search, metadata, store and NPI; Accept headers ranked by q (q=0
  excluded), each instance sent in the first form it fits.
- **DICOMweb STOW-RS streaming and metadata.** `dicomweb.StreamBackend`,
  `WithMaxHeaderBytes` and `DefaultMaxHeaderBytes`: over a streaming backend
  each STOW-RS part is read only as far as its identifying UIDs, refused
  there if it belongs to another study (A900H), and handed on byte for byte
  as it arrives; `dcmstore.Store.PutStream` spools it to disk. STOW-RS with
  metadata and separate bulk data (PS3.18 10.5.1.4), JSON or XML, server and
  client (`Client.StoreMetadata`, `MetadataInstance`, `BulkPart`): compressed
  frames kept as they came, a missing Image Pixel Description read from the
  first frame, PNG and GIF made native pixels, C000H for missing or
  mismatched bulk data. What the server coerces or corrects is kept in an
  Original Attributes Sequence item (PS3.3 C.12.1.1.9); pixel data in a lossy
  syntax gets Lossy Image Compression 01 and its method. Checked against
  dcm4che `stowrs`.
- `uid.TransferSyntaxFacts.LossyMethod`, the Lossy Image Compression Method
  of PS3.3 C.7.6.1.1.5.1 for every syntax that may be lossy, from one table;
  `compress.DescribeFrame` and `FrameDescription`; `jpeg2000.Codestream`
  `Part2`, `HighThroughput`, `Irreversible` and `jpeg2000.BareCodestream`;
  `capture.SamplesOfImages`.
- Streaming twins of the buffered DICOMweb client calls:
  `RetrieveMetadataEach`, `RetrieveFramesStream`, `RetrieveBulkDataStream`,
  `RetrieveRenderedStream` and `StoreDatasetsStream`.
- **WADO-URI** (PS3.18 9), server and client (`ParseWADOURI`,
  `WADOURIRequest`, `Client.RetrieveWADOURI`, `Server.WADOURI`; `qrscp -web`
  at `/wado`). **Retrieve Capabilities** (PS3.18 8.9): OPTIONS answers a WADL
  description (Annex H) or its JSON form (Annex G); `Client.Capabilities`,
  `ParseCapabilities`.
- **Query/Retrieve View** (PS3.4 C.4.1.2.2.2): `dcmstore` agrees to Enhanced
  Multi-Frame Image Conversion and answers a CLASSIC or ENHANCED request from
  each patient's view, made from headers, pixels made only when sent, bounded
  by `Store.SetViewLimits` (`DefaultViewInstances` 2000,
  `DefaultViewCacheBytes` 256 MiB; past them A700 for C-FIND, A701 for C-MOVE
  and C-GET). `QueryOptions.View`; `multiframe.Options.WithoutPixelData`;
  `multiframe.ApplyView` updates the instances that refer to a converted one
  (PS3.4 C.3.5). `findscu`, `movescu` and `getscu -view classic|enhanced`.
- **Workflow over DICOMweb.** UPS-RS (PS3.18 11): `dicomweb.Worklist` over a
  `network.UPSService`, with the WebSocket notification connection (8.10;
  RFC 6455, checked with the Autobahn test suite, 0 failures); Storage
  Commitment (13) over a `network.StorageCommitmentProvider`; Modality
  Scheduled (14) and Performed (15) Procedure Steps. Client calls for every
  transaction, including `OpenEventChannel` and `OpenEventChannelAt`.
  Commands: `upsscp`, `upsscu -web`, `wlmscp -web`, Storage Commitment on
  `qrscp -web`. Checked against pynetdicom, Python `websockets` and
  dcm4chee-arc 5.36.0.
- **TLS profiles** of PS3.15 Annex B: B.12 (BCP 195) and B.13 (Modified BCP
  195, without the CCM, Camellia and DHE suites crypto/tls lacks):
  `TLSConfig.Profile`, `-tls-profile` on every network command and on `-web`.
- **UPS SCP Status Change** events (PS3.4 CC.2.4.3): `UPSService.ReportSCPStatus`;
  `upsscp` sends RESTARTED at start and GOING DOWN at stop.
- network: `UPSNotifiers`, `UPSChannelNotifier`, `UPSSubscriptionLookup`,
  `UPSService.MaxSubscriptionsPerAE`, `CleanAETitle`, `WorklistFunc`,
  `MPPSHandler.FindMPPS`.
- `scripts/tools/install-dcm4che.sh` and `scripts/tools/dcm4chee-arc.sh`; the interop CI
  job runs every dcm4che test (STOW-RS, MPPS both ways, UPS with events) and
  the Worklist client against dcm4chee-arc 5.36.0, with a skip counted as a
  failure.
- **Video decoding, in pure Go.** `Dataset.DecodeVideo`,
  `DecodeVideoContext`, `OpenVideoFrames` and `VideoFrames` (`Dataset`,
  `Frames`, `ReadFrame`, `ReadFrameBytes`, `Close`) decode the frames of an
  MPEG-2, H.264 or HEVC instance, to RGB for YBR_PARTIAL_420 or to the luma
  for MONOCHROME2; `DecodedPixelData`, `DecompressInPlace`, `RenderFrame`,
  `RenderEachFrame`, the DICOMweb server and `convert --frame N` use them.
  `compress.VideoDecoder`, `VideoStream`, `VideoFrame`, `RegisterVideoDecoder`
  and `VideoDecoderFor` put a decoder of your own in place of this module's;
  `compress.ErrVideoNotDecoded`, `video.ErrInterFrame` and
  `video.InterFrameError` say why a stream or a frame was not decoded.
  - MPEG-2 and the MPEG-1 video it includes (`.100` to `.101.1`): every
    frame, I, P and B, frame and field pictures, 4:2:0, 4:2:2 and 4:4:4;
    bit for bit as MSSG `mpeg2decode` (IEEE 1180 IDCT) decodes the 43
    streams of ISO/IEC 13818-4, and as ffmpeg (simple IDCT) decodes 41 of
    them. `scripts/tools/install-mpeg2decode.sh` and
    `fetch-mpeg2-conformance.sh` set the check up.
  - H.264 (`.102` to `.106.1`): I, P and B slices in CAVLC and CABAC; frame,
    field and MBAFF pictures; the Baseline, Extended, Main, High, High 10,
    High 4:2:2 and High 4:4:4 profiles, their Intra forms and CAVLC 4:4:4
    Intra, at 8 to 14 bits; lossless transform bypass, separate color
    planes, slice groups, arbitrary slice order and redundant pictures; and
    the Extended profile whole: slice data partitioning, SP and SI slices,
    switching or not. All 256 streams of H.264.1 decode bit for bit as
    their published reference output (3900 intra and 21569 inter frames),
    and JM 19.1 agrees on every one (with a fix to its SP chroma DC, which
    without it misses two); five streams JM's own encoder
    wrote for data partitioning, SI and switching SP agree with JM 19.1, and
    212 libx264 streams agree with ffmpeg.
  - HEVC (`.107`, `.108`): intra and inter pictures of version 1 (Main, Main
    10, Main Still Picture), the range extensions (4:0:0 to 4:4:4, up to 16
    bits, every tool of the range extension parameter sets) and the screen
    content coding extensions (palette mode, intra block copy, adaptive
    motion vector resolution, the adaptive color transform); every stream of
    H.265.1 version 1 (147), of the range extensions (49) and of the screen
    content extensions (15) matches the reference decoder's output.
  - Multilayer video: `compress.VideoLayers` and `DecodeVideoLayers`, and
    `Dataset.VideoLayers`, `VideoLayersContext`, `DecodeVideoLayers` and
    `DecodeVideoLayersContext`, list and decode the views of an H.264 MVC
    stream (Stereo High, Multiview High) and of MV-HEVC, the alpha and depth
    layers, and the layers of SHVC, with their resampling (spatial and bit
    depth scalability, reference layer offsets and phases), color gamut
    scalability and picture order count resets (`VideoLayerKind`,
    `VideoLayer`, `VideoLayerPicture`, `VideoLayerDecoder`). The 30 views
    other than the base of the 20 MVC conformance streams match JMVC 8.5,
    and the layers of the MV-HEVC and SHVC conformance streams match the
    reference decoder's output but one, whose base layer is outside the
    stream and is refused. `DecodeVideo` gives the base layer or view.
- **Float pixel data rendered and read.** `Dataset.StoredValues`,
  `RealWorldValues` and `ValueRange`; `RenderOptions.Range` and
  `NotANumber`. A Float or Double Float Pixel Data image is drawn as
  grayscale over the range its Real World Value Mapping declares, or the
  range of its values, with NaN, the infinities and padding drawn at
  `NotANumber`.
- **Overlays.** `dataset.Overlay`, `Dataset.Overlays`, `Dataset.OverlayPlane`,
  `Overlay.PlaneFrame` and `OverlayOptions` read overlay planes, separate,
  embedded in unused bits of Pixel Data, and multi-frame (PS3.3 C.9);
  `RenderOptions.Overlays` draws them. `dicomweb.WithRenderedOverlays`,
  `Render.SetOverlays` and `Render.Overlays`. `go-dicom convert --overlays
  all|none|6000,6002` (default none), checked against DCMTK `dcm2img +O`.
- **Presentation states applied whole.** `pstate.Render` draws the Displayed
  Area at SCALE TO FIT, MAGNIFY and TRUE SIZE (`RenderOptions.Width`,
  `Height`, `DisplayPixelSpacing`), the overlays a state activates, XA/XRF
  mask subtraction (AVG_SUB, TID and REV_TID, contrast frame averaging, pixel
  shift and its regions, `Mask.IntensityLUTs` for a Pixel Intensity
  Relationship LUT), frame shutters, the Variable Modality LUT, the ICC
  profile of a Color Softcopy Presentation State (`RenderOptions.ColorSpace`)
  and MATRIX and DISPLAY annotation units; INTERPOLATED graphics are drawn
  as curves and text in a bitmap font, cut to its box (Hangul composed from
  its jamo). `pstate.Find`, `Applies` and `Frames`; `RenderOptions.Warn`.
  `dataset.RenderOptions.Subtraction` (`MaskSubtraction`) subtracts a mask
  without a state. `go-dicom convert --pstate`, `--viewport` and
  `--pixel-pitch`.
- **Blending and Planar MPR drawn.** `pstate.RenderBlend` (`BlendSource`,
  `MemorySource`, `PresentationState.BlendDrawnOn`) draws a Blending or an
  Advanced Blending state (`AdvancedBlending`, `AdvancedBlendingSOPClass`,
  `AdvancedBlendingDetails`, `AdvancedInput`, `Threshold`, `BlendStep`);
  `pstate.RenderMPR` draws a Grayscale Planar MPR state (`GrayscalePlanarMPR`,
  `CompositingPlanarMPR`, their SOP classes, `VolumeInput`,
  `PlanarMPRDetails`, `PresentationState.PlanarMPR`), reading at most
  `RenderOptions.MaxVoxels` voxels (2^26 by default). `volume.PlanesOf`.
  What is drawn where the standard leaves it open, and what is refused, is
  in CONFORMANCE.md §8.11.
- **More of PS3.3 C.11 rendered.** ICC profiles of lookup tables (lut8,
  lut16, mAB, mBA), of floating point tables (D2Bx, B2Dx: cvst, matf, clut)
  and output profiles, in rendering and in JPEG XL; abstract and device link
  profiles (`RenderOptions.ICCAbstract`, `ICCDeviceLink`). The retired
  photometrics of PS 3.3-1998 (HSV, ARGB, CMYK, YBR_PARTIAL_422) and Samples
  per Pixel 4; YBR_PARTIAL_420 outside a video, with a warning; any whole
  number of bytes a sample up to 8, signed or unsigned; Presentation LUT
  Shape LIN OD (C.11.4; PS3.4 H.4.2.2.1.1's defaults of 2000 and 10 for Max
  Density and Illumination), drawn as IDENTITY with a warning when the image
  has no densities.
- **DICOMweb rendered study, series and presentation state** (PS3.18
  10.4.1.1.3, 8.3.5.1): every frame of every instance in the order of PS3.18
  8.3.5.1, a video as its stream or first frame, documents as themselves,
  reports through `WithRenderText`, the rest counted in a Warning;
  `WithRenderLimit` (`DefaultRenderFrames` 10,000 parts, `DefaultRenderBytes`
  2 GiB). A presentation state's rendered resource and thumbnail, Blending
  and Advanced Blending states included; Retrieve Capabilities describes the
  rendered study and series.
- **Annotation burned into rendered pictures** (PS3.18 8.3.5.1.1):
  `dataset.Annotation` (`AnnotatePatient`, `AnnotateTechnique`),
  `RenderOptions.Annotate`, `Dataset.AnnotatePicture` and
  `AnnotationReport`; `dicomweb.Render.Annotation`. The DICOMweb rendered
  resources and WADO-URI draw `annotation=technique`, and `patient` too
  when the server allows it (`WithRenderedAnnotation`).
- **JPEG XL.** Lossy JPEG XL (`.112`) is written: `jpegxl.EncodeLossy`,
  `EncodeLossyContext`, `LossyOptions` (`Distance`, `Step`, `MaxDistance`),
  `compress.EncodeJPEGXL` and `EncodeJPEGXLContext`,
  `Dataset.CompressJPEGXLInPlace`, `EncoderParamJPEGXLDistance`,
  `EncoderParams.JPEGXLDistance` and `TranscodeOptions.JPEGXLDistance`,
  `NetworkConfig.JPEGXLDistance`, `dicomweb.FrameEncoding.JPEGXLDistance`,
  and `compress`/`storescu -syntax jpeg-xl-lossy -distance`. `PixelEncoders`
  lists seventeen syntaxes. Decoded too: splines, layered and blended
  frames, animation (`DecodeOptions`, `DecodeWith`), the HLG and PQ transfer
  functions, other primaries and white points, XYB with an ICC profile, gray
  XYB with a white point other than D65, Modular chroma subsampling and the
  alpha-weighted patch modes. `jpegxl.Features` and `Config.Features` say
  what a codestream uses; `DecodeFloat`, `DecodeFloatWith`, `FloatImage` and
  `ErrFloatSamples` give floating point samples.
- `Dataset.MarkLossyCompression` records a lossy coding (PS3.3
  C.7.6.1.1.5); `Dataset.RecompressRedactingRegionsWith` redacts and
  recodes with a coder of the caller's choice.
- `compress.FrameEncapsulator`, `NewFrameEncapsulator` and
  `NewFrameEncapsulatorTo` encapsulate frames as they are coded;
  `dataelem.StreamedValue.Encapsulated`.
- **Access, continued.** `SCP.Shutdown(ctx)` drains a server started with
  `ListenAndServe` or `Serve`. `network.DefaultMaxAssociations`,
  `DefaultMaxDataSetSize`, `DefaultWriteTimeout` and `Unlimited`. The CLI
  servers (echoscp, storescp, qrscp, wlmscp, upsscp) take
  `-max-associations`, `-max-dataset-size` and `-write-timeout`, and drain
  on SIGTERM or Ctrl-C for up to 30 seconds; qrscp takes `-view-instances`
  and `-view-cache-bytes`. `getscu -class`.
- `fileset.Record…` constants for every record type of PS3.3 F.5 and the
  root types, and `RecordPrivate`; `scripts/gen/directory-records.py`
  generates the table of each SOP class's record type from PS3.3 and PS3.4.
- `dicomweb.WithLogger`, `WithMaxPartBytes` (`DefaultMaxPartBytes`, 1 GiB)
  and `WithMaxSearchResults`.
- `dcmstore`: `Store.Close`, `ErrLocked`, `LockedError`, `ErrClosed` and
  `QueryOptions.Limit`.
- Package `service`: the service class models of PS3.4 (UPS, Storage
  Commitment, Instance Availability Notification, Modality Worklist, MPPS,
  the statuses) with no transport. Package `network` keeps every name it had
  for them as an alias. `service.MPPSService`, `StatusDetail`,
  `MPPSHandler.Service` and `PerformedProcedureSteps`, and
  `dicomweb.WithPerformedProcedureStepService`, which shares one MPPS store
  between DIMSE and DICOMweb.
- `filewriter.MetaForDataset`, `FileMetaInfo.StripOrigin` and
  `filereader.ReadOptions.TransferSyntaxUID`.
- `overlays.FromDataset` and `OverlayGroup.OriginRow`, `OriginColumn`,
  `Frames` and `FirstFrame` (the package is deprecated; see below).

### Changed
- **The generated tables follow DICOM 2026e.** The dictionary, the UID
  registry, the IOD tables, PS3.15 E.1-1, E.3.4-1 and E.3.10-1, the
  character set terms, the waveform IODs, the PS3.16 context groups, the SR
  relationships and the directory records are regenerated from 2026e, and
  every `Edition` constant says so. New: Total Number of Frames in
  Concatenation (0020,9168). Sex Parameters for Clinical Use Category
  Reference, Wave Dimension Values Sequence and Data Streaming Protocol are
  VM 1, not 1-n. Numeric Value is Type 2C, with a Numeric Value Qualifier
  Code Sequence when it is empty, and the RT Assertions Sequence is new in
  several modules; `validate` evaluates 1428 of 1896 Type 1C and 2C
  attributes. Table E.1-1's rows are the same as in 2026d, so de-identification
  does not change; a checksum over `anonymize.ProfileTableEdition` does.
  2026e splits PS3.6's "SOP Class" into three UID types; all three are
  `Type` "SOPClass", as before, so `uid.IsSOPClass` is unchanged. 2026e no
  longer gives the number of characters of a character set; `TermInfo` keeps
  it from the registration.
- **DICOM JSON and XML say the source's character set.** A data set read
  from a file holds its text as UTF-8 and says ISO_IR 192; the JSON and XML
  writers wrote that, so a file in ISO_IR 100 came out declaring ISO_IR 192.
  PS3.18 F.2 and PS3.19 A.1 have Specific Character Set say what the source
  was in: they write the file's declaration, the text still UTF-8, as
  dcm2xml does. A declaration set since is written as set, and the readers
  still take the text as UTF-8.
- **`tag.Tag.IsPrivate` leaves out the groups PS3.5 7.1.1 reserves.**
  (0001,eeee), (0003,eeee), (0005,eeee), (0007,eeee) and (FFFF,eeee) are odd
  but not private, so `IsPrivate` and `IsPrivateCreator` are false for them
  and no Private Creator is looked for there. De-identification, the
  validator and the data set's private-block helpers still treat every odd
  group as they did: they test the group's parity.
- **A STOW-RS request of which no part is an instance is 400.** A request
  whose parts could none be read as a DICOM instance, or as metadata naming
  one, was answered 409 with an empty answer; it is now 400, bad syntax
  (PS3.18 Table 10.5.3-1), with the reason. A part refused for a bound of
  the server is still counted under 409 or 202 as before.
- `getscu` and `movescu` at `STUDY`, `SERIES` or `IMAGE` level need
  `-study`, `-series` or `-instance`, the unique key of the level (PS3.4
  C.4.2.2.1), and stop before connecting without it; a peer, `qrscp` among
  them, refuses such a retrieval with A900.
- **A retrieval from `dcmstore` names what it retrieves.** A C-MOVE or
  C-GET whose identifier gives no value for the unique key of its level
  (only `QueryRetrieveLevel=STUDY`, an empty Study Instance UID, or a
  wildcard) is refused A900 (PS3.4 C.4.2.2.1). It was taken as every
  instance in the archive, so one request could move all of it. Other keys
  beside the unique key are still matched.
- **A DICOMweb frame list may not be longer than the instance's frames.**
  A WADO-RS frames or rendered request listing more frames than the
  instance has is refused with 400. Frames out of order or listed twice are
  still answered as before, but a short URL repeating one frame asked for
  many times the instance: 40 KB of `1,1,1,...` drew a 658 MB answer, and
  half a minute of encoding when a transcode was asked for.
- **`volume.Assemble`'s default spacing tolerance follows the pixels.**
  With `Options.SpacingTolerance` left at zero it is a fifth of the series'
  finest pixel spacing, at least 0.01 mm, where it was 0.01 mm: an oblique
  series whose positions are written to one decimal, as many scanners write
  them, was refused as a tilt, and to two decimals came out irregular.
- **DICOMweb rendered pictures have square pixels.** A frame whose pixels
  are not square, by Pixel Spacing, Imager or Nominal Scanned Pixel Spacing,
  a frame's Pixel Measures or Pixel Aspect Ratio (PS3.3 C.7.6.3.1.7), was
  drawn one picture pixel per image pixel, so the anatomy came out
  stretched. The rendered and thumbnail resources now stretch it along its
  longer side, after the viewport's region is cut and before the picture is
  fitted, as dcmtk's dcm2img does; WADO-URI does the same. `RenderFrame` is
  unchanged; new `Dataset.PixelAspect` gives the ratio.
- **With no window, `RenderFrame` leaves padding out of the range it
  stretches.** Pixels whose stored value is the image's Pixel Padding Value,
  or between it and Pixel Padding Range Limit, are outside the image (PS3.3
  C.7.5.1.1.2); they counted toward the lowest value, so a CT padded with
  -2000 had its tissue squeezed into a narrow band of gray. `ValueRange`
  leaves them out too. They are still drawn, as any other value. New
  `Dataset.PixelPadding` reads the pair, signed when the pixels are.
- **The older display methods draw what `RenderFrame` draws.**
  `Dataset.ApplyWindowing`, `ApplyWindowingWithParams`, `ApplyVOILUT`,
  `ApplyVOILUTToPixelData` and `ApplyPresentationLUT` read signed samples as
  unsigned, applied no rescale, ignored MONOCHROME1, fell back to a CT window
  of 40/400 for any image, and `ApplyPresentationLUT` dropped its Modality
  LUT result: a CT row windowed 40/400 came out all white, with no error.
  They now draw each frame with `RenderFrame` and give the levels of a
  grayscale image as `[][][]uint8` (the three that return `interface{}`
  hold one); a color image is an error, as `RenderFrame` draws it. With no
  window or VOI LUT in the image, `ApplyWindowingWithParams` spans the
  image's values as `RenderFrame` does, not 40/400.
- **The CLI servers refuse to start open.** storescp, qrscp, wlmscp, upsscp
  and echoscp now stop at start when anyone could associate: plain TCP, an
  address beyond the loopback, and neither `-allow` nor `-access`. Give
  `-allow`, `-access`, `-tls` or `-bind 127.0.0.1`, or `-allow-any` to start
  open on purpose. `-allow` now builds `SCPConfig.Access` instead of an
  admission function; its decisions are unchanged, and the printed reasons
  are the policy's words.
- An SCP calls out (C-MOVE sub-operations, commitment reports, UPS events)
  under the called title only when it is one of its own titles (`AETitle`,
  `AETitles`), and as `AETitle` otherwise, so a caller cannot choose the
  title the SCP calls a peer under (PS3.8 7.1.1.3). With a policy, a C-MOVE
  destination is checked (A801) before anything is matched.
  `EVTAccessGranted` and `EVTAccessRefused` are added at the end of the event
  list, and `OnAny` receives them.
- The DICOMweb server serves a video (MPEG-2, H.264, HEVC) whole in the media
  type of PS3.18 Table 8.7.3-5, for its frames, rendered form and Pixel Data
  bulk data, where it answered 406.
- `validate` reports video findings by default (`Options.SkipVideo`,
  `validate -video=false` to leave them out).
- **A UR value is a `string`, not a `[]byte`.** `dataelem.ConvertRawDataElement`
  and every value read with the UR VR (Universal Resource Identifier) now
  give text, as PS3.5 Table 6.2-1 defines UR (one value, trailing spaces not
  significant); v1.12.1 gave the raw bytes. Code that type-asserts a UR value
  to `[]byte` must assert `string`.
- `encaps.ItemRanges` refuses bytes after the last item that are too few
  for an item header, and anything other than (FFFE,E000) as an item
  (PS3.5 A.4).
- `scripts/` is grouped by kind: `gen/` (the standard's tables), `check/`
  (other implementations), `fixtures/`, `tools/` (pinned installers),
  `lib/sh/` (CI and release helpers) and `requirements/` (each check's Python
  packages); `scripts/README.md` lists them. A command that named a script by
  its old path names it under its folder now, for instance
  `scripts/check/interop.sh` for `scripts/interop-test.sh` and
  `scripts/gen/standard.sh` for `scripts/standard.sh`.
- `volume.Assemble` accepts a CT stacked along a tilted gantry. A stack whose
  slices are stacked along the table, not along their normal (Gantry/Detector
  Tilt, or a sheared position sequence), was refused with `KindTilt`; it is
  now a regular stack with its true geometry in the new `Volume.Step`,
  `Tilt`, `Sheared` and `Affine`, and `volume.Resample` puts it on
  perpendicular axes. `KindTilt` remains for slices whose tilt differs from
  one another and for a slice that leaves the line the others lie on;
  `AngleTolerance` now bounds the difference between slices' tilts, not the
  tilt itself. `Offset` and `Spacing` are still distances along the normal.
  A caller that assumes perpendicular axes checks `Volume.Sheared`, or puts
  the volume on perpendicular axes with `volume.Resample`, before using
  `Spacing` as the distance between slices.
- D on a sequence keeps it (PS3.15 Table E.1-1a: for a sequence "the action
  is applicable to the Sequence and all of its contents", and D is "a
  non-zero length value"). Under the Basic Profile, Institution Code,
  Operator Identification, Referenced Performed Procedure Step, Flow
  Identifier, Person Identification Code, Verifying Observer, Content,
  Waveform Annotation and Graphic Annotation Sequences were emptied; they
  now keep every item, and each value in them, at any depth, takes its
  dummy: `ANONYMOUS` for a name, `ANONYMIZED` for a text, the date and time
  dummies, `UNKNOWN` for a code string unless every value is a term PS3.3
  lists for it there (an SR's Value Type, Relationship Type and Continuity
  Of Content are kept), a zero for each number it held, and for a UID the
  new UID it gets elsewhere in the file. Attribute tags and Specific
  Character Set are kept; private attributes go unless Retain Safe Private
  keeps them. An SR's Verifying Observer Sequence keeps its item, which a
  Type 1C rule requires. A custom `ActionDummy` on a sequence, and
  `SetPrivateAction(..., ActionDummy)` on a private one, do the same. Z
  still empties a sequence.
- `anonymize.DummyValue` gives numbers a value: binary zeros of the width
  for US, SS, UL, SL, UV, SV, FL and FD, and one zero unit for OW, OL, OF,
  OD and OV, where it returned nil. A D on a binary value that holds only
  zero bytes writes the dummy instead of emptying it.
- Clean Structured Content decides each content item of Content,
  Acquisition Context, Specimen Preparation and Waveform Annotation
  Sequences, at any depth, by its concept name and value type from PS3.15
  Table E.3.4-1: items marked X are removed with their subtree (Accession
  Number TEXT, for one), D items get a dummy of their value type, option
  columns are honoured. A TEXT item the table does not list goes through
  the text cleaner (`CLEANED` by default) where its Text Value was emptied,
  which left an empty Type 1C value; an unlisted UIDREF is kept under
  Retain UIDs.
- Clean Graphics keeps Graphic Annotation Sequence, with its Unformatted
  Text Values cleaned (`CLEANED` by default) and its geometry kept, where
  it was emptied; Curve Data is removed; an overlay is kept, with its
  Comments cleaned, only after `CleanOverlay` or the overlay detector, and
  removed otherwise, as before. `Explain` reports C with `ActionClean` for
  Graphic Annotation Sequence, Overlay Data and Overlay Comments under it.
- C is carried out by the attribute's VR and never removes or empties: an
  AE title Retain Device Identity cleans is `DEIDENTIFIED` (was `CLEANED`),
  or a keyed pseudonym when `Pseudonyms.Key` is set; under Clean
  Descriptors, Maker Note and Device Setting Description get the OB dummy
  instead of being removed; a custom or template `ActionClean` on a value
  that is not text writes its VR's dummy, and a UID is replaced, where it
  wrote `CLEANED`. Text is still `CLEANED` by default. `New` refuses a
  `Pseudonyms.Key` shorter than 16 bytes even with no pseudonym selected.
- `go-dicom anonymize` removes the text of compressed frames by default:
  JPEG comment and application segments, JPEG 2000 and HTJ2K COM segments
  and JPEG XL metadata boxes, without decoding, so the samples are the same
  and the Pixel Data bytes differ from the input. `-keep-jpeg-text` gives
  the old output; a syntax not searched (video) is named on the standard
  error, or skipped with `-require-text-clean`.
- `JPEGSegmentText`, `RemoveJPEGText` and `SetRemoveJPEGText` search JPEG
  2000, HTJ2K and JPEG XL (container boxes; a `.111` frame loses its JPEG
  reconstruction box) and pass deflated frames, where they returned
  `ErrJPEGSegmentsNotSearched`; it remains for video and a JP2 container.
  A caller that routed by that error routes by transfer syntax.
- `DataElement.Tag` reads a tag given as `int`, `int64`, `uint` or `uint64`
  when it fits in 32 bits, so `NewDataElement(0x00100010, …)` makes an
  element with a tag. Before, such an element had none. `IsWaveformSequence`
  now recognizes the `tag.Tag` the file reader stores, and so finds a
  Waveform Sequence read from a file.
- `Dataset.Add` takes every tag form `DataElement.Tag` reads (a `uint32`,
  an integer, a "(gggg,eeee)" string), where it returned "invalid tag type"
  for all but `tag.Tag`.
- `PrivateTagsTotal` and `CountPrivateTags` are 8858, the size of the
  private dictionary (they said 6883), plus any registered entries.
  `FindPrivateTagVendor` gives the same answer on every call (the first
  creator in sorted order) and finds a tag in any private block.
- The writer encodes text in the character set its scope declares. It
  wrote the UTF-8 bytes of a Go string under whatever the declaration said,
  so a file could declare Latin-1 and hold UTF-8.
- `charset.EncodeString` writes "?" for a character the set cannot hold
  under WARN (with a warning that does not include the text) and IGNORE,
  as pydicom does, and returns an error under RAISE.
- The encoders keep to the sets the terms name: ISO_IR 13 writes JIS X 0201
  only (kanji need ISO 2022 IR 87), ISO 2022 IR 149 writes KS X 1001 only,
  and ISO 2022 IR 58 writes GB2312 as EUC-CN, where it used the wider
  GB18030 or CP949 encoders. ISO 2022 Japanese output no longer repeats an
  escape to a set that is already active, and closes with ESC ( B only when
  the value ends in a JIS run (PS3.5 H.3).
- `go-dicom modify` on a file without Specific Character Set no longer
  refuses non-ASCII text: it declares ISO_IR 192 and says so on standard
  error. `-unencodable fail` refuses as before.
- Every N-service of the SCU refuses a response that has the right message
  ID but another command's field.
- `Dataset.Add` logs a retired or unknown attribute at Debug, not Warn:
  both are legal in a stored object. A VR that contradicts the dictionary
  still warns.
- `go-dicom <command> -h` and `--help` print the command's help on standard
  output and exit 0 for every command. `help -h` exited 1, the network
  commands printed their help on standard error, and `version -h` printed
  the version.
- `go-dicom modify` and `go-dicom anonymize` write in preserve mode: only
  what they edit changes, and the rest is written as it was read. A file
  that declares Latin-1 (or any other set) keeps its declaration and its
  bytes when the edits fit that set; it is re-declared `ISO_IR 192` only
  for text the set cannot hold. `modify` keeps the file's meta (Source
  Application Entity Title, Private Information) and preamble, and names
  itself as the implementation; `anonymize` writes a meta of its own and
  carries no Private Information. A script that compared output with
  `--ignore SpecificCharacterSet`, or expected UTF-8 bytes, now sees the
  source's set: read text through the library, which decodes it.
- `storescp` writes each instance through a temporary file renamed into
  place; it, `dcmstore`, the STOW-RS server and the SR writer write through
  `filewriter.Write`.
- `codify -output`, `convert` (every format), `tag-doc -output`, `wado`,
  `anonymize -uid-map`, `Dataset.SaveJSON`, `SaveAsPNG` and the other image
  exports, bulk data files, `dicomdir --copy-to` and `roundtrip-check`
  replace their output whole: a failed or interrupted write leaves the file
  that was there and no temporary file. A new file has the permission it
  had before less the umask; a file written over keeps its own. `convert`
  to `dicom-xml` no longer truncates the output when it fails, and
  `dicomdir --copy-to` never replaces a file that is already there.
- `go-dicom validate` reports more: values that break their VR, codes outside
  their context group, rules between attributes, retired attributes, private
  elements without their creator, a File Meta Information that breaks PS3.10
  Table 7.1-1 (a wrong group length among them), 8-bit LUT Data held in 16-bit
  words, and more conditions evaluated. A file that passed can now report
  errors or warnings, and the exit status changes with them (2 for
  warnings, 3 for errors). A script that gates on the exit status can leave
  a check out with `-vr=false`, `-cid=false`, `-consistency=false`,
  `-retired=false` or `-private=false`. A Conditional or User Option module
  is no longer taken as present because of an attribute a Mandatory module
  names too.
- `validate` reports four more things, and a file that passed may now
  report them: a UID whose second arc ITU-T X.660 Annex A does not assign
  (under iso, 1, only 0 to 3; under itu-t, 0, only 0 to 5 and 9; the limit
  was 39), a Value Representation error; a value of the File Meta
  Information that breaks its VR, a Value Representation error; a
  Referenced Series Sequence that references no instance (PS3.3 C.12.2), a
  Consistency error; and a Pixel Aspect Ratio beside a Pixel Spacing,
  Imager Pixel Spacing or Nominal Scanned Pixel Spacing (PS3.3 C.7.6.3), a
  Type 1C error. The condition of the Single-Frame CT Series module is now
  read, so a CT image no longer has a "not checked" line for it. Nothing is
  rejected: `validate` only reports. A script that gates on the exit status
  can leave the first two out with `-vr=false` and the third with
  `-consistency=false`.
- `sr.Code`, `waveforms.Code` and `anonymize.MethodCode` are aliases of
  `codes.Code`, the same fields and `String`; code that uses them compiles
  as before. `multiframe` takes PS3.16 Table L-1 from `codes`.
- `DataElement.Equals` and `dataset.Diff` compare values by meaning: a number
  held as `uint16` equals the same number held as `int`, and two texts that
  differ only by their padding are equal. `Equals` no longer panics on a
  value held as a slice.
- `Dataset.PixelArray` returns an error for an image with Rows, Columns or
  Samples per Pixel of 0 (frames of no size), where it returned an array
  without error; a caller that took such an array for "no pixels" should
  handle the error. It also checks Number of Frames against the Pixel Data
  before it allocates anything.
- `go-dicom create` takes the file meta from the code the other commands
  use; its output is the same.
- `anonymize`: each option applies its whole column of Table E.1-1, where
  it applied a hand-picked part of it. Retain Device Identity keeps 48
  attributes (it kept 3) and cleans its 11 AE rows; Retain Patient
  Characteristics keeps 14 (it kept 4) and cleans 5; Retain Longitudinal
  Temporal Information with Full Dates keeps all 169 dates and times (it kept
  Study Date and Study Time); Clean Descriptors cleans 129 text attributes
  (it cleaned 2) and keeps its 9 sequences; Retain UIDs keeps Affected SOP
  Instance UID, Annotation Group UID and the referenced study, performed
  procedure step and patient sequences, and replaces UID (0040,A124) and
  Digital Signature UID, which its column does not list. A sequence an option
  keeps or cleans keeps its items, and the attributes inside are
  de-identified with the same options. Clean Structured Content keeps and
  walks Acquisition Context, Specimen Preparation and Waveform Annotation
  Sequences, and a content item's Person Name, Date, Time, DateTime and UID
  follow their own rows (a dummy, or a new UID) where they were emptied.
  `CleanDescriptorsTemplate`, `RetainDatesTemplate` and `RetainDeviceTemplate`
  are built from the table and hold the whole column. The Basic Profile,
  Clean Graphics and Retain Safe Private give the same output as before.
- `anonymize`: the D code writes a non-empty value of the attribute's VR,
  as PS3.15 E.1.1 asks, where it wrote an empty one for every VR but DA, TM,
  DT and PN: 58 attributes of the Basic Profile (Institution Name, Structure
  Set Label, RT Plan Label, the clinical trial identifiers, ...) now hold
  `ANONYMIZED` or the VR's dummy, and a UID with D gets the new UID its
  original maps to. `DummyValue(vr)` gives the value. An element that had no
  value stays empty. Patient ID (Z/D, resolved to D) is `ANONYMIZED` in every
  output, where it was empty in every output: either way, outputs of
  different patients share one Patient ID.
- `anonymize`: under Retain Longitudinal Temporal Information with Full
  Dates, `Anonymize` writes Longitudinal Temporal Information Modified
  (0028,0303) as UNMODIFIED (PS3.15 E.3.6); without a date option it writes
  nothing there, as before.
- `anonymize`: when Overlay Data of an overlay group (6000 to 601E) is
  removed, the whole group goes with it, where the rest of the Overlay Plane
  module was kept and the file failed validation for its missing Type 1
  attributes. An overlay embedded in unused high bits of native Pixel Data
  has its bit set to zero. `Explain` reports such an attribute with its
  group's Overlay Data row.
- `anonymize`: an action set with `SetCustomAction` on a private tag is
  honored under every option; every private element was removed regardless,
  so a private attribute the caller kept was lost.
- `anonymize`: a UID attribute holding several values keeps them all, each
  replaced with the UID it maps to alone; the whole list became one UID, so
  an attribute of VM 2 came out with VM 1 and references through it broke.
  `RemapUID` returns "" when a caller's `UIDMapper` fails. `GetUIDMapping`
  is empty, and `ResetUIDMapping` does nothing, for a mapper that keeps no
  map.
- `anonymize`: a Patient ID given `ActionReplace` gets one random ID per
  original within an Anonymizer, so the files of one patient keep one ID;
  each file got a new one.
- `Dataset.PrivateBlock` finds a creator written with or without padding,
  and writes a new creator padded to an even length.

- A file whose meta names a transfer syntax PS3.6 does not define, a private
  UID or one that is not a UID, is written in the encoding it was read in
  (the reader finds it from the first element). The writer wrote Implicit VR
  for what is not a UID and Explicit VR for an unknown UID, whatever the
  data set was, with the elements Preserve keeps as read in the other
  encoding.
- An explicit VR element whose two VR bytes are letters but not a VR PS3.5
  6.2 defines ("AA") is held as UN, as the writer writes it; `WrittenVR`
  and `Original` keep the letters read. A known tag then takes its
  dictionary VR as any UN does.
- `filewriter` runs every PreSerialization hook of a group before it
  writes the group, so that a group length is measured from what the hooks
  return; each hook still runs once per element, and each PostSerialization
  hook after its element is written.
- `anonymize.Explain` of a private tag under Retain Safe Private says
  `ActionKeep`, and `ActionClean` only under Clean Descriptors, where a text
  value is now cleaned (see Fixed). `ExplainIn` reads the element's creator
  and value and says which applies to it.

- **`volume.Assemble` takes a stack with a slice missing or uneven
  spacing.** It no longer refuses a series whose slices lie on one line
  at unequal distances (a slice missing, spacing that changes); the volume
  holds each slice's exact position (`Frame.Offset`, `Frame.Position`). New:
  `Volume.Regular`, `Volume.Intervals`, and `Grid.SliceAt` for an uneven
  grid. When not Regular, `Volume.Spacing` is 0 and `Volume.Step` is the
  mean step (the unit of the Affine's third axis), not a distance between
  slices. `KindGap` and `KindUnevenSpacing` are no longer returned; slices
  off the line, mixed geometry and duplicate positions are still refused.
  `volume.Resample` reads between the real slice positions of an uneven
  source or target. A caller that took a successful Assemble to mean equal
  spacing, or places slices at `Spacing` along `Normal`, checks
  `Volume.Regular`: `Spacing` is 0 when it is false.
- `rtstruct export` and `seg export` refuse a NIfTI of an uneven stack
  unless `-resample <mm>` is given, and `seg create` needs `-resample` for an
  uneven series: nothing is resampled unless asked.
- Status 0107 (Attribute List Error) and 0116 (Attribute Value Out of Range)
  are warnings, not failures, with one rule for Store, StoreStream, Move and
  Get.
- **`SCU.StoreStream` returns an error for a Failure or Cancel status.** It
  returned the peer's status and nil; it now returns that status with a
  `*DIMSEError` carrying it, as `Store` does. A caller that took any error
  for a lost association, and sent the instance again, would retry an
  instance the peer refuses (C000H, 0122H) for ever: `network.IsTransportError`
  tells the two apart, true only when no status was obtained.
- An SCP accepts the retired storage SOP classes by default.
- `dcmstore` refuses a C-MOVE or C-GET at a level the information model
  lacks with A900, and checks the model per SOP class.
- A STOW-RS request whose type is DICOM JSON, DICOM XML, octet-stream or a
  compressed bulk type is stored instead of answered 415.
- Every DICOMweb 405 Allow header comes from the table of served resources
  and includes OPTIONS; GET on a Non-Patient category without a
  `NonPatientBackend` answers 405, not 404.
- `qrscp`/`dcmstore` agree to Enhanced Multi-Frame Image Conversion.
- The UPS service sends the events PS3.4 CC.2.4.3 requires: initial State
  Reports on subscribe, a State Report and UPS Assigned on create, and a
  State Report, Assigned and Progress on an N-SET that changes them; Cancel
  Requested names the Requesting AE. A subscriber now receives these reports.
  A subscription past 1024 held by one AE is refused 0213H.
- Every UPS DIMSE-N request names the UPS Push SOP Class (PS3.4 CC.2), and
  the association on which an SCP sends UPS events proposes the UPS Event SOP
  Class alone with role selection for the SCP role (PS3.7 D.3.3.4); `upsscp`
  accepts the UPS Event SOP Class.
- `capture.FromJPEG` names the transfer syntax of a JPEG it refuses; a
  `StreamPart`'s Data fails when read after its function returned.
- **Video pixel data is decoded.** MPEG-2, H.264 and HEVC instances
  decode through `DecodedPixelData`, `DecompressInPlace`, `RenderFrame`,
  `RenderEachFrame`, a transcode onto an uncompressed context and `convert
  --frame`, where they were refused with `ErrUndecodedSyntax`. After
  `DecompressInPlace` the data set is Explicit VR Little Endian, RGB with
  Planar Configuration 0 (YBR_PARTIAL_420 converted with the inverse of PS3.3
  C.7.6.3.1.2), or MONOCHROME2 luma; a frame deeper than 8 bits is two bytes
  a sample at its own depth, and in `.108` an 8-bit stream comes out at 10
  bits. What is still refused: a frame predicted from a frame the stream
  does not hold (a stream that starts at a picture that is not a random
  access point, an open GOP), with an error that is `ErrUndecodedSyntax` and
  `video.ErrInterFrame` and the frames after it still read; and, with
  `compress.ErrVideoNotDecoded`, the few codings CONFORMANCE.md §8.6 lists. A
  stream whose frame size or count differs from Rows, Columns and Number of
  Frames is refused for decoding, and still stored and served whole.
- The DICOMweb server answers a video's frames, bulk data as
  `application/octet-stream`, rendered resources and thumbnails with the
  decoded frames (200), where it answered 406; an `Accept` of the video's own
  media type still gets the stream as stored. A frame that does not decode is
  406, with the nearest frames that do, before any part is sent; a video
  whose Number of Frames is more than its stream holds is 406 for decoded
  frames.
- `PixelArray` and `PixelArrayBySample` return `[]float32` and `[]float64`
  arrays for Float and Double Float Pixel Data, where they failed.
  DICOMweb's rendered resources and thumbnails and WADO-URI render such
  instances (200, where they answered 501), with one range for every frame
  when no window is given; thumbnails no longer skip them.
- A VOI LUT Function of LINEAR_EXACT or SIGMOID takes any Window Width above
  0 (PS3.3 C.11.2.1.3); LINEAR still needs 1 or more.
- **`MaxHeaderBytes` counts what a header holds.** `filereader.ElementCost`
  is 512 and `ItemCost` 320, where they were 64 and 32: measured, an element
  takes about 510 bytes and an empty item about 300 once the read and
  `GetDataset` are done, so the count was a quarter to a tenth of the memory
  and a 12 MB file of empty items held 450 MB under a bound of 64 MiB. With
  `SkipBulkData` the memory now stays within about the bound, as the option
  says; a header refused is one with about an eighth as many elements as
  before for the same bound. `dcmstore`'s bound of 256 MiB takes about half
  a million elements.
- **Privacy: rendered pictures can carry text in their pixels.** DICOMweb's
  rendered pictures, thumbnails and WADO-URI pictures draw
  `annotation=technique` (Study Date among it) into the picture, where the
  parameter was ignored with a Warning; a Warning 299 now says what could
  not be drawn. `annotation=patient` (Patient's Name, ID, Birth Date and
  Sex) is still left out with a Warning, as before, unless the server is
  given `WithRenderedAnnotation(dataset.AnnotatePatient|dataset.AnnotateTechnique)`:
  identifiers reach the pixels only when a server asks for them. The
  pictures also draw the instance's overlay planes by default, an overlay
  embedded in the samples' unused bits included, and an overlay can hold
  text: a server whose pictures go where identifiers must not also gives
  `WithRenderedOverlays(false)`, and `WithRenderedAnnotation(0)` for no text
  at all.
- `RenderFrame` applies an ICC profile of lookup tables, where it refused it
  with `ErrUnsupportedICCProfile`; it renders 64-bit samples, a Presentation
  LUT Shape of LIN OD and the retired color photometrics, which it refused.
  `go-dicom convert --icc` no longer says lookup-table profiles are refused.
  `iccprofile=srgb` and the other spaces on a DICOMweb rendered resource are
  400 only for a device link, abstract or named color profile, or a
  malformed one.
- The DICOMweb rendered study and series are rendered (200), where they were
  501; a rendered instance of more frames than `WithRenderLimit` allows, and
  a WADO-URI multi-frame picture past it, are 413.
- `compress/jpegxl`: `Decode` returns the first frame shown of an animation,
  as djxl does, where it returned the last; an image of floating point
  samples gives `ErrFloatSamples`, where it gave an `*UnsupportedError`;
  `DecodeConfig` reads every frame header and fails on a frame cut short;
  `Image.Lossless` is false for a Modular frame whose residuals were
  quantized. JPEG XL Pixel Data of floating point samples is refused with
  `ErrUndecodedSyntax` (DICOMweb 406, where it was 500). `PixelEncoders`
  lists `.112`, so a send or a DICOMweb frame request in `.112` is encoded,
  and `GetSupportedCompressions` marks it lossless and lossy.
- `Transcode`, and so a C-GET or C-MOVE that re-encodes an instance, sets
  Lossy Image Compression to `01` with the method from
  `uid.TransferSyntaxFacts.LossyMethod` when the pixels were decoded from a
  lossy syntax (PS3.3 C.7.6.1.1.5).
- `anonymize.CleanPixelData` and `RedactDetectedText`, and the `anonymize`
  command, keep a lossless transfer syntax: the redacted frames are coded
  again in it (JPEG-LS Near-Lossless at NEAR 0), where they were left
  native. A recoded image has an empty Basic Offset Table (PS3.5 A.4). The
  `Compress…InPlace` coders stream coded frames into the value, so their
  peak memory falls (200 frames of 256 by 256 at 16 bits: RLE from 71-84 MB
  to 56, JPEG-LS 68 to 52, JPEG Lossless 63-71 to 51, JPEG 2000 63 to 53).
- **An SCP is bounded by default.** A zero `SCPConfig` serves at most 32
  associations at once (`DefaultMaxAssociations`), takes a data set of at
  most 2 GiB (`DefaultMaxDataSetSize`) and gives each PDU written 60 seconds
  (`DefaultWriteTimeout`); it had no bound. `network.Unlimited` lifts one.
  A caller over the association limit is refused rejected-transient, source
  3, reason 2 (PS3.8 Table 9-21); at most 16 such refusals run at once, and
  past that a connection is closed unanswered.
- The CLI servers drain on SIGTERM or Ctrl-C, for up to 30 seconds, where
  they stopped at once; a second signal stops them at once.
- QIDO-RS and Non-Patient Instance searches that match nothing answer 200
  and an empty list (an empty multipart body for XML), where they answered
  204 (PS3.18 10.6.3, CP-2473). The client still accepts 204.
- A QIDO-RS search answers at most 10,000 results (`WithMaxSearchResults`)
  with the Warning of PS3.18 8.3.4.4 when there were more; there was no
  bound. A STOW-RS part held whole (a backend that does not stream, or a
  request of metadata and bulk data) over 1 GiB (`WithMaxPartBytes`) is
  refused A700H, where anything under the 4 GiB request bound was taken.
- A DICOMweb server without `WithLogger` logs the cause of every 500, and of
  every instance not kept, to the logger the request's context carries
  (`config.Logger` by default), and its refusals of requests at debug
  level.
- `dcmstore.Open` locks the directory: a second `Open` of it, in this
  process or another, fails with `ErrLocked` until the first `Store` is
  closed. `dcmstore` syncs the directory after each file renamed into place
  (not on Windows), one more fsync a stored instance, and logs to the logger
  of the context it is given, a server's own, so
  `network.SetDefaultLogLevel` no longer sets its level. `qrscp` closes its
  store, so a restart on the same directory works.
- DICOMDIR records take the type PS3.3 F.5 gives their SOP class, from a
  table generated from PS3.3 and PS3.4; a class outside those tables takes
  the type its registry name names (Ultrasound Waveform Storage is
  WAVEFORM, where it was IMAGE). A private class is PRIVATE with its class as
  Private Record UID (0004,1432). HANGING PROTOCOL, PALETTE, IMPLANT,
  IMPLANT ASSY, IMPLANT GROUP and INVENTORY records are at the root, without
  a Study or Series. Each record carries every Type 1 and 2 key of its F.5
  table, and its Type 1C and 2C keys when their condition holds: a STUDY
  record gains Study Description (empty when absent), INVENTORY Scope of
  Inventory Sequence, SR DOCUMENT Verification DateTime when VERIFIED, SR
  DOCUMENT and KEY OBJECT DOC their Content Sequence (the root's HAS CONCEPT
  MOD items).
- `getscu` asks C-FIND for the SOP classes of what it retrieves, or proposes
  every storage class of the registry over up to three associations, each
  with the SCP role (PS3.7 D.3.3.4); it proposes the Study Root C-GET first,
  and `-view` scopes that C-FIND too. It writes each instance as the bytes the archive
  sent, the file meta from the C-STORE and the context's transfer syntax,
  with mode 0644 (`storescp` writes 0600).
- `StoreStream` with a transcode bounds the decoded pixel size by `MaxBytes`
  too. A retrieval of stored bytes holds each instance to
  `RetrieveItem.Request.MaxBytes`: one over it fails alone
  (`ErrStoreStreamTooLarge`), and the final status is B000 with the counts.
- A data set received in Explicit VR Big Endian holds its numbers little
  endian, as one read from a file does, and `Encode` swaps byte-order
  sensitive values, Pixel Data by its Bits Allocated, for a big-endian
  syntax. Received text is decoded as the file reader decodes it (UTF-8 in
  memory), with the bytes received kept for preserve writes. The parser's
  leniency applies to received data sets, but for one that ends inside an
  element, still refused. De-identified output drops the source's AE titles
  and Private Information from its file meta.
- `FileMetaInfo`'s AE titles and Implementation Version Name no longer end
  in a pad space.
- `filewriter.MetaFromFile` of a file with no meta fills Media Storage SOP
  Class and Instance UID from the data set (PS3.10 7.1).
- `validate`'s condition texts name the module, section or table they refer
  to.
- `roundtrip-check` refuses a second option.
- `dataelem.GetVRInfo` reads a table built once; each call returns its own
  copy.
- DICOM JSON and XML read AT values alike, leniently (XML refused "10"); the
  texts of their errors for AT values changed, and a number XML cannot read
  says `"%q is not a value of VR %s"`.
- The docs page `/docs/packages/tid1500` is now `/docs/packages/sr-tid1500`.

### Deprecated
- `Dataset.ApplyWindowing`, `ApplyWindowingWithParams`, `ApplyVOILUT`,
  `ApplyVOILUTToPixelData` and `ApplyPresentationLUT`: use `RenderFrame`.
  They now draw through it (see Changed).
- Package `cli`: the `go-dicom` command's implementation is in
  `internal/cli`, and `cli`'s names are aliases of it, kept so that programs
  using them still build. Commands added since 1.12 have no alias.
- Packages `overlays`, `element`, `multival`, `util` and `jsonrep`: nothing
  else in the module uses them; each package comment names what to use
  instead (`Dataset.Overlays`, `values`, `valuerep`,
  `Dataset.ToDICOMJSON`). The parts of package `errors` the library never
  returns.
- The data set event hooks, which nothing fires: `GlobalDatasetEventHooks`,
  `RegisterDatasetHook`, `ClearDatasetHooks`, `GetDatasetHookCount`,
  `NewDatasetEventHooks` and their types. `filewriter.SetValidationMode`
  and `GetValidationMode`, which no writer reads.
- `compress.GenerateFragmentedFrames`, `GenerateFrames` and `GetFrame`: use
  package `encaps`.
- `Dataset.GetByTag`, `HasTag`, `GetByKeywordWithDefault`,
  `GetStringByKeywordWithDefault` and `GetSequenceItem`; each comment names
  the accessor to use.
- `dicomweb.WithPerformedProcedureSteps`: use
  `WithPerformedProcedureStepService`.
- `network.MaxMaxPDUSize`, which is zero and never bounded anything.

### Fixed
- **`valuerep.ValidateValue` checks the range of an IS.** It passed
  2147483648 and -2147483649, which `CheckValue` refuses as outside a
  signed 32-bit integer (PS3.5 Table 6.2-1); both judge it with one check.
- **A DICOM JSON or XML value its VR does not allow is warned of.** The
  readers took an IS of 1.5 or 2147483648, a DS longer than 16 bytes or a
  UR with a space without a word. Such a value is still kept as given, as
  the file reader keeps one, and a warning names the rule it breaks
  (`valuerep.CheckValue`).
- **The writer nests no deeper than the reader reads.** A data set with
  sequences nested past `filereader.MaxSequenceDepth` (64) was written, and
  go-dicom then refused to read the file. The writer refuses it, as the
  reader does.
- **DICOM JSON member names are case-sensitive.** PS3.18 F.2 names an
  attribute's members `vr`, `Value`, `InlineBinary` and `BulkDataURI`; Go's
  decoder matched them in any case, so `{"VR":"LO","value":["x"]}` was read
  as if written right. Such a member is refused, at the top level and in a
  sequence item.
- **An untyped DICOM JSON or XML value keeps its bytes.** An element with no
  VR, or one the model does not define, took the dictionary's VR whatever
  its value held: binary bytes under a text VR were changed by the round
  trip. The dictionary's text VR is taken only when the value is text
  (valid UTF-8 without control characters but TAB, LF, FF, CR and ESC);
  otherwise the value stays UN, with a warning. An object among the values
  of a VR other than PN or SQ is refused, and an XML person name's
  components lose their trailing padding as the JSON ones do.
- **A UN whose bytes are not items stays UN.** A defined-length UN of an
  attribute the dictionary calls a sequence is read as one (PS3.5 6.2.2
  Note 2); when its bytes are not items, the read failed. The element is
  kept as the UN it was written as, with a warning, and the rest of the
  file is read.
- **`charset.EncodePersonName` writes what the file writer writes.** It
  encoded each component group with one set of its own: Japanese in the
  alphabetic group under `\ISO 2022 IR 87` came out `??^??` with no error,
  the Korean (IR 149) and Chinese (IR 58) components lacked the escape
  PS3.5 Annexes I and K repeat in each, and under `ISO 2022 IR 13\ISO 2022
  IR 87` a run closed with `ESC ( B` rather than `ESC ( J`. It now encodes
  the whole value as `EncodeString` does, which gives the standard's
  examples byte for byte; `DataElement.SetPersonNameValue` with it.
- **DICOM JSON numbers are range checked.** A number of US, SS, UL or SL
  outside the VR's range, or with a fraction, was converted without a word:
  US 70000 stored as 4464, SS 40000 as -25536, UL 5000000000 as 705032704;
  an FL past its range became infinity. They are refused, as the DICOM XML
  reader and `Add` refuse them; both readers share one check. A whole
  number written as a float (`512.0`) is taken, in XML too.
- **A value too long for its VR's 16-bit length is written as UN.** Writing
  Explicit VR, a value over 65534 bytes in a VR whose length field has 16
  bits (an RT Contour Data of 87 KB in DS, legal in implicit VR) was
  refused; it is written as UN with a 32-bit length, as PS3.5 6.2.2 says
  and pydicom, DCMTK, dcm4che and fo-dicom do, with a warning. A reader takes
  the VR back from the dictionary. The file meta group still refuses one.
- **A deflate bomb costs no memory to refuse.** A deflated data set was
  inflated into a buffer that grew by doubling until the limit, 1000 times
  its compressed size up to 256 MiB, so a 280 KB file held about 600 MB
  before it was refused, in the file reader and in a data set received over
  a Deflated context alike. Both now inflate it twice, first only counting:
  past the limit it is refused having held nothing, and within it it is held
  once at its size. A source that cannot seek grows its buffer no further
  than the limit.
- **A File Meta Information Group Length too small ends the header no
  sooner.** The rest of group 0002, the Transfer Syntax UID with it, was
  read into the data set, and a big endian data set was lost with no error.
  The header is every element of group 0002 that follows, with a warning
  for those past the stated length, as pydicom reads it; a deflated data
  set, and a source that cannot seek, still end it at the stated length.
- **A Transfer Syntax UID padded with a space names its syntax.** PS3.5
  6.2 pads a UID with a NUL; one padded with a space named no syntax, so a
  big endian data set was read as little endian and lost with no error. The
  meta group's UIDs are read without trailing spaces, as pydicom and dcmdump
  read them.
- **A request that names no SOP class is refused.** A C-FIND, C-ECHO or
  any other request without its Affected (or Requested) SOP Class UID,
  which PS3.7 makes mandatory, was served as if it named its context's
  class; it is now answered 0122H and the handler is not asked.
- **Presentation-context IDs are checked.** A context proposed under an
  even ID is refused no-reason (PS3.8 9.3.2.2), and a request proposing two
  contexts under one ID is aborted, invalid-PDU-parameter. Both were
  accepted, and the second of two contexts with one ID took the first's
  place.
- **Connections that send nothing no longer fill an SCP.** A connection
  took one of `MaxAssociations` slots when it was accepted, so as many idle
  sockets, renewed every ARTIM, kept every caller out with
  local-limit-exceeded. A connection now counts once its A-ASSOCIATE-RQ has
  arrived; until then it waits with at most 256 others, 64 from one address,
  and past that is closed unanswered.
- **A DICOMweb search says how many results remain.** A search cut by its
  `limit` left the rest unmentioned; one cut by the server's maximum sent a
  Warning in other words. Both now send `Warning: 299 ... "There are N
  additional results that can be requested"`, as PS3.18 8.3.4.4 (2026e)
  words it.
- **A command where a data set was announced aborts the association at
  once.** An SCP that read a command in place of the data set its request
  announced dropped both and waited for the DIMSE timeout (60 s) to end the
  association. It now aborts with unexpected-PDU-parameter (PS3.8 9.3.5),
  for C-STORE, C-FIND, C-MOVE, C-GET and the N-services alike.
- **A Move Destination with leading spaces is the AE it names.** `" WS01"`
  was answered A801, Move Destination Unknown, while `"WS01"` was moved;
  leading and trailing spaces of an AE are not significant (PS3.5 Table
  6.2-1). The Move Originator AE title is read the same way.
- **An SCP keeps the role it agreed.** A requestor that proposed a storage
  class as SCP alone, and was agreed so, could still store on its context
  when no access policy was set. Such a C-STORE is now answered 0124H
  (PS3.7 D.3.3.4).
- **An SCP performing one operation at a time agrees a window of 1.** It
  echoed the asynchronous operations window a requestor offered (5/5, or
  0/0 for unlimited), which told the requestor it could have several
  operations outstanding while they waited unread, a C-CANCEL behind the
  operation it named (PS3.7 D.3.3.3).
- **An SCP rejects an association request in another protocol.** An
  A-ASSOCIATE-RQ whose Protocol-version lacks bit 0 is rejected
  protocol-version-not-supported (PS3.8 9.3.2), and one naming an
  application context other than DICOM's, or none,
  application-context-name-not-supported (Table 9-21). Both were accepted.
  A name padded with trailing NULs or spaces is still taken as DICOM's.
- **`VRInfo.SupportsVM` is true for AE, AS, AT, LO, SH and UC.** They hold
  several values (Retrieve AE Title, Other Patient IDs, Frame Increment
  Pointer), as PS3.5 6.4 allows every VR but LT, ST, UT, UR, SQ and the
  one-valued binary VRs; the table said they could not.
- **A dummy for a value left in the file is not empty.** `go-dicom
  anonymize` leaves a binary value over 1 MiB in the input file, and the
  dummy (D) read it as no value and wrote it empty, so a large encapsulated
  PDF's Encapsulated Document (0042,0011), Type 1, came out with zero
  length. Such a value now gets its dummy, as PS3.15 Table E.1-1a asks ("a
  non-zero length value"). Nothing of it leaked before.
- **The Basic Profile says the dates were removed.** With no date option,
  an input's Longitudinal Temporal Information Modified (0028,0303) was
  kept, so UNMODIFIED stayed while the dates were gone. It is now REMOVED
  when present (PS3.3 C.7.6.1).
- **`ScrubKnownIdentifiers` finds a possessive and a name written without
  spaces.** "Smith's" was read as the word SMITHS and kept; a Chinese,
  Japanese or Korean name runs into the text around it (山田太郎, 홍길동) and
  was kept whole, and a one-character family name (홍, 王) was never
  collected, so `-clean-text scrub` left 홍길동 in a Study Description while
  emptying Patient's Name. A word ending in 's now matches its name, and a
  name in Han, Kana or Hangul is matched as its run of characters.
- **A GBK or GB18030 character ending in 0x5C is not split.** `Dataset.Values`
  and the validator split raw bytes at every backslash, so under GBK a name
  holding 誠 (D5 5C) was counted as two values, reported as a Value
  Multiplicity error, and `Values` returned half a character. Only a
  backslash that is a character of its own is a delimiter (PS3.5 6.1.3).
- **A Latin character under a declaration that starts with the default
  repertoire gets its escape.** With (0008,0005) `\ISO 2022 IR 100` or
  `ISO 2022 IR 6\ISO 2022 IR 100`, the default repertoire was taken as
  ISO-8859-1, so "Müller" was written as a bare 0xFC with no `ESC - A`, in
  a G1 no set had been designated into, which DCMTK refuses to read. The
  file writer wrote such values, and `anonymize` turned a valid input with
  the escape into an output without it. The default repertoire as the first
  of several values is now ASCII alone, and `ConvertEncodings` names it
  `US-ASCII` there (it is still `ISO-8859-1` alone, and either is read as
  ISO-8859-1, so files that wrote the bare byte still read).
- **`Anonymizer.AnonymizeFileMeta` clears the AE titles.** It changed only
  the Media Storage SOP Instance UID, so a file written the way the package
  documentation showed kept the Source, Sending and Receiving AE titles,
  Private Information and the preamble of the original, which PS3.15 E.1.1
  says shall be replaced. It now clears the AE titles; `Anonymizer.FileMeta`
  gives a meta with all of it left out, and the documentation uses it. The
  `anonymize` command was not affected.
- **De-identification protects the references Table E.1-1 does not list,
  and removes group 0004.** PS3.15 E.1.1 asks, over and above the table,
  that "all references to other SOP Instances" be protected and that every
  element of group 0004 be removed from anything but a DICOMDIR. An
  attribute the table does not list was kept, so Multi-frame Source SOP
  Instance UID (0008,1167), SOP Instance UID of Concatenation Source
  (0020,0242), the Volume, Table, Target and Equipment Frame of Reference
  UIDs and others kept the original UIDs, and Referenced File ID
  (0004,1500) kept a file path. Such a UID is now remapped (U) unless Retain
  UIDs is selected or the value is one the standard registers; a UID that
  names a definition (a class, transfer syntax, coding scheme, template) is
  kept; group 0004 is removed from anything but a DICOMDIR.
- **A Photometric Interpretation with a leading space is recognized.** The
  pixel description trimmed only the end of CS and IS values, so an image
  whose (0028,0004) read " MONOCHROME1" was drawn uninverted, white for
  black, though a leading space is not significant (PS3.5 6.2). Both ends
  are trimmed now.
- **`convert --format nifti` places the image where it is.** It wrote
  DICOM's LPS position into NIfTI's RAS affine with no rotation, so every
  image came out mirrored left to right and front to back, and a non-axial
  one turned; it read only top-level attributes, so an Enhanced image had
  spacing 1, position 0 and no rescale, and an RT Dose was stacked 1 mm
  apart with Dose Grid Scaling dropped. It now places the voxels as
  `volume.Assemble` does (every voxel of CT_small and of an oblique Enhanced
  CT where dcm2niix puts it, an RT Dose where PS3.3 C.8.8.3.2 does), with the
  rescale, per frame if need be, and refuses what one affine cannot place.
  The qform of a sheared grid (a gantry-tilted CT) from `seg` and
  `rtstruct export` is left out, as it was not a rotation and disagreed with
  the sform.
- **`volume.Assemble` places the frames of an RT Dose.** A multi-frame
  image with no functional groups gives one Image Position (Patient) for
  all its frames, and was assembled without error as one slice. Its frames
  are now placed by Grid Frame Offset Vector (PS3.3 C.8.8.3.2), and such an
  image without one is refused with KindMissingGeometry.
- **A JPEG-LS frame with a mapping table decodes to the table's values.**
  The decoder skipped LSE segments of types 2 and 3 (T.87 C.2.4.1.2) and the
  scan's table selector, so such a frame decoded to its indices. Tables of one-
  and two-byte entries are now applied; wider entries, and a scan with a point
  transform, which was decoded unscaled, are refused with an error that names
  them.
- **JPEG Lossless with a point transform decodes to the right values.** A
  frame of `.57` coded with a point transform Pt above 0 decoded with every
  sample 2^Pt times too small, and no error: the decoder used Pt for the
  first prediction and never shifted the samples back (T.81 H.1.1). A frame
  dcmcjpeg codes with `+pt 2` now decodes as dcmdjpeg decodes it.
- **The release binaries are built with Go 1.26.12.** govulncheck under Go
  1.26.11 reported GO-2026-7049, GO-2026-7051 and GO-2026-7052 in
  `net/http`, reachable from the `dicomweb` client and the WebSocket dial,
  all fixed in Go 1.26.12. The toolchain in `go.mod`, the scan and the
  release build now name it. `go.mod` still says `go 1.25.0`: a program
  using the module builds it with its own Go and should take that Go's
  latest patch release.
- Encapsulating Pixel Data no longer writes into the caller's memory:
  `compress.FragmentFrame`, `compress.EncapsulateFrames` and
  `compress.EncapsulateExtended` padded an odd-length frame by appending to
  the caller's slice, which overwrote the byte after it when the slice had
  spare capacity. `EncapsulateFrames` now splits each frame once and writes
  the value in one allocation (output unchanged), and the compressing
  encoders use it rather than a second copy of their own.
- The PS3.15 Table E.1-1 view (`anonymize`) names 24 attributes without the
  zero width spaces the standard's text carries ("GPS Latitude Ref", not
  "GPS Latitude\u200b Ref"). No tag, action or column changed, and the
  edition is still 2026d; a checksum taken over the names changes.
- `sr.WriteContentTree` writes Referenced Waveform Channels (0040,A0B0) of a
  WAVEFORM item in the item of its Referenced SOP Sequence, where the Waveform
  Reference Macro puts it (PS3.3 Table C.18.5-1), moving it there from the
  content item; a reader of the standard found no channels. The waveform
  annotation reader takes it from there, and from the content item for
  documents written before.
- An empty item (length 0) that ends a defined-length sequence is read as an
  item, as DCMTK and pydicom read it; it was dropped with a warning, so a
  Legacy Converted image's empty Frame Content items read as a Type 1
  sequence with no item, and preserve mode wrote the sequence without them.
- The repeating groups (50xx), (60xx) and (7Fxx) are even groups from xx00
  to xx1E (PS3.5 7.6). They also matched odd groups, so the private creator
  (7FE1,0010) was named "Variable Pixel Data" and, in an Implicit VR file,
  read as OW instead of the LO it is.
- Two goroutines listing the private vendors at once raced on the list's
  cache.
- `DataElement.ToJSON` writes the Value of a PN held as text (`[]byte`,
  `string` or `[]string`), as pydicom's `to_json_dict` does, and keys an
  element whose tag was given as a number by that tag, not "00000000".
- `SCU.NDelete` read its response with both decode errors thrown away and
  no check of the message ID or command field, so a reply it could not
  decode, or one to another request, came back as Success. It now reads it
  as the other N-services do, and reports such a reply as an error.
- `go-dicom wado -metadata` prints the JSON the server sent, BulkDataURIs
  included. It re-encoded the metadata and dropped them.
- `Dataset.SaveJSON` writes PS3.18 DICOM JSON. It returned "not fully
  implemented". `Dataset.ToJSON` writes US, SS, UL, SL, FL, FD, SV and UV as
  numbers, not as their raw bytes in a string, and `FromJSON` reads them
  back to the same bytes.
- `uid.IsCompressed` is true for JPEG 2000 Part 2 (`.92`, `.93`), JPEG XL
  (`.110` to `.112`), HTJ2K (`.201` to `.203`), the video syntaxes (`.100`
  to `.108` and their fragmentable forms), JPIP (`.94`, `.95`, `.204`,
  `.205`) and Deflated Image Frame Compression (`1.2.840.10008.1.2.1.99`),
  and `CompressedTransferSyntaxes` lists them, retired ones too.
  `uid.IsLossless` is true for `.110`, `.201`, `.202`, `.98` and
  `1.2.840.10008.1.2.1.99`, and false for `.111`, JPIP, video and the
  document encodings. `uid.SupportsMultipleFrames` is false for a UID that
  is not a transfer syntax, for JPIP, the RTV flows and the MIME and XML
  encodings. `compress.IsCompressed` is false for `.98`, SMPTE ST 2110-20
  and -30, RFC 2557, XML and Papyrus 3, and `compress.IsEncapsulated` is
  false for Papyrus 3, which is native. All of them now answer from one
  table, `uid.TransferSyntaxFacts` (PS3.5).
- `fileutil.GetTransferSyntaxSupport` names the codec a syntax needs: JPEG-LS,
  JPEG 2000, HTJ2K, JPEG XL and the deflated syntaxes were reported
  uncompressed, and `.57` and `.70` as plain JPEG.
- `Dataset.ToJSON` and `FromJSON` carry OV and UN as base64 InlineBinary
  (PS3.18 F.2.7), and `MarshalJSON` writes OV so; UR is text everywhere.
  `go-dicom convert --format json` shows an OV or UN value as `<n bytes>`.
- `valuerep.ParseTime` takes a fraction of 1 to 6 digits (PS3.5 Table
  6.2-1). `ValidateVRLength` counts characters, not bytes, for LO, LT, PN,
  SH and ST, checks each value of a multi-valued element (PN each component
  group), accepts a multi-valued US, SS, UL, SL, FL, FD, AT, SV or UV, and
  refuses a length that is not a whole number of values. DA and DT refuse
  day 00, a day past the end of its month (29 February of a common year
  among them) and a UTC offset outside -1200 to +1400; only the explicit
  validation calls refuse, and reading and writing never do. `GetPadByte`
  is NUL for UI, a space for LT and NUL for OW.
- `validate` reports a SOP Class UID with a leading space as an Error on
  (0008,0016), and still chooses the IOD and checks against it.
- `volume` reads values held as any Go type; a value that does not fit its
  VR reads as absent.
- Group lengths are written with the length of the group as written: the
  (7FE0,0000) of encapsulated Pixel Data was 8 bytes short, leaving out the
  Sequence Delimitation Item.
- `values.EncodeValue` accepts OV, where it returned "unsupported VR: OV".
  The STOW-RS response reads values held as `[]string`, which it read as
  empty.
- `filewriter.Write`, `WriteFile` and preserve mode write a Pixel Data held as
  a plain value under a transfer syntax PS3.6 does not define as native, where
  they wrote an undefined-length element no reader could parse.
- `multiframe.ToClassic` no longer trusts Number of Frames: it refuses an
  instance whose images would copy more than the larger of a million
  elements and one for every 16 bytes of Pixel Data (a 200 kB file declaring
  a hundred thousand frames took 3.4 GB), and an empty Per-Frame Functional
  Groups Sequence no longer panics. `Dataset.PixelArray` checks Number of
  Frames against the Pixel Data before it allocates (a count of a billion
  was a 24 GB allocation, a larger one a panic).
- A DICOM JSON or XML element whose VR PS3.5 6.2 does not define ("ZZ", "0")
  is read as UN with its bytes and a warning, and the writer writes UN for
  any such VR; a valued one was written under the undefined VR, which no
  reader can parse.
- `go-dicom diff` compares the repeated occurrences of a tag, inside items at
  any depth, and decodes their text by the character set of their own data
  set.
- The waveform writer (`Dataset.AddWaveforms`) put Waveform Originality,
  the channel and sample counts, the sampling frequency and Waveform Data
  at tags of group 5400 where PS3.3 C.10.9 has none of them, and wrote no
  Channel Definition Sequence, so no other reader could read the result.
  It writes the Waveform Module now, through the one encoder
  (`dataelem.EncodeWaveformSequence`); items written by 1.12 are still read.
  Waveform Data of 32 and 64 bits is read, and in Explicit VR Big Endian is
  swapped by 16-bit words as OW is (PS3.5 7.3), as DCMTK writes it.
- Text re-encoded into another set is padded once: "Hôpital " read from a
  Latin-1 file was written as "Hôpital" and two spaces in UTF-8.
- `matching.MatchWildcard`'s documentation gives its worst case, O(pattern x
  value) steps.
- Encapsulated Pixel Data inside an item, an Icon Image Sequence (0088,0200)
  of a JPEG file above all, is written encapsulated; since 1.12.1 it was
  written as a defined-length OB holding the fragments' bytes.
- A group length is the length of the group as written: a PreSerialization
  hook that dropped or changed an element left a group length describing
  the group as given. Measuring it no longer reads a value that is not in
  memory twice.
- An element of group FFFE inside an item is written as the reader reads it,
  a tag and a 4-byte length with no VR; read back, the VR written was taken
  for its length.
- An element read with undefined length whose value holds no items is
  written with the length of what it holds; only a value of items is
  written with undefined length (PS3.5 7.1.2, 7.5).
- Papyrus 3 Implicit VR Little Endian (1.2.840.10008.1.20) is implicit: the
  writer wrote such a file explicit under a meta naming an implicit syntax.
- A data set whose encoding has to be sniffed, and whose first element reads
  the same in both byte orders, such as (0000,0000), is read in the byte
  order the next element shows; a big-endian file was read as little
  endian.
- The ISO_IR 192 declaration the reader adds for text it had to guess is
  added only for text the data set keeps, not for an element a repeated tag
  replaced.
- A DT offset from UTC is valid from -1200 to +1400 (PS3.5 Table 6.2-1);
  +1459 and -1259 passed.
- `anonymize` under Clean Structured Content (PS3.15 E.3.4) decides every
  value attribute a content item holds: a Text Value in an item with no
  Value Type, or in a NUM, CODE, CONTAINER or PNAME item, was kept, a name
  written there included. One the Value Type does not name is decided by
  its own kind, as the value of an unlisted content item.
- `anonymize` under Retain Safe Private with Clean Descriptors (PS3.15
  E.3.10, E.3.5) passes a kept private text through the TextCleaner, as
  `Explain` said it did; it was kept as it was.
- `Anonymizer.AnonymizeFileMeta` gives Media Storage SOP Instance UID what
  the decision for SOP Instance UID (0008,0018) makes of it, a custom
  action or template included, so the two agree (PS3.10 7.1); it looked at
  Retain UIDs alone.
- UPS (PS3.4 CC.2.5.3, CC.2.6.2): N-CREATE is accepted only for a SCHEDULED
  step (C309 otherwise, Table CC.2.5-4); an N-SET of a SCHEDULED step
  without a Transaction UID is accepted; an N-GET never returns the
  Transaction UID.
- Query/Retrieve extended negotiation is answered in no more bytes than were
  proposed.
- A read's interruption can no longer reach the read after it on the same
  connection; a wait stopped by its context's deadline is reported as
  stopped.
- `dataset.CodeItem` puts the value in Code Value, Long Code Value or URN
  Code Value as PS3.3 8.8 says, and counts the 16 characters of a Code Value
  as characters, not bytes.
- The SR reader no longer panics on a short Instance Creation Time.
- `multiframe`: a converted instance's Contributing Equipment item has the
  Purpose of Reference PS3.4 C.3.5 names, (109106, DCM, "Enhanced
  Multi-frame Conversion Equipment"), and its Contribution Descriptions, not
  (109103) "Modifying Equipment".
- A UPS event receiver that holds to roles (dcm4che) refused every context of
  an SCP's event association, which carried no role selection.
- A data race between `serve` setting `SCPConfig.Events` and a UPS event, a
  deferred storage commitment result or a C-MOVE sub-operation reading it.
- `Dataset.ConvertColorSpace` panicked on every image with pixels, in all
  four directions (it indexed a row of Columns×3 bytes by c×3); it converts
  now, RGB to YCbCr rounded as T.871 says where it truncated, and HSV to RGB
  gives the right middle component.
- DICOMDIR records copy numeric keys as they are: SPECTROSCOPY Rows,
  Columns, Data Point Rows and Data Point Columns and HANGING PROTOCOL
  Number of Priors Referenced were trimmed and space-padded as text.
- A data set forwarded with an element of group FFFE was refused by
  `DecodeDataset`: such an element is written without a VR.
- The DICOMweb server answers 406, not 500, for pixel data larger than the
  platform can address.

## [1.12.1] - 2026-12-04

A patch release: the documentation now says what the code does, and the bugs
a review of it found are fixed. Nothing exported is removed or renamed, and
one field is added; settings and helpers that do nothing are marked
`Deprecated:` and kept. The behavior changes a program could notice are
listed under Changed. Nothing in the format of `show --json` changes.

### Added
- **`EncoderParams.AllowFurtherLoss`** lets `PixelEncoder.EncodeInPlace`
  code lossily again pixels that are lossy already, for a caller that means
  the second loss: burned-in text blanked (PS3.15 E.1) and the image coded
  again in its own syntax. Lossy Image Compression stays `01`, and the new
  coding's ratio and method follow the earlier ones (PS3.3 C.7.6.1.1.5).
- **`-bind`** on `echoscp`, `storescp`, `qrscp` and `wlmscp` names the
  address the server listens on (IPv4 or IPv6). Without it they listen on
  every interface, as before.
- **`storescu` sends the DICOM files of a directory**, subdirectories
  included, passing over anything else (a DICOMDIR among them).
- **Search engines and AI tools on the documentation site:** every page has
  a description, doc pages carry structured data (TechArticle and
  breadcrumbs) and a `text/markdown` alternate link to their Markdown copy,
  and `llms.txt` and `llms-full.txt` link with absolute addresses.

### Changed
- **`SetValue`, `SetValueByKeyword` and `SetStringByKeyword`** create an
  absent element with the dictionary VR instead of OB. A tag the dictionary
  does not know is still OB; an existing element keeps its VR.
- **Character sets.** `EncodeString` and `DecodeBytes` accept the Specific
  Character Set defined terms ("ISO_IR 100"), not only Go encoding names.
  Bytes a character set cannot decode, which became U+FFFD without a word,
  now log a warning under WARN (the value is read as before) and are an
  error under RAISE, as CONFORMANCE §6 said.
- **Kanji under `ISO 2022 IR 13\ISO 2022 IR 87`** is written as JIS X 0208
  in an `ESC $ B` run, returning to JIS X 0201 Roman after it (PS3.5 H.3.1),
  instead of as Shift_JIS, which only go-dicom read back. pydicom reads the
  new bytes.
- **`uid.IsValid`** refuses a component with a leading zero and a UID over
  64 characters (PS3.5 9.1). `fileutil.ValidateUIDForPath` still accepts a
  leading zero, so such instances are still stored.
- **`valuerep.ParsePersonName`** splits the component groups on "=" (it
  split on "^", so "Smith^John" had an Ideographic "John").
  `DataElement.ParsePersonName` parses a value held as bytes instead of
  returning nil.
- **`ConvertValue`** returns every value of a multi-valued FD, FL, SL, SS,
  UL or US element as a `[]float64`, `[]int64` or `[]uint64`; a single value
  is still the scalar it was.
- **`GetDatasetInfo`** trims the space or NUL padding from its string
  fields ("CT", not "CT ").
- **Lossy pixels are not coded lossily again** outside `Transcode`:
  `compress`, the lossy `Compress...InPlace` methods and
  `PixelEncoder.EncodeInPlace` refuse such pixel data with
  `ErrLossyNotAllowed`, as `Transcode` already did, unless
  `EncoderParams.AllowFurtherLoss` is set. Lossless coding of them is
  unchanged.
- **`convert`** writes gzip (`--compress` wrote zlib, which no NIfTI tool
  opens as `.nii.gz`), writes a name ending in `.gz` gzipped, and without
  `--format` takes the format from the output's extension (`.json`, `.csv`,
  `.nii`, `.png`, `.jpg`, `.xml`); any other name is JSON, as before.
- **Hooks.** `FilteringHookFunc` returns nil with no error when its
  predicate is false, as documented. Hooks registered with
  `DCMFileWriter.RegisterHook` now run (they were stored and never called);
  a writer with no hooks writes the same bytes.
- **`GetWindowingParameters`** reads Window Center and Width as DS: the
  first of several values, a fraction rounded. A decimal or multi-valued
  window used to be ignored in favor of the default; a data set with no
  window still gets Center 40, Width 400.
- **`IsCompressionSupported` and `SupportedCompressions`** list every syntax
  the library writes, not only native and RLE.
- **`movescu`** prints how many instances were moved, or that nothing
  matched, instead of "C-MOVE completed successfully" for both.
- **`findscu`** asks for Series Instance UID at SERIES level and for it and
  SOP Instance UID at IMAGE level, so dcmtk's dcmqrscp answers IMAGE queries.
- **`getscu`** proposes the C-GET storage classes (`DefaultGetContexts`)
  with the SCP role, so a study holding an SR or Key Object Selection is
  retrieved.
- **Association rejections** keep their numbers and add names:
  "result=1, source=1, reason=7 (rejected-permanent, service-user:
  called-AE-title-not-recognized)".
- **Log levels.** A handler's chosen refusal, an unimplemented service and
  a refused TLS handshake log at WARN, not ERROR; a server stopped with an
  association open no longer logs an ERROR.
- **DICOMweb.** A search with `includefield=all` asks the archive for the
  Study Root keys and common series and image attributes; WADO-RS metadata
  leaves out Data Set Trailing Padding.

### Deprecated
- In `config`, the 15 settings nothing reads, their methods, the pixel data
  handler registry, and `dataelem.ShouldUseNoneAsEmptyTextVR` and
  `ShouldApplyJ2KCorrections`. Their defaults are unchanged.
- `GlobalHooks` and the raw element callbacks, which nothing calls;
  `JPEG2000DecoderSkeleton`; the jpeg2000 helpers exported only for tests.

### Fixed
- **Data races** on the global logger: `SetLogger` and `SetDebug` write
  under a lock, and the library reads the logger through `GetLogger`.
- **N-service requests** (`NEventReport`, `NSet`, `NAction`, `NCreate`,
  `NDelete`) return an error for a data set or command they cannot encode,
  instead of sending an empty one.
- **UPS N-GET** returns only the attributes named in its Attribute
  Identifier List.
- **C-GET sub-operations** go on the context of the instance's own syntax,
  or an uncompressed one, when the requestor has several accepted for its
  class. The choice was random, so an uncompressed instance was sometimes
  put on a lossy JPEG 2000 context it could not be coded in, and the C-GET
  failed with A702.
- **Waveforms** read from a file: `GetWaveforms` reads the Waveform
  Module's attributes, and channel labels and units come from the file.
- **`show file::Sequence`** prints the sequence's items.
- **`qrscp`'s banner** lists Storage Commitment; **`stow`** says an
  instance refused under `-study` may be of another study; **`sr`** names
  every storage class.
- **`NewCharacterSet`** describes the set it applied (an unknown term was
  described as ISO 2022 IR 100).

### Documentation
- The package docs of `dataset`, `dataelem`, `filebase`, `filewriter`,
  `compress`, `config`, `anonymize`, `network` and `waveforms` match the
  API; examples that did not compile are fixed.
- `Store`, `StoreStream`, `Move` and `Get` say exactly what each returns for
  a warning status (unchanged).
- The SCU commands' help says `-aec` must name the peer, and every example
  gives it. `validate`, `tag-doc`, `decompress`, `compress` and `sr` help
  corrected.
- CONFORMANCE.md has one §2.2, listing every class the SCP accepts, and
  describes the text and UPS fixes above.

## [1.12.0] - 2026-12-04

Every pixel syntax but video now decodes, and the library writes JPEG 2000
Part 2 and JPEG XL Lossless. Most of this release answers what a server
built on the library asked for: transcoding, stored retrievals, streamed
sends and searches, typed refusals and statuses. Nothing is removed or
renamed; for programs using the library there are additions only, and the
behavior changes are listed under Changed.

- **JPEG 2000 Part 2 and JPEG XL decode, in pure Go.** Part 2's multiple
  component transformations (`.92`, `.93`), packed packet headers in any
  JPEG 2000 stream, and JPEG XL in Modular and VarDCT mode, recompressed
  JPEG (`.111`) included. `.92`, `.93` and `.110` are also written, and
  HTJ2K gains an encoder. What JPEG XL still lacks (splines, blended frames,
  floating point samples, HLG) is refused with `dataset.ErrUndecodedSyntax`.
- **Transcoding in one place.** `Dataset.Transcode`, `network.TranscodeStream`,
  `dicomweb.ChooseInstances`, and `StoreStream` falling back to transcoding
  for a peer that does not take the stored syntax. A send never re-codes
  pixels that are already lossy.
- **For servers built on the library.** Retrieval from stored bytes with a
  plan, outcomes per instance and final responses by PS3.4; statuses a
  handler chooses; several operations of one association at once; contexts
  narrowed per caller; outbound associations the caller resolves; a write
  bound per PDU; a listener the caller made; the MPPS state machine
  (`MPPSHandler`); storage commitment reported later on its own association.
- **Clients that report and stream.** SCU operations return their statuses
  and counts and can be canceled; `SCU.StoreStream` and
  `dicomweb.Client.StoreStream` send what is not in memory; QIDO-RS searches
  stream; DICOMweb responses have a typed bound.
- **Reading.** `ReadOptions.Visit` reads a header element by element; the
  Native DICOM Model (PS3.19) is read and written; Deflated Image Frame
  Compression is read; typed reader errors with fixed text; truncation,
  overruns and repeated elements are reported, not guessed past.
- **`validate`** evaluates conditions joined by "and", checks overlay groups,
  and covers 173 SOP classes from the 2026d tables; it agrees with dciodvfy
  on the 102 errors both report on pydicom's files.
- **Documentation site** at <https://go-dicom.shadid.dev/>: guides, a page
  for every command and package, and pages for readers coming from DCMTK and
  pydicom.
- **De-identification.** PS3.15 Tables E.1-1 and E.3.10-1 as data, the
  method record exported, text hidden in a JPEG stream found and removed,
  and redaction over every decodable syntax, holding a frame at a time.

Nothing in the format of `show --json` changes: `schemaVersion` is still 1.

### Added
- **`Dataset.FromDICOMJSONWithContext` and `FromDICOMJSONStringWithContext`**
  read DICOM JSON logging their warnings (a retired attribute, an element
  dropped for a null among binary numbers) to the logger the context carries
  (`config.WithLogger`) instead of `config.Logger`, as file reads with a
  logger already do. A server reading stored JSON in bulk can route those
  warnings or discard them. `dicomweb.Client.SearchEach` passes its context.
- **Lossy JPEG XL decodes**, in pure Go: `compress/jpegxl` now decodes
  frames in VarDCT mode, which lossy `.112` and the pixel decode of a
  recompressed JPEG (`.111`) use, with the frame pipeline still images need
  (chroma from luma, LF smoothing, chroma upsampling, Gaborish, the
  edge-preserving filter, upsampling, photon noise, LF frames, and the XYB
  and YCbCr color transforms). Checked against libjxl's `djxl` on 20
  committed files from `cjxl`: within one level at 8 bits and four at 16.
  Rendering, the samples, `decompress`, redaction, transcoding and DICOMweb
  frames all decode such frames now; what is still not decoded (splines,
  blended frames, floating point samples, HLG) is refused as before with
  `dataset.ErrUndecodedSyntax`.
- **`compress.EncodeJPEGBaselineGray`** writes a grayscale JPEG Baseline image
  to an `io.Writer`, reading its rows in order from a callback, so a picture
  drawn a band at a time is never held whole. Its bytes are those of
  `EncodeJPEGBaseline` with one component.
- **`validate` evaluates conditions of clauses joined by "and":** "Required if
  Patient Identity Removed (0012,0062) is present and has a Value of YES and
  De-identification Method (0012,0063) is not present" and 21 more attribute
  conditions, and three of Functional Group Macros, were prose and reported as
  not checked; each clause is one of the forms already read, and
  `validate.Condition.And` holds the clauses after the first. Found by comparing
  with dciodvfy on pydicom's test files.
- **`validate` covers nine more Storage SOP classes,** 173 in all: the tables
  regenerated from the 2026d XML NEMA publishes now include the Acquisition
  Context, Simplified Adult Echo, Patient Radiation Dose, Planned and Performed
  Imaging Agent Administration, Enhanced X-Ray Radiation Dose and Waveform
  Annotation SR IODs and the two Planar MPR Volumetric Presentation States.

- **JPEG XL pixel data decodes**, in pure Go (`compress/jpegxl`, ISO/IEC
  18181-1 and -2): frames in Modular mode, the mode JPEG XL Lossless
  (`.110`) is coded in, and `.111` and `.112` frames coded that way, checked
  sample for sample against libjxl's `djxl` on files from `cjxl -d 0` at
  every effort. Rendering, the samples, `decompress`, redaction, transcoding,
  sends to a peer that needs another syntax and DICOMweb frames all decode
  it. A frame using a feature the decoder leaves out is refused by an error
  that is `dataset.ErrUndecodedSyntax` and wraps the new
  `compress.ErrJPEGXLNotDecoded`, and is still carried and served as
  stored. New: `compress.JPEG_XL`, `compress.JPEGXLDecompressor`, and the
  constants `compress.JPEGXLLossless`, `JPEGXLJPEGRecompression` and
  `JPEGXL`.
- **JPEG XL Lossless is written**, in pure Go: `jpegxl.EncodeLossless` codes
  gray or RGB samples of 1 to 16 bits as a bare codestream in Modular mode
  (YCoCg for RGB, the gradient predictor, prefix codes, runs as LZ77
  copies, group by group past 256 by 256), which libjxl's `djxl` decodes to
  the samples given. `compress.EncodeJPEGXLLossless` takes a native frame,
  and `Dataset.CompressJPEGXLLosslessInPlace` a data set of 8 or 16 bits
  allocated, signed images as their Bits Stored bit patterns. It is in
  `dataset.PixelEncoders`, so a send to a peer that accepts only `.110`,
  `go-dicom compress -syntax jxl` (or `jpeg-xl`, `jpegxl`, the UID) and the
  DICOMweb server, for `image/jxl` frames and `.110` instances, write it.
  Files come out about the size of JPEG-LS's and of `cjxl -d 0 -e 1`'s.
- **One instance transcoder:** `Dataset.Transcode(target, TranscodeOptions)`
  changes an instance's transfer syntax: between native syntaxes, decoding,
  and coding losslessly, or lossily when `TranscodeOptions` allows it, with
  `ErrNoEncoder`, `ErrUndecodedSyntax` and the new `dataset.ErrLossyNotAllowed`
  as its refusals. The network's sends call it, so the two cannot drift.
  `network.TranscodeStream` does the same for a bare data set.
- **`dicomweb.ChooseInstances`** picks the syntax an instance of a WADO-RS
  retrieve is sent in (PS3.18 8.7.3.5), and the server now transcodes an
  instance losslessly into a syntax it is not held in.
- **`StoreStream` falls back to transcoding** when asked
  (`StoreStreamRequest.Transcode`, `MaxBytes`, `ErrStoreStreamTooLarge`),
  `SCU.StoreStreamWithResponse` says the syntax sent, and
  `network.StoreStreamContexts` proposes contexts for stored instances.
- **`fileset.Builder`** writes a DICOMDIR from headers alone (about 720 bytes
  an instance), through the same code as `WriteDICOMDIR`, whose output is
  unchanged; typed refusals at `Add`. `ReadDICOMDIRWithOptions` with
  `MaxRecords`, and `Record.HasValidFileID`.
- **`sr.ReadKeyObjectSelection`** reads a Key Object Selection Document, with
  the CID 7010 titles as constants, `IsRejection` and `IsRejectionWithdrawal`.
- **`DecodedPixelSize` and `DecodedFrameSize`** from the header alone,
  `ErrPixelSizeOverflow` and `ErrNoPixelDescription`.
- **JPEG 2000 Part 2 Multi-component (`.92`, `.93`) decodes and encodes.**
  The decoder reads Part 2's Rsiz and CAP, the CBD, MCT, MCC and MCO
  segments, and applies the multiple component transformations of Annex J:
  dependency and decorrelation transforms, reversible and irreversible, and
  the 5/3 and 9/7 wavelet across components, in the stages MCO orders, for
  the image or a tile. Every other Part 2 extension is refused by name, as
  PS3.5 A.4.4 allows none. A multi-frame image held as one codestream whose
  components are its frames decodes too (`JPEG2000Decompressor.DecompressVolume`).
  `Dataset.CompressJPEG2000Part2LosslessInPlace` and
  `CompressJPEG2000Part2InPlace` (with `compress.EncodeJPEG2000Part2Lossless`,
  `EncodeJPEG2000Part2` and the `Part2` option of `jpeg2000.EncodeOptions`
  and `LossyOptions`) write a frame a codestream, with Part 1's tools under
  Part 2's Rsiz: an Annex J transform gains nothing on one or three
  components, and OpenJPEG and Apple's decoder read the frame only so. Both
  are in `dataset.PixelEncoders`, so a send, a transcode, `go-dicom compress
  -syntax jpeg2000-part2` and a DICOMweb frame asked for as `image/jpx`
  write them; `.93` only with a rate, and never from pixels already coded
  lossily. `compress.JPEG2000Part2MCLossless` and `JPEG2000Part2MC` name the
  syntaxes.
- **Packed packet headers (PPM, PPT) decode** (T.800 A.7.4, A.7.5), in any
  JPEG 2000 syntax, instead of being refused; `jpeg2000.TilePart.Headers`
  holds a tile-part's.

- **`ReadOptions.Visit` reads a header element by element:** it is shown each
  data element as it is read, at any depth, with the sequences and items it
  is inside (`Visit.Path`), and decides whether the parsed tree keeps it
  (`VisitKeep`, `VisitDiscard`). A discarded element gives back what it cost
  `MaxHeaderBytes`, so a header of a hundred thousand items is read within a
  1 MiB bound that refuses it whole. `ErrStopVisit` ends a read early without
  an error (`DICOMFile.Stopped`). A Visit that keeps everything reads the same
  tree as none, checked across pydicom's test files.

- **`MPPSHandler`** serves Modality Performed Procedure Step N-CREATE and
  N-SET over a pluggable `MPPSStore` (`MPPSMemoryStore` by default) and keeps
  the state machine of PS3.4 F.7.2: an N-CREATE must be IN PROGRESS (absent
  0120H, another value 0106H), a duplicate UID is 0111H, an N-SET to an
  unknown step 0112H, and one to a COMPLETED or DISCONTINUED step 0110H with
  Error ID A710. `OnCreate` and `OnSet` may refuse first. A default SCP
  accepts MPPS for an `MPPSHandler`. `SCU.CreateMPPS` and `SCU.SetMPPS`, and
  `StatusInvalidAttributeValue` (0106H).
- **UPS SCU helpers:** `SCU.ChangeUPSState`, `RequestUPSCancel`,
  `SubscribeUPS`, `SubscribeUPSFiltered`, `UnsubscribeUPS` and
  `SuspendGlobalUPSSubscription`, each on the SOP class that defines its
  action; `SCUConfig.OnUPSEvent`, `SCU.ReceiveUPSEvent` and
  `SCU.ServeUPSEvents` receive event reports on the subscriber's association
  and answer each. `UPSEventSCPStatusChange` (4) and `UPSEventAssigned` (5).
- **`upsscu -attrs`** asks N-GET for a list of attributes, and **`upsscu
  -watch UID|global`** subscribes and prints each event report.
- **`storescu -syntax`** sends in any transfer syntax the library writes, by
  the names `compress -syntax` takes or a UID, with `-quality`, `-near`,
  `-ratio`, `-psnr` and `-chroma`; an image the peer or the coder refuses in
  it is sent as it is. As with `-jpeg-quality` and transcoding on a send, a
  lossy copy keeps its SOP Instance UID.
- **Rendering converts color through ICC profiles** of the matrix and tone
  curve kind: `RenderOptions.ColorSpace` (`RenderSRGB`, `RenderAdobeRGB`,
  `RenderROMMRGB`, `RenderDisplayP3`) converts from the image's profile, or
  `RenderOptions.ICCProfile`, relative colorimetric and clipped. RGB and gray
  profiles, versions 2 and 4, curv and all five para curves; a profile built
  from lookup tables, or a malformed one, is an `*ICCProfileError`, and
  `errors.Is(err, ErrUnsupportedICCProfile)` for the first kind.
  `RenderColorSpace.ICCProfile` gives the destination profile to embed.
  DICOMweb rendered resources answer `iccprofile=srgb|adobergb|rommrgb|displayp3`
  by converting and embedding that profile (`Render.ColorSpace`), and
  `go-dicom convert --icc <space>` does the same.

- **SOP Class Extended Negotiation, typed for Query/Retrieve:**
  `ExtendedNegotiation.SOPClassExtended` proposes sub-items from an SCU, and
  `Association.AgreedSOPClassExtended` reads what was agreed on either side.
  `SCPConfig.AnswerSOPClassExtended` answers them as an SCP, and the outcome
  reaches the handler in `CFindRequest`, `CMoveRequest` and
  `CGetRequest.ExtendedNegotiation`. `QueryExtendedNegotiation` (the seven
  C-FIND fields of PS3.4 C.5.1.1) and `RetrieveExtendedNegotiation` (C-MOVE
  and C-GET) encode and decode them, and `AnswerQueryRetrieveNegotiation`
  agrees to what a handler supports. `qrscp` agrees to empty value and
  multiple value matching (`dcmstore.QueryNegotiation`). Checked against
  pynetdicom in both directions. Before, a sub-item was read and never
  answered, and an SCU could not propose one.
- **`qrscp -max-ops`** performs that many operations of one association at
  once (`SCPConfig.MaxOperationsPerformed`).

- **The Native DICOM Model (PS3.19 Annex A), read and written:**
  `dataset.ToDICOMXML`, `ToDICOMXMLWithOptions`, `WriteDICOMXML`,
  `FromDICOMXML` and `FromDICOMXMLWithOptions`, with `DICOMXMLOptions`,
  `DICOMXMLReadOptions` and `DICOMXMLBulkData`. Every VR, person name
  components, sequences, private creators, InlineBinary and BulkData (uri or
  uuid, fetched on read through a callback), text converted to UTF-8 from the
  Specific Character Set, and documents in an ISO-8859 XML encoding. On the
  command line, `go-dicom convert --format dicom-xml`, and `go-dicom create`
  from a `.xml` file (`-from xml`), with `-syntax` and `-bulk-dir` as for DICOM
  JSON.
- **`validate` checks overlay groups:** each even group 6000 to 601E against
  Overlay Plane, and against Multi-frame Overlay, Overlay Activation and the US
  overlay subtype when it uses them, its findings named by its own tag, such as
  (6002,0010). The "repeating groups not checked" finding is gone, and an odd,
  private 60xx group no longer counts as an overlay.

- **Deflated Image Frame Compression (`1.2.840.10008.1.2.8.1`) is read and
  written:** `compress.DeflateFrame` and `InflateFrame`,
  `Dataset.CompressDeflatedImageFrameInPlace`, a thirteenth entry in
  `dataset.PixelEncoders`, transcoding on a send, `uid` and `compress` names
  for it, and `go-dicom compress -syntax deflated-frame`. Lossless, for any
  image, 1-bit segmentations included; a frame is inflated to no more than one
  byte past its size.
- **JPEG Baseline with 4:2:2 chroma:** `NetworkConfig.JPEGChroma422`,
  `EncoderParams.JPEGChroma422` and `go-dicom compress -chroma 422` code a
  color image with its chroma halved across, described as YBR_FULL_422. Full
  chroma (YBR_FULL) stays the default.
- **Segmented palettes are rendered:** Segmented Palette Color Lookup Table
  Data (PS3.3 C.7.9.2) is expanded, discrete, linear and indirect segments
  alike, held to the descriptor's entries and a bound on segments visited.
  Rendering a PALETTE COLOR image with one used to be refused.

- **An SCP performs several operations of one association at once:**
  `SCPConfig.MaxOperationsPerformed` above one lowers the window of operations
  a requestor may invoke to it (PS3.7 D.3.3.3) and performs that many at once:
  C-ECHO, C-FIND, C-MOVE and the N-services concurrently, each answered as it
  finishes; a C-STORE beside them; a C-GET or storage commitment N-ACTION once
  those in flight have ended. A C-CANCEL reaches the operation it names. Each
  response goes out whole (PS3.8 9.3.1). The default, 0, keeps one at a time;
  above one, handlers must be safe for concurrent use.

- **The DICOMweb client retrieves frames, rendered pictures, thumbnails and
  bulk data:** `Client.RetrieveFrames` (with `FrameOptions`: uncompressed, as
  stored, or a compressed type such as `image/jpeg` or `image/jls`),
  `RetrieveRendered` (with `RenderedOptions`: media type, quality, window,
  viewport, ICC profile, annotation), `RetrieveThumbnail` and
  `RetrieveBulkData`. Each part is a `MediaPart` carrying its media type,
  transfer syntax and Content-Location. `RetrieveMetadataWithBulkData`
  returns metadata with every BulkDataURI value fetched and put back in its
  element, inside sequences too, so each data set is the whole instance.
  BulkDataURIs are fetched only from the service's own scheme, host and port,
  and all the values together are held to the response limit. Checked byte
  for byte against dicomweb-client 0.61.2.
- **An HTJ2K encoder.** High-Throughput JPEG 2000 (ITU-T T.814) is written in
  pure Go, in all three of its DICOM syntaxes. `.201` and `.202` are
  lossless and return every sample. `.202` is in RPCL order, with each
  resolution in a tile-part of its own and a TLM marker. `.203` is lossy, at
  a ratio or a PSNR. They are `Dataset.CompressHTJ2KLosslessInPlace`,
  `CompressHTJ2KLosslessRPCLInPlace` and `CompressHTJ2KInPlace`, and are in
  `dataset.PixelEncoders`. That table is what `compress -syntax htj2k`,
  `htj2k-rpcl` and `htj2k-lossy`, a send to a peer that accepts only HTJ2K,
  and a DICOMweb frame asked for as `image/jphc` all use. The codec
  functions are `compress.EncodeHTJ2KLossless` and `EncodeHTJ2K`, and the
  `HighThroughput` and `RPCL` fields of `jpeg2000.EncodeOptions` and
  `LossyOptions`. OpenJPEG decodes what it writes, exactly where lossless.
  Part 1 JPEG 2000 output is unchanged, byte for byte.
- **`dataset.ErrNoEncoder`.** `PixelEncoder.EncodeInPlace` returns an error
  that matches it through `errors.Is` when the library has no coder for the
  syntax. A caller can then tell "this syntax cannot be written" from a
  coding that failed. On a miss, `PixelEncoderFor` returns an encoder that
  carries the syntax, so the error names it. The text is unchanged.
- **Rendered and decoded frames for a caller's own routes.** `dicomweb.ParseRender`
  reads a rendered or thumbnail request (PS3.18 8.3.5) and refuses with a
  `*RequestError` that carries its HTTP status; `Render.Picture` cuts, fits and
  encodes one frame from the caller's own frame reader. `ChooseFrames` picks
  the form a frames request is answered in (PS3.18 8.7.3). The server uses the
  same code.
- **Streams on the client.** `Client.RetrieveStream` hands each WADO-RS part as
  a reader with a per-part bound (`ErrPartTooLarge`); `SCUConfig.OnCStoreStream`
  receives each C-GET sub-operation as a stream.
- **SCU operations that report.** `MoveWithSOPClass`, `GetWithSOPClass` and
  `FindEach` return the final status, counts, Failed SOP Instance UID List and
  Error Comment, call back on each pending response, give the message ID, and
  send a C-CANCEL on the operation's own context when the caller's context
  ends.
- **Retrieval from stored bytes.** `CMoveStoredSender` and `CGetStoredSender`
  give a plan and then items sent with `StoreStream` on a context of exactly
  the stored syntax, so a study of several classes and syntaxes moves whole.
  `StoreStreamRequest` carries Move Originator AE Title and Message ID.
- **Outbound associations resolved by the caller.** `SCPConfig.ResolveOutbound`
  gives the called and calling AE, dial function, TLS and timeouts for C-MOVE
  sub-associations and storage commitment results. `SCUConfig.DialFunc`.
- **Statuses a handler chooses.** `StatusError` (or any error with
  `DIMSEStatus()`) sets the final status and Error Comment of a C-FIND, C-MOVE
  or C-GET; a pending C-FIND match may be FF01. `WorklistStreamer` and
  `WorklistStreamHandler` stream worklist matches.
- **Contexts narrowed per caller.** `SCPConfig.NarrowAbstractSyntaxes` rejects
  the others with result 3 (PS3.8 9.3.3.2).
- **Query helpers.** `matching.CheckHierarchy` and `QueryLevel` check a Patient
  Root or Study Root identifier (A900 through `HierarchyError`);
  `Identifier.Keys` is a read-only view of a query's keys;
  `Options.CombinedDateTime` matches a date and time range pair as one range
  when combined datetime matching was negotiated (PS3.4 C.2.2.2.5.4).
- **A write bound per PDU.** `NetworkConfig.WriteTimeout` and
  `Transport.SetWriteTimeout`; a context's end, or `Close`, ends a write
  blocked on a peer that does not read.
- **Reading.** `ReadOptions.MaxHeaderBytes` bounds the whole parsed tree
  (`ErrHeaderTooLarge`); `ErrorKind` and `ReadErrorKind` give a read error's
  kind with a phrase holding no file bytes; `DICOMFile.Truncated` and
  `DeclaredCharacterSet`.
- **`charset.CharacterLength`** gives the bytes of the character a value
  begins with, as the package's decoder reads it, for any bytes, valid or
  not, so a long value can be cut into pieces that decode alone to the text
  of the whole.
- **`dataset.ErrUndecodedSyntax`** is what decoding, rendering, redacting
  or decompressing reports, through `errors.Is`, for pixel data this module
  carries and does not decode: a JPEG XL frame using a feature not decoded
  (splines, blended frames, floating point samples, HLG), and encapsulated
  pixel data in a syntax with no decoder (the video syntaxes).
  The text, naming the syntax, is unchanged.
  `dicomweb.RequestError` gains `Unwrap`, so a refusal still finds its cause.
- **WADO-RS serves JPEG XL frames as stored**, as `image/jxl` (PS3.18
  8.7.3.3.2); they had no media type and could only be refused.
- **What became of each instance of a stored retrieval.** `RetrieveItem.Done`
  is called once per item with a `RetrieveOutcome`: the peer's C-STORE status,
  or why there was none (`ErrRetrieveNoContext`,
  `ErrRetrieveDestinationUnavailable`, `ErrRetrieveCanceled`,
  `ErrRetrieveAssociationEnded`, or the error of opening, reading or sending
  the bytes), and the syntax the instance went out in. Every item the handler
  emits gets one, those skipped after a cancel included, before the final
  response.
- **A stored retrieval can decode for a peer that takes only uncompressed.**
  With `RetrievePlan.Transcode`, an instance whose own syntax the peer did not
  accept is re-encoded in one it did for its class: decoded to Explicit VR
  Little Endian first, or another uncompressed syntax, or failing those coded
  losslessly. A C-MOVE then also proposes Explicit and Implicit VR Little
  Endian for each class. Off by default, which sends byte for byte as before.
- **Worklist matching.** `matching.Options.CombineDateTime` matches named
  date and time pairs as one period without negotiation, and
  `matching.WorklistDateTime` names the Scheduled Procedure Step Start pair
  that Table K.6-1 always combines. `Options.Literal` names keys matched by
  single value matching alone, so `CT*` is literal. `Options.AnswerCharacterSet`
  writes an answer in a chosen Specific Character Set, failing with
  `*matching.CharacterSetError` for a value the set cannot hold. The `wlmscp`
  command uses the first two as `wlmscpfs` does.
- **N-service status fields.** `StatusDetail` (Error Comment, Error ID,
  Offending Element, Attribute Identifier List) on every N-service response
  type, sent by the SCP and read by the SCU (PS3.7 C.4.2).
- **A streamed QIDO-RS search.** `Client.SearchEach` hands each match as it
  is decoded, with a per-match bound (`ErrMatchTooLarge`), so a search of
  any size is read in the memory of one match.
- **A typed error for the DICOMweb response bound.** A response past
  `WithMaxResponseBytes` fails with `*ResponseTooLargeError`, which
  `errors.Is(err, ErrResponseTooLarge)` matches, so it is told from a server
  that cannot be reached.
- **Contexts for a C-GET.** `GetContexts` and `DefaultGetContexts` propose
  each storage class uncompressed and in each compressed syntax alone,
  within the 128 contexts of an association, and `DefaultGetRoleSelections`
  the SCP role for them, so a retrieve receives instances as stored.
- **A lenient C-FIND hierarchy check.** `matching.CheckHierarchyWith` with
  `HierarchyOptions{Lenient: true}` allows keys of upper levels that are not
  unique keys, listing them in `Hierarchy.ParentKeys`, and an IMAGE query with
  a universal Series Instance UID under its study's, as viewers send and
  dcmqrscp and Orthanc answer. Relational queries are refused with
  `RelationalQueryError` (C000). `CheckHierarchy` is unchanged.
- **PS3.6 2026d.** The tag dictionary (5,261 entries) and the UID registry (494
  UIDs, with `UIDInfo.Keyword`) are generated from the standard by
  `scripts/ps36-tables.py`.
- **Pixels.** `RedactPixelRegionsWith` and `DecompressRedactingRegionsWith`
  take a fill value and run-length masks; `StoredValue` converts a physical
  value through the rescale. `BurnedInRiskReason` gives a fixed reason code.
  `RemoveJPEGTextFrom` cleans an image a frame at a time from the file.
- **The `volume` package.** `Assemble` stacks a series by its geometry, with
  typed refusals for gaps, uneven spacing, tilt, mixed geometry and
  duplicates, for one file per slice and for enhanced multi-frame.

- **A deflated file can be read and rewritten with its values left in it.**
  `GetDatasetWithValuesInFile` refused a deflated file, because its values are
  in the inflated bytes and not in the file to be copied from, so a program
  that rewrote files in place (de-identifying them, say) had to read a deflated
  one whole, or refuse it. `DICOMFile.GetDatasetWithValuesIn(file)` returns the
  data set with its values left, and the source to give `filewriter`'s
  `SetValueSource`: the file itself, or for a deflated file a source of the
  inflated data set that inflates the file's DEFLATE stream as values are asked
  for, forward only and starting again from the start of the data set when a
  range lies behind. A writer copying values in increasing order inflates the
  stream once. `DICOMFile.ValueSource(file)` is that source alone, for
  `FrameReader` and for a program that reads values by position. The old method
  still refuses a deflated file, now naming the new one, since a writer given
  the file itself would copy the wrong bytes. The output is the same bytes a
  whole read writes: checked for pydicom's deflated file and for deflated files
  made with dcmtk's `dcmconv +td` from corpus images, and read back the same by
  `dcmdump` and pydicom.

- **The DICOM JSON of a header can be written without linking the codecs.**
  The only DICOM JSON writer (PS3.18 Annex F) was `Dataset.ToDICOMJSON`, so a
  program that read a file with `filereader/attributes` to avoid the image
  codecs linked them all again as soon as it wanted the JSON of what it read.
  `attributes.DICOMJSON` (and `DICOMJSONWithContext`) writes the document from
  the elements `attributes.Read` returns: text decoded under the Specific
  Character Set as `GetDataset` decodes it, nested sequences, PN as
  Alphabetic, Ideographic and Phonetic, numbers for IS, DS and the binary
  numeric VRs, AT, InlineBinary. `JSONOptions.BulkData` is a hook called for
  each value with its VR, tag, the sequences it is in, and its offset and
  length in the file; it returns a `BulkDataURI` for the values it chooses or
  leaves them out, which is how a header of a file read with `SkipBulkData` is
  written with its pixels left where they are. There is one implementation,
  not two: `dataset` writes through the same code, so for every file of
  pydicom's corpus and of the repository's test data (180 files) the two
  documents are equal byte for byte, and a test holds them to it. The package
  still links none of `dataset`, `dataelem` or the codecs, which its existing
  test checks. `dataset.DICOMJSONElement` is now an alias of the type
  `attributes.JSONElement` names; its fields and methods are unchanged.

- **The order of a data set's tags is reported as values.**
  `DICOMFile.TagOrderViolations` lists each data element whose tag is not
  greater than the one before it in its data set or sequence item (PS3.5 7.1),
  with both tags, its offset, whether it is in an item and whether it repeats,
  up to a thousand; `TagOrderViolationCount` counts them all. The warning in
  `Warnings` is unchanged; a program acts on these instead of matching its
  words.

- **A private sequence that arrives as UN can be walked.**
  `network.DecodeUNSequence` reads the value of a UN element as the items of a
  sequence, in Implicit VR Little Endian as PS3.5 6.2.2 has it, and refuses
  bytes that are not items: a value that does not start with an item, bytes
  after the last one, an item or element cut short or running past the length
  of what holds it, an item or nested sequence of undefined length with no
  delimiter before the end, and a Sequence Delimitation Item inside an item.
  A received data set is still read leniently, as far as it goes. The reader keeps a defined-length UN value as
  bytes, since it cannot tell items from other bytes; a caller that knows the
  tag holds a sequence now reads it. Checked against pydicom's own conversion
  of the same value.

- **`SCU.StoreStream` sends a stored file as it is.** `Store` encodes a data
  set and may transcode it to a syntax the peer accepted, so a program that
  keeps instances as files could not send the bytes it had stored. `StoreStream`
  takes a `StoreStreamRequest` (the SOP class, the SOP instance, the transfer
  syntax and an `io.Reader` over the encoded data set), uses only the accepted
  presentation context with exactly that SOP class and transfer syntax (the
  error names both when there is none), and sends the fragments as the reader
  yields them, holding two at a time: a 512 MB data set is sent with the heap
  under 16 MB. It returns the peer's status word, a warning (0xB000, 0xB006,
  0xB007) or a refusal included, with a nil error; the error is for a failed
  transport or reader. A reader that fails partway gets an A-ABORT before any
  fragment is marked last, so the peer never receives a data set cut short.
  `StoreStreamRequestFromFile` builds the request from a Part 10 file, reading
  its File Meta Information for the UIDs, the syntax and where the data set
  begins. Checked against dcmtk's `storescp` and a pynetdicom SCP: the data
  set each stored equals the file's, byte for byte, in seven transfer syntaxes.

- **`dicomweb.Client.StoreStream` sends a study that is not in memory.**
  `Store` takes every file as a byte slice and builds the whole request body
  before sending it, so an archive storing a study to another server had to
  hold the study twice. `StoreStream` takes a function that returns each
  instance's Part 10 bytes as a reader, and `io.EOF` after the last, and
  writes the multipart/related body through a pipe as they are read, a part
  for each reader and the body chunked: 2,000 instances of 1 MB (2 GB) are
  sent with the heap under 16 MiB, to this library's server and to one that
  only reads. The result is `Store`'s. An error from a reader ends the body
  without its closing boundary, so the server cannot take it for a whole
  request. No STOW-RS server of another project was available; the chunked
  body was read by aiohttp's HTTP and multipart parsers and each part by
  pydicom, byte for byte.

- **A server can take a listener the caller made.** `ListenAndServe` and
  `StartServer` bind the address from `BindAddress` and `Port` themselves, so
  a program that has to choose how the socket is made, which of IPv4 and IPv6
  a wildcard covers or a descriptor handed to it, could not, and one that
  bound a probe socket to find a free port left a window in which another
  process could take it. `SCP.Serve(ctx, listener)` and
  `StartServerOn(ctx, config, handler, listener)` serve on a listener the
  caller bound, so there is no window between the bind and the serving: a
  caller that connected before `Serve` began is answered when it does.
  A TLS configuration wraps the listener as it does one the server made, and
  `Close`, `Stop` and the end of a `Shutdown` drain close it. Checked with
  dcmtk's `echoscu` and pynetdicom, on the loopback and on the IPv4
  wildcard; neither takes an IPv6 literal, so an IPv6 loopback listener is
  checked in the package's own tests only.

- **PS3.15 Table E.1-1 as data.** `anonymize.ProfileTable`,
  `ProfileEntries` and `LookupProfileEntry` return every attribute of the
  table with its name, its code in the Basic Profile column and its code in
  each option column (`ProfileColumn`: retain safe private, UIDs, device
  identity, institution identity, patient characteristics, longitudinal
  temporal information with full or modified dates, clean descriptors, clean
  structured content, clean graphics), as the standard writes them: `X/Z/D`,
  `X/D`, `Z/D`, `X/Z` and `X/Z/U*` are not resolved. `ProfileTableEdition`
  names the edition the table was generated from (2026d). The option columns
  come from the standard's own DocBook source, through the new
  `scripts/ps315-table.py`, and not from the library's option switches. What
  comes back is a copy.

- **PS3.15 Table E.3.10-1, the safe private attributes, as a lookup.**
  `anonymize.LookupSafePrivate(group, creator, element)` reports whether the
  table lists a private attribute as safe and gives its value representation,
  and `SafePrivateEntries` iterates the 479 rows. The table already held the
  value representation, in a comment; it is now data (empty for five
  SIEMENS Ultrasound SC2000 rows whose VR the standard leaves blank).
  `SafePrivateEdition` names the edition (2026d).

- **The de-identification method record, exported.**
  `anonymize.RecordDeidentificationMethod(ds, codes, record)` writes Patient
  Identity Removed (0012,0062), De-identification Method (0012,0063),
  De-identification Method Code Sequence (0012,0064) and, when the
  `MethodRecord` names them, Burned In Annotation (0028,0301) and
  Longitudinal Temporal Information Modified (0028,0303). The 13 codes of
  PS3.16 CID 7050 are the constants `MethodBasicProfile` ...
  `MethodRetainInstitutionIdentity` (type `MethodCodeValue`, with `Meaning()`
  and `Code()` giving the scheme DCM and the meaning), checked against
  pydicom's table. `Anonymize` and `CleanPixelData` record through it, so the
  library has one implementation.

- **A repeated or out-of-order data element is warned of.** PS3.5 7.1 puts
  the data elements of a data set in increasing tag order, each tag once. When
  the reader meets an element whose tag is not greater than the one before it,
  in the data set or inside the same item of a sequence, it adds a warning to
  `DICOMFile.Warnings` naming both tags and the offset (the first ten of a file,
  then a count of the rest). The elements are kept as read. `show --json` shows
  it in `warnings`, which stays an array of strings at `schemaVersion` 1.
  None of the 78 `.dcm` files of pydicom's corpus gets one.

- **Text hidden in a JPEG stream is found and removed.** A comment (COM) or
  application (APPn) segment in the frames of encapsulated JPEG Pixel Data is
  neither an attribute nor a pixel, so no profile touched it.
  `anonymize.JPEGSegmentText` reads those segments of every frame of Baseline,
  Extended, Lossless and JPEG-LS data and returns their text, and the bytes
  after the end-of-image marker; `RemoveJPEGText` (and
  `Anonymizer.SetRemoveJPEGText`, which makes `Anonymize` call it) removes
  them without decoding or encoding the image data. APP0 JFIF (without its
  thumbnail), APP14 Adobe and, in JPEG-LS, the APP8 `mrfx` color transform
  stay, since they decide how the samples are read. Checked on ten corpus files
  and four dcmtk encodings: the cleaned frames decode, in this library, in
  dcmtk's `dcmdjpeg` and `dcmdjpls` and in pydicom, to the same samples as the
  untouched file, and the image data is the same bytes. JPEG 2000 is not
  searched and returns `ErrJPEGSegmentsNotSearched`.
- **A separate bound for requests that are not a C-STORE.**
  `NetworkConfig.MaxNonStoreDataSetSize` bounds, on an SCP, the identifier of
  a C-FIND, C-MOVE or C-GET and the attribute list of an N-service request,
  which are held whole before the handler runs, so an SCP whose
  `MaxDataSetSize` admits large images no longer admits a query of the same
  size. A request past it is aborted once that much has arrived: a 64 MiB
  identifier against a 1 MiB bound leaves the heap a few MiB larger.
- **A storage commitment result reported later on the request's own
  association.** A handler that takes the `StorageCommitmentReporter` from its
  context (`StorageCommitmentReporterFromContext`) and returns a Deferred result
  has the N-ACTION-RSP sent at once; `Report` sends the N-EVENT-REPORT on the
  same association and returns when the requestor has answered, or an error
  matching `ErrStorageCommitmentNotReported` when the requestor ended the
  association or `SCPConfig.StorageCommitmentReportWait` passed. `Release`
  gives the association back without a report, from the handler or after
  it, so a handler that will not report does not hold the requestor for the
  rest of the wait.
- **`StorageCommitmentReportError`.** Once its result has been checked,
  `ReportStorageCommitment` fails with this error. It holds the stage
  (requestor unreachable, association failed, report not sent, report
  refused), the requestor, the Transaction UID and the cause. The stage's
  phrase names neither the requestor nor the UID, so a caller can record
  the failure without them. The text is unchanged, and `errors.As` still
  finds the `*PDUError` or `*StatusError` underneath.
- **An application's own implementation identity.**
  `NetworkConfig.ImplementationClassUID` and `ImplementationVersionName` are
  sent in every A-ASSOCIATE-RQ and -AC in place of this library's, and carry to
  the associations an SCP opens itself.
- **`SCPConfig.OutboundSCUConfig`** gives the configuration of an SCU that opens
  an association as the SCP opens its own, from an `OutboundTarget`.

### Changed
- A recompressed JPEG (`.111`) whose data set says `YBR_FULL_422` or
  `YBR_FULL` says `RGB` once decompressed, since the JPEG XL decoder hands
  back RGB, and renders without converting from YCbCr a second time.
- **`convert --format jpeg` writes a grayscale picture in the memory of a
  band:** it was copied whole into an `image.Gray` for `image/jpeg`, which
  writes one component only for that type. A 10000 x 10000 frame of 200 MB
  peaked at 128 MB and now at 28 MB. Grayscale JPEGs come from the library's
  own baseline encoder: the bytes differ from before, at the same quality
  (46.52 against 46.53 dB PSNR on that frame, decoded by Pillow and macOS
  sips alike) and 3% smaller. A color picture is still written by
  `image/jpeg`.
- **Lossless JPEG decodes about 30% faster:** a Huffman code of up to eight
  bits is decoded with one table lookup instead of bit by bit (1024 x 1024
  12-bit frame: 111 ms to 77 ms on Apple M-series, one core). The output is
  unchanged: decoding 104 streams (dcmtk's seven predictors and this library's
  own) and 4,488 damaged copies gives the same pixels or the same error as
  before.
- **Every encapsulated syntax is negotiated by `AllTransferSyntaxes()`:** MPEG-2
  Main Profile Fragmentable (`.100.1`) and the three JPEG XL syntaxes (`.110`,
  `.111`, `.112`) were missing, so `storescp`, `qrscp` and a store built on
  `dcmstore.SupportedTransferSyntaxes()` refused instances in them. It now
  returns 41. The SMPTE ST 2110 syntaxes stay out: PS3.5 8.2.13 defines them for
  DICOM-RTV.

- **A send no longer codes pixel data that is already lossy lossily again,**
  even with `JPEGQuality` or `JPEG2000Rate` set: it fails with
  `ErrLossyNotAllowed`, as a DICOMweb frame already did, rather than losing
  more of an image that has lost some. `network.ErrLossyNotAllowed` is now the
  same value as `dataset.ErrLossyNotAllowed`.
- **The DICOMweb server transcodes an instance losslessly** into a requested
  syntax it is not held in, where it left the instance out (206 or 406).

- **`BaseHandler.HandleCStore` refuses with Error C000 instead of answering
  Success.** A Success status tells a modality its instance is stored (PS3.4
  B.2.3), and a modality may then delete its copy; BaseHandler kept nothing.
  Since every storage class is accepted by default, an echo-only server, or
  any handler embedding BaseHandler without its own HandleCStore, told
  senders their instances were stored. A handler that means to accept and
  discard, such as a test sink, implements HandleCStore, or uses a
  StorageHandler whose OnStore returns StatusSuccess.

- **A default SCP accepts every storage SOP class.** With no
  `SCPConfig.AbstractSyntaxes`, it accepted CT, Enhanced CT, MR, Enhanced MR,
  US, Secondary Capture, CR and DX storage alone, and refused at negotiation
  PET, NM, mammography, XA, RT, structured reports, PDFs and every other kind
  of instance a modality sends. A server that should take fewer names them in
  `AbstractSyntaxes`; a handler that stores nothing answers C-STORE for these
  classes as it did for CT.

- **A request whose SOP class is not its context's is refused with 0122.** A
  C-FIND sent on a context accepted only for Verification reached the C-FIND
  handler, its identifier read whole first. Such a request is now answered
  0122H, SOP Class not supported, before its data set is read, which is read
  past without being kept, and the association continues. Print management
  Meta SOP Class members and the UPS classes keep fitting one another's
  contexts.
- **`ReportStorageCommitment` proposes the SCP role** for Storage Commitment
  (PS3.4 J.3.3), and fails with a `*StatusError` when the requestor answers its
  N-EVENT-REPORT with a failure status; it returned nil.
- **Final C-MOVE and C-GET responses follow PS3.4 C.4.2.1.4 to C.4.2.1.9.**
  When any sub-operation failed the response carries the Failed SOP Instance
  UID List as its Identifier; Number of Remaining Sub-operations is sent only
  on Pending and Cancel; a retrieval whose sub-operations all failed ends with
  A702, not B000, so `SCU.Get` and `Move` return an error there. go-dicom's
  SCU reads the Identifier; an SCU of 1.11.0 or earlier does not.
- **`BurnedInRisk` covers more images:** the ultrasound, VL, ophthalmic
  photography and tomography, and whole-slide classes, and the modalities OP,
  OPT, SM, PX and IO. A whole-slide LABEL or OVERVIEW image, or one with
  Specimen Label in Image YES, is a risk even with Burned In Annotation NO. `share` and `anonymize` refuse more
  images without `-redact` or `-allow-burned-in`.
- **`RemoveJPEGText` leaves only defined bytes.** JPG, JPGn and reserved-marker
  segments are removed and reported; APP8 mrfx is cut to 5 bytes; a table or
  header segment longer than its contents is refused
  (`ErrJPEGSegmentOverlong`).
- **Region fills refuse Pixel Data longer than its frames**, and decoding drops
  the Extended Offset Table (7FE0,0001) and (7FE0,0002).
- **`Cancel` sends the C-CANCEL on the context of the operation it cancels,**
  as one whole message.
- **Dictionary and registry follow PS3.6 2026d:** Ethnic Group is retired, four
  tag names and four transfer syntax names changed, and
  `fileutil.DetectFromTransferSyntax` accepts transfer syntaxes only.

- **A deflated file is no longer inflated into memory to be read in place.**
  A read with `SkipBulkData` of a deflated file inflated the whole data set into
  one slice to find where the values end, so a 200 MB value cost 200 MB, and
  the file writer encoded a deflated data set whole before compressing it.
  Both are streams now: the read measures the DEFLATE stream once, so
  `MaxInflatedDatasetSize` and the ratio bound refuse a deflate bomb with the
  same error as before, then reads it forward, inflating and dropping a value it
  skips; the writer compresses each element as it is reached. `go-dicom
  anonymize` of a deflated file with a 200 MB value took 848 MB of resident
  memory and takes 32 MB, with the same output byte for byte; `show`, `diff`,
  `validate`, `image` and the DICOMweb frame and bulk data resources of a
  deflated file no longer read it whole either.

- **A received data fragment is no longer copied out of its PDU.** Each
  fragment of a P-DATA-TF is a slice of the PDU's body, capped at its own end.
  A 64 KiB PDU cost 139,529 bytes to read and costs 73,992, and reads at
  twice the rate.

- **`Server.Shutdown` refuses a new caller as transient, as it documents.**
  Shutdown closed the listener at once, so a caller arriving while the
  associations in progress finished met a refused TCP connection, and only a
  connection already open was answered with the A-ASSOCIATE-RJ,
  rejected-transient, service-provider (presentation), temporary-congestion,
  that tells a caller to try again later. A modality treats a refused
  connection as a failure and may not retry; one that is told to retry later
  does, which is what PS3.8 Table 9-21 provides the reason for and what the
  documentation of `Shutdown` has always said. The server now keeps accepting
  while it drains and refuses each new association that way, and closes the
  listener when the drain ends: when no association is left, at once for an
  idle server, or at the bound of the context. A server that is not draining
  is unchanged, and so is what happens to an association in progress.
  Checked with pynetdicom, which read the refusal as result 2, source 3,
  diagnostic 1.

- **Redacting the pixels of an image holds a frame, not the image.**
  `CleanPixelData`, `RedactDetectedText` and the `-redact` options of
  `anonymize` and `share` decoded every frame of the image, filled a copy of
  it, and held a clone of the data set under that: 500 frames of 1024 by 1024
  16-bit samples (1 GB) took 3.4 GB peak resident to redact when native and
  5.9 GB when RLE Lossless or JPEG-LS compressed. The pixels now stay in the
  input file and are filled as the output is written, a frame at a time: native
  samples are read and written a megabyte at a time with the region's bytes
  worked out from Rows, Columns, Bits Allocated, Samples per Pixel and Planar
  Configuration, and a compressed frame is read, decoded, filled and written
  before the next is read. `anonymize` takes 24 MB for the native image and
  45 to 49 MB for the compressed ones. What is written is unchanged: the same
  bytes for every file of pydicom's corpus, with regions, with `-redact auto`
  and with both, and the same pictures from `share`. The image still comes
  out native (a compressed image is decoded, not encoded again), so Lossy
  Image Compression and the method recorded are as they were. An image whose
  frames will not decode is refused when it is written, no longer when it is
  read, and no file is left.

  For a program, `CleanPixelData` and `RedactPixelRegions` work on a data set
  read with `GetDatasetWithValuesInFile`: the Pixel Data becomes a
  `dataelem.StreamedValue` that `filewriter` fills as it copies the pixels from
  the file given to `SetValueSource`. `Dataset.DecompressRedactingRegions`
  does `DecompressInPlace` and `RedactPixelRegions` in one pass, a frame at a
  time, and for a data set in memory needs the decoded image once and not
  twice. `RedactDetectedTextFrom` and `DetectBurnedInTextFrom` look for text in
  frames read from the file, and `Dataset.FramesAsWritten` is the frames of an
  image with regions filled for `RenderFramesFrom` to render.
  `DetectBurnedInText` renders a frame at a time too.

### Fixed
- **A sequential JPEG scan whose header names a partial spectrum decodes.**
  pydicom's `JPEG-lossy.dcm` (JPEG Extended, 12-bit) says Se=0 in its scan
  header while its data codes all 64 coefficients; the 12-bit decoder refused
  it. T.81 fixes a sequential scan's Ss, Se, Ah and Al at 0, 63, 0 and 0, and
  libjpeg (dcmtk's `dcmdjpeg`) warns and decodes it so; the decoder now reads
  them so too. The file decodes within one level of dcmtk. Progressive frames
  are refused as before.
- **DIMSE command elements are written in ascending tag order.** An element a
  builder's caller added afterwards was written last: a C-MOVE or C-GET
  failure with an Error Comment (0000,0902) put it after the sub-operation
  counts (0000,1021-1023), and dcmtk's `movescu` warned that the data set was
  not in ascending order (PS3.5 7.1, PS3.7 6.3.1). `EncodeCommandDataset`
  sorts by tag.

- **Frames of a video are refused typed:** `FrameReader` and `FrameRanges`
  refuse MPEG-2, MPEG-4 AVC/H.264 and HEVC/H.265 with
  `filereader.ErrVideoFrames` (matching `dataset.ErrUndecodedSyntax`), where
  they failed untyped or split the bitstream into false frames, and DICOMweb
  answers 406 where it answered 500. `ChooseFrames`' 406 matches
  `ErrUndecodedSyntax` for a syntax not decoded here.

- **The UPS SCP reads Deletion Lock from (0074,1230).** It read (0074,1200),
  Scheduled Procedure Step Priority, so a Deletion Lock was never recorded and
  a filtered global subscription on priority lost that key and matched every
  step.
- **An element length near 2^31 no longer overflows a bounds check on 32-bit
  platforms** in the concurrent dispatcher's command scan and in the JPEG text
  search of `anonymize`, which sliced out of range on 386 and arm.

- **An SCU no longer stalls when a server answers out of order:** a response
  routed to one caller while another was reading the association was not seen
  until that read ended, which with a quiet peer was never.
- **An SCP encodes a C-FIND identifier before sending its command,** so an
  identifier that cannot be encoded fails the operation instead of leaving a
  command announcing a data set that never follows.

- **`AllStorageSOPClassUIDs` lists all 194 current storage classes** of
  PS3.4 Table B.5-1; 25 were missing, among them CT Image Storage - For
  Processing, Height Map Segmentation, Ultrasound Waveform, Thermography,
  Hanging Protocol and the implant templates. A test now fails when the UID
  registry holds a storage class the list lacks.
- **`AllStoragePresentationContexts` proposes at most 128 contexts,** the
  common classes first, each with its own odd ID. Past 128 the IDs wrapped
  and repeated, which no peer accepts.
- **A C-CANCEL reaches a handler that returns a slice.** A C-FIND or C-GET
  handler of that kind ran under a context no cancel touched, so a search over
  a large archive ran to its end, and a C-FIND then sent every match after
  the requestor had asked it to stop. Its context is now canceled, the matches
  stop going out, and the final status is Cancel (FE00), as for the streaming
  interfaces. C-MOVE's already was.
- **A refused send can be told apart with `errors.Is`.** The error of a send
  with no coder for the negotiated syntax matches `dataset.ErrNoEncoder`; one
  needing a lossy coding the `NetworkConfig` does not allow matches the new
  `network.ErrLossyNotAllowed`; a coder's own failure is reached through the
  new `PDUError.Err` (and `Unwrap`). The texts are unchanged.
- **`compress.NewDecompressorRegistry` registers JPEG Lossless, JPEG-LS and
  JPEG 2000,** whose decoders this package has long had; `Get` refused all
  three. `GetCompressionInfo` now reports them supported and needing nothing
  outside the module, and `fileutil.CodecIntegration.GetSupportedCompressions`
  lists them. A decoder a caller registers still replaces the built-in one.
- **Stale limitations removed from the package documentation, the CLI help and
  the guides:** compression is no longer said to be RLE only, nor JPEG 2000 to
  need a decoder supplied; `Clone` is a deep copy; `FileSet.FindByModality`
  filters; `PixelDataInfo` carries the rescale values; one `SCU` overlaps
  operations up to the negotiated window; `dcmodify` and `dcmmkdir` map to
  `modify` and `dicomdir`.
- **JPEG Lossless Process 14 (`.57`) was missing from
  `AllTransferSyntaxUIDs`,** which listed SV1 (`.70`) twice through the
  deprecated `JPEGLosslessUID`, so an SCP accepting that list refused a
  context proposing `.57` alone.
- **A storage commitment N-ACTION refusal carries its Error Comment** and the
  status a handler's `*StatusError` chooses, as the other N-services do.
- **A Referenced SOP Sequence item that is not a data set is an error.**
  `ParseStorageCommitmentRequest` skipped it, so its instance was neither
  committed nor listed as failed; the request is now refused as unreadable.

- **A sequence key with one empty item was answered with an empty item.**
  `matching.Response` now answers it with the candidate's items whole, as
  PS3.4 C.2.2.2.6 and K.2.2.1.2 ask and `wlmscpfs` does.
- **The SOP Instance UID an SCP assigns to an N-CREATE was dropped.** A
  request with no Affected SOP Instance UID is answered with the one the
  handler returns (PS3.7 10.1.5), and the SCU's `NCreate` reports it.
- **An N-service handler's error was answered C000**, a C-service status. It
  is answered 0110 Processing failure, or with the status a `*StatusError`
  (or an error with `DIMSEStatus()`) chooses, with its comment. The same for
  storage commitment and the UPS handler without a store.
- **A peer that went away mid-operation held its association for good.**
  When a requestor sent an A-ABORT, or reset or closed the connection, during
  a streaming C-FIND, the C-CANCEL watcher's read failed and canceled nothing;
  the send loop stopped at the next failed send and the SCP waited for a
  handler blocked sending its next match, so the association, and its slot of
  the listener, never ended. The operation's context is now canceled when the
  watcher's read fails or a send fails, and what the handler still sends is
  drained. The same for C-MOVE, whose handlers now run under that context.
- **Rendering a frame the module does not decode failed with 500.**
  `Render.Picture` now refuses it with a `*RequestError` of status 406, and
  the server answers 406 wherever such pixels are needed (rendered,
  thumbnail, frames decoded or encoded, an instance in Explicit VR Little
  Endian). Asked for as stored, they are sent.
- **A C-MOVE could abort the association that asked for it.** Its cancel watcher
  was stopped after the final response, so a requestor that sent its next
  request at once could lose that request's first bytes. The watcher now stops
  first, and once a PDU has begun it is read whole, within the read timeout.
- **A write whose context had ended** before it began failed, and a late cancel
  callback could cut the next write; both fixed.
- **`Client.StoreStream`** returned "closed pipe" instead of the request's error;
  **`RetrieveStream` and the response bound** took a part cut short at the bound
  for a whole one; **`writePDU`** left an earlier write deadline in place.
- **Sub-operation counts** wrapped at 65,536 and could report success.
- **A data set cut inside an element header read as whole.** A cut 2, 4 or 6
  bytes into the header was taken for the end of the data set, and an odd one
  failed as a malformed element. Any cut inside an element now drops it and
  sets `Truncated`, and so does a sequence, item or encapsulated pixel data
  that ends with the file before its delimiter. `ReadTag` and
  `ReadDataElement` return `io.EOF` only where the stream ends before an
  element; a cut is of kind `ReadErrorTruncated`. `filebase.ReadBytes` reads
  until its buffer is full, as `io.ReadFull` does.
- **Sequences nested past the reader's maximum** stopped the read in silence,
  keeping what came before and dropping the rest of the data set with only a
  warning. The file is now refused with `ErrNestingTooDeep`, as a value past
  `MaxValueLength` is.
- **A stray delimitation item at the top level ended the data set** in
  silence: (FFFE,E0DD) or (FFFE,E00D) outside any sequence dropped every
  element after it, with no error, flag or warning (pydicom does the same for
  the item delimiter). It is now stepped over with a warning, the elements
  after it are read, and `Overrun` is set, since they sit where no length
  placed them. One that ends the file is a warning only.
- **An element that ran past the end of its item**, or an item past its
  sequence (once read, or as declared: an item claiming more than its
  sequence has left is still read to the sequence's end), went unremarked. Reading goes on, as pydicom's does, and the new
  `DICOMFile.Overrun` says so, with a warning.
- **Encoding text in several character sets** was slow on long values; it is
  linear now.
- **Delimiters after a malformed byte in a multi-byte run.** The delimiter
  scan in an ISO 2022 multi-byte run stepped two bytes at a time from the
  run's start. After a byte that is one character there, such as 0xFF or LF
  in JIS X 0208, it missed a delimiter at an odd offset. It now steps as
  `charset.CharacterLength` counts, so a whole value and one decoded in
  pieces split in the same places.
- **The server's frames dropped palette and LUT data**, failing palette images.
- **A streamed C-GET whose match count failed** sent no final response.

- **A server that is stopping admits no caller, whatever its admission
  function answers.** An admission function that returns once its context
  ends, as it should, made its answer and the stop ready at the same moment,
  and the server took either at random: about half the time it admitted the
  caller to a server that was stopping, whose association then failed as a
  receive error instead of being refused. Stopping now wins. Seen as a rare
  failure of `TestStoppingServerDoesNotBlameTheFunction` on a loaded CI
  machine; `TestStoppingServerAdmitsNoCallerWhateverTheFunctionAnswers` makes
  the two ready together and admitted the caller in 85 of 200 rounds before.

- **`StoreStream` no longer sends a truncated data set as complete.** It took
  a reader's `io.ErrUnexpectedEOF`, the usual word of a reader whose source
  was cut short, for the end of the data set, and sent the bytes it had as the
  whole: the peer then refused a data set it could not parse. Only `io.EOF`
  ends it now; any other error is answered with an A-ABORT before the last
  fragment, like every reader failure.

- **Overlay and curve data are matched in their own groups only.** The
  profile's (60xx,3000), (60xx,4000) and (50xx,xxxx) matched a private odd
  group such as 6001 too, in `LookupProfileEntry` and in the anonymizer's own
  rules. PS3.5 7.6 numbers the repeating groups xx00 to xx1E, even only; an
  odd group is private (PS3.5 7.8).

- **`valuerep.IsValidVR` takes OV, SV and UV.** The three 64-bit VRs of PS3.5
  6.2 were missing from its table, though the rest of the library knows them.

- **An invalid first PDU is answered with an A-ABORT, not a closed
  connection.** An SCP waiting for the A-ASSOCIATE-RQ closed the connection in
  silence on a PDU type that does not exist and on an A-ASSOCIATE-RQ whose
  items or length were bad, so the sender learned only that the connection was
  gone. PS3.8 Table 9-10 has the acceptor in Sta2 send an A-ABORT with the
  service-provider as source for these (AA-1) and wait for the peer to close:
  now reason 1 (unrecognized PDU), 2 (unexpected PDU) for a P-DATA-TF,
  A-ASSOCIATE-AC, A-ASSOCIATE-RJ or A-RELEASE, or 6 (invalid PDU parameter
  value), the same for a connection turned away at the association limit.
  An A-ABORT as the first PDU, which was answered with an A-ABORT of the SCP's
  own, now closes the connection and nothing else (AA-2). A PDU cut short by
  the connection closing gets nothing, as before: it is not yet an invalid
  PDU. dcmtk 3.7 `storescp` leaves an unrecognized or malformed first PDU
  unanswered; pynetdicom 2.1 answers it with an A-ABORT.

- **`BasicProfileTemplate` and the templates built on it de-identified far less
  than the Basic Profile.** The template held 39 attributes, and an
  `Anonymizer` applies a template's actions before the profile's own table, so
  a program that gave one to `ApplyTemplate` or `SetTemplate` kept Patient's
  Sex, Age, Size and Weight, among others. Over pydicom's corpus the template
  kept Patient's Sex in 52 files, Age in 26, Weight in 17 and Size in 7 that
  the Basic Profile empties or removes (53 of 79 files differed). The
  template, and `CleanDescriptorsTemplate`, `RetainDatesTemplate` and
  `RetainDeviceTemplate`, now hold every attribute of Table E.1-1 with the
  action the profile applies; Patient's Name and ID are now emptied, as the
  profile does, and no longer replaced by `ANONYMOUS` and a random identifier.

## [1.11.0] - 2026-11-19

The largest release so far. The library now writes every compressed syntax
it reads, decodes JPEG 2000 whole, serves DICOMweb in full, checks an
instance against its IOD, and the command line covers the jobs people use
dcmtk for. Nothing is removed or renamed; for programs using the library
there are additions only.

- **Every compressed syntax is written.** RLE, JPEG Baseline and 12-bit
  Extended, lossless JPEG, JPEG-LS lossless and near-lossless, and JPEG 2000
  lossless and lossy (a ratio met by rate-distortion optimal truncation, in
  quality layers). `compress` and `decompress` change a file's transfer
  syntax, and a send is transcoded to what the peer accepts.
- **JPEG 2000 decodes whole.** Every progression order and progression
  change, precincts, every code-block style, region of interest, subsampled
  components, and High-Throughput JPEG 2000 (Part 15). Checked against
  OpenJPEG, and against Apple's decoder where the two disagree. Packed packet headers (PPM/PPT) are still refused by
  name, and JPEG XL is carried and not decoded.
- **The DICOMweb server is complete.** Frames, bulk data at every level,
  rendered images and thumbnails (with their lookup tables and ICC profile),
  float and 1-bit frames, and a frame encoded into the syntax a request
  names.
- **New commands.** `diff`, `dicomdir`, `sr`, `modify`, `create`,
  `compress`, `decompress`, `validate`, `findscu -worklist`, `wlmscp`,
  `mppsscu` and `upsscu`; `storescp` and `qrscp` admit only the callers
  they are given (`-allow`, `-allow-file`).
- **`validate`** checks an instance against what its SOP class requires:
  modules, Type 1/2/1C/2C attributes whose conditions are stated in a fixed
  form, enumerated values, and the functional groups of enhanced IODs.
- **For servers built on the library.** A server can stop without cutting
  the stores in progress, set what it accepts before it listens, take a
  C-STORE as a stream, refuse a caller before negotiation, and have its own
  logger; an abort says why; a failed TLS handshake is an event; a read can
  bound the length of any one value.
- **Memory.** `convert`, `anonymize`, `info` and `validate` no longer hold
  the image: a 200 MB frame becomes a PNG in 28 MB where it took 340 MB. A
  JPEG 2000 codestream of a few hundred bytes can no longer claim gigabytes,
  and a frame that is not the image its data set describes is refused.
- **Correctness found by checking against dcmtk, pydicom and OpenJPEG.**
  JPEG color by its Photometric Interpretation, JPEG-LS thresholds and
  restart markers per T.87, the PS3.8 close after a rejection or an abort,
  and C-GET order among others; see Fixed.

- **Built with a patched Go.** The release binaries are built with Go
  1.26.11, which fixes eleven vulnerabilities in the standard library's
  `net/http`, `crypto/tls`, `crypto/x509` and `mime/multipart` that the
  DICOMweb server and client, `qrscp -web` and TLS associations reach. Go
  1.25, which built 1.10.0, no longer receives these fixes.
  `golang.org/x/text` is v0.41.0. The module still builds with Go 1.25.

Nothing in the format of `show --json` changes: `schemaVersion` is still 1.
Every `-events` line now carries `"schemaVersion":1`, which a reader of
1.10.0's lines may ignore.

### Added

- **The guides can be published as a site.** `docs/` gains an index page and
  the configuration GitHub Pages builds from, so the pages for readers coming
  from pydicom and dcmtk, the examples, and the two written output formats
  read as one site once Pages is pointed at `docs/` on `main`. Links that left
  the directory are absolute, so they hold on the site as on GitHub.

- **Lossy JPEG 2000 meets a ratio by rate-distortion optimal truncation, in
  quality layers, and reversibly when asked** (#552). `EncodeLossy`
  met a ratio by searching the quantization step, with every pass of every
  block coded in one layer. It now codes every block once, finely, keeps
  each coding pass as a truncation point with its bytes and the error it
  removes, and cuts the blocks where their convex hulls reach one slope
  (T.800 J.14), within half a percent of the target where the step search
  stopped within one. Over 21 corpus and generated images at 5, 10, 20 and
  40:1, 74 codestreams that are not lossless, the PSNR is 0.10 dB higher on
  average than the step search's (median 0.00, from 0.82 dB lower to 4.4
  higher) and 0.18 dB higher than `opj_compress -I -r`'s (better in 63 of
  66). Near lossless, where the decoder's rounding decides more than the
  coding, the step search is tried as well and the nearer codestream kept.
  `LossyOptions.Layers` writes up to 32 quality layers, each half the size
  of the next, and `LossyOptions.Reversible` the 5/3 filter cut short,
  0.19 dB above `opj_compress -r` on average and never below it on the same
  images. Every codestream decodes in `opj_decompress` and
  pylibjpeg-openjpeg. Encoding takes about 1.4 times as long.

- **Which transfer syntax each coder writes is one table** (#534). A send,
  the `compress` command and a frame encoded over DICOMweb each kept their
  own map from a syntax to a `Dataset.Compress…InPlace` method, with which
  of them lose detail and what each takes, so a coder added to one was
  missing from the other two. `dataset.PixelEncoders` and
  `PixelEncoderFor` are that table, with each syntax's name, whether it is
  lossy and its parameter (JPEG quality, JPEG-LS NEAR, a JPEG 2000 rate),
  and all three read it. Nothing they accept, refuse or write changed: for
  every transfer syntax in the dictionary, each of the three gives the same
  answer, message and bytes as before.

- **A query can be matched against a data set** (#515). C-FIND matching
  lived only inside `dcmstore`, unexported and written against its index, so
  a program with entries of its own, a worklist for one, had nothing to call:
  `WorklistHandler` sends whatever `OnWorklist` returns. Package `matching`
  reads a query once (`Compile`) and matches it against any data set, by
  every rule of PS3.4 C.2.2.2: universal, single value, list of UID,
  wildcard, range, sequence matching item by item, so a step at one station
  and a date from another step is not a match, and the two rules nothing
  had: `""` matches an entity where the attribute is empty, and a key of
  more than one value, `CT\MR`, matches either. Both were compared as plain
  text before and never matched. `Response` builds the answer from a match:
  the keys asked for, empty where the entry has none, sequences cut to the
  items that matched and the keys asked for in them, text in UTF-8 with
  ISO_IR 192 declared when it needs it. `dcmstore` now matches through it
  rather than its own code. Over the pydicom corpus and 24 generated
  instances, 192 queries at the four levels give answers byte for byte the
  same as before, except the 12 that use the two new rules, which matched
  nothing before. A text value of LT, ST, UT or UR is one value: split at a
  backslash, a comment `a\b` matched a query for `a` and never itself.

- **An N-GET can ask for the attributes it wants** (#486). An SCP has read
  the Attribute Identifier List (0000,1005) since #380, but `SCU.NGet` could
  not send one, so a requester always asked for every attribute.
  `SCU.NGetAttributes` takes the tags wanted and sends them in that order
  (PS3.7 10.1.2.1.4). `NGet` is unchanged and sends no list. It is a new
  method, not a parameter added to `NGet`, so that a method value or an
  interface written against `NGet` keeps compiling. Against pynetdicom's
  N-GET SCP, `NGetAttributes` with Manufacturer and Device Serial Number
  receives those two of the five attributes, and pynetdicom reports the two
  tags as the list it was given.

- **`modify` takes a binary value from a file, and changes or removes an
  attribute everywhere it occurs** (#439). `-set-file` and `-insert-file`
  (dcmodify's `-mf` and `-if`) give an OB, OW, OF, OD, OL, OV or UN attribute
  the bytes of a file, padded to an even length and checked to be a whole
  number of words; until now every binary value was refused, so a palette or
  a private blob could not be set without writing Go. `-set-all` and
  `-delete-all` (`-ma` and `-ea`) act on an attribute in the data set and in
  every item of every sequence, to any depth, where a path needed one edit
  per item and the item counts. Over pydicom's corpus the results match
  pydicom's element by element, and dcmodify's. No invocation that worked
  before changes; the refusal of a binary value given as text now names the
  new flags.

- **`show --json` and the `-events` log have a written contract.** Two other
  programs read them, and what `schemaVersion` 1 promised was written nowhere.
  `docs/show-json.md` and `docs/events.md` say what each property means and
  what a version number covers, and `docs/show-json.schema.json` and
  `docs/events.schema.json` are JSON Schemas for them. The tests check the
  output of every corpus file, and of real associations over TCP, against the
  schemas, and fail on a property the schemas do not describe. Nothing the
  commands print changed by this. The `-events` lines carried no
  `schemaVersion`; the next entry gives them one.

- **Every `-events` line says `"schemaVersion":1`** (#480). A reader could not
  tell a version 1 line from a later one by anything in the line. The
  property is on every line, so a reader that starts following the file
  midway, or reads a file two processes append to, can check each line, and
  it is the last property: a line is the line 1.10.0 wrote with
  `,"schemaVersion":1` before the closing brace, every other property in its
  place, byte for byte. A line without one, as 1.10.0 wrote, is version 1;
  the schema does not require it.

- **Media Creation Management and the two event logging classes are
  verified against a peer** (#370). CONFORMANCE §8.5 said they "still have
  no test against a peer": they had UID constants and presentation context
  helpers, and no message of theirs had reached another implementation.
  Each is now run against pynetdicom in both directions by
  `scripts/interop-test.sh`. Media Creation goes through N-CREATE with a
  Referenced SOP Sequence, N-ACTION to initiate and N-GET of the Execution
  Status. Procedural Event Logging and Substance Administration Logging go
  through N-ACTION to their well-known instances. Each side reports what it
  read. Writing them found two defects in the N-DIMSE primitives, #379 and
  #380, which are recorded separately.

- **`findscu -worklist` queries a Modality Worklist** (#389). A worklist
  could be reached only by naming its UID with `-sop-class`, and that query
  was the patient hierarchy's: it sent a Query/Retrieve Level, which Basic
  Worklist does not have and dcmtk's `wlmscpfs` reports as unsupported, sent
  none of the worklist keys, and printed only top-level values, so the
  scheduled step, which is held in a sequence, was not shown. `-worklist`
  sends the keys a modality asks for (PS3.4 Table K.6-1), the Scheduled
  Procedure Step Sequence among them, with `-modality`, `-date` (a date, a
  range or `today`) and `-station-aet` matched inside it. Naming the model
  by UID now sends the same query. Every `findscu` answer prints its
  sequences, each item indented under its sequence. MPPS, UPS and serving
  a worklist have commands of their own: `mppsscu`, `upsscu` and `wlmscp`,
  below.

- **`mppsscu` reports a Modality Performed Procedure Step** (#495). The
  library's SCU sends N-CREATE and N-SET, and no command used them, so a
  modality's report that an exam had started and was done could not be
  made from the shell. `mppsscu` sends an N-CREATE that makes a step IN
  PROGRESS. It carries every attribute PS3.4 Table F.7.2-1 requires at
  creation: the patient, the Scheduled Step Attributes Sequence (study,
  accession, requested procedure, scheduled step), the performed step's ID,
  station, start date and time, and modality. Type 2 attributes are present
  and empty when no flag gives them. The step's UID is printed.
  `-complete UID` or `-discontinue UID` sends the N-SET that ends it, with
  its end date and time and, from `-series`, `-protocol` and `-instance`, a
  Performed Series Sequence. `-json` adds a DICOM JSON object's attributes
  over what the flags give. A refusal is printed with its status and exits
  nonzero. Run against pynetdicom's MPPS SCP in `scripts/interop-test.sh`:
  two steps created and ended, their attributes read back by pydicom where
  the flags put them, and a final step and an unknown one refused (0110H,
  0112H). dcmtk has no MPPS tool to compare with.

- **A rendered image goes through its lookup tables** (#334). `RenderFrame`,
  and so `convert --format png|jpeg`, `share` and the burned-in text
  detector, applied Rescale Slope and Intercept and a window and nothing
  else. An image whose Modality LUT or VOI LUT is a table came out as a
  straight ramp, or black, and one marked Presentation LUT Shape INVERSE the
  wrong way round. It now applies the Modality LUT Sequence, the VOI LUT
  Sequence (chosen over a window when a file has both, as pydicom does;
  `--window` still wins), Presentation LUT Shape and the Presentation LUT
  Sequence (PS3.3 C.11). No file in pydicom's corpus has any of these, so
  `scripts/render-lut-fixture.py` writes seven that do, with pydicom's
  picture of each: every pixel is equal. dcmtk's `dcm2pnm` agrees within 1
  on the six it applies; it leaves a Presentation LUT Sequence in an image
  alone. The 59 corpus files that rendered before render to the same bytes.
  An ICC profile is still not applied.

- **Pages for readers coming from pydicom and from dcmtk** (#391). The README
  was the only manual, and nothing said what `dcmread`, `pixel_array`,
  `dcmdump` or `dcm2pnm` are called here. `docs/coming-from-pydicom.md` and
  `docs/coming-from-dcmtk.md` map each familiar call and command to its
  equivalent, and say where there is none; `docs/examples.md` shows the
  common jobs as command lines and as Go. Every Go sample is an `Example`
  function in `examples/commonjobs`, run and checked by `go test`, and
  every command line was run on a file from pydicom's corpus before it was
  written down.

- **`diff` compares two files** (#329). Every check of a file against its
  anonymized or recompressed copy was a throwaway script, and `show` of each
  followed by `diff(1)` is unreadable: the offsets move when the elements do
  not. `go-dicom diff a.dcm b.dcm` compares the file meta group and the data
  set element by element, into sequences and items, and prints the elements
  only one file has and those whose VR or value differ (nothing when there is
  none), or with `--json` a document with `schemaVersion` 1. The exit status
  is the answer, as in `diff(1)`: 0 equal, 1 different, 2 the comparison could
  not be made. Bulk values are read from the two files in chunks and never
  held whole, and report the byte they first differ at; a value is compared
  as what it means, so padding, a character set and the byte order of a number
  or of pixel samples do not make files differ. Big endian Pixel Data is
  reversed at the sample width Bits Allocated gives, as the reader does: in
  OW's two-byte words, a 32-bit RT Dose and its correct little endian copy
  differed from the first byte (#426). `--ignore` (a tag or keyword,
  at every depth), `--ignore-meta` and `--ignore-private` leave elements out.
  `cli.ExitError` lets a command choose its exit status; the others still end
  with 1.

- **An SCP can refuse a caller before anything is negotiated** (#316). An SCP
  accepted every association that reached its port, whatever the calling AE
  title and wherever it came from; a handler learned who was calling only
  after the association was accepted, and could do no more than fail each
  message. `SCPConfig.Admit` is called once per association, after the
  A-ASSOCIATE-RQ is read and before it is answered, with the calling and
  called AE titles, the remote address and, over TLS, the verified
  certificate chains. It admits the caller, or refuses it with the result,
  source and reason it chose from PS3.8 Table 9-21, and a refused caller
  learns nothing of what the SCP supports. dcmtk's `echoscu` and `storescu`
  and pynetdicom print the refusal as it was chosen. It is asked only about
  well-formed AE titles (PS3.5 6.2), given without their padding: a request
  whose calling or called title holds a control character, a backslash or a
  byte outside the default repertoire, or is all spaces, is refused before
  it is asked. It is also given the request's User Identity Negotiation
  item, unchecked. The SCP goes on checking the called AE title
  itself, so a function that only observes does not open the SCP to every
  title; `SCPConfig.AcceptAnyCalledAE` leaves the title to the function, so
  one SCP can answer to several. It has the ARTIM timer to answer, and a
  panic in it refuses that caller without taking the server down. Unset,
  nothing changes.

- **`EVTAssocRejected` says why.** Its `Description` names the result, source
  and reason of the A-ASSOCIATE-RJ. It was empty, so `LoggingEventHandlers`
  logged "Association rejected: SCU -> SCP: " with nothing after the colon.

- **`storescp` and `qrscp` admit only the callers they are given** (#351).
  Both answered anyone who reached the port and named their AE title.
  `-allow` takes calling AE titles, and IP addresses or CIDR ranges, comma
  separated and repeatable, and hands them to `SCPConfig.Admit`. With both
  kinds a caller needs a listed title and a listed address. Any other caller
  is refused before anything is negotiated: an unlisted title as
  calling-AE-title-not-recognized, which dcmtk's `echoscu` prints as `Reason:
  Calling AE Title Not Recognized`, and an unlisted address with no reason
  given, since PS3.8 Table 9-21 has none for an address. The server prints
  its list when it starts and a line for each caller it refuses. A host name
  is not resolved. `-allow` covers DIMSE only: `qrscp -web` has its own
  token.

- **A C-STORE SCP can take the data set as a stream** (#317). `HandleCStore`
  is given a decoded data set, which the SCP built by holding every
  fragment of the message in memory and then decoding it: memory grew with
  the instance, once for the bytes and again for the values, and a handler
  that wrote a file wrote this library's encoding of the data set rather
  than what the peer sent. A handler that also implements `CStoreStreamer`
  is given the command, the transfer syntax of its presentation context,
  and an `io.Reader` over the data set's bytes exactly as received, read
  from the association as the handler reads. A 1 GiB instance is received
  with the heap under 15 MiB, where `HandleCStore` peaks at 278 MiB for an
  eighth of that, and a slow handler slows the peer through TCP.
  `WriteCStoreFile` writes the stream as a Part 10 file, File Meta
  Information built from the command and then the bytes untouched; dcmtk's
  `dcmdump` and pydicom read the files, and their data sets are what
  `storescu` and pynetdicom sent, byte for byte, for implicit and explicit
  little endian and RLE. `MaxDataSetSize` still applies, counted as the
  bytes pass. A handler that does not implement it is served as before.
  A data set that does not arrive whole ends the read with an error that is
  `io.ErrUnexpectedEOF` and never `io.EOF`, by `==` or by `errors.Is`,
  whatever cut it short: a connection the peer closes reports an error that
  wraps `io.EOF`, and a handler testing for the end with `errors.Is` would
  have kept a truncated file as the instance. `WriteCStoreFile` checks the
  UIDs the peer put in the command (PS3.5 9.1) before it writes anything and
  refuses with `ErrInvalidSOPInstanceUID` or `ErrInvalidStoreCommand`, and
  leaves out an AE title that is not one. A C-STORE-RQ that says no data set
  follows is refused with 0xC000 without the handler being called.
  `CompositeHandler` passes the stream to a store handler that implements
  `CStoreStreamer`.

- `CStoreRequest` carries the command's Priority, Move Originator AE Title
  and Move Originator Message ID to the handler, whichever way it takes the
  store. `HandleCStore` was given none of them.

- `filewriter.EncodeFileHeader` returns the preamble, `DICM` and File Meta
  Information that come before a data set, for a writer that has the data
  set encoded already.

- **`dicomdir` writes and lists a DICOMDIR** (#348). `fileset.WriteDICOMDIR`
  and `ReadDICOMDIR` existed, and indexing a directory still meant writing a
  program. `go-dicom dicomdir <directory>` writes the DICOMDIR of the DICOM
  files under it, and `dicomdir --list <DICOMDIR or directory>` prints one as
  a tree, or as JSON with `schemaVersion` 1. A File ID is at most eight
  components of at most eight characters from A-Z, 0-9 and `_` (PS3.10 8.5),
  which `ct.dcm` is not: the command refuses by name, every such file at
  once, and writes nothing. It never renames. `--copy-to <new directory>`
  copies the files there as `DICOM/IM000001` onward and indexes the copies.
  A data set without the file meta information of Part 10 is left out and
  named, as is anything that is not DICOM; an existing DICOMDIR is replaced
  only with `--force`. `fileset.ValidFileID` exports the File ID check.

- **`sr` prints a structured report as a document** (#359). The `sr` package
  reads a content tree and no command printed one; `show` gives the flat
  element list, which does not read as a report. `go-dicom sr file.dcm` prints
  a header and then the content items as an indented tree: relationship, value
  type, concept name and value, with a number's unit, a code's scheme, dates
  and times written as people read them, the SOP class and instance an
  IMAGE, WAVEFORM or COMPOSITE item points at (frames, segments, channels and
  presentation state too), spatial and temporal coordinates, and an item that
  only refers to another as `-> 1.2.3`. `--json` gives the same tree with each
  item's position and `schemaVersion` 1. Compared with dcmtk's `dsrdump` on
  the three reports of the pydicom corpus and one more with what they lack:
  the same nodes in the same order with the same values.

- **A data set can be written back without its pixels in memory** (#331).
  `filereader.DICOMFile.GetDatasetWithValuesInFile` gives a file read with
  `ReadOptions.SkipBulkData` as a data set whose skipped values say where
  they are (`dataelem.ValueInFile`), and `filewriter`'s `SetValueSource`
  copies them from that file as each element is written, a megabyte at a
  time, swapping byte order when the target's differs. The file is the one a
  whole read writes, lengths, sequences and encapsulated fragments included:
  across pydicom's corpus, 151 writes in 11 transfer syntaxes are identical
  byte for byte. A deflated file is refused by name, since its values are
  not in the file; an element whose value is in the file, written with no
  source, is an error and never an empty value, and `dataelem.ValueBytes`,
  and with it the network encoder, refuses one too.

- **An instance is checked against what its SOP class requires** (#383).
  Nothing in the library knew what a CT must hold: a CT with no Modality,
  Patient ID or study and series UIDs, and Bits Stored 99, was read, shown
  and sent without a word. Package `validate` and `go-dicom validate` check
  an instance against its IOD: the modules PS3.3 Annex A gives it, and in
  each one that is Mandatory or present, every attribute's Type, its value
  multiplicity, its Enumerated Values (an error) and Defined Terms (a
  warning), and the number of items of a sequence, into sequences at any
  depth. Each finding names the tag, the path through the sequences, the
  module, the rule and the section of PS3.3 it is in. The tables are
  generated from the standard's own XML, PS3.3 and PS3.4 2026d, by
  `scripts/iod-tables.py`: 153 IODs and 528 module and macro tables, for 164
  Storage SOP classes, and none of it is typed by hand. Conditions are prose
  in PS3.3, and none is evaluated: a Conditional module, an absent Type 1C
  or 2C attribute, and a macro included under a condition are reported as
  not checked, with the condition, never passed. That CT gets its eight
  errors and nothing else; across pydicom's corpus 71 files are checked and
  the rest are refused by name for having no SOP Class UID. `--json` gives
  the findings to a program, and the exit status is 3 for errors and 2 for
  warnings. No other validator was at hand to compare with, so five corpus
  files were compared with the standard by hand.

- **`modify` sets, inserts and deletes attributes of a file** (#332). The
  library could change a data set and write it back in any syntax, and no
  command reached it, so fixing a patient name meant writing Go or reaching
  for `dcmodify`. `-set` changes what is there, `-insert` creates what is
  not, with the sequences and items on its path, and `-delete` removes an
  attribute or an item; paths are dcmodify's, by keyword or tag:
  `ReferencedSeriesSequence[0].SeriesInstanceUID`, `[*]` for every item. A
  private attribute is named with its creator, `(0029,xx10,"ACME 1.0")`,
  and an insert reserves the block. Every value is checked against its VR
  and multiplicity before anything is written. The transfer syntax is kept
  and the pixel data copied as read; a new SOP Instance UID only with
  `-new-uid`; the input is changed only with `-in-place`. Checked against
  pydicom making the same edits over pydicom's corpus: identical, element by
  element, in 73 of the 77 files either reads; the other four are files the
  reader already treats differently (two truncated values it drops, two
  private sequences in an implicit VR file, #354).

- **A data set is compressed to RLE Lossless and JPEG-LS Lossless in place**
  (#363). Both were written only when a network send needed them, by code in
  the network package, so a file could be written in neither.
  `Dataset.CompressRLELosslessInPlace` and
  `Dataset.CompressJPEGLSLosslessInPlace` sit beside the JPEG 2000 and JPEG
  Baseline methods, and the network now uses them: one coder for a file and
  a send. dcmtk (`dcmdrle`, and `dcmdjpls`, which is CharLS) and pydicom's
  decoders return the samples coded for every image of pydicom's corpus that
  can be written in each: 56 as RLE, 48 as JPEG-LS.

- **`compress` and `decompress` write a file in another transfer syntax**
  (#390). The library's four coders and its decoders had no command, so
  this meant writing Go or using dcmtk. `compress -syntax rle|jpeg-ls|
  jpeg2000` is lossless and keeps the instance's UID; `-syntax jpeg` is
  JPEG Baseline, lossy, and refused without `-quality`; its file records the
  loss and is a new instance with a new SOP Instance UID (PS3.3
  C.7.6.1.1.5). A UID works as well as a name. What no coder here writes is
  refused by name; lossy JPEG 2000, JPEG Lossless, 12-bit JPEG and JPEG-LS
  Near-Lossless, refused at first, are written since their coders came
  (`compress` writes every syntax the library writes, below).
  `decompress` writes native pixel data and keeps the UID and
  any record of a loss. Over pydicom's corpus, pydicom and dcmtk decode
  every lossless output to the source's samples (RLE 47, JPEG-LS 47, JPEG
  2000 44 by pydicom), and the 16 JPEG outputs to within 2 of each other.

- **`create` makes a DICOM file from DICOM JSON, a picture or a PDF**
  (#402). `convert` went one way, and nothing made a file. From DICOM JSON
  (PS3.18 Annex F), read with the reader the DICOMweb client uses; from a
  PNG or JPEG, a Secondary Capture image (PS3.3 A.8.1), the JPEG put in as
  it is in JPEG Baseline and recorded as lossy, the PNG decoded; from a PDF,
  an Encapsulated PDF (A.45.1) with its length beside it. UIDs come from the
  library's generator; the patient and study from `-template` or flags.
  `convert --format dicom-json` writes what `create` reads: the existing
  `json` format has no sequences or binary values and stays as it is.
  Checked: 66 of the 74 corpus files pydicom reads come back from DICOM JSON
  as the same data set (six have no SOP Class UID and are refused, two are
  truncated files the reader drops a value of), and so does pydicom's own
  `to_json` of five; pydicom shows the pictures' pixels as PIL reads them;
  `dcmdecap` gives back the PDF byte for byte; `dcmdump` reads every file.

- **A file or a send can be compressed to lossless JPEG** (#336). Nothing
  wrote T.81 Process 14, so a peer that accepted only `.57` or `.70` could
  not be sent an image, though both decoded here.
  `Dataset.CompressJPEGLosslessSV1InPlace` writes `.70`, each sample
  predicted from the one to its left, and `Dataset.CompressJPEGLosslessInPlace`
  writes `.57` with the predictor that codes each frame smallest. Both
  syntaxes are now ones a send transcodes to. The coding is exact: 2 to 16
  bits, signed or unsigned, gray or color, with Huffman tables built for each
  frame, since the example tables stop at 11 bits. `compress.EncodeJPEGLossless`
  codes one frame. dcmtk and libjpeg decode every image of pydicom's corpus
  written in either syntax to the samples that went in, and the
  interoperability suite has dcmtk check it.

- **JPEG 2000 in every progression order, with any precincts** (#346).
  The decoder read only LRCP and RLCP with one precinct per resolution, and
  refused the RPCL, PCRL and CPRL orders and a coding style with its own
  precinct sizes. RPCL with precincts is a common encoder default, so a file
  written for resolution or spatial access could not be displayed without
  an external decoder. All five orders and user-defined precincts now
  decode. OpenJPEG returns the same samples on 95 codestreams across depths,
  signs, component counts, tiles, image offsets, layers and both wavelets,
  and CI checks it on every push.
  A codestream that declares a one-sample precinct above the lowest
  resolution is refused, as T.800 A.6.1 requires and as OpenJPEG does.
  `opj_compress -c` writes one when the precinct list runs out too soon.

- **JPEG 2000 with the code-block style options** (#372). Selective
  arithmetic coding bypass, reset of context probabilities, termination on
  each coding pass, vertically causal context, predictable termination and
  segmentation symbols were each refused. Encoders use them for error
  resilience, speed and hardware. All six decode, in any combination, with
  a block split into several codeword segments across layers. OpenJPEG
  returns the same samples for all 63 combinations, and with tiles,
  precincts, a position-driven order and the 9/7 filter. A block coded
  without them takes the loop it took before.

- **JPEG 2000 with a region of interest** (#396). An RGN segment, which an
  encoder writes to give part of the image priority by the Maxshift method,
  was refused in the main header and taken for an unexpected marker in a
  tile-part header. Both now decode: the band's bit planes are counted s
  higher and every coefficient of 2^s or more is scaled back down. OpenJPEG
  returns the same samples across shifts, components, layers, tiles,
  precincts, the style options and the 9/7 filter. With selective
  arithmetic coding bypass as well, OpenJPEG 2.5.4 cannot decode its own
  lossless output, and this decoder returns every sample that was encoded.

- **JPEG 2000 with progression order changes, and JP2 boxes with 64-bit
  lengths** (#417). A POC segment, which divides a tile's packets into
  volumes each in its own order, was refused in the main header and taken
  for an unexpected marker in a tile-part header, which is where
  `opj_compress -POC` writes it. Both now decode, and a packet an earlier
  volume carried is not read again. A JP2 box giving its length in 64 bits
  was refused, and is now read. OpenJPEG returns the same samples. Packed
  packet headers are still refused by name.

- **The DICOMweb server serves frames** (#330). `…/instances/{uid}/frames/1`
  answered 404, and a web viewer loads an image by frame, so none could show
  what `qrscp -web` holds. `GET …/frames/{list}` now answers with one part
  per frame, in the order asked: uncompressed (`application/octet-stream`,
  Explicit VR Little Endian) by default, a compressed frame decoded for it;
  as stored for `transfer-syntax=*` or the frame's own type (`image/jpeg`,
  `image/jls`, `image/jp2`, `image/dicom-rle`). A frame is read from the file
  by where it lies, so one frame of a 200-frame image costs that frame:
  `filereader.DICOMFile.FrameRanges` says which bytes hold each frame, with
  the Extended and Basic Offset Tables and a frame split over fragments
  (`encaps.FrameRanges`, which shares its rules with `encaps.Frames`), and
  `Dataset.DecodeFrame` decodes one. A frame number that is not in the image
  is 404, a list that is not frame numbers 400, and a compressed type the
  frame is not held in 406. Across pydicom's corpus, 56 files, seven of them
  multi-frame: every frame is the bytes pydicom divides out of the same file,
  and Orthanc sends the same bytes for 49 of them; two more are 32-bit big
  endian, which Orthanc reverses in two-byte words and pydicom does not.

- **The DICOMweb server serves bulk data, and metadata points at it**
  (#368). Metadata left each value over 1 KiB out and named it by its VR
  alone, so an overlay, an icon, a document or the pixels could be had only
  by downloading the instance. Each now carries a `BulkDataURI`
  (PS3.18 F.2.6), inside a sequence as well, and
  `…/instances/{uid}/bulkdata/{tag}[/{item}/{tag}…]` serves the value, read
  from the file by where it lies: `application/octet-stream`, little endian.
  Pixel Data is sent as its frames are: one part a frame in their own type
  when that is asked for, otherwise every frame in one part, uncompressed.
  Across pydicom's corpus, all 61 URIs that metadata gives serve the bytes
  pydicom reads at that place in the file.

- **The DICOMweb server serves the bulk data of a study, a series or an
  instance in one answer** (#454). `/studies/{uid}/bulkdata`, the series'
  and the instance's answered 404, so a client that held a series' metadata
  asked for each value on its own. They are served now (PS3.18 Table
  10.4.1.5-1): every value metadata names, a part each, with the
  `BulkDataURI` metadata gives it as the part's `Content-Location` (PS3.18
  8.6.1.2), one instance open at a time and each value read from the file
  by where it lies. Pixel Data is uncompressed in one part, or, for
  `transfer-syntax=*`, compressed frames as stored, a part a frame at the
  frame's resource. Another type than
  `multipart/related; type="application/octet-stream"` is 406, and a
  resource with no bulk value 204. Across pydicom's corpus, each of the 56
  instances' bulk data holds exactly the values its metadata names, at
  those URIs, with the bytes pydicom reads. Orthanc 1.13 answers 404.

- **The DICOMweb server renders images and thumbnails** (#382).
  `…/rendered` and `…/thumbnail` answered 404. They are served now for an
  instance and for frames, and the thumbnail for a series and a study too,
  as JPEG or PNG by `Accept`, through `Dataset.RenderFrame` on a frame read
  by position. `window=center,width,function`, `viewport=vw,vh[,sx,sy,sw,sh]`
  and `quality` are applied. What is not done is refused, not ignored: a
  flipped region, a conversion into a named color space (`iccprofile=srgb`
  and the others; `iccprofile=yes` embeds the image's own profile, #546
  below), a malformed parameter are 400, GIF and the
  other types 406, a study or series rendered whole, or an instance with no
  image, 501; `annotation` is answered with the picture and a `Warning: 299`
  that says it was not drawn. `RenderOptions.Window` gains `Function`, so a
  window given by the caller can be LINEAR_EXACT or SIGMOID. Across
  pydicom's corpus, 21 grayscale frames are within one level of pydicom's
  windowing and 26 color frames within two levels of its pixels, but for
  four lossy JPEGs whose subsampled chroma the two decoders upsample
  differently at color edges.

- **The DICOMweb server serves the frames of float and packed 1-bit
  images** (#441). An image held in Float Pixel Data (7FE0,0008) or Double
  Float Pixel Data (7FE0,0009), a Parametric Map for one, was answered as an
  instance with no pixels (404). A 1-bit image whose frame is not a whole
  number of bytes, 5 x 5 for one, was answered 500: its frames are packed with
  no padding between them (PS3.5 8.1.1), so all but the first start inside a
  byte, and `FrameRanges` refused it. Float frames are now sent as
  `application/octet-stream`, their floats little endian whatever the file's
  byte order. A packed 1-bit frame is sent as a 1-bit image of one frame is
  laid out: its first pixel in the lowest bit of the first byte, zero bits
  after its last; its rendered picture is drawn too. A float image is not
  drawn, and its rendered resource says so (501). `FrameRanges` gives such a
  frame the bytes that hold its bits, and `DICOMFile.FrameFirstBit` the bit
  it starts at; `DICOMFile.PixelDataElement` finds whichever of the three
  pixel elements an image has. Files pydicom writes, float and double, little
  and big endian, and a 3-frame 5 x 5 1-bit image: every frame equals
  pydicom's `pixel_array`. Orthanc 1.13 answers all three with 400.

- **A file or a send can be compressed to JPEG-LS Near-Lossless** (#337).
  The JPEG-LS encoder coded NEAR 0 only, so `1.2.840.10008.1.2.4.81` was
  refused by name and a peer that accepted only it could not be sent an
  image. `compress.EncodeJPEGLSNearLossless` takes the allowed error, and
  every sample decodes to within it. `Dataset.CompressJPEGLSNearLosslessInPlace(near)`
  writes a file in it, marked Lossy Image Compression `01` with its ratio
  and `ISO_14495_1` when the error is above zero. A send that needs `.81`
  uses `NetworkConfig.JPEGLSNear`; at the default, zero, the image is coded
  losslessly under that syntax, so nothing is lost unasked. A signed image
  is coded only losslessly, as dcmtk does. dcmtk and libjpeg decode every
  unsigned image of pydicom's corpus coded at NEAR 1, 2 and 5 to within the
  error and to the same samples as each other, and the interoperability
  suite has dcmtk check it at NEAR 2.

- **A file or a send can be compressed to 12-bit JPEG** (#338). JPEG
  Baseline is 8-bit, so a CT, MR or CR of 12 bits could be written lossy
  only by dropping 4 bits, which was refused, and a peer that accepted only
  `1.2.840.10008.1.2.4.51` could not be sent one.
  `Dataset.CompressJPEGExtendedInPlace(quality)` writes JPEG Extended: 12
  bits for an image of up to 12 stored in 16, 8 bits for an 8-bit one, with
  Huffman tables built for each frame since the example tables do not hold
  12-bit coefficients, marked Lossy Image Compression `01` with its ratio
  and `ISO_10918_1`. A send needing `.51` uses `NetworkConfig.JPEGQuality`,
  as JPEG Baseline does, and is refused without it. Signed images and more
  than 12 bits stored are refused by name. `compress.EncodeJPEGExtended`
  codes one frame. dcmtk and libjpeg decode every corpus image that fits; at
  quality 90 the size and PSNR match dcmtk's own encoder at the same
  quality.

- **A file or a send can be compressed to lossy JPEG 2000** (#339). The
  JPEG 2000 encoder was lossless only, so `1.2.840.10008.1.2.4.91` was
  refused by name and a peer that accepted only it could not be sent an
  image. `jpeg2000.EncodeLossy` codes the irreversible 9/7 wavelet, the
  irreversible component transform and a quantization step for each
  subband, and meets a compression ratio or a PSNR.
  `Dataset.CompressJPEG2000InPlace` writes a file in it: an RGB image
  becomes `YBR_ICT`, a signed one stays signed, and the data set is marked
  Lossy Image Compression `01` with its ratio and `ISO_15444_1`. A send
  needing `.91` uses `NetworkConfig.JPEG2000Rate` and is refused without
  it. A ratio a small image cannot meet is refused rather than met with an
  empty picture. OpenJPEG and pylibjpeg-openjpeg decode every corpus image
  coded at 10:1 and at 45 dB, and at the same size the PSNR matches
  OpenJPEG's own encoder or betters it by a few tenths of a decibel. A PSNR
  is met by searching for the step; a ratio, met the same way at first, is
  met by the pass-by-pass truncation of Annex J.14 (#552, above).

- **`compress` writes every syntax the library writes.** It offered RLE,
  JPEG-LS Lossless, JPEG 2000 Lossless and JPEG Baseline, and refused the
  rest by name. It now also writes `-syntax jpeg-lossless` (`.57`) and
  `jpeg-lossless-sv1` (`.70`), and the lossy ones only when asked with
  their parameter: `jpeg-ls-near -near N` (`.81`; `-near 0` is lossless
  and keeps the UID), `jpeg-extended -quality Q` (`.51`), and
  `jpeg2000-lossy -ratio R` or `-psnr DB` (`.91`). A lossy file records
  the loss and is a new instance, as `jpeg` already did; a parameter given
  to a syntax that does not take it is refused. dcmtk, libjpeg and OpenJPEG
  decode what it writes in each new syntax.

- **`create` makes a file for each object of a DICOM JSON array, and reads a
  BulkDataURI that names a local file** (#448). An array of more than one
  object, which is what a DICOMweb metadata response is, was refused ("one
  file is made from one"), and any value held at a BulkDataURI was refused
  because the reader would have written it empty. Now an array makes one file
  for each object in the output directory, named by SOP Instance UID as `wado`
  names them, with nothing written when any object is refused or two share a
  UID. A BulkDataURI that is a `file:` URI or a path is read into the value
  from inside `-bulk-dir` (by default the JSON file's directory), links
  followed, so JSON from a server cannot pull another file of the machine into
  the one made; a `http:` or `https:` one is refused by name and not fetched,
  since a command that makes a file does not reach the network unasked. Checked
  against the JSON pydicom writes for a list of instances, with its values
  inline and with them in files, and against the metadata and bulk data
  `qrscp -web` serves: each comes back as the original data sets. An array of
  one object, and every object that worked, are as they were.

- **`sr` prints what it left out: verifying observers, predecessor documents,
  nested template identifiers and Real World Value Mapping references**
  (#455). The help said the document's verifier and the reports it replaces
  were not printed, and a reader had to fall back on `show`. The header now
  lists each verifying observer (name, organization, time and code) and each
  predecessor document with its series and study; an item built from a
  template other than the root's ends with `# TID 1411 (DCMR)`, as dsrdump's
  `+Pt` prints it; an image reference ends with `mapped by` and the mapping
  instances it names. `--json` has them as `verifyingObservers` and
  `predecessorDocuments` in the document, `template` on an item and
  `realWorldValueMappings` in a reference, each present only where the report
  has it, so `schemaVersion` stays 1 under the rule it already had: it changes
  when a field is renamed, removed or changes its meaning, not when one is
  added. A report with none of them prints as it did. Compared with dcmtk's
  `dsr2xml +Wt` and `dsrdump +Pt` on four reports written with pydicom (all
  four features, none, several predecessor studies and series, an image with a
  presentation state and a mapping deep in the tree) and on `test-SR.dcm`: the
  same observers, predecessor instances, templates and mappings. The identical
  documents of a report are still not printed.

- **`-allow` pairs a title with an address, and its list can be read from a
  file** (#462). `-allow` kept titles and addresses as two lists a caller had
  to match both of, so "PRISMA1 only from 10.0.0.5" could not be said:
  `PRISMA1@10.0.0.5` was read as an AE title that nobody has, and the server
  refused its own scanner. `TITLE@ADDRESS` (an address or a CIDR range) now
  admits that title from there and from nowhere else; each pair is a way in of
  its own beside the titles and addresses given together, whose rule is as it
  was. An @ in a title that is not followed by an address stays a title, and
  one followed by something that reads as an address and is not (`CT@10.0.0`)
  is an error. `-allow-file` reads entries from a file, one to a line, with `#`
  comments on a line of their own or after a space, and is joined with `-allow`;
  a file with no entry, or none that is there, stops the server, since an empty
  list admits every caller. A listed title calling from an address it is not
  admitted from is refused with no reason given, as an unlisted address is,
  since "not recognized" would be untrue of it, and the server prints which.
  Checked with dcmtk's `echoscu` and pynetdicom against `storescp` and
  `qrscp`: admitted and refused callers, and the reason each is shown, match.
  Admission by TLS client certificate is not part of `-allow`: it names a
  certificate by subject, SAN or fingerprint, a third kind of entry, and would
  be a flag of its own.

- **`validate` evaluates the conditions PS3.3 states in a fixed form**
  (#449). Every Type 1C and 2C attribute and every Conditional module was
  reported "not checked", so a CT image with no Pixel Data and no Pixel Data
  Provider URL passed with exit status 0. The generator now reads a
  condition as data when the whole of what PS3.3 says about presence is one
  sentence of a few forms naming one attribute by its tag ("Required if
  Pixel Data Provider URL (0028,7FE0) is not present", "... is present",
  "... has a Value of YES", "Image Type (0008,0008) Value 1 is ORIGINAL or
  MIXED", "... is present and has a Value of X"), with "May be present
  otherwise" when it is said. Of 1681 Type 1C and 2C attributes in the tables
  of PS3.3 2026d, 580 are read so, and 25 of 316 Conditional modules; the
  rest, and any sentence matching a form only in part, stay prose and are
  still reported as not checked with their text. An attribute or module
  absent where its condition holds is an error, and so is one present where
  it does not hold unless PS3.3 allows it otherwise (PS3.5 7.4.2, 7.4.4;
  PS3.3 A.1.3.2). Over pydicom's corpus, seven findings are new, each
  checked against the file with pydicom, and 524 fewer are not checked.
  Exit statuses and `--json` are as they were.

- **`validate` checks the functional groups of an enhanced multi-frame
  image** (#463). The IOD's Functional Group Macros table was not read, so
  an Enhanced CT with Pixel Measures removed, with Frame Content moved into
  the shared item, or with a frame missing its Plane Position, passed with
  no error. The generator now reads the 29 Functional Group Macros tables of
  the enhanced Storage IODs (437 rows), with each macro's usage, condition
  and where it may be ("May not be used as a Shared Functional Group"), and
  the 105 macro tables they name. A macro the IOD requires must be in the
  shared item or in every frame's, none may be in both or where the table
  forbids it, the per-frame sequence holds one item for each frame, and
  each macro present is checked attribute by attribute, a fault found in
  many frames being one finding that says in how many. Reading those tables
  also reads 65 more Type 1C and 2C conditions as data, among them the
  "..., may be present otherwise." form many of them use.

- **`validate`'s findings are compared with the standard on ten more IODs**
  (#482). No other IOD validator can be run where it is built (`dciodvfy`
  and the Python `dicom-validator` are not installed), and CONFORMANCE said
  so without saying what had been compared instead. Ten corpus files of ten
  IODs (RT Structure Set, RT Plan, RT Ion Plan, Segmentation, both
  Ultrasound IODs, Basic Text and Comprehensive SR, 12-Lead ECG, Secondary
  Capture) were compared with PS3.3 by hand: each of their ten errors is a
  real defect of the file, and a second reading of the tables found no
  missing Type 1 or Type 2 attribute of a Mandatory module that it had not
  reported. CONFORMANCE §8.6 says what was compared, and what was not.

- **A read logs to a logger of its own** (#481). A file read logged only to
  the global `config.Logger`, stderr by default, so a server could not give
  one read its own logger, or keep one read quiet, without changing it for
  every read in the process. `ReadOptions.Logger` takes a `*slog.Logger` for
  everything the read logs, the reader, the character set decisions and the
  validation `GetDataset` runs, and none of it reaches the global one; nil
  is the global one, as before. `slog.New(slog.DiscardHandler)` reads
  silently. The logger is carried in a context, by the new
  `config.WithLogger` and `config.LoggerFromContext`, to `charset`'s
  `WithContext` functions and the new `Dataset.AddWithContext` and
  `AddSequenceWithContext`. The character set lines printed the file's own
  Specific Character Set value; they now name only the defined term assumed,
  or the length of one that is not a term.

- **Attributes are read without linking the codecs** (#498). `filereader`
  was the only way to read a file, and it depends on `dataset`, `encaps`,
  `compress`, `compress/jpeg2000`, `pixels` and `waveforms` through
  `GetDataset`, `FrameRanges` and `GetWaveforms`, so a program that only
  reads attributes linked them all. The new `filereader/attributes` package is
  the parser alone: `Read`, `TextEncodings` and `DecodeText`, returning the
  same element types as `filereader`. A test runs `go list -deps` on it and
  fails if any of those packages, or `dataelem`, joins its dependencies, and
  another holds its elements to `GetDataset`'s for every corpus file. The
  parser moved to an internal package that `filereader` is now built on;
  every `filereader` identifier is where it was, the element types by alias
  and printing with `%T` as they did (`*filereader.DataElementValue`).
  A program that prints a file's attributes is 235 KB smaller built this
  way (5.67 MB against 5.91 MB). What it saves depends on what else a
  program calls, since the linker drops unreachable code.

- **What a server accepts can be set before it listens** (#468). The abstract
  and transfer syntaxes could only be set by method, and a `Server` exists only
  once `StartServer` has started accepting, so a peer that connected in the
  gap negotiated with the defaults: a storage archive accepted Study Root FIND
  and MOVE from it. `SCPConfig.AbstractSyntaxes` and
  `SCPConfig.TransferSyntaxes` are read before the listener opens. Nil keeps
  the defaults; a non-nil list is used exactly as given, so an empty one
  accepts nothing. `StorageAndVerificationSyntaxes()` returns Verification and
  every storage class. The setters still work.

- **A server can stop without cutting the stores in progress** (#464).
  `Server.Stop` cancels the context every handler is given before anything
  else, so a C-STORE in flight was cut wherever it was: dcmtk's storescu,
  sending a 96 MiB instance, was reset partway and failed. `Server.Shutdown(ctx)`
  closes the listener, refuses an association asked for on a connection
  already open (rejected-transient, temporary-congestion), aborts at once an
  association waiting for its next request, since everything it sent was
  answered, and lets one in the middle of an operation finish it and release.
  When `ctx` ends first, what is left is aborted and the returned
  `*ShutdownError` counts the associations cut short. The same storescu send
  is now answered Success and released. `Stop` is unchanged.

- **An abort says why** (#470). A timeout, a protocol violation by the peer,
  a handler that panicked and an unknown command all sent an A-ABORT that was
  reported to events with nothing but the PDU, and a timeout and a panic were
  byte for byte the same. The EVTPDUSent and EVTAssocAborted of an A-ABORT this
  side sends now carry `Event.LocalAbort`, with its `Cause`
  (`AbortCauseTimeout`, `AbortCauseProtocolViolation`, `AbortCauseHandlerPanic`,
  `AbortCauseStopping`, `AbortCauseRequested`) and the error behind it. An
  abort the peer sent has none. The PDU on the wire is unchanged, and the
  `-events` log does not write the cause.

- **A failed TLS handshake is an event** (#471). A TLS server runs the
  handshake inside its read of the A-ASSOCIATE-RQ, so a client it turned away
  left only a log line, and events saw the connection open and close as for a
  port scan. It now emits `EVTTLSHandshakeFailed`, before any association
  exists, with the client's address and a `*TLSHandshakeError` whose `Check`
  names what failed: `TLSCheckNotTLS`, `TLSCheckNoClientCertificate`,
  `TLSCheckUnknownAuthority`, `TLSCheckCertificateInvalid`,
  `TLSCheckPeerAlert`, `TLSCheckProtocol` or `TLSCheckConnection`. It carries
  nothing of the client's certificate: crypto/tls's verification error holds
  the certificates themselves, and is not passed on. `OnAny` includes it, so
  the `-events` log of a TLS server writes an `EVT_TLS_HANDSHAKE_FAILED` line
  where it wrote none.

- **A server or a client can have its own logger** (#472). Every line the
  network package logged went through the global `DefaultLogger`, and the
  lines name AE titles, addresses and SOP Instance UIDs, so two servers in one
  process logged into one stream that did not say which was which.
  `SCPConfig.Logger` and `SCUConfig.Logger`, a `*slog.Logger` as
  `filereader.ReadOptions.Logger` is, take everything that server or client
  logs, at every level: its associations and their negotiation, refusals, a
  handler panic, a timeout, a failed TLS handshake, the associations a server
  opens itself, a panic in a handler of its events, and a `Server`'s start-up
  line (`Server.Logger` writes there). Nothing of it reaches the global logger.
  Nil keeps the global one. The validation warnings of the `dataset`,
  `dataelem` and `charset` packages while a data set is decoded go there
  too (#503, under Fixed).

- **The DICOMweb server encodes a frame into the syntax a request names**
  (#474). A frame was sent in a compressed type only when the instance was
  stored in it; anything else was 406, "nothing is encoded on request",
  though the library has encoders for most of them. Now a frame is encoded
  with them (PS3.18 8.7.3.3.2): RLE Lossless, JPEG-LS Lossless and
  Near-Lossless, JPEG Lossless (Process 14 and SV1), JPEG Baseline and
  Extended, and JPEG 2000 Lossless and lossy. A type named without a syntax
  gets its default from Table 8.7.3-5, which is lossless for every type. A
  lossy syntax is used only when the request names it, and loses what
  `dicomweb.WithFrameEncoding` sets: JPEG quality 90, JPEG-LS NEAR 2 and JPEG
  2000 at 10:1 unless told otherwise. The forms are taken in the order the
  request lists them. JPEG 2000 Part 2, an image the coder does not take
  (16 bits to JPEG Baseline, for one) and a frame held lossy, which is not
  coded again, are 406 with the reason. Seven corpus images were asked for
  in every syntax and each returned frame was decoded by pylibjpeg's
  libjpeg and OpenJPEG or pydicom. Lossless encodings (32) decoded to the
  stored pixels, JPEG-LS near-lossless within 2, and JPEG and lossy JPEG 2000
  at 38 dB or better. The interop job installs pylibjpeg for this step.

- **`upsscu` works Unified Procedure Steps** (#500). The library serves UPS,
  but its SCU has no UPS call, and no command sent one, so a performer or a
  test of a UPS SCP had to be written in code. `upsscu` builds each
  operation from the SCU's N-DIMSE primitives and C-FIND, on the SOP class
  PS3.4 CC.2 defines it on:
  - `-create` (N-CREATE SCHEDULED, Push);
  - `-query` (C-FIND, Query, answers with their sequences);
  - `-get` (N-GET, Pull);
  - `-claim` (Change State to IN PROGRESS with a Transaction UID it prints);
  - `-set` (N-SET with that Transaction UID);
  - `-complete` and `-cancel` (Change State with it);
  - `-request-cancel` (Push).

  `-json` adds a DICOM JSON object to what is sent. A refusal prints its
  status and exits nonzero. Watch is left out, since no command receives
  the event reports. Run against pynetdicom's UPS SOP classes in
  `scripts/interop-test.sh`: one step's whole life, each request on its SOP
  class, and a completion under another Transaction UID (C301H) and a
  cancellation of a final step (C311H) refused.

- **`wlmscp` serves a Modality Worklist from a directory of files** (#506).
  The command line could ask a worklist (`findscu -worklist`) and not answer
  one, so a modality, or `findscu -worklist` itself, could not be tested
  against this tool alone. `wlmscp -dir` serves the worklist files of a
  directory, one entry per file, with File Meta Information or without, as
  dcmtk's `wlmscpfs` does. It reads the directory again at every query, so
  a file added, changed or removed while it runs is served as it is; a file
  that is not a worklist entry, not DICOM or with no Scheduled Procedure Step
  Sequence, is not served and is reported once. It answers Modality Worklist
  C-FIND by package `matching`, the step matched item by item and each
  answer holding the keys asked for, answers C-ECHO, refuses every other SOP
  class, and takes `-tls`, `-events` and `-allow`. Over dcmtk's sample
  worklist database, dcmtk's `findscu -W` and pynetdicom get the same
  entries, attribute for attribute, from `wlmscp` as from `wlmscpfs`, for 14
  queries by modality, date, date range, time range, station, patient name
  with wildcards, universal matching and one that matches nothing; so does
  `go-dicom findscu -worklist`. They differ on a name in another case:
  `wlmscp` finds VIVALDI^ANTONIO for `vivaldi*`, as the archive does, and
  `wlmscpfs` does not.

- **The JPEG 2000 decoder decodes High-Throughput code-blocks** (#403). An
  HTJ2K codestream (ISO/IEC 15444-15, ITU-T T.814) keeps everything of Part 1
  but the block coder, and `jpeg2000.ParseCodestream` stopped at its CAP
  marker: `unexpected marker FF50`. `compress/jpeg2000` now reads the CAP
  segment and decodes HT code-blocks, the cleanup pass and the SigProp and
  MagRef refinement passes, written from the standard's text, inside the
  existing decoder, so tiles, precincts, progressions, layers and both filters
  carry over. pydicom-data's two HTJ2K files and openjpeg-data's HT
  codestreams decode to OpenJPEG 2.5.4's samples, exactly where reversible, and
  so do 390 codestreams transcoded to HT by the tests from `opj_compress`
  output at 8 to 16 bits, signed and unsigned, gray and color. HTJ2K pixel
  data in a data set decodes through it (the next entry). Placeholder
  passes, more than one HT set, a region of interest on HT blocks, and HT and Part 1 blocks mixed in one tile-component are
  refused by name; HTJ2K is not encoded.

- **High-Throughput JPEG 2000 images decode** (#403). Pixel data in
  `1.2.840.10008.1.2.4.201`, `.202` and `.203` was refused by name since #404:
  `the pixel data is in High-Throughput JPEG 2000 Image Compression ...,
  which is read and carried and not decoded`. It now decodes through the JPEG
  2000 decoder wherever pixel data is decoded: the samples, rendering,
  `decompress`, `convert`, redaction, DICOMweb frames (as stored, typed
  `image/jphc`), and a send to a peer that accepts only uncompressed syntaxes.
  pydicom-data's `.201` file decodes to pydicom 3's samples; no third-party
  `.202` file exists, so a generated RPCL one, wrapped by pydicom 3, is in the
  tests with two others, and all three decode to pydicom's samples. Nothing is
  encoded into HTJ2K. JPEG XL stays refused by name.

- **The text detector finds a clock and short labels in a small fixed-pitch
  font** (#535). On the ultrasound screen in pydicom's corpus,
  `examples_rgb_color.dcm`, the clock and the `PWR` labels beside the color
  bars were not found: their glyphs are 4 by 6 pixels with soft edges, and
  measured one by one a soft glyph is drawn like a blob (a `W` fills its
  box, a `0` has a stroke 4 pixels wide), so what was left of each label was
  two shapes. A screen's character generator puts every glyph in a cell of
  one size, so its glyphs have identical boxes a whole number of cells apart
  however soft their strokes; the detector now looks for three or more on
  such a grid, on a plain ground, and adds what it finds where nothing else
  was. On that screen 15 of 17 lines are covered whole, from 11; the fourth
  `PWR` touches its color bar and is still missed. Every other region over
  the 79 files of the corpus, and on every picture the tests draw, is
  unchanged. Lettering blurred until its characters run together is still
  not found (the 7 drawn known misses), and `auto` stays not the default.
  A new test measures the detector on lettering it was not shaped by: a
  second font at three sizes, four kinds of blur, over six real scans of the
  corpus (51 of 164 lines found, from 50, and no more of any scan marked).

- **The text of a file read for its attributes is decoded to the read's
  logger** (#539). `attributes.TextEncodings` and `DecodeText` take no
  logger, so what decoding logs, a misspelled Specific Character Set read
  as the term it means, an unknown one read as the default repertoire, a
  value that does not decode, went to `config.Logger` even for a read
  given a logger of its own (`ReadOptions.Logger`).
  `TextEncodingsWithContext` and `DecodeTextWithContext` log to the logger
  the context carries (`config.WithLogger`), as the rest of a read does.
  Every corpus file and two made from charset files with a misspelled and
  an unknown term decode with nothing reaching the global logger.

- **JPEG 2000 components with subsampling decode** (#555). A component with
  a separation other than 1 (XRsiz, YRsiz) was refused by name. Each now
  decodes to a plane of its own size, `Image.ComponentSize` and
  `Image.Subsampled` say which, and 54 codestreams `opj_compress` wrote with
  4:2:0, 4:2:2, 3x2, 1x4 and 4x4 separations, in tiles off the origin, with
  precincts, layers, every progression and every code-block style, decode
  component by component to what `opj_decompress -c` returns: exactly with
  the 5/3 filter, within its tolerance with the 9/7. A DICOM frame with a
  subsampled component is still refused, now by the data set's rule: PS3.5
  8.2.4 allows JPEG 2000 with no Photometric Interpretation that describes
  components of different sizes. Packed packet headers (PPM, PPT) stay
  refused, since nothing here can write one or decode one for reference
  (#556).

- **A rendered image carries its ICC profile** (#546). An image's ICC
  Profile (0028,2000, PS3.3 C.11.15) says what color space its RGB values
  are in, and every PNG and JPEG made of it dropped the profile, so a viewer
  that manages color took a Display P3 or Adobe RGB image for sRGB. `convert
  --format png|jpeg` now writes the profile into the picture as it is, an
  iCCP chunk in a PNG and APP2 segments in a JPEG, and the DICOMweb rendered
  frames and thumbnails do for `iccprofile=yes`, which answered 400 before.
  Nothing is converted, and the pixels are the same, byte for byte; no
  parameter, or `iccprofile=no`, embeds nothing, as before. Converting into
  sRGB or another named space (`iccprofile=srgb` and the others) takes a
  color management engine and is still refused with 400, now saying why. A
  profile is embedded only where the picture can carry it: a gray profile in
  a grayscale picture, an RGB one in a color picture, as PNG requires.
  `Dataset.ICCProfile` returns the profile, from the data set or from the one
  optical path of a whole-slide image that has one. Checked with Pillow on
  pydicom-made files carrying macOS's Display P3 and gray gamma 2.2
  profiles: the profile read back from every PNG and JPEG is the file's,
  byte for byte, LittleCMS opens it, and the pixels are those written
  without it. pydicom converts only when `apply_icc_profile` is called;
  dcmtk 3.7.0 and Orthanc 1.13 neither embed nor apply a profile, and
  Orthanc ignores `iccprofile`.

- **`scripts/benchmark.py` times the same jobs with go-dicom, dcmtk and
  pydicom.** The README had one table, the parser inside one process, and no
  number for decoding a codec or sending over the network. The script reads a
  file, decodes RLE, JPEG, JPEG Lossless, JPEG-LS and JPEG 2000, and sends over
  loopback, each as a whole process with its median of 11 runs, after checking
  that every program decodes to the samples that were encoded. The README
  has the table this machine printed, with the date, hardware and versions, and
  says the machine was loaded (#361).

### Changed

- **JPEG-LS and lossless JPEG decode faster** (#563). The JPEG-LS decoder
  placed each of a sample's three gradients into its bucket by eight
  comparisons, and both decoders took the bits of a code from the stream one
  at a time. The buckets are now read from a table built for the scan, a run
  of zero bits is counted a buffer at a time, and the bits of a value are
  taken at once. On a Mac, a 2048 x 2048, 8-bit frame decodes in 135 ms
  where it took 217 ms as JPEG-LS, and in 87 ms where it took 114 ms as
  lossless JPEG. What is decoded is the same: pydicom's corpus as before,
  and 2,400 damaged streams made from it, which the old and the new decoder
  refuse or decode alike, sample for sample. dcmtk's decoders are still
  faster, by about two times.

- **`convert --format png` and `jpeg` read the frame asked for, not the
  image** (#533). The renderer read every sample from the whole Pixel Data in
  memory, so one frame of a hundred cost all hundred, and a 200 MB frame took
  340 MB to become a PNG: the samples and the 8-bit picture together. The
  Pixel Data now stays in the file. A compressed frame is read and decoded
  alone; a native frame is read a band of rows at a time, about a megabyte,
  as the PNG encoder asks for its rows. On a Mac, frame 50 of a hundred
  frames of 1024 x 1024 takes 28 MB where it took 237 MB, all hundred 29 MB
  where they took 239 MB, and the 200 MB frame 28 MB as PNG and 132 MB as
  JPEG, where both took 340 MB. A grayscale JPEG still holds the whole
  picture: `image/jpeg` writes one component only from an `*image.Gray`. An
  image with no window is still drawn over the range of all its frames, so
  every frame is read once to find it before the first row is drawn, a band
  at a time; that reads the file twice, and decodes a compressed image twice.
  The pictures are the same, byte for byte: every PNG (133, every frame) and
  JPEG (59) of pydicom's corpus, with the file's window and with one given,
  and the DICOMweb rendered frames and thumbnails. `Dataset.RenderFramesFrom`
  renders from a `dataset.FrameReader`, which `filereader.DICOMFile.FrameReader`
  gives for a file; the DICOMweb server reads its frames through the same
  reader. A deflated file, one without a transfer syntax, or one in a syntax
  with no decoder is read whole as before.

- **dcmtk reads this library's JPEG-LS frames below 8 bits** (#521). dcmtk
  3.7.0 bundles a CharLS from before 2.1, which works out the default
  thresholds differently from T.87 below 8 bits: losslessly at 6 and 7 bits,
  and at most NEAR values from 2 to 7 bits. It refused most of those frames
  and decoded the odd one to a slightly different image without an error.
  Where the two sets differ, and only there, the encoder now writes T.87's
  thresholds in an LSE segment, as T.87 C.2.4.1.1 allows, so dcmtk uses
  them. At 6 and 7 bits dcmtk now decodes every frame, at every NEAR, to
  CharLS 2.2's and libjpeg's samples, where it refused 52 of 65. Every other
  frame is unchanged, and the ones that gained the segment are byte for byte
  what CharLS 2.2 writes when given the thresholds.

- **Events no longer copy every received byte** (#469). A received PDU was
  copied whenever its connection reported events, and a `Server` always has
  an `EventManager`, so every instance received was copied once more with no
  handler registered: 64 MiB more for a 64 MiB C-STORE. Whether to keep a
  PDU's bytes is now decided from its type before its body is read: a
  P-DATA-TF is copied only while a handler of EVTPDURecv, the one event that
  is given its bytes, is registered; every other PDU, small and bounded, is
  copied as before, so the association events keep their `PDUBytes`. A
  server with only association-level handlers allocates 0.5 MiB over one with
  no `EventManager` for a 64 MiB store, where it allocated 67 MiB. The
  `-events` log registers every event type and is unchanged, byte for byte.

- **`validate` no longer holds the image to check the attributes** (#440).
  It read every value of the file, Pixel Data included, though the checker
  needs only a value's presence and length: a 200 MB CT took 240 MB of
  memory. Pixel Data and binary values longer than 1 KB now stay in the file,
  and the same file takes 28 MB. The findings are the same, text, `--json`
  and exit status, for every file of pydicom's corpus. A deflated file is
  still read whole, as its values are not in the file as written.

- **A subsampled color JPEG decodes to the picture libjpeg gives** (#398).
  The decoder repeated each chroma sample of a 4:2:2 or 4:2:0 frame, where
  libjpeg, which both dcmtk and pydicom decode with, filters between
  neighboring samples by default. Neither is wrong under T.81, but the same
  file came out up to 43 levels away from dcmtk and pydicom at a color edge
  in pydicom's corpus (`SC_rgb_jpeg_lossy_gdcm.dcm`), and up to 75 once
  rendered to RGB. The chroma is now filtered as libjpeg's "fancy
  upsampling" does, and every subsampled color JPEG in the corpus decodes
  within one level of both, the inverse DCT's difference. The interop
  script's rendered-frame check holds subsampled JPEG to two levels, like
  every other color frame, instead of to a mean of three.

- **`info` no longer holds the image to print a few lines.** It read every
  value of the file, Pixel Data included, so a 200 MB image took 218 MB of
  memory to print the patient, the modality and the dimensions. Bulk values
  now stay in the file, as they have for `show` since 1.9.1: the same file
  takes 17 MB. What `info` prints does not change, including the sizes of
  `--stats` and `--verbose`, which count the bytes in the file (#328).

- **`anonymize` no longer holds the image in memory** (#331). A file was read
  whole, Pixel Data included, to change a few hundred bytes of text, so
  memory followed the size of the image: 220 MB for a 200 MB CT, and a
  whole-slide image of several gigabytes could not be de-identified on a
  small machine. Unless `-redact` is given, the pixels now stay in the input
  and are copied into the output as it is written: the same CT takes 20 MB,
  as a 39 KB one does. The output is the same, byte for byte, as before:
  checked over every file of pydicom's corpus under every profile, with the
  pixels left in the file and with every binary value left there.

- **`convert --format png` and `jpeg` hold one picture at a time** (#331).
  Every frame asked for was rendered before the first was written, and each
  was encoded into memory before its file was made: a hundred frames of a
  megapixel took 418 MB, and a 200 MB image of noise took 482 MB to become
  one PNG of 100 MB. Each frame is now rendered, encoded straight into its
  file and let go before the next: 223 MB and 321 MB, with the same pictures,
  byte for byte, over every file of pydicom's corpus. The files are written
  under temporary names and take theirs together, so a failure still leaves
  none of them. `Dataset.RenderEachFrame` is the new call that hands frames
  over one at a time. What this left was the image itself, the whole Pixel
  Data read so that one frame of a multi-frame image cost every frame; it
  now stays in the file (#533, above).

- **A store costs the same at the hundred-thousandth instance as at the
  first** (#410). Every store rewrote the archive's whole index, so it took
  time in proportion to the archive: 11 ms an instance over the first
  thousand and 865 ms over the hundredth, when the index had grown to
  108 MB. A thousand-image study received at that size took a quarter of an
  hour. A store now appends a record to `index.log` beside `index.json`;
  `Open` replays it, and it is folded into a new `index.json` once it holds
  more records than the archive has instances. Measured the same way, the
  hundredth thousand cost 13 to 30 ms an instance, the first thousand 12 to
  29: the cost of syncing each instance's file, which varies with the disk's
  load. A crash between putting an instance's file in place and indexing it
  was found only by a full rebuild; each change is now recorded and synced
  before its file is put in place or deleted, and one left unfinished is
  settled from the disk at the next `Open`. An index of version 3 is read
  as it is and written again as version 4, which an older release rebuilds
  rather than read without its log.

### Fixed

- **The release binaries carry no known vulnerability of the standard
  library** (#568). govulncheck, run in CI under the toolchain `go.mod`
  names, reported eleven (GO-2026-6603, 6605, 6607, 6608, 6610, 6611, 6612,
  6613, 6617, 6809, 6859) reachable from `cli.serveWeb`, the `dicomweb`
  client and server, and TLS, all fixed only in Go 1.26. The toolchain, the
  scan and the release build are now Go 1.26.11, and `golang.org/x/text`
  v0.41.0 (GO-2026-6629, not reachable from this code). `go.mod` still says
  `go 1.25.0`, so a program on Go 1.25 builds the module as before.

- **A validation finding names an attribute without invisible characters**
  (#564). The standard's XML puts zero-width spaces into 27 names of the
  camera and GPS attributes of group 0016, and the tables `validate` is
  generated from kept them: a finding printed "GPS Latitude" followed by a
  character nobody can see, which is not "GPS Latitude" to a program reading
  the report. The generator leaves them out, and a test holds the tables to
  it.

- **A frame that is not the image its data set describes is refused**
  (#548). Nothing compared a compressed frame's own size with Rows, Columns
  and Samples per Pixel; only a frame shorter than the image was refused. A
  1888-byte file of a 64x64 image holding a 4096x4096 JPEG 2000 frame was
  decoded at 4096x4096 (300 MB resident) and `decompress` wrote its 32 MiB
  out under Rows and Columns of 64, and a frame of the right length in
  another shape, 64x64 read as 32x128 or a color frame as one sample a pixel,
  decoded as a picture it is not. Every codec had the gap. PS3.5 8.2 has the
  data set describe the decompressed image and agree with the compressed
  stream, so a frame whose columns, rows or components differ is now refused
  with both sets of numbers, before it is decoded where its header states
  them: JPEG 2000's SIZ, JPEG's frame header, JPEG-LS's SOF55. The 1888-byte
  file is refused with under a megabyte allocated. An RLE frame has no size
  of its own; each segment must decode to Rows times Columns bytes and is
  refused as soon as it passes that, so a 4096x4096 frame in a 64x64 data set
  costs the 64x64; a reshaped RLE frame of the right length cannot be told
  from the right one. Every path that decodes a frame has the rule: decoded
  pixel data, `decompress`, rendering and `convert`, DICOMweb frames and
  rendered, redaction and a send that transcodes. Any frame longer than the
  image is refused too, as a shorter one was, and the JPEG decoders refuse a
  second frame header. `compress.FrameHeaderReader` and `ErrFrameMismatch`
  let a decoder of the caller's take part. Every file of pydicom's corpus,
  and dcmtk's encodings of nine of them, decodes to the same samples as
  before.

- **A refusal is logged once where a server has its own logger** (#537).
  `LoggingEventHandlers` leaves out a refusal the SCP has already logged to
  the same log, and asked `DefaultLogger` whether it had; since a server can
  have its own logger (`SCPConfig.Logger`), the SCP's line goes there. A
  server with its own logger, logging its events to `server.Logger`, had
  each refusal in its log twice, and one logging its events to the global
  log with `DefaultLogger` at the info level had the refusal in neither.
  The event now carries where the SCP logged its line and at what level,
  and the handler gives way only where that line reached its own log. A
  stopping server's refusal of an association on a connection it had
  already accepted was logged by nothing at all; the SCP logs it, at the
  info level, as it logs every refusal it decides.

- **A JPEG 2000 codestream of a few hundred bytes no longer costs
  gigabytes to decode** (#526). The decoder sized its work from the header
  before it read a packet: a list of every code-block of the image, a state
  for each block of a precinct as soon as a packet named the precinct, and a
  visit to each of those blocks in every packet. A codestream of 244 bytes
  declaring 185 million samples in 4x4 code-blocks made `Decode` allocate
  4.3 GB, and `Dataset.PixelArray` and rendering decode `.90` and `.91`
  unasked, so a small file or a C-STORE was enough. Now a tile must hold a
  byte for each precinct it declares, which the 244 bytes do not, and is
  refused with less than a megabyte allocated. Code-blocks are found by
  arithmetic rather than listed, a block has state only once a packet
  includes it, and the blocks a tag tree answers for together are stepped
  over together, so reading packet headers costs what their bits say: the
  120 bytes of an empty 2048 by 2048 image in 4x4 blocks and 20 layers took
  475 MB to read and take under 4 MB. The image limit of 2^28 samples now
  counts every component. Nothing sized by the image is allocated until
  every tile's packets are read. A codestream within these bounds still
  decodes at the size it declares, which JPEG 2000 can describe in very few
  bytes; the package documentation states the rule. Every Part 1 codestream
  that decoded before decodes to the same samples.

- **A C-GET goes on past an instance it cannot encode** (#518). A C-GET
  sub-operation sent its C-STORE-RQ, which says a data set follows, and
  encoded the instance only then. When the instance could not be put in the
  syntax the requestor had negotiated, a lossy one that is not sent unasked
  for instance, nothing followed: the requestor read the next sub-operation's
  C-STORE-RQ where it was owed a data set, and the whole retrieve ended with
  "expected a data set for the C-STORE sub-operation, got a command". The
  instance is now encoded before anything is sent, so one that cannot be is
  one failed sub-operation and the rest are delivered. C-MOVE was not
  affected.

- **An A-ABORT is read by the peer before the connection is closed** (#513).
  This side wrote its A-ABORT and closed the connection behind it. A peer
  still sending had bytes on their way that were never read, and a connection
  closed with bytes unread is reset, which discards what the peer had not yet
  read: the A-ABORT. On Windows a client that sent a request and then read
  got "connection forcibly closed" and never learned it had been aborted, or
  why. This side now stops sending, reads and drops what arrives until the
  peer closes or a second has passed, and closes then, on a goroutine of its
  own: the association gives back its slot and its handler at once. PS3.8
  gives the wait ARTIM; a second is kept so that a peer that will not close
  holds a connection and nothing else.

- **An Implicit VR image is no longer warned about for its own VR** (#483).
  Where the dictionary offers a choice of VRs, an element read from an
  Implicit VR file carries the whole choice, and the check added with the fix
  for LUT Data compared it with each choice only. Pixel Data was reported as
  `expected OB or OW, got OB or OW`, and Smallest and Largest Image Pixel
  Value the same way, on ordinary images. Never in a release.

- **A C-STORE with no data set is refused whatever the handler** (#457). A
  C-STORE-RQ whose Command Data Set Type says no data set follows was
  refused with C000H by a handler that streams, but a handler given the
  decoded data set was called with a nil one and its status sent:
  pynetdicom's request got Success from `storescp`, which wrote a 316-byte
  file with an empty data set. PS3.7 9.3.1.1 requires the data set. The
  check now comes before either kind of handler is chosen, so both answer
  C000H without being called, and `CStoreRequest.DataSet` is never nil for
  a handler given the decoded data set.

- **A refused caller is left to close the connection** (#430). An SCP sent
  its A-ASSOCIATE-RJ and closed the connection behind it. PS3.8 9.2 has the
  acceptor start ARTIM and wait for the caller to close (AE-8, Sta13), and
  close it itself only when the timer expires (AA-2). The close could reach
  a caller before it had acted on the rejection: pynetdicom, on a loaded
  machine, then held the PDU with the right result, source and reason and
  did not count the association as rejected. The SCP now waits, up to
  `NetworkConfig.ARTIMTimeout`, and answers nothing that arrives meanwhile.

- **A server at its association limit says it is full** (#318). A caller
  over `SCPConfig.MaxAssociations` was refused from the service-user with
  reason 2, which from that source is "application context name not
  supported": dcmtk's `echoscu` printed `Reason: App Context Name Not
  Supported`, a misconfiguration on the caller's side, when the server was
  only busy. The refusal now comes from the service-provider (presentation
  related function), and reason 2 from there is local-limit-exceeded
  (PS3.8 Table 9-21). It is still transient, so a caller tries again.

- **Six bytes no longer buy 128 MiB of a server's memory** (#323). A PDU's
  body was allocated from the length in its header before any of it had
  arrived, for every PDU type, up to `MaxPDULengthLimit`. The first PDU on
  a connection is read before the called AE title is looked at, so eight
  connections each sending the header of a 128 MiB A-ASSOCIATE-RQ and then
  1 MiB took a default server's heap from 2 MiB to 1039 MiB and held it
  until ARTIM expired. A length is now checked against what a PDU of its
  type can be, from the header: an A-ASSOCIATE-RQ or -AC against the new
  `MaxAssociatePDULength` (1 MiB; all 128 presentation contexts with 40
  transfer syntaxes each are 358 KB), an A-ASSOCIATE-RJ, A-RELEASE-RQ,
  A-RELEASE-RP and A-ABORT against the four bytes PS3.8 gives them, and a
  P-DATA-TF against the Maximum Length the SCP advertises, before the
  association as well as after. A PDU of an unknown type is refused without
  its body being read. A body within its bound is allocated as its bytes
  arrive, so memory follows what a peer has sent: a P-DATA-TF stating
  128 MiB and sending 1 MiB costs 3 MiB.

- **The conformance statement names every JPEG 2000 feature the decoder
  refuses** (#340). §8.1 listed five, and the decoder refuses more: three of
  the five progression orders (RPCL, PCRL, CPRL), a region of interest,
  predictable termination, components deeper than 16 bits and a JP2 box with
  a 64-bit length. A reader expecting an RPCL file to decode would have been
  told nothing. Each was given one line, with the error text a caller sees.
  The progression orders, the region of interest, predictable termination
  and the 64-bit box length decode by now (under Added), and §8.1 lists
  what is still refused the same way.

- **The irreversible JPEG 2000 tolerance is stated as measured** (#360). The
  statement gave one sample against another decoder. Against OpenJPEG that
  holds up to 12 bits; at 16 bits OpenJPEG lands up to two away, and this
  decoder is the nearer of the two to what was encoded.

- **A panic in a handler ends its association, not the server** (#325).
  Nothing in `network` recovered from a panic. A handler is the
  application's code, called on a goroutine the SCP started, so a nil map
  or an index out of range in one, reached by a single instance from a
  single peer, ended the process: the listener and every other association
  in progress. A panic in a DIMSE handler, including the streamed C-FIND,
  C-GET and C-MOVE handlers that run on a goroutine of their own, is now
  logged with its stack, the peer is sent an A-ABORT (service-provider,
  reason-not-specified), and that association's slot is given back; the
  associations beside it go on and the next caller is served. No status is
  sent for the message in progress, since how far it got is not known. A
  panic in an event handler is logged and the handlers registered after it
  are still called.

- **The JPEG 2000 decoder is checked against OpenJPEG in CI** (#322). The
  interoperability check that decodes an OpenJPEG codestream built its
  fixture with numpy, which the CI venv does not have, and reported that as
  a skip, so it never ran. Where it did run, the fixture was wrong:
  OpenJPEG's PGX reader takes the precision from the largest sample, so
  `MR_small.dcm` was encoded signed 12-bit and every sample over 2047
  clipped. The fixture is now built from the data set's own samples with
  the depth stated, OpenJPEG must say 16 bits and return the original before
  the decoder is asked, a fixture that cannot be built fails, and the job
  fails if the check did not pass. The decoder itself was right.

- **An N-GET handler is given the attributes that were asked for** (#380).
  `NGetRequest.AttributeList` was always empty: the SCP never read
  Attribute Identifier List (0000,1005) from the request, and to a handler
  an empty list means every attribute (PS3.7 10.1.2.1.4). pynetdicom asking
  a Media Creation SCP for Execution Status got a handler that saw no list.
  The list now reaches the handler in the order it was sent. A list whose
  length is not a whole number of tags is refused with 0x0110 Processing
  failure, and the handler is not called.

- **An N-service response's data set is read with it** (#379).
  `SCU.NCreate`, `NSet`, `NAction` and `NEventReport` read the response's
  command and stopped. When the peer sent a data set after it, as PS3.7
  10.1 lets it for each of them, the data set stayed on the association
  and the next operation read it as its own response. Against pynetdicom
  as an MPPS SCP that returns the attribute list on N-CREATE, the N-SET
  that reports the step complete panicked. Where the stray data set
  decoded as a command, the status read from it was usually 0, so a
  failure was reported as success. Each response is now read whole, by its
  message ID, as the C-services read theirs. Its data set is in the
  response's `DataSet`, which was always nil, and a response that does not
  decode is an error. The SCP side had the mirror defect; see the next
  entry.

- **An SCP sends the data set its handler returns with an N-service
  response** (#399). `NCreateResponse.DataSet`, `NSetResponse.DataSet`,
  `NActionResponse.DataSet` and `NEventReportResponse.DataSet` were dropped:
  the SCP sent only the status, with a Command Data Set Type saying no data
  set follows. An MPPS SCP could not return the attribute list of the step
  it created (PS3.4 F.7.2.1.2); pynetdicom read an empty one. An N-ACTION
  whose reply carries information could not reply. Each is now sent after
  its response, and the Command Data Set Type says a data set follows only
  when one does (PS3.7 E.2). A data set that cannot be encoded is answered
  with 0x0110 Processing failure and no data set. N-GET, the one that did
  send its data set, sent an empty one after such a failure and reported
  success.

- **An HTJ2K or JPEG XL image is refused by name, not read as samples or
  sent as them** (#404). Pixel data in a syntax with no decoder here was
  taken for native. `storescu` sent pydicom-data's HTJ2K file to dcmtk's
  `storescp` as Explicit VR Little Endian with its fragments as the pixels,
  and both sides reported success; rendering and redacting refused with a
  count of bytes, or, where the fragments were longer than the image,
  rendered codestream bytes and wrote black into them. Encapsulated pixel
  data in High-Throughput JPEG 2000 (`.201`, `.202`, `.203`) or JPEG XL
  (`.110`, `.111`, `.112`), or any other syntax without a decoder, is now
  refused by `RenderFrame`, `PixelArray*`, `DecompressInPlace`, redaction
  and the network transcoder with the syntax's name, and the six UIDs are
  in the `uid` dictionary. The file is still read, stored, de-identified
  and sent as it is to a peer that accepts its syntax. What exists to
  decode them against is in #403: HTJ2K decodes by now (under Added), so
  of the six it is JPEG XL that is refused.

- **A caption over saturated texture no longer takes a third of the scan
  with it** (#367). The text detector found the caption, then grew its
  region over every pixel of the caption's color, and over texture
  stretched to full white every pixel is: the region for a caption 94
  pixels wide ran across the scan and down it, and `-redact auto` would
  have blacked out a third of the picture. Over texture a line is now grown
  only where its ground is plain. The detector's other known misses are now
  measured by a test rather than remembered: blurred labels of two or three
  characters and a blurred clock are still not found (0 of 7), so `auto`
  stays not the default. Across pydicom's corpus every region is unchanged.

- **An AE title padded on the left is the same title.** Leading and
  trailing spaces of the calling and called AE titles are both
  non-significant (PS3.8 Table 9-11), and only the trailing ones were
  removed: a caller asking for `"  ARCHIVE"` was refused as asking for
  another title, and a handler was told the calling title with its spaces.

- **A data set that shares a P-DATA-TF with its command is no longer lost**
  (#320). A P-DATA-TF may carry several PDVs, and the last fragment of a
  command may travel with the first of its data set. The PDVs after the
  fragment a read stopped at were dropped with the PDU, so the SCP waited
  for a data set it had already received and aborted the association when
  its timeout ran out. What a read leaves of a P-DATA-TF now waits for the
  next read. dcmtk and pynetdicom send one PDV to a PDU, which is why it
  did not show against them.

- **A value too long for a 16-bit length is refused, not written with a
  wrong length.** UI, AE, SH and the other short VRs state their length in
  16 bits in explicit VR. `filewriter` wrote a longer value with the low 16
  bits of its length: a 70,002-byte Media Storage SOP Instance UID went out
  as length 4466 while the group length (0002,0000) counted all of it, so
  the File Meta Information pointed 65,536 bytes past where its elements
  ended. `WriteDataElement` and `WriteFileMetaInfo` now return an error
  before writing any of the element or the group.

- **A time with fractional seconds is a valid TM, and a DT is checked**
  (#356). `valuerep.ValidateValue` refused `120000.5`, which PS3.5 Table
  6.2-1 allows (up to six digits after the dot), and passed any text as a
  DT. Both now follow the table; `DataElement.ValidateVR` and
  `SetValueWithValidation`, which use it, follow with them.

- **A JPEG-LS frame that ends on 0xFF decodes everywhere** (#385). The
  encoder stopped after the last byte of a scan, and when that byte was
  0xFF the EOI marker followed it at once. The byte after a 0xFF in a
  JPEG-LS scan has its high bit clear (T.87 A.1), so CharLS and libjpeg
  ended the scan a byte early: dcmtk refused the frame, libjpeg decoded its
  last samples wrong, and this library, which reads zeros past the end,
  read it back without complaint. About one frame in 256 sent as JPEG-LS
  Lossless ended so. A scan that ends on 0xFF now has the stuffed zero byte
  after it.

- **A native 4:2:2 image sent as RLE or JPEG-LS was still called
  YBR_FULL_422** (#363). Its chroma was expanded to every pixel before
  coding, and a receiver believing the description expected half of it. It
  is YBR_FULL now, with Planar Configuration 0 for any color image. A
  JPEG-LS send of 8 bits stored in 16 allocated was refused, and so was one
  whose samples used the bits above Bits Stored; both are coded exactly.

- **A value held as a Go string is not absent** (#377). `Dataset.GetValue`
  returned the value only when it was held as `[]byte`, and
  `GetValueByKeyword`, `GetStringByKeyword`, `GetByKeywordWithDefault` and
  `GetStringByKeywordWithDefault` went through it. The library builds some
  elements with a string (de-identification records Patient Identity Removed
  as `"YES"`), so after `Anonymize`, `GetStringByKeyword("PatientIdentityRemoved")`
  answered `""` for an element `ContainsByKeyword` reported present, while
  `show` on the written file printed `YES`. The private-element accessors,
  `String`, `GetStatistics`, `ToJSON` and the text formatter had the same
  assertion. They now ask one helper, which uses `dataelem.ValueBytes`, the
  conversion the writer already used, so reading and writing agree on what an
  element holds. A data set built in memory, one read from a file and one
  decoded from DICOM JSON answer alike. Nothing `show` prints changed.
  Packages other than `dataset` asserted `[]byte` in places too; they are
  the two #420 entries below.

- **De-identification reads a value held as a list of strings** (#420).
  The UID action knew a value held as `[]byte` or a string, so a UID list
  built in memory as a `[]string`, such as Failed SOP Instance UID List, was
  taken for no UID and kept its original values, which link the result back
  to the source instances; the same list read from a file was replaced.
  Retain Safe Private read a private creator held as a string as no creator
  and dropped the safe attributes it owned, and a De-identification Method
  held as a list lost the automatic redaction note on a second pass. Every
  read now goes through the new `DataElement.Bytes`, the conversion the file
  writer uses, and `dataset` uses it in place of its own helper. A test runs
  every profile over pydicom's corpus twice, once as read and once rebuilt
  with string values, and requires the same result.

- **`GetPixelDataInfo` holds the rescale** (#378). `PixelDataInfo` has
  `RescaleSlope` and `RescaleIntercept`, and nothing ever set them, so both
  were 0 for every image: a CT with intercept -1024 read `0 0`, and
  `624*slope + intercept` came to 0 rather than -400, as pydicom's
  `apply_modality_lut` gives. They now hold Rescale Slope (0028,1053) and
  Intercept (0028,1052), and 1 and 0 when the image has none, since an absent
  slope means no scaling and not a slope of 0. An enhanced multi-frame image
  keeps them per frame in the functional groups; there the fields hold frame
  0's values, its own group's or else the shared one's, and the doc comment
  says so. The rendering code and this share one lookup, which now also finds
  a Pixel Value Transformation whose slope is absent but whose intercept is
  there. Compared with pydicom on the 62 corpus files that have pixels.

- **LUT Data is not reported as a VR mismatch** (#352). The check made when an
  element is added to a data set, when one is validated and when a file is read
  accepted a dictionary entry that offers a choice only if the string was in a
  hand-written list, and there were three lists, each different. None had both
  `US or OW` (LUT Data, (0028,3006), the table in every Modality, VOI and
  Presentation LUT Sequence item) and `US or SS or OW` (Gray Lookup Table
  Data), so reading a file whose LUT Data is OW, or US, logged `VR mismatch for
  (0028,3006): expected US or OW, got OW`, a warning on a conformant element.
  There is now one function, `dataelem.VRMatchesDictionary`, used by all three,
  and it reads the choices out of the dictionary's own string (`VRChoices`), so
  `OB or OW`, `US or SS`, `US or OW` and `US or SS or OW` work, and so would a
  choice a later edition adds. The other places that tested a VR for `" or "`
  by hand use `OffersVRChoice`. Read with the LUT test files, the warning is
  gone, and a VR the dictionary does not offer is still reported.

- **`show file::Element` takes a keyword** (#384). The element was matched
  against its tag and its dictionary name, which for Patient's Name is
  `Patient's Name`, so `show ct.dcm::PatientName` answered `element
  'PatientName' not found` for an element that was there, and so did every
  keyword of two words or more, `StudyInstanceUID` among them. The help's own
  example, `patient.dcm::ImageComments`, was one. The element is now read
  with the parser `diff` uses for its tags, `parseTagOrKeyword`: a keyword, or
  a tag as `0010,0010`, `(0010,0010)` or `00100010`. The dictionary name still
  works, and is all a private element has. A test runs every example in
  `show`'s help text against a file that has what they ask for, so the help
  cannot go stale again. `show --json` is untouched. dcmtk's `dcmdump +P
  PatientName` prints the same value.

- **A private sequence written to an Implicit VR file is still a sequence**
  (#354). Every sequence was written with its byte count. Implicit VR names
  no VR, and a private tag has no dictionary entry, so the only thing that
  tells a reader such an element holds items is an undefined length
  (PS3.5 6.2.2 Note 5). dcmtk, pydicom and this library's own reader read the
  rewritten sequence as one opaque value: pydicom's `nested_priv_SQ.dcm`
  through `modify` came out with `(0001,0001) ?? fe\ff\00\e0...` in
  `dcmdump`. Every command that writes a file did this to an Implicit VR
  file, and to an Explicit VR file's private sequence when it was written
  as Implicit VR. In Implicit VR a sequence the dictionary does not know is
  now written with undefined length and a Sequence Delimitation Item; every
  other sequence keeps its bytes. Across pydicom's corpus, every file written
  back in its own syntax and in Implicit VR reads in pydicom to the elements
  of the original, the three files with private sequences included,
  except two truncated files whose cut-off element this library does not
  read. The network codec had the same defect (#424, below).

- **A private sequence crosses an association as a sequence** (#424). The
  network codec sent every sequence with its byte count, so in Implicit VR a
  vendor's private sequence reached the peer as one opaque value: dcmtk's
  `storescp +B` stored `nested_priv_SQ.dcm`'s `(0001,0001)` as
  `?? fe\ff\00\e0...`, 66 bytes. On receipt it read an undefined-length
  element the dictionary does not call a sequence as encapsulated pixel data,
  so the same instance from pynetdicom's `storescu` was refused with 0110
  ("a pixel data fragment declares 4294967295 bytes but only 179 remain"), on
  every path that hands a handler the decoded data set: `storescp`, `qrscp`,
  queries and storage commitment. Inside an item such an element silently
  ended the item. Sending now follows the file writer's rule, undefined
  length and a delimiter for a sequence the dictionary does not know in
  Implicit VR, and receiving follows the file reader's: undefined length on
  anything but pixel data is a sequence, and a UN element's items are
  Implicit VR Little Endian (PS3.5 6.2.2). Both writers and both readers ask
  `tag.Tag` the same two questions, `SequenceNeedsUndefinedLength` and
  `IsPixelData`. `nested_priv_SQ.dcm` and `UN_sequence.dcm` now cross in
  Implicit VR from pynetdicom to `storescp`, and from `storescu` to dcmtk's
  `storescp` and to pynetdicom, and read in pydicom element for element like
  the original. dcmtk's own `storescu` still sends a private sequence with its
  byte count, which no receiver can tell from a value; dcmtk's `storescp`
  stores it so too.

- **A file-set does not take in a data set with no File Meta Information**
  (#394). `FileSet.AddFile` and `ScanDirectory` accepted a bare data set,
  with no preamble, no `DICM` and no group 0002, when it carried an
  instance's UIDs, and `WriteDICOMDIR` gave it a record. A file in a
  File-set is in the DICOM File Format (PS3.10 7.1, 8.1): dcmtk's `dcmmkdir`
  refuses pydicom's `rtstruct.dcm` with "file not in part 10 format (no file
  meta information)", and pydicom's `FileSet` could not load the file the
  DICOMDIR named. `AddFile` now returns an error wrapping the new
  `fileset.ErrNoFileMeta`. A directory scan leaves such a file out and goes
  on, because a scan that failed on the first stray file would index
  nothing. The new `FileSet.Scan` says which files it left out and why
  (`ErrNoFileMeta`, `ErrNotDICOM`), and `ScanDirectory` is the same scan
  returning the count. The `dicomdir` command checked the file's first
  bytes itself; it now prints the library's answer, and its output is
  unchanged. Over 68 corpus files, the files the library leaves out for
  missing File Meta Information are the three `dcmmkdir` refuses for it,
  and pydicom's `FileSet` loads all 64 the DICOMDIR names.

- **A native YBR_FULL_422 image compressed to JPEG 2000 says YBR_FULL**
  (#374). `CompressJPEG2000LosslessInPlace` coded the image with its chroma
  expanded to every pixel and kept the description `YBR_FULL_422`, which
  PS3.5 Table 8.2.4-1 does not allow for JPEG 2000, and a reader that
  believed it looked for half the chroma there was. The RLE and JPEG-LS
  methods had been fixed for the same thing, and the lossless JPEG and
  JPEG-LS Near-Lossless methods had copies of that fix; every
  `Compress…InPlace` method now describes its result through one method.
  All of them, run on ten corpus and generated color and grayscale images,
  give a Photometric Interpretation and Planar Configuration PS3.5 8.2 allows
  for the syntax, and dcmtk decodes every lossless result to the samples
  that were coded.

- **A frame coded at 8 bits in a 16-bit image decodes to the whole image**
  (#362). The JPEG-LS, lossless JPEG and JPEG Baseline/Extended decoders
  unpacked a frame at its own precision, one byte a sample at 8 bits or
  fewer, so an image of 16 bits allocated whose frames were coded at 8 came
  back from `DecodedPixelData` at half its size with no error, and was read
  as 16-bit samples by everything after it. T.81 and T.87 allow such a frame;
  dcmtk's `dcmdjpeg` decodes it, `dcmdjpls` refuses it, and pydicom's main
  branch widens a JPEG-LS one. Every bundled decoder now writes the width
  Bits Allocated says, through the new `compress.FrameDecompressor`
  interface that JPEG 2000's `DecompressFrame` already had the shape of, and
  refuses a frame coded at more bits than Bits Allocated instead of writing
  it two bytes a sample or, for JPEG 2000, keeping its low bits. A decoded
  frame shorter than the image is now an error from `DecodedPixelData` too,
  as it already was from `DecompressInPlace`.

- **A value held as a Go string or number is read in every package**
  (#420). `validate`, `fileset`, `network`, `sr`, `dcmstore` and the
  commands read a value only when it was held as `[]byte`, so a data set
  built in memory read differently from the same data set read from a file:
  a file-set of such data sets could not be indexed (its UIDs read as
  absent), a storage commitment report read as no instances, a UPS state
  as none, a command set built with numbers could not be encoded, a SOP
  Instance UID held as a `[]string` was sent as `[1.2.3]`, an SR lost its
  text and its by-reference items, and the store indexed a person name with
  its other groups as the alphabetic group alone. Each now reads through
  `DataElement.Bytes`. Files read from disk hold `[]byte` and read as
  before; `show --json` is unchanged.

- **A refusal is logged once** (#476). An SCP logs each refusal of
  `SCPConfig.Admit` at the info level, and `LoggingEventHandlers` logged its
  `EVTAssocRejected` again, so a server logging its events had every refusal
  twice. Making the SCP give way cannot work, because a `Server` always has
  an `EventManager`. So the event handler gives way, and only when the
  SCP's line went to the same log: at the default warning level, where the
  SCP's line is not written, the handler's line is still the one report. An
  SCP with no admission function now logs its refusal of a called AE title
  that is not its own, which before only the event handler reported.

- **A JPEG whose Photometric Interpretation is RGB is no longer decoded as
  YCbCr** (#443). The decoder let image/jpeg guess the color space from the
  stream, and with no JFIF or Adobe marker and component identifiers other
  than R, G, B it guesses YCbCr and converts. pydicom's
  `SC_jpeg_no_color_transform.dcm` is such a frame: a gray picture, which
  came out magenta, `[255 122 255]` where dcmtk shows `[244 244 244]`, in
  decoded pixel data, `decompress`, `convert`, rendering, the DICOMweb
  frames and rendered endpoints and `share`. **Pictures change color with
  this fix, and v1.10.0 shows the same magenta.** PS3.5 8.2.1 has the data
  set say what the components are, so with RGB, YBR_FULL or YBR_FULL_422
  they are now returned as stored, whatever markers the stream carries, as
  dcmtk's `dcmdjpeg` decodes by default; a YBR frame with an Adobe marker
  saying RGB is no longer left half-decided either. Every color JPEG in
  pydicom's corpus renders within one level of dcmtk's picture; this one
  was 137 levels off. CONFORMANCE §8.1 says where pydicom 3 decides
  differently.

- **JPEG-LS thresholds follow T.87 at every precision, and a frame read with
  the wrong ones is refused by name** (#422). Near-lossless coding with a
  large NEAR clamped a default threshold above MAXVAL to MAXVAL, where T.87
  C.2.4.1.1 sets it to the threshold below: at 8 bits and NEAR 127 the frame
  was coded with 255, 255, 255 instead of 128, 128, 128, and CharLS and dcmtk
  refused it while libjpeg decoded it to a different image. The same holds
  from 3 bits upward wherever NEAR is large, and frames of theirs failed
  here the same way. An LSE segment that gave some thresholds and left the
  others at zero was refused instead of having each zero one defaulted. At 6
  and 7 bits this library was right and dcmtk is not: its bundled CharLS
  predates the 2.1 fix of the default thresholds there, so each refuses the
  other's frames. A 7-bit dcmtk frame decoded here without an error to an
  image up to 127 levels off; a scan whose samples are all decoded with more
  than a byte of its data unread is now refused, and at 6 and 7 bits the
  error says dcmtk's thresholds may be the cause, gives both sets, and how
  dcmcjpls codes a frame everyone reads. Lossless frames from 2 to 8 bits
  are byte for byte CharLS 2.2's; CONFORMANCE §8.2 has the comparison.

- **A JPEG-LS run that reaches the end of a line is coded as T.87 codes it**
  (#453). When the line ended partway through a block, the encoder wrote a 0
  bit and the length left, as for a run that a sample interrupts, where T.87
  A.7.1.2 writes a single 1 bit. Every decoder read both to the same
  samples, so no image was wrong, but such a line cost up to 15 bits more
  and the output could not be compared with CharLS's byte for byte. Frames
  are now byte for byte CharLS 2.2's at every precision from 2 to 16,
  lossless and near-lossless (above 12 bits CharLS adds an LSE segment
  repeating the default parameters). Frames written by 1.10.0 still decode.

- **A JPEG decoded to RGB is converted as libjpeg converts it** (#497). The
  conversion was image/color's, which scales Y with the products and
  truncates, so a frame decoded straight to RGB differed from dcmtk and
  Pillow by up to two levels where their inverse DCT agreed with this one,
  and three on pydicom's corpus. It now rounds as libjpeg's `jdcolor.c`
  does: on a frame of flat blocks every sample equals Pillow's and dcmtk's,
  where one in six differed, and every color JPEG in the corpus is within
  one level of both except `examples_ybr_color.dcm`, at two, from the
  inverse DCT.

- **A value read from a stream costs what arrived, not what its header
  states, and a read can set a maximum** (#458). A declared length was held
  to the bytes left only when the source could seek; from a socket or an
  upload body the value was allocated whole first, so a 200-byte stream
  whose first element stated 1 GiB cost 1 GiB. A File Meta element was never
  checked at all, from any source. Such a value is now read in pieces as its
  bytes arrive, never holding more than twice what came, and a meta element
  is held to the size of a file like any other. `ReadOptions.MaxValueLength`
  refuses a longer value before allocating it, with a `*ValueTooLongError`
  (`errors.Is(err, filereader.ErrValueTooLong)`) naming the attribute, its
  tag, offset and stated length; zero, the default, is no maximum. With
  `SkipBulkData`, Pixel Data is passed over and everything read is held to
  the maximum.

- **The frames of one image rendered over DICOMweb share one scale when
  neither the request nor the image gives a window** (#489). Each frame was
  drawn from a data set holding only that frame, so with no window it was
  stretched over its own lowest and highest value: frames of a 12-bit image
  holding 0 to 999, 1000 to 1999 and 0 to 3999 came out as the same picture,
  one gray a different value in each. PS3.3 C.11.2.1.2.2 makes the VOI LUT
  the identity when an image has neither a window nor a VOI LUT, so a frame
  is now drawn over the range its Bits Stored can hold, through its rescale
  or Modality LUT; those three frames end at 62, run from 62 to 124, and end
  at 249. The range is found without reading a pixel. An image whose values
  fill little of it, 32-bit RT Dose for one, is dark until a `window` is
  given. `RenderOptions.StoredRange` asks `RenderFrame` for this; without it
  `RenderFrame` and `convert` keep spanning the values across all frames.
  Orthanc 1.13 stretches each frame to its own values, as this server did.

- **A server or client given its own logger gets the warnings of what it
  receives** (#503). The data sets and command sets the network decoded were
  built with `dataset.Add`, whose validation warnings (a retired attribute, a
  VR the dictionary does not give) went to `config.Logger` whatever logger
  the server or client had: the corpus sent as C-STOREs wrote 14 lines to the
  global logger and none to the server's. They are now built with
  `dataset.AddWithContext` under a context carrying that logger, as a file
  read with its own logger builds its data set (#481): C-STORE, the C-FIND,
  C-MOVE and C-GET identifiers and results, the C-GET sub-operations a client
  receives, the N-service data sets both ways, storage commitment, and the
  command sets. A server's handlers, and a client's `OnCStore`, are given the
  same context, so the built-in UPS handler's warnings, as it applies an
  N-SET, go to the server's logger too. With no logger given, nothing
  changes. Never in a release.

- **A JPEG-LS frame with restart markers decodes** (#452). A frame coded with
  a restart interval, a DRI segment and an RSTm marker every so many lines
  as T.87 allows, was refused as corrupt at the first marker: the scan was
  read straight through it, without starting the decoder again or moving to
  the byte after it. A frame whose only marker came near the end could
  decode with no error to a wrong last few lines. CharLS's restart test
  files now decode to the T.87 test images, as libjpeg decodes them, and
  1237 generated frames at 2 to 16 bits in all three interleave modes decode
  as libjpeg decodes them. A marker missing, out of order or where the DRI
  does not put it is refused with an error saying so.

- **`-redact auto` no longer blacks out half of a scan with no text in it**
  (#536). On pydicom's `examples_overlay.dcm`, an abdominal MR, smoothed as
  a picture resampled by half a pixel is, the text detector took three
  blobs of anatomy at a quarter of the picture's size for large lettering
  and grew the line over the scan: one region of 46.6% of the picture, which
  `anonymize -redact auto` and `share -redact auto` filled with black. Taken
  at sixteen offsets and five kinds of smoothing, the same scan is marked
  over 38% in 40 of 80 pictures, up to 86.5%. No rule of the detector was
  found that tells those blobs from large lettering at every offset without
  losing lettering, so the detector is unchanged and the redaction is
  guarded instead: when the regions found cover more than a quarter of the
  picture, nothing is filled, the command fails naming the share, and in a
  directory the other files are still written. On every scan of the corpus
  without text the detector marks either 1.6% or less or 38.7% or more; on
  the real screens it marks at most 17.8%, and on the scans the tests draw
  labels over at most 20.0%. A picture that is nothing but large lettering
  is over a quarter too and is refused, which destroys nothing: its regions
  can be given with `-redact x,y,w,h`. `-detect` and `share -preview` still
  show everything found. In Go, `RedactDetectedText` returns an error
  wrapping `ErrImplausibleRedaction`, and `CheckDetectedShare` applies the
  same bound to a caller's own regions.

- **`info` prints the frames, and the image's own size and patient.** It read
  Number of Frames from (0020,1209), so a multi-frame file never got a
  `Frames:` line. And it took the last match of every key element, items of
  sequences included: `examples_overlay.dcm` printed the 64x64 of its icon
  for an image of 300x484, and `CT_small.dcm` the ID of an "other patient" for
  its own. Only the data set's own elements are read now (#335).

- **A lone 9/7 sample at an odd coordinate is no longer halved twice**
  (#549). Where a tile is too narrow for its decomposition levels, a
  resolution can be one sample at an odd coordinate. The JPEG 2000 decoder
  halved it, which the 5/3 filter must do, also for the 9/7, whose
  coefficients here (as in OpenJPEG) carry that factor of two already: a
  flat tile of 200 written by `opj_compress -I -t 48,40 -n 6` came back as
  146 where OpenJPEG and Apple's ImageIO, an independent decoder, both give
  164, and the narrow edge tiles of a color image came back tens of levels
  away from OpenJPEG's (115 for 145 at the first such sample). It is now
  left as it is, and the encoder no longer doubles it, which it never had
  occasion to. Those codestreams now decode to OpenJPEG's samples within
  the 9/7 tolerance, and every other one as before. (164 and not 200 is
  `opj_compress`, which writes that sample at half; every decoder agrees.)

## [1.10.0] - 2026-11-17

Three things the library could only do from the other side, it now does
itself, and the command line is finished where programs and people lean on
it:

- **A DICOMweb server.** Package `dicomweb` was a client. `dicomweb.NewServer`
  is the origin server: search (QIDO-RS), retrieve with metadata (WADO-RS)
  and store (STOW-RS), over any backend, and `dcmstore.Store` is one. So
  `qrscp -web <address>` serves one archive over DIMSE and over HTTP, on
  this machine only unless a bearer token is given.
  Frames, rendered images and bulk data URIs are not served.
- **A JPEG 2000 lossless encoder.** `compress/jpeg2000` decoded and nothing
  wrote the format. A data set is compressed to JPEG 2000 Lossless in
  place, and a send is transcoded to it when that is what the peer accepts.
  OpenJPEG returns every sample of what it writes. Lossy is not written.
- **Text burned into the pixels is found.** `anonymize -redact auto` and
  `share -redact auto` black out the lettering a pure Go detector finds,
  `-detect` prints the regions, and `share -preview` shows them. A detector
  can miss, so `auto` is never the default, what it did is recorded as
  unverified, and only a person looking confirms an image is clean.
- **The command line.** `show file::Element` prints a whole value and the
  table has `--full`; the table prints every value of a number; `STORED`
  carries its association's id; the commands print their own output and not
  the library's log; a file with elements written without a VR says so in
  its warnings.
- **The archive.** Its index is UTF-8, so a C-FIND answer declares its
  character set and non-Latin names match; a person name matches whatever
  its case; a date written `1997.04.24` matches a range; an answer carries
  the size of the image.
- **Releases.** A release merged into `main` tags and publishes itself.

Nothing in the format of `show --json` changes: `schemaVersion` is still 1.
A program reading it sees two differences from 1.9.1: the new warning on a
file that has elements written without a VR, and an empty value of a bulk
binary VR, which was printed as `"value": ""` and now has none.

For programs using the library there are additions and no changes; nothing
is removed or renamed.

### Added

- **Text burned into the pixels is found** (#310). `-redact` took rectangles
  a person had measured. `anonymize.NewTextDetector` now finds lettering in
  a rendered frame: detection, not recognition, in pure Go, with no OCR
  engine and no new dependency. It marks the pixels that stand out from
  their surroundings, keeps the connected shapes that are drawn like
  characters, and takes runs of them that line up, in one color, for
  lines of text, at several scales. On the commands:
  `anonymize -redact auto` and `share -redact auto` black out what it
  finds; `-detect` prints the regions and writes nothing; `share -preview`
  writes the picture with the regions outlined. A detector can miss, and
  a missed name is a leak, so `auto` is never the default, an image at
  risk is still refused unless something is asked for, an automatic
  redaction is recorded in De-identification Method as "Burned-in text
  redacted where detected, unverified", and Burned In Annotation is not
  set to NO by it. Measured on pictures the tests draw, where every
  letter's place is known: 24 of 24 lines of text covered whole, in five
  sizes, four colors, on plain grounds and beside and over ultrasound-like
  texture, with at most 3.9% of a picture marked beside the text, and a
  picture of texture alone left unmarked. On the two ultrasound screens
  in pydicom's corpus every caption block is found; in the one whose
  lettering is six pixels tall and blurred, a clock and three two- and
  three-letter labels are not. `anonymize.TextDetector` is an interface,
  so a program with a recognition engine can use its own.

- **A JPEG 2000 lossless encoder** (#308). `compress/jpeg2000` decoded and
  nothing wrote the format. `jpeg2000.Encode` now writes an image as a
  lossless codestream (ISO/IEC 15444-1): the reversible 5/3 wavelet, and
  the reversible component transform for three components, at 1 to 16
  bits, signed or unsigned. One tile, one quality layer, code-blocks of
  64 by 64. Each stage is the mirror of a decoder stage and is tested
  against it: the MQ coder, the wavelet transform, the block coder
  (`EncodeBlock`) and the packet headers, with the rules for a
  coefficient's context shared by both so they cannot differ. OpenJPEG
  decodes what it writes: across 360 images of every depth, sign and shape
  tried, `opj_decompress` returned each sample as it was encoded. The next
  entry is what makes `1.2.840.10008.1.2.4.90` something a file or a send
  can be compressed to.

- **A file or a send can be compressed to JPEG 2000 Lossless** (#308).
  `Dataset.CompressJPEG2000LosslessInPlace` replaces the Pixel Data with
  `.90` frames and makes the data set say so: an RGB image becomes
  `YBR_RCT` with Planar Configuration 0, as PS3.5 8.2.4 has it, and decodes
  back to RGB. `1.2.840.10008.1.2.4.90` is now a transfer syntax a send
  transcodes to, as RLE and JPEG-LS Lossless are, so a peer that accepts
  only JPEG 2000 can be sent an uncompressed image. An image held in
  another compressed syntax is decoded first. A frame is coded at Bits
  Stored, or at Bits Allocated when a sample uses the bits above it, so
  what was in the file is what comes back. `compress.EncodeJPEG2000Lossless`
  codes one frame of native samples. Checked in the interoperability suite,
  which now has OpenJPEG: every uncompressed image of pydicom's corpus is
  written as `.90`, each frame is decoded by `opj_decompress` to the
  samples of the source, dcmtk reads each file, and dcmtk receives one over
  the network with its codestream intact.

- **A DICOMweb search service** (#294). Package `dicomweb` was a client; it
  now has the server's side of QIDO-RS (PS3.18 10.6).
  `dicomweb.NewServer(backend)` is an `http.Handler` for `/studies`,
  `/series`, `/instances` and the same within a study or a series. A search
  is turned into the identifier a C-FIND would carry and put to the
  archive, so what matches over DIMSE matches over HTTP: wildcards, date
  ranges, lists of UIDs and attributes inside a sequence
  (`RequestAttributesSequence.RequestedProcedureID=...`), with
  `includefield`, `limit` and `offset`. The answer is DICOM JSON, or 204
  when nothing matches. `dicomweb.Backend` is what the server asks of an
  archive, and a `dcmstore.Store` is one as it is. Compared with Orthanc
  over 77 files of pydicom's corpus, 25 of 26 searches return the same
  results and the same values, once the matching fixes listed under Fixed
  and Changed were in; the one left is a date range, where Orthanc also
  returns the studies that have no date. The entries after this one add
  the archive's side, the command, retrieving and storing.

- **The archive answers with the size of an image** (#294). The index held
  the C-FIND keys of PS3.4. It now also holds what a DICOMweb search
  returns for each level (PS3.18 10.6.3.3): Rows, Columns, Bits Allocated,
  Number of Frames, Timezone Offset From UTC and Performed Procedure Step
  Start Date and Time, and Instance Availability is answered `ONLINE`.
  They are return keys of a C-FIND as well, and can be matched on: a
  number is matched whether a query carries it as bytes or, from a URL, as
  text, and is answered as a number of its VR. The index file is version
  3, so an index written before is rebuilt once on opening. Against
  Orthanc over the same 77 files, a search returns every attribute
  Orthanc does.

- **`qrscp -web` serves the archive over HTTP as well** (#294).
  `go-dicom qrscp -web 8080` adds a DICOMweb search service at
  `http://127.0.0.1:8080/dicom-web` over the store its DIMSE side writes
  to, so what a modality stores a web client finds. A port alone listens
  on this machine only. An address other machines can reach is refused
  unless `-web-token` or `DICOMWEB_TOKEN` gives a bearer token, which every
  request must then carry. Under `-tls` the service is HTTPS with the same
  certificate. Each request is printed with its method, path and status,
  and never its query, which is where a search carries a patient's name.
  The interoperability suite stores three files with pynetdicom over DIMSE
  and searches for them over HTTP with a client that is not this library:
  the answers agree with pydicom's reading of the files, with a C-FIND on
  the same archive, and with Orthanc holding the same files.

- **The archive is retrieved from over HTTP** (#294). The DICOMweb server
  gains WADO-RS (PS3.18 10.4): a study, a series or an instance as
  `multipart/related; type="application/dicom"`, and `/metadata` for each
  as DICOM JSON without its bulk data. With `transfer-syntax=*`, or a
  request that accepts anything, an instance is the file the archive holds,
  byte for byte. A request that names no transfer syntax asks for Explicit
  VR Little Endian, and an instance held compressed is decoded for it. Any
  other syntax is given the instances already in it: 206 when some are
  not, 406 when none is. One instance asked for as `application/dicom` is
  the file itself, which is what `curl -O` wants. A search result now
  carries its Retrieve URL. `dicomweb.Backend` gains `Locate` and `Open`,
  which `dcmstore.Store` has. In the interoperability suite, files stored
  by pynetdicom are retrieved by urllib: the pixel data is what was sent,
  an RLE image decoded for the default syntax has the pixels pydicom
  decodes, the metadata has every attribute Orthanc's has with the same
  values, and `go-dicom wado` writes the bytes the server sent.

- **The archive is stored to over HTTP** (#294). The DICOMweb server gains
  STOW-RS (PS3.18 10.5), which completes it: `POST /studies` and
  `POST /studies/{study}` take Part 10 files as the parts of one request.
  Each instance is kept or refused on its own, and the answer lists both:
  200 when all were kept, 202 when some were, 409 when none was. An
  instance sent into a study it is not of is refused with A900H. A request
  is bounded at 4 GiB unless `dicomweb.WithMaxStoreBytes` says otherwise.
  `dicomweb.Backend` gains `Put`, which `dcmstore.Store` has. With this an
  instance stored over HTTP is found by C-FIND, and one stored over DIMSE
  is retrieved over HTTP: the interoperability suite does both with
  pynetdicom and urllib, and `go-dicom stow` against the archive as well.

- **`show` prints a whole value when asked for one, and `--full` prints
  them all** (#282). The table printed the first hundred bytes of a value,
  and so did `show file::Element`, so a long text value or a list of numbers
  could be read from the command line only through `--json`. Asking for one
  element now prints its value whole. The table keeps its cut, since it is
  read in a terminal, and `--full` lifts it. Bulk binary such as Pixel Data
  is a count of bytes either way, and stays in the file.

- **A handler knows which association it is answering, and `STORED` says
  so** (#284). The events of an association carry an id, and a handler's
  context did not, so `storescp` and `qrscp` wrote their `STORED` line with
  none and a reader paired it with the `EVT_C_STORE` before it by SOP
  Instance UID, which two associations sending the same instance at once
  make ambiguous. `network.AssociationInfo.ID` is that id, and the `STORED`
  line now has `associationId`, `role` and the AE titles and addresses, as
  the association's own events do.

### Changed

- **A file with elements written without a VR says so in its warnings**
  (#305). A file that declares explicit VR and holds elements with none is
  read, each such element as implicit, as pydicom reads it. That it
  happened was said only in the library's log, which the commands silence
  since #283, so nothing a program could read said the file is not
  conformant. `DICOMFile.Warnings`, and so `warnings` in `show --json`, now
  has one line for it: how many elements, and the first. The log keeps a
  line for each at debug level. Elements inside a sequence written as UN
  are not counted: there the rule is implicit VR (PS3.5 6.2.2). Across
  pydicom's corpus the warning appears for the one file pydicom warns of
  for the same reason, and `show --json` is otherwise unchanged.

- **The archive matches a person name whatever its case** (#301). A C-FIND
  for `smith*` did not find `SMITH^JOHN`. PS3.4 C.2.2.2.1 lets an SCP
  ignore case for person names, Orthanc and dcm4chee do, and modalities
  disagree on how they write one, so matching as written found only some
  of a patient's studies. Single value and wildcard matching of a PN now
  ignore case. Every other VR is matched as before, and accents are kept:
  `Jerome` does not match `Jérôme`. CONFORMANCE.md section 2.7 lists this
  and the archive's other choices in matching.

- **A release merged into `main` publishes itself** (#287). The release
  workflow ran only for a pushed tag, so a release sat merged and
  unpublished until someone tagged the right commit by hand. It now also
  runs on a push to `main`: when `main.go`'s version has no tag and the
  changelog has that version's section, it builds and publishes, and the
  release carries the tag. Any other push to `main` builds nothing. A tag
  pushed by hand is released as before, and starting the workflow by hand
  builds every binary and publishes nothing.

### Fixed

- **The commands print their own output and not the library's log** (#283).
  The library logs what it notices as it reads: a retired attribute, an
  element written without its VR. Under a command those lines went to the
  terminal in the logger's format, among the command's output: over
  pydicom's corpus `show`, `info`, `convert` and `codify` each printed
  forty of them, and `anonymize` and `share` printed them too. A command
  now logs the library's errors alone. `GODICOM_LOG=warn`, `info` or
  `debug` brings the rest back to diagnose a file. A program that uses the
  packages as a library keeps the logger it set.

- **The table prints every value of a number** (#282). A binary number VR
  was printed as a number only when it held exactly one: `256\0\16` came
  out as `<6 bytes>`, and some came out blank or as bytes that are not
  valid UTF-8. The table now formats numbers with the function `--json`
  uses, so the two agree. Floats are printed as `--json` prints them, `2`
  and `0.5` where the table had `2.000000` and `0.500000`. Across pydicom's
  corpus 289 of 9,117 rows change, all of them numbers. `--json` is the
  same byte for byte but for one thing: an empty value of a bulk binary VR
  was printed with `"value": ""`, the only place such a VR had a value, and
  now has none, as when it holds bytes.

- **DICOM JSON carries the values of a data set built in memory** (#295).
  `Dataset.ToDICOMJSON` wrote a value only when the element held it as
  bytes, as the file reader leaves it. An element given a string, a list, a
  number, a `PersonName` or a tag was written with its VR and no `Value`,
  with no error, so a data set that wrote to disk and sent over DIMSE whole
  came out of JSON empty. The JSON writer now renders a value with
  `dataelem.ValueBytes`, as the file writer and the network encoder do, and
  one that does not fit its VR is an error that names the element. The JSON
  of a data set read from a file is unchanged.

- **A C-FIND answer says which character set it is in** (#297). The archive
  indexed an instance's text as the bytes it arrived with and answered a
  C-FIND with them and no Specific Character Set, so a peer could not read
  a name outside ASCII: of seven such names in pydicom's character set
  files, pynetdicom read none correctly when `go-dicom storescu` had sent
  them and two when dcmtk had. The index now holds text as UTF-8 however
  an instance arrived, a query is read in the character set it declares,
  so `Jérôme` in UTF-8 finds a name stored in ISO_IR 100, and an answer
  with anything outside ASCII declares `ISO_IR 192`. All seven names now
  read back as they are in the files, for both senders. An answer in ASCII
  is unchanged, except that a query which declared a character set no
  longer gets an empty one back. The index file has a version, and an
  index written before is rebuilt from the files once, on opening.

- **A date written `1997.04.24` matches a date range** (#300). That is the
  date form of ACR-NEMA 300, which older equipment still writes and PS3.5
  lets a reader accept. The archive read the old form of a time and not
  of a date, so such a study matched no range and no `19970424`. Found by
  asking Orthanc and the archive for the same range over the same files.

## [1.9.1] - 2026-11-15

`show` is what other programs read a file through, and this release makes
what it prints right in the cases 1.9.0 got wrong:

- **Implicit VR files.** Numbers were printed as bytes, and `show --json`
  wrote the whole of Pixel Data into its output as text: 772 MB of JSON and
  4 GB of memory for a 200 MB image. Each value now has its real VR.
- **Text that is not Latin.** Greek, Arabic, Hebrew, Cyrillic and UTF-8 were
  all read as Latin-1 by `show`, `info`, `convert` and `qido`. They are read
  in the character set the file declares.
- **Memory.** `show` in both its forms leaves bulk data in the file: 18 MB
  for a 200 MB image where it took 218. The output is the same.
- **The file meta group.** `show` lists its first element, (0002,0000),
  which it left out, and a file whose meta group does not state the transfer
  syntax is read as it is actually written, with a warning.

Nothing in the format of `show --json` changes: `schemaVersion` is still 1,
and every offset is where it was. Programs reading it get corrected values
in the cases above and nothing else moves.

For programs using the library there are additions and no changes:
`filereader.ReadDICOMFileWithOptions` and `ReadOptions`, to read a file
without its bulk data, and `filereader.TextEncodings` and `DecodeText`.

### Added

- **A file can be read without its bulk data, and `show` reads it so**
  (#274). `show` prints a bulk value's position, or its first hundred
  bytes, and read every one whole to do it: 218 MB of memory for a 200 MB
  image.
  `filereader.ReadDICOMFileWithOptions` with `ReadOptions.SkipBulkData`
  leaves Pixel Data, the fragments of encapsulated Pixel Data and the
  values of the binary VRs in the file, seeking past them where the stream
  can seek. Each such element has `ValueSkipped` set and keeps its length
  and position. `BulkDataThreshold` reads the short ones. `show` reads
  this way in both its forms: the table needs the first hundred bytes of a
  value at most, and reads those. Either form now takes 18 MB for that
  file, and prints what it printed: across pydicom's corpus the JSON
  document and every row of the table are identical either way.

### Fixed

- **`show`, `info` and `convert` show text in the character set the file
  declares** (#270). They read every text value as Latin-1 whatever
  Specific Character Set said, so a Greek or Arabic name came out as
  accented Latin letters, and so did one in UTF-8. The library decoded them
  correctly all along; the commands did not ask it to. They now use the
  reader's own rules, which `filereader.TextEncodings` and
  `filereader.DecodeText` make available: the data set's declared
  character set, or the enclosing data set's for an item with none, applied
  to the VRs a character set covers. Of pydicom's 17 character set files,
  the name in each of the 15 that have one is shown as pydicom reads it.
  `qido` printed such a name in a search result as a count of bytes, and
  prints it now. `codify` is unchanged, since the code it writes carries
  the bytes and their declaration.

- **`show` settles a VR the file does not state** (#272). An implicit VR
  file carries no VRs, and for some attributes the dictionary offers a
  choice. `show` printed the choice: Pixel Data as "OB or OW", with its
  bytes as an 8192-character string in `show --json`, growing with the
  image, and Smallest and Largest Image Pixel Value as "US or SS" with their
  bytes for a value. Both forms now apply `dataset.ResolveVR`, the rules the
  file writer and the network already used, so the signed or unsigned
  choice follows Pixel Representation, from an enclosing data set where an
  item does not repeat it, and Pixel Data is bulk data given by position.
  A private creator the file gives no VR is shown as LO. Any other
  element nobody knows the VR of keeps its value in `show --json` when the
  value is text, and is given by position when it is not. `convert` and
  `codify` take the same VRs. Across pydicom's corpus no VR is left as a
  choice, and 6,134 of 6,135 are the VR pydicom settles on; the other is
  8-bit Pixel Data in implicit VR, OB here and OW there, where the standard
  allows either.

- **`show` lists the File Meta Information Group Length** (#271). The text
  table began the file meta group at (0002,0001), and `show file::0002,0000`
  answered that the element was not found, though it is the first one in the
  file and `show --json` lists it. Both forms now show it. `convert`,
  `codify` and `info` are unchanged: the element counts the bytes of its
  group, which a writer works out, so it is not carried into what they
  produce.

- **A file meta group that does not state the encoding is said to, and the
  data set is read as it is written** (#273). Transfer Syntax UID
  (0002,0010) is required, and files are written without it. The reader
  took such a file for implicit VR little endian without a word, so a guess
  could not be told from a declaration, and where the data set was in fact
  explicit VR every element of it was lost. The reader now looks at the data
  set's first element, as it does for a file with no meta group, and records
  in `DICOMFile.Warnings` that the UID was missing and what it read the data
  set as. A UID outside the standard's transfer syntax registry is treated
  the same way.

## [1.9.0] - 2026-11-14

This release shows what the library sees: where every element sits in a
file, and what crosses a connection.

- **`go-dicom show file.dcm --json`** gives every element with the offsets
  of its tag, VR, length field and value, nested items and their delimiters
  included, and the preamble, prefix, file meta and data set regions. A hex
  viewer can be drawn from it without a second parser. Its value offsets are
  the ones pydicom records, across pydicom's corpus.
- **`-events trace.jsonl`** on every network command logs what happens on an
  association, one JSON object a line: each PDU with its bytes, each
  presentation context as proposed and as answered, each DIMSE message with
  its status. Programs get the same through `SCUConfig.Events` and
  `SCPConfig.Events`. pynetdicom's own decoder reads every logged PDU.
- **32-bit targets work again.** 1.8.0 did not compile for 386 or 32-bit
  ARM. It does now, the tests run on 386 in CI, and releases carry a static
  `go-dicom-linux-386` that runs on Alpine.

It also corrects `uid.CTImageStorage()`, which returned Enhanced CT's UID,
and a C-STORE handler that could leave the sender waiting.

**Upgrading:** `uid.CTImageStorage()` now returns
`1.2.840.10008.5.1.4.1.1.2`. A program that used it was naming Enhanced CT
Image Storage; `uid.EnhancedCTImageStorage()` returns that. Nothing else
changes for existing code.

### Added

- **`-events` logs what happens on an association, and the library reports
  it** (#260). `network/events.go` declared pynetdicom's `EVT_*` set and
  emitted two of them, from an SCP only; an SCU had nowhere to report to at
  all. `SCUConfig.Events` and `SCPConfig.Events` now take an `EventManager`
  that is told of every PDU either way, with its bytes; of the association
  being requested, accepted, established, rejected, released and aborted,
  with each presentation context as proposed and as answered; of every DIMSE
  message either way; and of each request arriving (`EVTCStore` and the
  rest). The bytes and the contexts are read with `Event.PDUBytes` and
  `Event.PresentationContexts`. An SCP's own associations, such as the one a C-MOVE opens to its
  destination, report to the same place. `EventManager.OnAny` registers one
  handler for all of them. The nine network commands take `-events <file|->`
  and append one JSON object a line. pynetdicom's own PDU classes decode
  every logged PDU to what the log says of it.

- **A linux/386 binary** (#258). Releases carry `go-dicom-linux-386` beside
  the 64-bit builds, for 32-bit x86: older hardware, embedded boxes, and
  emulators with no 64-bit mode. `install.sh` picks it on such a machine.

- **`show --json` says where every element sits in the file** (#259). `show`
  printed the decoded tree and nothing about its bytes, so a tool tying an
  attribute to them needed a parser of its own. `--json` gives, for each
  element, its value and the offsets of its tag, VR, length field and value
  and of its end, for nested items and their delimiters as well, the
  fragments of encapsulated pixel data, and the preamble, prefix, file meta
  and data set regions. The reader records these as it goes:
  `filereader.DataElementValue.Position`, and `DataSetOffset`,
  `MetaGroupLength` and `Deflated` on `DICOMFile`. Across pydicom's corpus
  the positions account for every byte of each file with no gap or overlap,
  and each value offset is the one pydicom records.

### Changed

- **The Linux release binaries are static, and all are smaller** (#258).
  They are built without cgo, so they run on a musl system such as Alpine,
  and every release binary is built with `-trimpath -ldflags "-s -w"`.

### Fixed

- **A C-STORE or C-ECHO response carries the request's Message ID whatever
  the handler returned** (#266). The SCP used the ID in the handler's
  response. A handler returning `&CStoreResponse{Status: StatusSuccess}`
  answered message 0, which the requestor never matched to its request, so
  `SCU.Store` waited out its timeout for an instance that had been stored.
  A handler returning no response and no error made the SCP dereference nil;
  it is now answered `0xC000`.

- **The module builds for 32-bit targets again** (#258). 1.8.0 did not
  compile for `GOARCH=386` or `arm`: the JPEG Baseline encapsulation compared
  a size with a constant that does not fit a 32-bit `int`. 1.7.0 built. CI
  now runs the tests on 386 and builds for 32-bit ARM, which nothing did.

- **A crafted image cannot overflow a size on a 32-bit platform** (#258).
  The first runs of the tests on 386 found two. A JPEG-LS header declaring
  65535 by 65535 passed the size check, because the product wraps a 32-bit
  `int`, and the decoder panicked allocating for it. An RLE segment offset
  past 2^31 is negative as an `int`, passed for one inside the frame, and
  the decoder panicked slicing at it. The size checks of the JPEG-LS, JPEG
  Lossless, JPEG Extended and JPEG 2000 decoders and the RLE offsets are
  compared in 64 bits, and `GetPixelDataInfo` refuses an image whose size
  the platform cannot address, on which every later size depends. 64-bit
  builds were not affected.

- **`uid.CTImageStorage()` returns CT Image Storage, and the UID table names
  the right classes** (#264). The function returned
  `1.2.840.10008.5.1.4.1.1.2.1`, which is Enhanced CT Image Storage, and a
  test pinned it, since 1.0.0. It returns `1.2.840.10008.5.1.4.1.1.2`, and
  `EnhancedCTImageStorage()` is new. `GetUIDInfo` called CT Image Storage
  "CR" and Enhanced CT "CT", and listed `1.2.840.10008.5.1.4.1.1.6.4` as
  Ultrasound, which is not a registered UID. The table now has Computed
  Radiography (`.1.1.1`), CT, Enhanced CT and Ultrasound (`.1.1.6.1`) under
  the standard's names, marks Explicit VR Big Endian retired, and no longer
  calls `1.2.840.10008.1.2.4.91` lossy, which it need not be. The `network`
  package's constants were right throughout.

## [1.8.0] - 2026-11-12

This release takes a study from the archive to something that can be handed
on, without writing a program:

- **De-identify from the command line.** `go-dicom anonymize study/ clean/`
  applies the PS3.15 Annex E profiles to a file or a directory, and
  `-redact x,y,width,height` blacks out text burned into the pixels, in
  compressed images too. An image of a kind that commonly carries such text
  is refused until you say where it is or that there is none.
- **A picture that is safe to share.** `go-dicom share scan.dcm scan.png`
  applies the same rule and writes pixels only. `convert --format png` and
  `Dataset.RenderFrame` render any frame as a viewer shows it: rescaled,
  windowed, MONOCHROME1, YBR and palette color. A windowed CT matches the
  PS3.3 formula to within half a gray level.
- **DICOMweb.** A client for QIDO-RS, WADO-RS and STOW-RS, and `qido`, `wado`
  and `stow` commands. Against Orthanc, a retrieved file is the one Python's
  requests fetches, byte for byte, and stored files come back byte for byte.
- **JPEG Baseline can be written**, and `storescu -jpeg-quality` sends an
  image that way. dcmtk and pydicom decode the result.

It also fixes images that were read or sent wrong: a compressed frame split
over several fragments, a 4:2:2 JPEG sent uncompressed and misread by the
receiver, 1-bit images, and `SaveAsPNG` showing a CT as white.

Nothing is removed or changed incompatibly. The interoperability suite runs
34 checks against pynetdicom and dcmtk in both directions.

### Added

- **`storescu -jpeg-quality` sends an image as JPEG Baseline** (#252). The
  library could send an 8-bit image that way and the command could not ask it
  to. With the option, `storescu` offers JPEG Baseline beside each class it
  holds uncompressed, and compresses an image at the given quality when the
  peer accepts it. A peer that does not, and an image Baseline cannot hold,
  get the file as it is, and the command says which. Nothing lossy is sent
  without the option. dcmtk receives the result and decodes it to the
  original within the loss of the quality.

- **A DICOMweb client, and `qido`, `wado` and `stow` commands** (#244). The
  library reached an archive over DIMSE only, and many now speak HTTP. The new
  `dicomweb` package searches a service for studies, series and instances
  (QIDO-RS), retrieves them as DICOM files or as metadata without the pixel
  data (WADO-RS), and stores files (STOW-RS), with a bearer token, Basic
  credentials or any header a deployment asks for. `Client.RetrieveEach`
  hands each instance over as it arrives, so a study need not be held whole,
  and a response is bounded in size. A store reports what the server kept and
  what it refused, instance by instance. `go-dicom qido`, `wado` and `stow`
  do the same from the command line. Search and retrieve return what Python's
  requests and pydicom do against a public Orthanc server, byte for byte, and
  files stored to a local Orthanc come back byte for byte.
  Frames, rendered images, bulk data on its own, the XML encoding and the
  server side are not implemented.

- **`go-dicom anonymize` de-identifies a file or a directory** (#232). The
  `anonymize` package had no command, so using it meant writing a program.
  `go-dicom anonymize <input> <output>` applies the Basic Profile, or the
  option `-profile` names, to a file or to every DICOM file under a directory,
  which keeps its layout. One mapping serves the whole run, so the instances
  of a study get the same new Study Instance UID, and the file meta gets the
  data set's new SOP Instance UID. `-uid-map` writes the original-to-new
  mapping, which is off by default because it links the output back to the
  patient. Files that are not DICOM and DICOMDIRs are left out of the output
  and reported.

- **Burned-in text can be removed, and an image that may hold it is not
  written unasked** (#233). De-identification stopped at the attributes, so a
  name drawn into an ultrasound or a screen capture survived it.
  `Dataset.RedactPixelRegions` fills rectangles of native pixel data with
  black, in every frame, at any bit depth and sample layout.
  `Anonymizer.CleanPixelData` does that, sets Burned In Annotation to NO and
  records the Clean Pixel Data Option of PS3.15 E.3.1, and
  `anonymize.BurnedInRisk` says whether an image is of a kind that is
  commonly drawn on. `go-dicom anonymize -redact x,y,w,h` applies it, and the
  command refuses an image at risk unless `-redact` or `-allow-burned-in` is
  given. Nothing here finds the text: the rectangles are the caller's.
  Native `YBR_FULL_422`, whose chroma is shared between pixels, is refused.

- **Compressed images can be redacted** (#240). `-redact` and
  `CleanPixelData` refused compressed pixel data, which is how most
  ultrasound and screen captures are stored. They now decompress first.
  `Dataset.DecompressInPlace` replaces encapsulated Pixel Data with its
  samples and makes the data set describe them: Explicit VR Little Endian,
  Planar Configuration 0, `YBR_FULL_422` as `YBR_FULL`, and the JPEG 2000
  `YBR_RCT` and `YBR_ICT` as `RGB`. Nothing is encoded again, so redacting
  adds no loss; the file is written uncompressed and is larger. An image
  that is not redacted keeps its syntax.

- **`go-dicom share` renders an image as a picture that is safe to hand on**
  (#241). Getting from a study to a PNG took `anonymize` and then `convert`,
  and leaving out the first gave a picture of an image nobody had checked.
  `share <input.dcm> <output.png|.jpg>` renders as `convert` does, with
  `--window`, `--frame` and `--quality`, and applies `anonymize`'s rule
  first: an image that may hold burned-in text is refused unless `-redact`
  says where it is or `-allow-burned-in` says there is none. Redaction
  decompresses a compressed image in memory. The picture holds pixels only,
  and the input is not changed.

- **`go-dicom convert` writes PNG and JPEG, and `Dataset.RenderFrame` renders
  an image for display** (#234). The library decoded every image it read and
  could not show one. `RenderFrame` and `RenderFrames` return a frame as a
  viewer shows it, at 8 bits: stored values read with their sign, Rescale
  Slope and Intercept applied, then the window, which is the caller's, the
  file's first Window Center and Width with its VOI LUT Function, or the range
  of the data when the file has none. MONOCHROME1 is inverted, YBR is
  converted to RGB, PALETTE COLOR goes through its tables, and an enhanced
  multi-frame image takes its rescale and window from its functional groups.
  `convert --format png|jpeg` writes it, with `--window center,width`,
  `--frame n|all` and `--quality`. The file holds pixels only, so none of the
  data set's attributes are in it. The existing `ApplyWindowing` reads samples
  as unsigned and applies no rescale; it is unchanged.

- **JPEG Baseline can be written** (#243). The library decoded the most widely
  accepted compressed syntax and could not produce it, so a peer that takes
  only `1.2.840.10008.1.2.4.50` for a storage class could not be sent a native
  image. `compress.EncodeJPEGBaseline` codes 8-bit frames of one component or
  three, each at full resolution.
  `Dataset.CompressJPEGBaselineInPlace(quality)` encodes an image and makes
  the data set describe it: color as `YBR_FULL`, a fragment per frame with a
  Basic Offset Table, Lossy Image Compression `01` with its ratio and method.
  The network sends an image this way only when `NetworkConfig.JPEGQuality` is
  set; with it unset the send fails and names the setting, since nothing lossy
  is done unasked. Deeper images and PALETTE COLOR are refused. dcmtk and
  pydicom decode the output, at the quality and size libjpeg gives for the
  same setting.

### Changed

- **`help <command>` is the command's own help, and names the binary it was
  run as** (#242). `help` had a page of its own for `show`, `info`, `tag-doc`
  and `codify`, written by hand beside each command's `-h`; the `tag-doc`
  page left out `--limit` and `--output`. `help` now runs the command's `-h`
  for every command, so the two cannot differ. Each command's help also uses
  the name the binary was invoked under, where `-h` used to say `go-dicom`
  whatever it was called.

### Fixed

- **A compressed color image sent uncompressed is described as it was
  decoded** (#246). Sent over a context that negotiated an uncompressed
  syntax, a compressed instance was decoded and still described as stored. A
  4:2:2 JPEG arrived with chroma for every pixel and saying `YBR_FULL_422`,
  which in native data means two bytes a pixel, so the receiver read the
  bytes for the wrong pixels: pydicom's reading was off by up to 255, and the
  send reported success. The transcoder now uses `Dataset.DecompressInPlace`,
  so Photometric Interpretation and Planar Configuration describe what is
  sent, for C-STORE and for C-GET and C-MOVE sub-operations, and from one
  compressed syntax to another as well.

- **A compressed frame stored in more than one fragment decodes** (#238).
  PS3.5 A.4 lets a frame span several fragments, and each fragment was decoded
  as a frame of its own, so such an image failed inside the codec: pydicom's
  `examples_jpeg2k.dcm`, one JPEG 2000 frame in three fragments, gave
  "tile-part 0 declares 152189 bytes, 65434 remain". `encaps.Frames` now
  groups fragments into frames, by the Basic Offset Table when it has an entry
  per frame, by count when there is a fragment per frame or a single frame,
  and by the end-of-image marker otherwise, and refuses what it cannot assign.
  `PixelArray` and everything built on it use it. `Extractor.ExtractFrame`,
  behind `Dataset.GetEncapsulatedFrame`, returned a fragment twice when a
  table was present and counted the table's offsets without the item headers
  they include; it uses the same grouping.

- **1-bit images render** (#242). `RenderFrame` and `convert --format png`
  refused Bits Allocated 1, which is how segmentations are stored. They are
  read eight samples to a byte from the low bit up, with frames following one
  another unpadded, and render as black and white.

- **A redacted region of a palette image is black** (#242).
  `RedactPixelRegions` filled a PALETTE COLOR image with index 0, which is
  whatever color the palette gives it. It now fills with the palette's
  darkest entry, and falls back to index 0 only when the tables cannot be
  read.

- **`GetImage`, `SaveAsPNG` and `SaveAsJPEG` show an image as a viewer does**
  (#253). They turned 16 bits into 8 with a window of 40/400 over the stored
  values read as unsigned, whatever the image: a CT came out white, a signed
  image wrong, and Rescale Slope and Intercept, the data set's own window and
  MONOCHROME1 were ignored. YBR color was shown as RGB. They now render
  through `RenderFrame`. `SaveAsWindowedPNG`, `SaveAsWindowedJPEG` and
  `SaveWithOptions` take their window in rescaled units, Hounsfield units for
  CT, where they applied it to stored values, and no longer refuse an image
  that is not 16-bit. `SaveWithOptions` scaled a one-row image to no rows.

## [1.7.0] - 2026-10-30

### Added

- **A private dictionary taken from vendor documentation** (#188). The one it
  replaces was generated, with VRs given in rotation and invented names, and
  #186 had to stop trusting it. This one is GDCM's, by way of pydicom, generated
  by `scripts/private-dictionary.py`: 8,858 attributes under 423 private
  creators. An implicit private attribute takes its VR from it again where the
  VR is unambiguous and the value is a whole number of values of it, and is UN
  otherwise, so a wrong entry cannot write a file pydicom refuses. Across
  pydicom's corpus every private attribute now gets the VR pydicom gives it.
  GDCM's BSD license and pydicom's MIT license are in `THIRD_PARTY_NOTICES`,
  which is published with each release.

- **TLS for every association, and on every network command** (#182). The
  README listed TLS as supported, but only `DialTLS` and `ListenTLS` had it, and
  neither reached an `SCU`, whose `Associate` always dialed plain TCP, or
  `ListenAndServe`. `SCUConfig.TLS` and `SCPConfig.TLS` now put an SCU's
  associations and an SCP's on TLS, through `Associate`, `ListenAndServe` and
  `StartServer`. `SCPConfig.OutboundTLS` covers the associations an SCP opens
  itself: C-MOVE sub-operations, storage commitment results and UPS event
  reports. It is plain TCP when unset, since a peer the SCP calls need not be
  reached the way the SCP is.

  All nine network commands take `-tls`, `-tls-cert`, `-tls-key` and
  `-tls-ca`, and the clients also take `-tls-server-name` and `-tls-insecure`;
  `qrscp -tls-outbound` puts its C-MOVE and commitment associations on TLS too.
  A `-tls-*` option given without `-tls` is an error rather than a command that
  quietly connects in the clear. `SCUConfigTLS` and `SCPConfigTLS`, which nothing
  ever read, are deprecated.

  `scripts/interop-test.sh` checks it against pynetdicom in both directions,
  with an OpenSSL-made PKI and mutual authentication: a C-STORE each way arrives
  intact, and a client without a certificate is refused.

### Changed

- **JPEG 2000 decodes up to four times faster** (#184). Code-blocks are coded
  independently (ISO 15444-1 B.7), and the decoder now decodes a
  tile-component's blocks in parallel rather than one at a time. The inverse
  wavelet reuses one scratch buffer per pass instead of allocating one for every
  row and column, and computes the symmetric extension only where it applies.
  A 512×512 lossless frame took 48.8 ms and now takes 12.0 ms, and allocates a
  third less; a 400×400 RGB frame of 16 tiles goes from 22.0 to 13.1 ms. On one
  CPU it is no slower. The samples are unchanged: all 49 decodable files in
  pydicom's corpus still match it sample for sample.

- **The network timeouts are enforced** (#206). `ARTIMTimeout` (30 s) and
  `DIMSETimeout` (60 s) were accepted and ignored. They now apply, so an SCP
  aborts an association that sends nothing for `DIMSETimeout`, and an SCU
  operation fails if no PDU of the response arrives within it, a C-MOVE whose
  sub-operations each take longer included. Raise `DIMSETimeout` for such
  peers, or set it below zero to turn it off. The entry under Fixed has the
  details.

- **A DICOMDIR refuses a path that is not a valid File ID** (#215). PS3.10
  8.5 allows at most 8 components of at most 8 characters from A–Z, 0–9 and
  `_`. A name such as `ct.dcm` was written into the index as it was, which
  no media reader has to accept. `WriteDICOMDIR` and `GenerateDICOMDIR` now
  return an error naming the file. `DICOMDIROptions.AllowNonConformantFileIDs`
  indexes such names anyway, for a local directory.

### Fixed

- **Structured reports round-trip, and the ones this library writes are
  conformant** (#216). `WriteContentTree` wrote each item from the tree's
  fields alone, so a document read and written back lost what the fields do
  not model: across pydicom's test-SR.dcm, 38 of 201 attributes, among them an
  SCOORD's GraphicData, which made dcmtk refuse the file. It now keeps what
  each item was read with, and writes from the fields only what was changed;
  all three SR documents in pydicom's corpus come back unchanged.
  `StructuredReport.ToDataset`, behind the README's `WriteSRFile`, wrote
  (0002,0000) into the data set, the number of findings into Concept Name Code
  Sequence as IS, the first finding into Study Description, and nothing else of
  the report. It now writes the modules every SR IOD requires and the report
  as a content tree, which dsrdump accepts as Basic Text, Enhanced and
  Comprehensive SR. `ReadSRFile` returned an empty report whatever the file
  held; it reads the file, and `FromDataset` reads the content tree.

- **A failed Associate closes the connection it opened** (#210). A rejected,
  aborted or timed-out request left its socket to the garbage collector, so
  200 rejected calls held 200 descriptors open with `GOGC=off`, and a client
  retrying against a peer that refused it could run out. It now holds none.

- **ARTIMTimeout and DIMSETimeout are applied** (#206). Both were documented
  and defaulted, and nothing read them, so a peer that connected and sent
  nothing held an association slot for good. A connection that arrived while
  the server was full was read inline in the accept loop, so one silent peer
  stopped the server from accepting anything. An SCU waited on a silent peer
  until its context ended, which with `context.Background` was never. ARTIM
  now bounds the wait for the A-ASSOCIATE-RQ, A-ASSOCIATE-AC and
  A-RELEASE-RP (PS3.8 9.1.5). `DIMSETimeout` bounds each PDU after that, and
  an SCP aborts an association idle for longer. An over-limit connection is
  answered off the accept loop. A negative value turns either timeout off.

- **Data sets are written in ascending tag order** (#214). The file writer
  and the network encoder wrote elements in the order they were added, so an
  attribute added to a file read from disk landed after its Pixel Data. PS3.5
  7.1 requires ascending order, and dcmtk warns on such a file. Out of order,
  a big endian write could also reach Pixel Data before Bits Allocated and
  swap 32-bit pixels as 16-bit ones, so pydicom read other values. Both now
  write in tag order, at every level of nesting, through the new
  `Dataset.ElementsInTagOrder`. `GetAll` keeps insertion order.

- **A request whose data set does not decode is refused, not answered
  Success** (#207). A C-STORE whose data set failed to decode was handed to the
  handler as an empty data set and answered 0x0000, so the sender believed an
  instance was stored that never was. A C-FIND whose identifier failed got no
  response at all, and C-GET, C-MOVE and the N-services went on with whatever
  the decoder returned. Every one of them now answers without calling the
  handler: 0xC000, cannot understand, for the C-services (PS3.4), and 0x0110,
  processing failure, for the N-services.

- **US is a valid VR** (#201). The VR table had no US entry, so
  `IsValidVR(US)` was false and `GetVRInfo(US)` nil, and `AllVRs` also left out
  OV, SV and UV. Callers fell back quietly, which is why it went unseen, but a
  check built on the table skipped every US. All 34 VRs of PS3.5 Table 6.2-1
  are there now.

- **A JPEG 2000 tile grid that does not cover the image is refused** (#164). The
  SIZ parser checked where the image starts but not where the tile grid does, and
  ISO 15444-1 A.5.1 requires the grid to start at or before the image. Every
  tile's bounds are computed unsigned, so a grid starting past the image wrapped
  the subtraction, and a 32×32 codestream asked the decoder for 144 TB. Running
  out of memory is a fatal error in Go rather than a panic: no `recover` catches
  it, and `Dataset.PixelArray` on such a file took the whole process with it.
  OpenJPEG refuses the same file for an illegal tile offset.

  Fuzzing past that found two more of the same kind. The image-size limit was
  applied by `Decode` alone, so `ParseCodestream` and `ReadTilePackets` sized
  their precincts from a 285212704×32 image and reached 6.2 GB first; the parser
  now applies it too. And the tile count was a 32-bit ceiling division, which
  counted a single tile wider than 2^31 as none. A grid of more tiles than a
  tile-part can name, 65535, is refused as well.

- **An 8-bit JPEG frame with no samples is an error** (#165). 8-bit frames are
  decoded by the standard library, which takes a frame header of zero columns,
  or of zero rows with the count left to a DNL marker it does not read, as an
  empty image and says nothing. `JPEGDecompressor` passed that on as a
  successful decode of no bytes, leaving every caller to notice the buffer was
  empty. The 12-bit path already refused the same header, and libjpeg refuses it
  too: "Empty JPEG image (DNL not supported)". `FuzzJPEGExtendedDecompress`
  found it within three seconds of running past its seeds.

- **Every way of starting a server applies `MaxAssociations`** (#170). An SCP
  accepted associations in three loops, `SCP.ListenAndServe`, `StartServer` and
  `StartServerTLS`, and only the first consulted the limit: with
  `MaxAssociations: 1`, `StartServer` accepted three associations held open at
  once. All three also retried a failed accept immediately and forever, so after
  `SCP.Close()`, which closes the listener without canceling the context,
  `ListenAndServe` never returned and logged a million lines in two seconds.

  There is one loop now. A closed listener ends it, and `ListenAndServe`
  returns nil after `Close`. Any other accept error is retried after a pause
  that doubles from 5 ms to a second, as `net/http` does. `StartServerTLS`
  emits the connection events `StartServer` always did.

- **Lossless JPEG prediction resets at every restart marker** (#174). T.81
  H.1.2.1 starts each restart interval afresh: its first sample takes the
  default prediction, and its first line is predicted from the left, as the
  image's first line is. The decoder did that at the start of the scan only, so
  in a frame with restart markers every interval after the first was predicted
  from the row before it and came out offset from the right values, with no
  error. Neither dcmtk nor pydicom's corpus has such a file, which is how it went
  unseen; `scripts/jpeglossless-restart-fixture.py` now writes two, at selection
  values 1 and 7, and keeps them only once libjpeg decodes them to the original
  samples. A restart interval that is not a whole number of rows, which T.81 H.2
  does not allow in a lossless frame, is refused by name.

- **`TLSConfig.CAFile` verifies the peer** (#180). It was documented as the CA
  that client certificates are verified against, and nothing read it. A server
  given a `CAFile` asked for no client certificate and accepted any client, so a
  deployment set up for mutual TLS had none; a client given one verified the
  server against the system roots, so a PACS certificate from a private CA
  failed. A server with a `CAFile` now requires a client certificate and
  verifies it against that CA, and a client verifies the server against it.
  Half a key pair, or a CA file with no certificate in it, is an error rather
  than ignored. OpenSSL's `s_client` is refused without a certificate and
  accepted with one from the CA.

- **An implicit private attribute is written as UN, not with an invented VR**
  (#186). `ResolveVR`, which the file writer and the network encoder use, took
  the VR of an element read without one from the private dictionary. Most of
  that dictionary was generated: `gen_private_dict_tool.go` gives a vendor's
  attributes VRs in rotation and names from a list, so `SIEMENS MR HEADER`
  (0019,1008), a CS, is listed as SL, and (0019,100A), a US, as FL. An implicit
  VR Siemens MR sent to `storescp` was stored with its text as three numbers and
  a 2-byte value labeled with a 4-byte VR, which pydicom refuses to read, and
  `ToDICOMJSON` failed on the same file. The dictionary is no longer consulted
  for a VR: a private creator is LO and any other private attribute without a
  VR is UN, its bytes unchanged, which pydicom and dcmtk both read. The README no
  longer advertises the dictionary's size, and replacing it with one taken from
  real vendor documentation is left to a later release.

- **`dcmstore` no longer loses or tears instances it acknowledged** (#189).
  Instances were written into their final path with `os.Create`, which truncates
  first, so a store killed midway left an empty or partial file where the good
  copy had been, still indexed and served. Two stores of one SOP Instance UID at
  once left a file that was neither copy: 172 of 200 trials. The saved index
  could be an older snapshot renamed in after a newer one, losing an instance
  across a restart; an instance stored again under another study or series left
  its old file, which `Rebuild` brought back after a `Remove`; and `Rebuild`
  dropped instances stored while it ran, 24 of 50, with a data race besides.

  Files are now written beside their final path, synced, and renamed into
  place, so a reader, a rebuild or a crash sees a whole copy or the previous
  one. Writers of one UID are serialized, a moved instance's old file is
  removed, the index snapshot and its rename happen under one lock, and
  `Rebuild` runs with stores held off. It also clears what an interrupted
  write leaves behind, and keeps the newer file where an older version of the
  store left two for one UID.

- **`dcmstore` matches Modalities in Study, and `?` matches a character**
  (#191). Modalities in Study was skipped with the computed keys, so a STUDY
  query for MR returned every study, some answering "CT" in the attribute that
  asked for MR. It is now matched as PS3.4 C.6.2.1 has it: a study matches when
  any value asked for, wildcards allowed, names a modality it holds. And `?`
  matched one byte, so `M?ller` missed `Müller`, whose `ü` is two bytes in
  UTF-8; it now matches one character, as C.2.2.2.4 says.

- **Thai text is decoded, and Chinese text loses its escape sequences** (#195).
  ISO_IR 166 and ISO 2022 IR 166 fell back to UTF-8 because `x/text` has no
  ISO-8859-11, so every Thai character became U+FFFD and the data set then
  declared ISO_IR 192 over them; Windows-874, the same table for every Thai
  character, now decodes and encodes them, and pydicom's reading matches. Under
  ISO 2022 IR 58 the escape `ESC $ ) A` was left for a decoder assumed to
  interpret it, and stayed in the text; it is now stripped as Korean's is, and
  `EncodeString` writes it, as PS3.5 Annex K requires.

- **`FromDICOMJSON` keeps the values it is given** (#193). Four kinds changed on
  the way in, so this library's own JSON did not survive being read back. A null
  number became 0; it is now no value, and a null among binary numbers, which
  have no empty component, drops that element with a warning rather than
  inventing a number, as a truncated element is dropped. UV and SV were read
  through float64 and lost precision above 2^53; numbers are now decoded
  exactly. An empty sequence came back as no value; it is now a sequence with no
  items. And text was kept under whatever (0008,0005) the JSON declared, though
  DICOM JSON text is UTF-8: a Latin-1 name was written back as "JÃ©rÃ´me". The
  declaration now says ISO_IR 192 wherever the text needs it. pydicom's JSON for
  every file in its corpus now reads back with no other difference.

- **Only the text VRs a character set covers are decoded with it** (#198).
  (0008,0005) applies to SH, LO, UC, ST, LT, UT and PN (PS3.5 6.1.2.3), and
  every text VR was decoded with it, so a CS of bytes E9 58 under ISO_IR 144 read
  "щX" where pydicom reads "éX". The others are now decoded in the default
  repertoire, which changes nothing for the ASCII they should hold.
  `dataelem.IsCharacterSetVR` names the seven.

- **`charset.EncodeString` writes code extensions as the standard has them**
  (#197). An empty first value of (0008,0005) was dropped, so
  `\ISO 2022 IR 149` made EUC-KR the base set and Korean was written with no
  `ESC $ ) C`; it now means the default repertoire, as PS3.5 6.1.2.5.3 says.
  Text needing a second set was cut in bytes where it had been measured in
  characters, failed, and came back as raw UTF-8 with no error; Latin-1 with Greek or Cyrillic is
  now encoded with `ESC - F` or `ESC - L`. Each component between delimiters is
  encoded from the initial designation, since a reader resets at `^`, `=` and
  the line separators, and an encoder that writes its own escapes no longer has
  another put in front: Japanese had IR 159's `ESC $ ( D` before its `ESC $ B`.
  pydicom decodes all of it to the original text. The library's own writing
  path writes UTF-8 and did not use this.

- **CI fuzzes every target, not six of nine** (#168). The fuzz job named its
  targets by hand, and the JPEG 2000 parser, its MQ decoder and the JPEG
  Extended decoder were not among them, so they ran on their seeds alone. Both
  defects above were found within seconds of running past those seeds. The job
  now finds its targets with `go test -list`, so a new one cannot be left out.
  The JPEG 2000 fuzzer is seeded with whole codestreams, where before every seed
  stopped in the main header, and RLE, which had no fuzz target, has one.

- **The pynetdicom interop tests listen on a free port** (#172). Three of them
  asked `NewSCP` for port 0, which it reads as `DefaultPort`, so they bound
  11112 and failed with "never bound a port" whenever anything else held it,
  another test run included, or talked to whatever was listening there. They now
  pick a free port, and report `ListenAndServe`'s own error if it fails.
  `SCPConfig.Port` documents that 0 means `DefaultPort` to `NewSCP` and any free
  port to `StartServer`.

- **A lossless JPEG scan that runs out before its frame does is an error**
  (#175). The bit reader counted the bytes it invented past the end of the
  entropy-coded data, but a scan ends at a marker, EOI at the latest, and zeros
  fed at a marker were not counted. A scan cut short and followed by any marker
  decoded to a full frame, its missing part decoded from zeros, which is what
  `maxLosslessPixels` says must not happen. Decoding now stops at the row where
  the data ran out, counted per restart interval. A scan with fewer than one bit
  per sample is refused before its samples are allocated, so 4396 bytes
  declaring 5792×5792 no longer allocate 319 MB to produce 67 MB of invented
  samples. A component that no scan covers is refused rather than returned as
  zeros.

- **The fuzz job no longer fails at random** (#177). Go's fuzz coordinator stops
  when `-fuzztime` expires and can keep that expiry as the run's error, because
  it checks it against the workers' context a moment before that context is
  canceled too. A target that fuzzed its whole budget without finding anything
  was then reported as `context deadline exceeded`, with no input written, and
  passed on a re-run. Exactly that outcome is now a warning; a crash, a hang, or
  an expiry that wrote an input still fails the job.

- **A de-identified UID keeps nothing of the original** (#211). The
  anonymizer built a replacement by keeping the original's first three
  components as a root and appending a random number, so a UID of three
  components or fewer, every `2.25` UID among them, survived whole inside its
  replacement: the original could be read off the de-identified data. The cut
  to 64 characters then returned a 64-character original unchanged and a
  63-character one ending in a dot. A replacement is now a fresh UUID-derived
  UID (`2.25.` and a random 128-bit number, PS3.5 B.2). The generator moved to
  `uid.Generate`, which `network.GenerateUID` now calls.

- **De-identification keeps no SR free text and no unsafe private
  attribute** (#212). Content Sequence (0040,A730) is D in PS3.15 Table
  E.1-1, but the walk went into it as into any sequence, and Text Value is not
  in the table, so an SR's free text survived every profile: across pydicom's
  corpus, `test-SR.dcm` kept 89 values, its findings among them. A sequence
  marked D is now emptied, and `CleanStructuredContentProfile`, which had no
  code at all, keeps the coded tree and empties the free values (Text Value,
  Person Name, dates, times, UIDs). `RetainSafePrivateProfile` switched
  private-tag removal off altogether, keeping a vendor field that held the
  patient's name and ID; it now keeps only the 479 attributes Table E.3.10-1
  lists, generated by `scripts/safe-private-table.py`. And Dose Calculation
  Model Name (3004,007F), the one Table E.1-1 row the package was missing, is
  removed. The values left in the corpus after de-identification fall from 745
  to 453, and none is identifying.

- **A de-identified data set says it was de-identified, and keeps no link
  back through its UIDs** (#213). Nothing wrote Patient Identity Removed
  (0012,0062) or the method, which PS3.15 E.1.1 requires, so a downstream
  system could not tell. `Anonymize` now sets it to YES and records the profile
  and option in (0012,0063) and (0012,0064), with CID 7050 codes.
  `RetainUIDsProfile` kept only the four UIDs of an old table, so a Referenced
  SOP Instance UID or Frame of Reference UID was remapped while the instance it
  points at kept its UID. It now keeps every UID the Basic Profile remaps.
  `GetDataset` leaves out the file meta, so its Media Storage SOP Instance UID
  kept the original. `AnonymizeFileMeta` and `RemapUID` give it the same new
  UID. The docs said Patient Name becomes ANONYMOUS and Patient ID a random
  ID; both are emptied, as Table E.1-1 says.

- **Written files are conformant in three more places** (#215).
  - UR was padded with NUL, so pydicom read the NUL back as part of the URI.
    PS3.5 6.2 pads it with a space, and both writers now do.
  - Implementation Class UID (0002,0012), Type 1 in PS3.10, was written only
    when the caller set one. A meta that does not name one now gets this
    library's, `uid.ImplementationClassUID`, with its version name. The
    network's `DefaultImplementationClassUID` and
    `DefaultImplementationVersionName` are now the same constants.
  - DICOMDIR records carried no Specific Character Set, so a Japanese name
    read as mojibake, and every instance was an IMAGE record. Each record now
    copies its instance's character set. SR documents, RT plans, doses,
    structure sets and treatment records, presentation states, waveforms,
    key object documents, encapsulated documents and the rest of pydicom's
    list get their own record type (PS3.3 F.5), with that type's keys,
    sequences included.
  - `scripts/roundtrip-check` keeps the source's implementation fields, since
    a DICOMDIR's record offsets count from the start of the file and a meta of
    another length moves every record.

- **What a peer sends is bounded** (#208). A P-DATA-TF longer than the
  Maximum Length this side advertised was accepted, though PS3.8 D.1 makes
  that the bound, and the fragments of a message were appended until one was
  marked last, so a peer that never marked one grew the buffer without limit.
  Such a PDU is now refused before its body is read, and the association
  aborted. So is a command set over 1 MiB, a message whose fragments switch
  presentation context or kind, and a data set over
  `NetworkConfig.MaxDataSetSize`, a new setting with no limit by default.

- **The association state machine aborts and answers as PS3.8 requires**
  (#209). P-DATA on a presentation context that was never accepted reached
  the handler, decoded as Implicit VR Little Endian; it is now aborted (PS3.8
  9.3.5). An A-ASSOCIATE-RQ, AC or RJ on an established association, or a PDU
  of an unknown type, closed the connection without saying why; it now gets
  an A-ABORT naming an unexpected or unrecognized PDU (Table 9-10, AA-8).
  When the peer released as the SCU did, `Release` failed and the peer never
  got its A-RELEASE-RP. The collision is now answered as PS3.8 9.2.7 orders
  it, and P-DATA still arriving during a release is set aside. A message
  whose fragments switch context or kind was already aborted by #208.

## [1.6.0] - 2026-09-20

### Added

- **`Dataset.PixelArrayInterpreted` reads signed samples as signed** (#159).
  `PixelArray` and `PixelArrayBySample` choose their Go type from Bits Allocated
  alone, so a signed 16-bit image came back as `[][][]uint16` and a sample of
  -2016 read as 63520. The values were the stored bits and were not wrong; the
  type did not say how to read them, and every caller of a signed image had to
  know to reinterpret.

  Changing those two would break a documented contract — code asserting
  `[][][]uint16` would begin to panic — so the signed reading is a new call
  instead. It applies `(0028,0103)` and nothing else, the way
  `pixels.Accessor.GetInterpretedValue` already does, returning `int8`, `int16`
  or `int32` for a signed data set and exactly what `PixelArray` returns for an
  unsigned one.

  Sign extension is from **Bits Stored**, not Bits Allocated. For a 13-bit
  sample in a 16-bit word the sign bit is bit 12, so a stored `0x1830` is -2000
  where a plain `int16` conversion gives 6192. Most files store the two widths
  equal and hide the difference, which is why the test that proves it is
  synthetic rather than from the corpus.

- **JPEG 2000 decodes, in pure Go** (#72). It was the last codec in the registry
  with no bundled decoder: `.90` and `.91` instances parsed, stored and
  transferred with their pixel data intact, but could not be read without a
  decoder the caller supplied. `Dataset.PixelArray` now decodes them without
  being asked — both the 5/3 reversible and 9/7 irreversible wavelets, 1 to 16
  bits, signed or unsigned, single or multi component, any number of tiles and
  quality layers, with the reversible and irreversible component transforms. No
  CGO and nothing to register; a decoder you register still takes precedence, so
  code already using `examples/jpeg2000` is unaffected.

  `TestPixelsAgainstWholePydicomCorpus` no longer skips anything: **all 49** files
  in pydicom's corpus that pydicom can decode now decode here to the same
  samples, up from 43. Reversible codestreams match sample for sample. An
  irreversible one is held to a tolerance of one, because the 9/7 filter is
  defined in real arithmetic and ISO 15444-4 grades a decoder on how close it
  comes rather than on equality.

  Features the decoder does not implement are refused by name rather than
  guessed at — subsampled components, custom precinct sizes, the code-block
  style options, packed packet headers, progression-order changes. A decoder
  that quietly mis-decodes is worse than none: the image looks plausible and the
  numbers are wrong, and in an RT Dose that is a wrong dose.

  A codestream states its own signedness and may disagree with the data set's
  Pixel Representation; real files do. The data set is the authority, so an
  unsigned sample in a data set that calls it signed is read back as two's
  complement of Bits Stored — without which `J2K_pixelrep_mismatch.dcm` reads its
  background as 6192 rather than -2000.

- **`qrscp` answers Storage Commitment** (#113). `commitscu` shipped, but no
  go-dicom server offered the Push Model, so it had no go-dicom peer. The SCP side
  already existed. `dcmstore.Handler` now implements `StorageCommitmentProvider`,
  and `dcmstore.SupportedSOPClasses()` includes the Push Model, so any archive built
  on the package gets it. An instance is committed only if the store holds it under
  the SOP Class named and its file is on disk, since the index alone could promise a
  file that has gone. Otherwise it fails with 0112H, 0119H or 0110H. pynetdicom and
  `commitscu` both get their answer from `qrscp` on the same association.

### Fixed

- **A pre-release tag is published as a pre-release** (#157). The release
  workflow triggers on `v*`, which matches `v1.6.0-rc.1` as readily as
  `v1.6.0`, and then published both the same way: no `prerelease` input was
  given, so a release candidate cut for testing would have been marked Latest
  and offered to everyone as the current version. A hyphen is what semver uses
  to mark a pre-release and it is the only signal a tag carries, so that is what
  decides it now. Its notes fall back to the base version's section, then to
  `[Unreleased]`, with a line saying what it is — a test build published with no
  notes is the one kind of release whose contents most need reading.

- **The tests run on every pull request** (#158). They were restricted to pull
  requests targeting `main` or `develop`, so a pull request based on another
  feature branch got no checks at all. Work that arrives as dependent stages —
  the JPEG 2000 decoder came as four — could then only be reviewed by pointing
  every stage at `develop` and reading overlapping diffs.

- **Three `fileset` benchmarks that had never run, run** (#155).
  `BenchmarkAddFile`, `BenchmarkListFiles` and `BenchmarkGetStatistics` built
  their filenames as `"test_" + string(rune(i)) + ".dcm"`, and at `i = 0` that
  is a NUL byte, which no filesystem accepts; each failed on its first
  iteration. `string(i)` on an integer is what `go vet`'s `stringintconv` flags,
  and wrapping it as `string(rune(i))` silences the warning while leaving the
  meaning as wrong — the tool went quiet and the code stayed broken.


- **Signed pixel values are read as signed** (#156). Three places built a
  `pixels.PixelData` and set `pd.PixelRepresentation = 0 // unsigned by default`,
  discarding (0028,0103) — which the same `info` struct was holding. There is no
  default about it: Pixel Representation is Type 1 on every image module, always
  present, and it is the only attribute that says whether a sample is signed.

  The `pixels` package had handled both all along: it has `signExtend`, and
  `GetInterpretedValue` branches on the representation. The support was there and
  the value never reached it. A CT sample of -2000 HU, which is air, came back
  from `PixelArrayWithAccessor` as 63536, and `GetPixelStatistics` reported a
  minimum of 63536 for an image whose minimum is negative — so a signed image
  could not report a minimum below zero at all.

- **32-bit big endian pixel data is no longer stored half-swapped** (#124).
  Pixel Data is OW, so reversing byte order by VR is two-byte
  words. At Bits Allocated 32 or 64 that leaves each sample's halves transposed:
  an RT Dose of 1249000 was stored as 250085395. The pixel accessor compensated,
  but only while the transfer syntax was still big endian, so reading a file
  looked right and rewriting it handed every other reader the scramble — in a
  file, over the network, and in DICOM JSON alike. Native Pixel Data is now
  swapped at the sample width Bits Allocated gives, on read and on write, and a
  sequence item uses its own Bits Allocated, so an 8-bit icon inside a 32-bit
  dose is not swapped at the parent's width.

- **A standard tag encoded as UN is read with its dictionary VR** (#117). An
  intermediary that does not know a tag re-encodes it as UN, and PS3.5 6.2.2 Note 2
  lets a receiver that does know it read the value as Implicit VR Little Endian.
  The VR was kept as UN instead, so the typed accessors refused the value and a
  UN-encoded sequence was never parsed: pydicom's `rtdose_rle.dcm` had 35 such
  elements, its Referenced RT Plan Sequence stayed an opaque blob, and the reader
  emitted 35 "VR mismatch ... got UN" warnings about a thing it could have
  resolved. It now reads like `rtdose.dcm`, the same study written normally.

  A private creator becomes LO (PS3.5 7.8.1). Every other private tag keeps UN,
  as does an ambiguous dictionary entry, and a UN element in a big endian file,
  whose value is little endian by Note 2 and must not be swapped with the rest.
  Across pydicom's corpus the only UN elements left are the four pydicom also
  leaves.

- **Text with no declared character set is decoded instead of mislabeled** (#115).
  `GetDataset` rewrote Specific Character Set (0008,0005) to `ISO_IR 192`
  unconditionally, while a value was left as it was found when there was no
  encoding to apply — and an empty declaration yielded none. A file declaring
  nothing and holding Latin-1 names therefore kept Latin-1 bytes under a UTF-8
  declaration, and the README's own round trip destroyed the names: pydicom read
  `Müller^Jürgen` from the original and `M?ller^J?rgen` after a write-back.

  An absent, empty or unknown declaration now decodes as ISO-8859-1, which is what
  pydicom does, with a warning that a guess was made. A file that had no
  declaration gains one, so the next reader is not handed UTF-8 described as
  something else. And the declaration is written only when every text value in
  scope is valid UTF-8; otherwise the file's own is kept, with a warning.

  No corpus file changes: they all declare a character set or are pure ASCII,
  which is why pydicom's seventeen charset fixtures never caught this.

- **A sequence item whose length overruns its sequence is kept** (#122). The item was dropped although every element inside it was
  complete: only its length field was wrong. pydicom's `DICOMDIR-nooffset` came
  back with 51 of its 52 records, one IMAGE record short, and nothing appeared in
  `DICOMFile.Warnings`, because data set warnings were copied to the file before
  the data set was parsed. The item is now clamped to the bytes that are there and
  its elements kept, with a warning; an item header sitting exactly at the
  sequence's end ends the sequence rather than adding an empty item.

- **`StatusRefusedOutOfResources` was 0x0112, which is No Such SOP Instance**
  (#137). PS3.7 Annex C: "Refused: Out of Resources" is a
  C-service status in the A7xxH range. An SCP handler reporting exhaustion with
  that constant told the peer the instance did not exist, and a peer that retries
  on a resource failure would not retry. `StatusNoSuchSOPInstance` is the correct
  name; the old one remains as a deprecated alias, so callers keep compiling.

- **The CLI is called `go-dicom` everywhere** (#120). The 1.5.0 rename left the old
  name in 58 lines across eight files, including `doc.go`, which is what pkg.go.dev
  shows, and the release notes, which told readers to download `dicom-linux-amd64`
  and friends while the assets are named `go-dicom-*`. CI built `-o dicom`, and the
  interop script defaulted to `./dicom`. `PrintUsage` now shows the name it was
  invoked as instead of a literal. A test greps the tracked files for the old name,
  so the next rename cannot half-land.

- **Storage Commitment's resource-limitation Failure Reason is 0213H** (#114). It
  was `0xA700`, the C-service status "Refused: Out of Resources", which is not one
  of the six Failure Reason values PS3.3 C.14.1.1 defines. So a requestor was told an
  instance failed for a reason the standard does not have. The two reasons that
  had no constant now have one:
  `StorageCommitmentFailureClassInstanceConflict` (0119H) and
  `StorageCommitmentFailureDuplicateTransactionUID` (0131H).
  `StatusStorageCommitmentResourceLimitation` in `status.go` carried the same wrong
  value and is corrected too. Code that uses the constants by name needs no change;
  anything that received `0xA700` from this library was receiving an undefined value.

- **DICOM JSON keeps LT, ST, UT and UR as one value** (#121). These hold a single
  value, and a backslash in them is a character (PS3.5 6.2). The JSON encoder split
  them like any other text. The 26,974-character private UT in
  `examples_ybr_color.dcm`, an XML document with Windows paths, came out as 17
  values with all 16 backslashes gone, and trimming the pieces removed spaces as
  well. An element holding only padding is now written with no `Value`, as pydicom
  writes it, instead of `[""]`. Across pydicom's corpus these are the only two
  differences from before, and both now match pydicom.

- **An image can be sent over a Deflated context** (#132). Deflated Explicit VR
  Little Endian compresses the data set, and its Pixel Data is native. The network
  transcoder asked whether the syntax was compressed, went looking for a pixel
  encoder for Deflated, and refused:

  ```
  cannot encode pixel data as 1.2.840.10008.1.2.1.99: this library writes RLE Lossless ...
  ```

  So a peer that chose Deflated received no image from go-dicom. dcmtk's
  `storescp +xa` does exactly that. `compress.IsEncapsulated` now answers the
  question that matters, whether Pixel Data is fragments, and the transcoder, the
  network encoder and `filewriter` share it.

- **`storescu` sends RT, SR and waveform objects** (#116). It proposed the
  library's default presentation contexts whatever it was sending, so an RT Dose,
  RT Plan, RT Structure Set, Structured Report or ECG failed with "not among the
  presentation contexts proposed", even against an SCP that supports them. Eight
  corpus objects sent in one run: 3 of 8 stored by `qrscp` and pynetdicom, and 0
  of 8 by dcmtk, which accepted Deflated for the default contexts and ran into
  #132.

  It now reads each file's header first and proposes one context per SOP class and
  syntax it holds: the file's own syntax, plus Explicit and Implicit VR Little
  Endian for an SCP that will not take it compressed. Over 128 contexts, the most
  one association carries, the files go over several associations. An unreadable
  file is reported and the rest still go. All eight now reach all three peers.

  `SCU.Store` chose among a class's accepted contexts in map order, which is
  random. It now prefers the data set's own syntax, then an uncompressed one, and
  breaks ties by the lowest ID.

- **A number set in Go is written and sent** (#119). `NewDataElement` takes any
  value, but both encoders rendered only `[]byte` and `string`. Rows set as
  `uint16(64)` went out from `EncodeDataset` as nothing, with no error, and
  `filewriter` dropped it with a warning. An image built in code reached the peer
  without Rows or Columns, and the peer accepted it.

  `dataelem.ValueBytes` renders a value by its VR, for both encoders:
  - Go integers, floats and slices of them, for the numeric VRs and for the OW, OL,
    OV, OF and OD words that pixel data uses;
  - numbers as text for IS and DS, with DS kept within its 16 characters;
  - `tag.Tag` for AT, `[]string`, and `PersonName`.

  These are also what the decoders return, so a value read can be set again. A
  value that does not fit is an error: 70000 in a US would otherwise have been
  written as 4464. `EncodeDataset` now fails on such a value instead of sending the
  data set without it.

- **Compressed pixel data sent to dcmtk no longer aborts the association** (#128).
  PS3.5 A.4 requires encapsulated Pixel Data to have undefined length and a closing
  delimiter. `EncodeDataset` wrote it with its byte count, and dcmtk refuses that:

  ```
  E: Found explicit length Pixel Data in top level dataset with transfer syntax
     JPEG Lossless, Non-hierarchical, 1st Order Prediction: Only undefined length permitted
  ```

  Every compressed data set go-dicom sent to dcmtk failed: a stored compressed file,
  pixels this library compressed to RLE or JPEG-LS, and a C-GET or C-MOVE of a
  compressed instance from `qrscp`. pynetdicom accepts both forms, and every
  compressed send in the interop suite went to pynetdicom. `filewriter` had the same
  defect and was fixed first. The interop suite now retrieves a JPEG instance from
  `qrscp` with dcmtk's `getscu`.

  Pixel Data that is not framed as items is now refused under a compressed syntax.
  Sending it would describe native pixels as fragments, which the receiver cannot
  detect.

- **`storescp` and `qrscp` store a compressed instance in the syntax it arrived in**
  (#126). Since 1.5.0 both servers accept compressed syntaxes (#93), but both wrote
  every instance as Explicit VR Little Endian. A JPEG instance became a file that
  declared native pixels and held JPEG fragments:

  ```
  pydicom: The length of the pixel data in the dataset (3884 bytes) doesn't match
           the expected length (30000 bytes)
  ```

  No reader can decode that, and nothing in the file says what the fragments are.
  The sender was told the store succeeded. #93's test sent instances with no pixel
  data and checked only the status.

  `DecodeDataset` never recorded the syntax a data set arrived in, so every writer
  took a received data set to be uncompressed. It now records it, and
  `filewriter.StorageTransferSyntax` gives the syntax to store in: the received one
  for encapsulated data, Explicit VR Little Endian otherwise. The decoder also used to
  take the rest of the data set as the encapsulated Pixel Data value. That value then
  kept the peer's closing delimiter, so the written file closed the sequence twice and
  dcmtk refused it. It also swallowed anything after Pixel Data. The decoder now reads
  the items up to the delimiter.

- **Writing an Implicit VR data set as Explicit VR no longer loses the pixel data**
  (#118). The reader gives an Implicit VR element the dictionary's VR, and for Pixel
  Data that is `OB or OW`. The writer put those eight characters into a two-byte field,
  so `OB` became the VR and `r OW` became the length:

  ```
  E: DcmElement: PixelData (7fe0,0010) larger (1464803442) than remaining bytes
  ```

  `storescp` and `qrscp` always write Explicit VR. So every image an Implicit VR sender
  stored in them was corrupt: DICOM's default transfer syntax, and what dcmtk sends.
  CT_small sent that way arrived with 25 of its 257 elements. Six files in pydicom's
  corpus lost elements when rewritten, `MR_small_implicit.dcm` its Pixel Data among
  them.

  The interop suite never noticed. Its C-STORE fixture is Explicit VR. Its round trip
  tolerated two rewrites dcmtk refuses, on the grounds that both fixtures are
  malformed, but dcmtk reads one of them, `meta_missing_tsyntax.dcm`, as supplied. Both
  rewrites were refused because of this defect. The round trip now judges each file
  against its source, and dcmtk also sends the fixture as Implicit VR.

  `Dataset.ResolveVR` now settles the VR for the file writer, the network encoder and
  DICOM JSON. Before, only the JSON path resolved it, and the network encoder sent
  `UN`. The rules are pydicom's:
  - `US or SS` follows Pixel Representation, inherited into sequence items.
  - Pixel Data is `OB` at 8 bits or fewer and `OW` otherwise.
  - LUT Data is `US` for a single entry and `OW` otherwise.
  - Anything else that offers `OW` is `OW`.

  JSON output for the corpus is byte-identical.

## [1.5.0] - 2026-08-15

### Fixed after the first tag

Thirteen fixes landed after v1.5.0 was first tagged, and the tag was moved to include
them. All thirteen were found by using the software rather than by testing it: three came
out of building a demonstration recording of the CLI, one out of auditing the CLI's
own help against the commands it advertises, and one out of rendering that help as a
cover image for the recording.

- **A group length is no longer reported as an unknown tag.** Every DICOM group may
  carry a group length element, `(gggg,0000)`, and the dictionary enumerates only the
  two with names of their own — so validating an ordinary file warned once per group:

  ```
  level=WARN msg="dataset: semantic validation" tag=(0008,0000)
     err="unknown standard tag: (0008,0000)"
  ```

  Six lines for a file with nothing wrong with it. Found by storing a file from the
  test corpus rather than one generated here: the fixtures this project generates carry
  no group lengths, which is why twelve earlier rounds of hunting log noise missed it.

- **The version is reported consistently however the binary was built.** The source
  declares `1.5.0`; the release workflow stamps the git tag, which is `v1.5.0`. So a
  released binary said `go-dicom version v1.5.0` while the same source built with
  `make` said `1.5.0`, and the Implementation Version Name sent to peers,
  `GO-DICOM-1.5.0`, agreed with neither. The test that exists to stop those drifting
  apart could not catch it: it runs against the source default and never sees the value
  the linker stamps in. A leading `v` is now stripped at the point of display, so every
  stamping form reads the same.

- **Flags are honored wherever they are written.** Go's flag package stops at the
  first positional argument, so the forms the help itself documents parsed no flags at
  all:

  ```
  $ go-dicom convert patient.dcm data.csv --format csv   # wrote JSON, exit 0
  $ go-dicom codify patient.dcm --output create.go       # wrote to stdout, exit 0
  ```

  `--format json`, `csv` and `nifti` produced byte-identical files. Both commands now
  accept flags in any position, which is what the help already promised.

- **`tag-doc <tag>` documents that tag.** The positional argument was read and
  discarded, so `tag-doc 0010,0010` printed the first fifty dictionary entries and
  exited zero. `(0010,0010)`, `0010,0010` and `00100010` are all accepted; junk is
  refused with a message saying what a tag looks like.

- **`tag-doc` with no arguments lists the dictionary, and writes no file.** It
  announced "Displaying first 50 tags", listed none, printed three hardcoded counts,
  and created `dicom_tags_text.txt` in the working directory as a side effect — one of
  which reached this repository. It now lists real entries sorted by tag, honors
  `-retired` and `-private`, counts what it actually has, and writes to a file only
  when `-output` names one.

- **`codify` produces Go that compiles.** Two defects: it emitted `package main` with
  no `main` function, so the default output of a command whose purpose is runnable Go
  would not build; and it decided whether a value was printable by ranging the string,
  which yields U+FFFD for invalid UTF-8 — so binary values were written into the source
  raw and the file failed to parse with "illegal UTF-8 encoding". Text VRs now go
  through `strconv.Quote`; numeric and binary VRs are emitted as the bytes they are,
  so the generated data set matches the file instead of carrying a placeholder.

- **A file that is not DICOM is reported as such.** `show`, `info`, `convert` and
  `codify` accepted any file at all: `show /etc/hosts` printed a header, a column
  heading, no rows, and exited zero, and `show /dev/null` did the same without even a
  warning. A file from which no element can be read is now an error.

- **The CLI is called `go-dicom`, everywhere.** It shipped under two names: `go
  install` builds it as `go-dicom`, after the last element of the module path, while
  the Makefile and the release assets called it `dicom`. The help text hardcoded
  `go-dicom`, so anyone who installed from a release was given instructions for a
  command they did not have —

  ```
  $ dicom
  USAGE:
    go-dicom <command> [options] [arguments]
  $ go-dicom
  zsh: command not found: go-dicom
  ```

  The build, the release assets and the installer now all produce `go-dicom`, and the
  help takes the name from how the binary was actually invoked, so it stays correct
  for a renamed copy too. **The release assets are renamed** accordingly:
  `go-dicom-macos-arm64` and so on.

- **`go-dicom help` lists every command.** It printed seven — the file commands —
  while the bare binary printed all sixteen grouped by category, because
  `displayMainHelp` kept a third copy of the list with its own descriptions. So the
  nine network commands, which are most of what the tool does, were absent from the
  listing a user reaches by typing `help`. Both listings now come from one place and
  print identically. Found by rendering `dicom help` as a cover image and counting
  the commands on it.

- **`help <command>` works for every command.** The top-level list advertised
  sixteen commands and `help <name>` knew seven of them: each of the nine network
  commands reported `unknown command 'storescu'`, while `storescu -h` printed a
  full page of help and the command ran correctly. A user following the CLI's own
  closing instruction — "Use 'go-dicom help <command>' for more information on a
  specific command" — was told the command did not exist. Help for a command with
  no hand-written page now comes from the command itself, so the two cannot drift
  apart again.

- **A bare TCP connect is no longer logged as an error.** Opening a connection and
  closing it without sending a PDU — which is what every health check,
  load-balancer probe and port scan does — arrived at the association read as an
  EOF and was reported at error level. A server behind a load balancer produced a
  steady stream of errors describing itself working correctly.

- **Ordinary presentation context negotiation is no longer reported as a problem.**
  Each refused context was logged at warning level, and a requestor proposing the
  default set has around twenty while any server supports a subset — so every
  association produced a handful of warnings, burying the refusals that matter.
  An individual refusal is now debug; refusing *every* context, which leaves the
  association established and useless, stays an error. Found by running the CLI for
  a demonstration, where normal traffic looked like a fault.

- **An association ending is no longer reported as an error.** A read timeout and
  an EOF were both logged at error level, and both are how associations ordinarily
  finish: a requestor that has done its work and gone leaves the server reading an
  idle connection until the network timeout fires, and a requestor that exits
  without releasing gives the server an EOF — which plenty of tools do. So every
  completed query produced an error describing healthy traffic. A read that fails
  for any other reason is still an error. Found the same way, in the same
  demonstration.

### Added

- **An installer.** `install.sh` works out the platform, downloads the matching build
  with the release's `SHA256SUMS`, and refuses to install unless the checksum matches.
  It prefers a directory already on `PATH` so nothing needs sudo, and clears the macOS
  quarantine flag that otherwise stops Gatekeeper running a downloaded binary.

  ```bash
  curl -fsSL https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh | sh
  ```

### Documentation

- The README now opens with a recording of the CLI: reading a DICOM file, standing
  up an archive, storing two studies into it and querying them back. Nothing in it
  is staged — every command runs against a real archive that is empty when the
  recording starts.

- The README now says how to install the CLI: the script, a manual download with a
  platform table and the verification step, and building from source. It previously
  covered only `go get` of the library.

- The README's command list covered eleven of the sixteen CLI commands. `codify`,
  `echoscp`, `getscu`, `qrscp` and `tag-doc` were absent, so the only way to learn
  they existed was to run the binary with no arguments.

### The release as first tagged

This release started as a pass over the documentation, checking each claim against
the code. Ten defects came out of it, and the pattern in almost every one is the
one 1.4.0 was about: prose and tests agreeing with each other while the code did
something else. A data set that sent correctly over the network wrote to disk
empty. `qrscp` answered a query for one study with the whole archive and never
wrote a file. `make build` stamped a version three releases old. A multi-scan
JPEG-LS frame from any encoder could not be decoded.

One was a security defect: `storescp`, `getscu` and `qrscp` each wrote received
instances to a path taken from a peer-supplied SOP Instance UID without validating
it, so an unauthenticated peer could write a file anywhere the server process
could.

The features are the ones that let the library be used as an archive rather than
as a client: an on-disk instance store with a queryable index, a JPEG-LS encoder
so RLE is no longer the only syntax it can compress to, DIMSE operations that
pipeline on one association, and the tier-2 SOP classes verified against a peer
instead of only against themselves.

Where something is not done, it says so and says why — the SCP side of
asynchronous operations, JPEG 2000 encoding and decoding, sequence matching outside
the standard's own matching keys.

### Added

- **DIMSE operations pipeline on one association, bounded by the negotiated
  window.** The read side used to assume the next message belonged to the request
  just sent, which is true only when one operation runs at a time — so operations
  were serialized and the asynchronous operations window was reduced to one before
  being proposed, because anything larger would have told the peer something
  untrue.

  Messages are now routed to the operation waiting for them by Message ID, and the
  window is proposed as asked and enforced: C-ECHO, C-STORE, C-FIND and all six
  N-services may overlap up to it.

  **C-MOVE and C-GET take the association exclusively.** Both interleave traffic
  that is not their own response — a C-GET receives C-STORE sub-operation requests
  between its responses, and a C-MOVE has a cancel watcher reading the association
  while nothing else does. Two readers with different ideas of what belongs to them
  is how a retrieval loses a sub-operation.

  The demultiplexing is cooperative rather than a goroutine owning the connection:
  whichever caller needs a message does the reading and queues what belongs to
  others. A dedicated owner would have had to take the read side from four
  mechanisms that already depend on it — `Association.pending`, the cancel watcher,
  a C-GET's unsolicited requests, and the SCP, which has no message IDs of its own
  to wait on.

  **As an SCP, dispatch is still one message at a time per association**, so
  `MaxOperationsPerformed` is proposed as asked but does not bound concurrent
  dispatch — a server answers in the order received however many the requestor has
  outstanding. That is the remaining half of asynchronous operations, and
  `CONFORMANCE.md` §1.3 says so rather than leaving it to be inferred from a
  passing test.

- **A JPEG-LS encoder, so RLE is no longer the only syntax this library
  compresses to.** `compress.EncodeJPEGLS` writes lossless JPEG-LS at 2 to 16
  bits, single or multi component, one scan per component, and the transcoding
  path uses it: a C-STORE over a context that negotiated JPEG-LS Lossless now
  encodes rather than failing.

  **JPEG-LS Near-Lossless is still refused**, although the same encoder could
  produce it. It is lossy, and how much error to accept is the caller's decision
  rather than one to make silently while transcoding.

  The encoder and this package's decoder were written against each other, so a
  round trip through both proves only that they agree — which is exactly the
  failure shipped in the RLE encoder before 1.4.0, where it emitted frames with no
  segment header and its own decompressor accepted them. So the output is also
  handed to **CharLS**, through pylibjpeg, which shares no code with this library:
  it decodes the frame to identical samples. A real instance from pydicom's corpus
  compresses and round-trips to identical pixels through the network codec.

  Three defects were found and fixed while getting the round trip to work, all of
  them cases where reasoning from the standard's prose disagreed with the decoder:
  the first row has no special case (the decoder relies on a zeroed line above, and
  predicting from the left instead disagrees at the very first sample); the
  run-interruption error must be reduced modulo the range, or a 16-bit sample
  predicted from zero needs 17 bits and the escape path silently drops the top one;
  and 16-bit samples are little endian, matching what the decoder writes back and
  what DICOM native pixel data holds.

### Fixed

- **A multi-scan JPEG-LS frame did not decode.** `decodeJPEGLSScan` returned the
  bit reader's position as the number of bytes consumed, and the reader fills up to
  eight bytes ahead of what it has used — so the caller advanced past the end of
  the scan. A frame with one scan per component, which is what ILV=0 means and what
  the new encoder writes for colour, had its second scan header read as entropy
  data. A single-scan frame never noticed, because nothing after the scan but EOI
  is read, which is why this went unseen.

- **`dcmstore`: an on-disk instance store with a queryable index.** A working
  archive is now a few lines:

  ```go
  store, err := dcmstore.Open("./archive")
  scp.SetHandler(dcmstore.NewHandler(store))
  scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
  ```

  It accepts C-STORE, answers C-FIND at all four levels, and serves C-GET and
  C-MOVE from what it has received, verified over a real association.

  `QueryRetrieveHandler` takes callbacks and every adopter had to write the same
  thing behind them first: file the instances, index the query attributes, then
  implement the matching rules from PS3.4 C.2.2. Those rules are the fiddly part
  and are now implemented once — universal, single value, list of UID, wildcard,
  and DA/TM/DT ranges, with partial bounds covering the period they name so
  `2024-2024` is the whole year. Wildcards apply only to the VRs C.2.2.2.4 allows
  them in, so a `*` in a UI is a literal and not "everything".

  Wildcard matching is written directly rather than translated to a regular
  expression: the pattern comes from a peer, and a real patient name contains `.`
  and `(`. It is linear, with a test that forty stars against four thousand
  characters returns immediately.

  An attribute the index does not hold is an unsupported optional key, returned
  with a zero-length value as C.2.2.1.2 allows, rather than matched on — matching
  would return nothing, which reads to the requestor as an empty archive.

  Instances are files under a directory per study and series, with an atomically
  written `index.json`. Losing the index costs a slow start, not the archive: it
  is rebuilt by walking the tree, and a file that cannot be read is skipped with a
  warning rather than failing the rebuild. Every UID that becomes a path component
  goes through `fileutil.InstanceFilePath`.

  `Handler` implements the streaming interfaces as well as the slice-returning
  ones, so a retrieval reads one instance at a time and stops on C-CANCEL.

  Sequence matching (C.2.2.2.6) is implemented for the sequences the standard
  defines as matching keys: Scheduled Procedure Step Sequence, which every
  Modality Worklist query filters on, and Request Attributes Sequence. Every
  criterion in a query item must be satisfied by the *same* stored item — a
  station from one scheduled step and a date from another is not a match, since
  that would return a step nobody scheduled. Responses carry the item that
  matched rather than whichever came first. Indexing every nested attribute of
  every instance would put the whole data set back in memory, so any other
  sequence remains an unsupported optional key.

### Changed

- **`storescp` and `qrscp` now accept compressed pixel data.** Both offered only
  the four uncompressed transfer syntaxes — the library default, which matches
  pynetdicom — so a modality that stores JPEG-LS or JPEG 2000 natively, which is
  most modern equipment, could not store to either. Every compressed context was
  refused, the association was established with nothing usable on it, and the
  failure surfaced only on the first C-STORE.

  A storage SCP does not have to decode an instance to keep it, which is what
  `CONFORMANCE.md` §8.2 already said about archives and routers. Both servers now
  accept all 37, and `dcmstore.SupportedTransferSyntaxes()` pairs with
  `SupportedSOPClasses()` for anyone building their own.

  **The library default is unchanged.** It applies to every caller, including an
  SCU that will try to decode what it asked for, and for that case a compressed
  syntax with no decoder moves the failure from association time — where #84 now
  names the cause — to pixel access, where it does not. §3.1 records the decision
  and why the two cases differ.

- **`qrscp` now stores and queries for real.** It held instances in memory and
  never wrote them to disk at all — `-output` created a directory and nothing was
  put in it. Its C-FIND returned one *empty* identifier per stored instance, and
  its C-GET and C-MOVE ignored the query and returned **every instance in the
  store**, so a request for one study retrieved the whole archive. It is now
  backed by `dcmstore`, so all three do what they say.

**A failed negotiation now says why, and what to change.**

`Associate` succeeds even when the peer refuses every presentation context — the
association is established and useless — and the failure surfaced later as `no
accepted presentation context for SOP Class 1.2.840.10008.5.1.4.1.1.2`. True, and
unactionable: the peer either does not support that SOP class, or supports it and
refused every transfer syntax proposed for it, and those call for opposite fixes.

The A-ASSOCIATE-AC says which it is, in the result code of each refused context.
That was being discarded by `BuildAcceptedContextMap`, which kept only the
acceptances. Refusals are now retained, and the five `NO_CONTEXT` errors in `SCU`
explain themselves:

```
no accepted presentation context for SOP Class 1.2.840.10008.5.1.4.1.1.2: the peer
supports the SOP class but none of the transfer syntaxes proposed for it (proposed
1.2.840.10008.1.2.1, 1.2.840.10008.1.2, …; to offer the compressed syntaxes as well,
associate with contexts built from AllTransferSyntaxes(): …)
```

This is the commonest negotiation failure in the field, because the default
proposal is the four uncompressed syntaxes and a modality storing JPEG-LS
natively refuses all of them.

An SCP now reports each context it refuses, naming the calling AE and the
syntaxes it asked for, and reports separately when it has accepted an association
with no usable context at all — previously invisible from that side, so an
operator watching a modality fail repeatedly had nothing to go on.

New API: `Association.RefusedContexts`, `ExplainNoContextFor`,
`ExplainNoContextForAny`, `BuildContextMaps`, `PresentationContext.RefusalReason`,
and `PresentationContext.Proposed`. `BuildAcceptedContextMap` is unchanged and now
delegates to `BuildContextMaps`.

**The library no longer writes to your stderr uninvited.**

`network` reported through `log.Printf` at 49 call sites, onto the standard
logger, which a consumer cannot redirect or silence. `DefaultLogger` existed,
was documented as "silent by default", and had 3 call sites against those 49 —
so a program embedding an SCP got association errors, rejections and abandoned
sub-operations on its own stderr, and `DefaultLogger.SetLevel` did nothing about
it because nothing consulted it.

All 49 now go through `DefaultLogger`, which writes to `config.Logger`. One
`config.SetLogger` call therefore controls everything this library emits, and
messages carry a `component=network` attribute so a shared logger can filter the
network layer in or out.

Three notes for existing callers:

- **`DefaultLogger` now defaults to `LogLevelWarn`, not `LogLevelSilent`.** Every
  one of the 49 messages was error- or warning-level and previously printed
  unconditionally, so this preserves what you actually saw while making it
  controllable. `network.SetDefaultLogLevel(network.LogLevelSilent)` reports
  nothing; `config.SetLogger` redirects it.
- **`NewLogger(level, nil)` now means config.Logger** rather than stderr
  directly. config.Logger writes to stderr by default, so the observable
  behaviour is unchanged unless you have replaced it.
- **`Logger.SetOutput(nil)` restores** the default of writing through
  config.Logger, which previously had no way to be expressed.

`LogLevel` gained a `String` method, and `DebugLogger()` still writes to stderr
directly — config.Logger's own level would otherwise discard the debug messages
it is called to reveal.

A test reads this package's source and fails on any direct import of `log`,
since a behavioral test cannot catch one new `log.Printf` in a branch it does not
reach. Another runs an SCP with `os.Stderr` swapped for a pipe and asserts the
error paths report to `config.Logger` and write nothing to the process's stderr.

The corrections to what the documentation claimed:

- **The README no longer contradicts itself about codec support.** It claimed
  JPEG-LS and JPEG Lossless "have no bundled decoder" one paragraph after a table
  correctly marking both as decoding. Both have had pure-Go decoders, registered
  at init, since 1.3.0. JPEG 2000 is the only syntax that does not decode, and
  the section now says so once.

- **`doc.go` no longer advertises a limitation that was fixed.** It named
  C-MOVE and C-GET not performing C-STORE sub-operations as the most significant
  known gap; both have been implemented since 1.3.0, and `CONFORMANCE.md` §2.3
  and the README parity table both already said so. This is the module's landing
  text on pkg.go.dev.

- **`network/doc.go` claimed data sets are not transcoded between transfer
  syntaxes.** They are — `transcodePixelData` is wired into `datasetcodec.go` and
  covered by `transcoding_test.go`. The real limitation, already stated correctly
  in `CONFORMANCE.md` §8.2 and the README, is that RLE Lossless is the only syntax
  pixel data is compressed *to*.

- **`compress` no longer describes its own decoders as placeholders.** The
  JPEG-LS and JPEG Lossless implementation guides told the reader to install
  libcharls or libjpeg-turbo, uncomment a CGO block and rebuild with
  `CGO_ENABLED=1` — for codecs this package decodes in pure Go, and via a CGO
  path that has never existed in this module. `TestGetImplementationGuide`
  asserted the same wrong claim, requiring the JPEG-LS guide to name libcharls,
  so the guides and the test agreed with each other and not with the code. The
  guides now state what is bundled and how to substitute a decoder, and the test
  is pinned to the registry rather than to a hardcoded library name, so bundling
  a JPEG 2000 decoder will fail it until its guide is rewritten.

  `JPEGLSDecoderSkeleton` and `JPEGLosslessDecoderSkeleton` are deprecated: they
  have no fields, no methods, and never had an implementation behind them.

- **`CONFORMANCE.md` §8.1 said 42 of pydicom's 49 decodable files matched.** It is
  43, and the 6 that do not are all JPEG 2000 — verified by running
  `TestPixelsAgainstWholePydicomCorpus` against the corpus rather than by
  recounting the claim.

- **`qrscp` now defaults `-output` to `./received`**, matching `storescp`. It
  defaulted to `./dcmstore`, which created a directory named after a Go import
  path and read as a package of this module that was missing.

- **`make lint` names the linter version CI uses.** `.golangci.yml` is a v2
  configuration and a v1 binary refuses it outright rather than degrading, so the
  target's `@latest` install instruction left a local run unable to lint at all.

### Added

- **The tier-2 SOP classes are verified against a peer.** `CONFORMANCE.md` §8.5
  said of Relevant Patient Information Query, Display System and the non-patient
  object information models: "Nothing verifies them against a peer." They had UID
  constants, presentation-context helpers, and no proof — the same condition the
  four N-DIMSE defects of 1.4.0 were found in.

  All three are now driven end to end, and the two query services against
  pynetdicom in `scripts/interop-test.sh`, which reports the abstract syntax it
  received so a request naming the wrong class shows up as a mismatch rather than
  as agreement. Display System asserts the SCP is asked about the well-known
  instance the requestor named, since naming the wrong instance is exactly the
  1.4.0 defect in another service.

- **`findscu -sop-class` and `-key`.** A model outside the patient hierarchy could
  not be queried from the command line at all: `findscu` proposed only the default
  query/retrieve models and always sent a QueryRetrieveLevel with the patient
  keys. It now takes the information model to query and repeatable
  `GGGG,EEEE[=value]` keys, and omits the level and patient keys for a model that
  has no hierarchy — a non-patient object is not filed under a patient, so
  PS3.4 GG.2 gives it a single level and no level element.

- **`network.AllNonPatientSOPClassUIDs`**, and
  `NonPatientObjectPresentationContexts` now returns the query models as well as
  the storage classes.
### Changed — an SCU can be shared, and says what it does

**An `SCU` is safe to use from several goroutines.** Operations on one are
serialized, so each waits its turn rather than reading another's response. The
documentation previously told callers to use one `SCU` per goroutine, which works
and costs an association per goroutine — and association setup is the expensive
part of talking to a PACS: TCP, TLS handshake, then negotiation. A caller sending
instances across eight workers paid for eight associations where one would do, and
a peer with an association limit may refuse the rest.

Serialized is not pipelined: one operation is in flight at a time, so sharing
bounds the number of associations rather than raising throughput. #96 tracks the
demultiplexer that would change that.

Two methods are deliberately outside the serialization. `Cancel` has to reach the
peer while the operation it cancels is still running — a cancel that waited for
that operation to finish would be useless — and `Release` and `Abort` must not
wait behind a `Find` whose results have not been drained.

Verified by driving eight goroutines at one `SCU` under `-race` and requiring
every instance to arrive exactly once. Without the serialization the same test
receives **4 of 32** instances and times out at sixty seconds, the goroutines
having deadlocked reading each other's responses.

**The asynchronous operations window now says what this implementation does.** It
was sent exactly as the caller asked for and nothing enforced it: a caller
requesting a window of four had four negotiated and reported back, while the SCU
issued one operation at a time and waited. A proposed `MaxOperationsInvoked` above
1 — or 0, which PS3.7 D.3.3.3 defines as unlimited and is furthest from the truth —
is now reduced to 1 with a warning naming what was asked for and what was
negotiated. `MaxOperationsPerformed`, which bounds what the peer may send us, is
proposed as asked. The caller's struct is copied rather than rewritten, so an
`SCUConfig` reused for a second association is unchanged.

### Security

- **The pinned Go toolchain was missing two standard library security patches.**
  `go.mod` named `toolchain go1.25.12`, and govulncheck reported `GO-2026-6090`
  (crypto/tls) and `GO-2026-5972` (encoding/asn1) as reachable from this code —
  through `DialTLS`, `Transport.WritePDU`, `DecodePDU` and
  `TLSConfig.buildTLSConfig`, so on the TLS paths a HIPAA deployment relies on.

  Both are fixed in `go1.25.13`, which the toolchain directive now names.
  Anyone building with `GOTOOLCHAIN=auto` therefore gets the patched standard
  library. The `go 1.25.0` directive is unchanged, so the minimum supported
  version has not moved.

  The Module Validation job also pinned an exact patch release rather than the
  `1.25` range. govulncheck's standard library findings are relative to the
  toolchain doing the analysis, so a job resolving its own patch version reports a
  different set of vulnerabilities week to week for reasons unconnected to this
  code — which is how a scan under `go1.25.12` produced these findings while the
  workflow was asking for `1.25`.

- **`storescp`, `getscu` and `qrscp` wrote files to a path chosen by the peer.**
  All three named the file after the SOP Instance UID and joined it into the
  output directory unchecked:

  ```go
  filename := filepath.Join(c.outputDir, sopInstanceUID+".dcm")
  ```

  `filepath.Join` cleans a path but does not confine it, so the `..` segments
  survived and a UID of `../../etc/cron.d/pwn` escaped the output directory. For
  `storescp` and `qrscp` the UID comes from any peer that can reach the port —
  a DICOM SCP does not authenticate, as `CONFORMANCE.md` §7 states — so this was
  an arbitrary-location file write as the user running the server.

  New `fileutil.InstanceFilePath` validates before joining, and all three call
  it. A UID is dotted decimal per PS3.5 9.1, so anything capable of traversal is
  not a UID and is refused rather than sanitized into something resembling one;
  the 64-character limit from the same section is enforced too. The result is
  then checked to be within the output directory — redundant given the
  validation, and deliberately so.

  Tests cover nine traversal shapes, a UID at exactly the length limit, and a
  source scan over the `cli` package that fails on any `filepath.Join` taking a
  SOP Instance UID. The scan was verified to fail when the pattern is
  reintroduced.

### Fixed

- **`NonPatientObjectPresentationContexts` proposed no way to query.** It offered
  the five non-patient *storage* classes and none of the information models, so
  the documented way to reach these services could store a hanging protocol and
  never find it again. Found by writing the first test that used the helper — a
  test of the SOP class list alone would not have caught it, since every UID it
  named was present and correct.

- **`filewriter` wrote an empty value for every string-valued element.**
  `ElementsFromDataset` discarded the second return of a type assertion:

  ```go
  value, _ := elem.GetValue().([]byte)
  ```

  so a `string` value became `nil` and the element was written with length 0. A
  data set built in code — `NewDataElement(t, vr, "SMITH^JOHN")`, which is the
  obvious way to write it — produced a file whose every element was present,
  correctly typed, and empty. Data sets read by `filereader` hold `[]byte` and were
  unaffected, which is why round-tripping a file worked and this went unnoticed.

  `network.EncodeDataset` had the same job and got it right, so a data set that
  sent correctly over the network wrote to disk empty. Strings are now converted,
  and a value of a type that cannot be rendered is reported rather than silently
  written as empty. Found by `dcmstore`'s round-trip test.

- **`DeferredPixelDataReader.Get` always failed.** Its load path was a stub
  returning "file loading not implemented in this stub", so the exported reader
  could never read anything, while `fileutil/doc.go` documented it with a working
  example. `Load` also never set `data` or `loaded` on that branch, and `Get`
  read `loaded` without holding the mutex — a data race under concurrent use.

  The test did not catch it because it called the constructor and `IsLoaded()`
  and stopped there, never calling `Load` or `Get`.

  `loadFromFile` now seeks, reads the extent with `io.ReadFull` and caches it,
  bounded twice before allocating: against `MaxDeferredPixelDataLength` (1 GiB),
  since the length reaches this code from an element header and is
  attacker-controlled, and against the file's actual size — so a declared length
  longer than the file is refused rather than yielding a short buffer the caller
  cannot tell is short. Tests cover a non-zero offset, the cached second access,
  and refusal of an over-long length, an offset past the end, a length past the
  limit, a negative offset, a zero length, and a missing file.

- **`make build` stamped version 1.1.0** into every locally built binary. The
  Makefile held a `VERSION` literal that was not updated for 1.2, 1.3 or 1.4, and
  `-ldflags "-X main.Version=$(VERSION)"` wrote it over the correct default in
  `main.go`. Released binaries were never affected — `build-release.yml` stamps
  the git tag — which is why it went unnoticed for three releases. The Makefile
  now derives the version from `main.go`, so there is no third copy left to
  drift.

## [1.4.0] - 2026-08-01

Correctness release. Everything below was found by running this library against
pydicom's test corpus or a live peer — not by its own tests, which passed
throughout.

### Fixed

- **Four N-DIMSE requests named their target with the wrong element.** N-GET,
  N-SET, N-ACTION and N-DELETE identify what they act on with Requested SOP
  Instance UID `(0000,1001)`; this library sent Affected SOP Instance UID
  `(0000,1000)` — the element for messages that create or report on an instance
  — and `(0000,1001)` did not exist in the codebase at all. Its own SCP read
  back the same wrong tag, so every test passed while no other implementation
  could see a target: pynetdicom answered a well-formed N-ACTION with "Received
  unexpected N-ACTION service message" and aborted the association. Found by
  running against pynetdicom, which now happens in CI.

- **Multi-frame images reported a single frame.** `NumberOfFrames` is IS, and
  PS3.5 §6.2 pads a value to an even length with a trailing space, so `"2 "`
  failed `strconv.Atoi` and the count silently fell back to its default of 1.
  For compressed data that meant every frame after the first was discarded with
  no error at all. Text values now have their padding stripped, as the standard
  says they should.
- **The deflated transfer syntax UID was wrong** in `compress`, recorded as
  `1.2.840.10008.1.2.4.1` — a UID in the JPEG arc that is not a transfer syntax.
  Real deflated files fell through to "unknown transfer syntax".
- **The RLE encoder produced frames nothing could read.** It emitted no segment
  header, and this package's decompressor accepted that because it had the
  matching defect. Its PackBits runs were also capped out of range: a replicate
  run at 256 emitted a control byte meaning a two-byte literal, and a literal
  run at 129 emitted the no-op marker.

- **Explicit VR Big Endian files could not be read, and files written as big
  endian could not be read by anything else.** Three separate defects:
  - The short-form value length was assembled by hand as little endian at two
    sites in `filereader`, ignoring the byte order the reader had already been
    given. `MR_small_bigendian.dcm` parsed to **1 element**; pydicom reads 72.
  - Values themselves stayed in big endian once the lengths were fixed, so
    BitsAllocated of 16 read back as 4096 — the same bits reversed. Values are
    now normalised to little endian as they are parsed, so `Dataset` needs no
    byte-order concept and everything downstream can assume one order.
  - The write side had no inverse. A file round-tripped through the library
    declared big endian while holding little endian values, and `filewriter`
    wrote the file meta header in the data set's byte order although PS3.10
    §7.1 requires it always be Explicit VR Little Endian — producing a header
    whose first tag read back as `(0200,0000)`.

  *Verified:* `MR_small_bigendian.dcm` now parses to 72 elements and decodes to
  pixels identical to pydicom's; a file written by this library and re-read in
  pydicom matches on both element values and pixel data.

- **C-CANCEL aborted the association.** `SCU.Cancel` sent a well-formed
  C-CANCEL-RQ and the SCP had no case for it, so it fell to the default branch,
  which aborts. Cancelling did not merely fail — it tore down the connection and
  discarded results the requestor had already received. It is now dispatched and
  the association survives.

- **The `file` input to the coverage upload was silently ignored** in CI, and
  `govulncheck` was installed from `@latest`, which broke the build when the
  tool raised its own Go requirement.

- **Text was returned as stored bytes, so most of the world's names came back as
  mojibake.** Decoding was reachable only through `DecodePersonName` and
  `DecodeTextValue`, so a caller who did not know to ask got Greek, Hebrew,
  Japanese or plain accented Latin as raw bytes. Two of pydicom's seventeen
  charset fixtures matched its reading; all seventeen do now. Values are decoded
  to UTF-8 on read and Specific Character Set is rewritten to `ISO_IR 192` so the
  data set stays self-consistent, item-scoped character sets included.

- **A data set with no file meta header read as empty, with no error.** PS3.5
  §10.1 makes Implicit VR Little Endian the default, and that was assumed. An
  explicit VR stream read that way takes the VR characters as part of the length
  — `(0008,0005) CS 10` becomes a length of 676675 — which runs past the end of
  the file, so the element is dropped and every one after it with it. pydicom
  reads 24 elements from each of its two headerless fixtures; this read none. The
  encoding is now taken from the first element.

- **A truncated sequence item discarded the whole sequence.** The complete items
  before it were thrown away to punish a defect they had no part in;
  `DICOMDIR-nooffset` lost 51 good records because its 52nd is cut short.

- **De-identification covered 38 of the 655 attributes PS3.15 names.** Measured
  across pydicom's corpus, 60 identifying attributes kept their original values
  in files reported as de-identified — Patient's Sex in 49 of 69 files, Age in
  25, Weight in 14. Sequences were never descended into, attributes named by a
  range of groups (curve and overlay data) could not be looked up at all, and the
  UID action silently did nothing when it met a sequence, leaving every
  Referenced SOP Instance UID intact in 18 files — each one a link from the
  de-identified object back to its original. Zero remain.

- **`fileset` searched nothing and counted wrongly.** `FindByModality`,
  `FindByPatient`, `FindByStudyInstanceUID` and `FindBySeriesInstanceUID` ignored
  their argument and returned every record; `GetStatistics` reported the file
  count as the patient, study and series counts; `ScanDirectory` and `AddFile`
  never parsed the files they listed, so nothing above them had anything to work
  with; and `GenerateDICOMDIR` returned an empty data set.

- **The Huffman table builder dropped a bit at every empty code length.**
  Canonical codes lengthen at each length, including one no code has. Skipping
  that shift left every longer code a bit short, so the table decoded a different
  symbol than the encoder wrote. It needs an interior gap to show and no lossless
  fixture had one; JPEG Lossless was wrong on any stream whose tables skip a
  length.

- **Byte order was not swapped for the 64-bit value representations**, so a big
  endian file carrying an SV, UV or OV kept its values in the wrong order and
  said nothing about it.

- **NIfTI export produced a file no reader could open.** The header was 348 zero
  bytes with the magic string at the end, so `sizeof_hdr` was 0 and nibabel
  answered "Cannot work out file type" while the command reported success. The
  pixel data was the stored value rather than the decoded one, so a compressed
  instance contributed a codestream described as an array of samples.

### Added

- **A DICOM Conformance Statement** ([CONFORMANCE.md](./CONFORMANCE.md)), in the
  structure of PS3.2: SOP classes per role, transfer syntaxes negotiated versus
  those readable from a file, extended negotiation, configuration, character
  sets, enforced limits, and a plainly stated list of limitations. Every UID and
  exported symbol it names was checked against the code.

  One thing it makes explicit that was easy to miss: the SCP negotiates only
  Implicit and Explicit VR Little Endian by default. A big endian, deflated or
  compressed data set is read correctly from a file but is not accepted on the
  wire unless the application calls `SetSupportedTransferSyntaxes`.

- **Storage Commitment (PS3.4 Annex J)**, as both SCU and SCP. An SCU asks a
  peer to take permanent responsibility for instances it has already sent, so it
  can delete its own copies:

      resp, err := scu.RequestStorageCommitment(ctx, &network.StorageCommitmentRequest{
          TransactionUID: network.GenerateUID(),
          Instances:      refs,
      })
      result, err := scu.ReceiveStorageCommitmentResult(ctx)

  An SCP provides it by implementing `StorageCommitmentProvider`, or with the
  `StorageCommitmentHandler` convenience type. A handler that does not implement
  it causes requests to be **refused** rather than silently accepted — accepting
  tells the requestor it may delete its only copy.

  The event type is derived from the result rather than passed in, so a report
  cannot claim everything succeeded while listing failures.

  *Verified against pynetdicom*, which reads the transaction UID, action type,
  and every instance reference. That check runs in CI.

- **`commitscu` CLI command**, and **`network.GenerateUID()`** for minting UIDs
  under the UUID-derived arc (`2.25`, ITU-T X.667), which needs no registered
  root.

- **Compressed frames can be extracted.** `filereader` discarded the Basic
  Offset Table and item headers of encapsulated Pixel Data and concatenated the
  fragment payloads, on the reasoning that frame boundaries would be recovered
  later. They could not be — the `encaps` package recovers them by parsing that
  structure, so `ExtractEncapsulatedFrames` failed with "failed to parse basic
  offset table" on every compressed file, and multi-frame images could not be
  split at all. `PixelData` now holds the encapsulation exactly as it appears in
  the file, matching what pydicom exposes.

  *Verified against pydicom:* `MR_small_RLE.dcm` gives one 6108-byte fragment
  from 6128 bytes of pixel data, and `SC_rgb_rle_2frame.dcm` splits into two
  664-byte fragments with a two-entry offset table — identical in both cases.

  This does not decode anything: `PixelArray()` still cannot decompress. It is
  the step that had to come first.

- **RLE Lossless pixel data decodes.** `Dataset.PixelArray()` now decompresses
  encapsulated pixel data instead of handing it to the sample parsers as though
  it were raw, which failed on every compressed file with "insufficient pixel
  data at frame 0, row N, col M".

  The RLE decoder itself was rewritten. It had ignored the 64-byte segment
  header (PS3.5 §G.5) and PackBits-decoded the whole frame as one stream,
  treating the header's offsets as control bytes — 8736 bytes out of
  `MR_small_RLE.dcm` where 8192 is correct, and not pixel data at any offset.
  Segments are now decoded separately and interleaved, since each sample is
  split across one segment per byte, most significant first.

  *Verified against pydicom in both directions:* `MR_small_RLE.dcm` and both
  frames of `SC_rgb_rle_2frame.dcm` decode byte for byte to what pydicom reads,
  and pydicom decodes a frame this library encoded back to the original pixels.
  `MR_small_RLE.dcm` also decodes to exactly the values of its uncompressed
  twin `MR_small.dcm`. These comparisons run in CI.

- **`Dataset` carries its transfer syntax.** `SetTransferSyntaxUID` and
  `TransferSyntaxUID`, populated by `filereader`. Whether PixelData is raw or
  encapsulated, and which codec compressed it, are properties of the transfer
  syntax; the meta header is not part of the data set, so a `Dataset` had no way
  to learn how its own pixels were encoded.

- **Deflated Explicit VR Little Endian files can be read and written.**
  `filereader` never inflated, so `image_dfl.dcm` parsed to **0 elements**; it
  now parses to 29, matching pydicom, with its pixel data decoding correctly.

  Writing was equally broken in the other direction: `filewriter` ignored the
  transfer syntax and wrote an uncompressed body, so a file declaring
  `1.2.840.10008.1.2.1.99` could be read by nothing — including this library,
  whose reader inflates on the strength of that declaration and failed with
  "flate: corrupt input before offset 5". *Verified:* a file written this way is
  read back by **pydicom** with matching element values and identical pixel
  data.
- **Patient/Study Only query/retrieve information model**
  (`1.2.840.10008.5.1.4.1.2.3.x`). Retired in the current standard but still the
  only model some archives offer. Added to the SCP's default contexts and to the
  SCU's Find/Move/Get fallback chain as a third rung.
- `dataelem.SwapByteOrder` and `dataelem.IsByteOrderSensitive` — one byte-order
  implementation shared by the reader and the writer, so they cannot drift apart.
- `compress.InflateLimitFor`, `MaxInflateRatio`, `MinInflateAllowance`.

- **RLE Lossless compression on send.** Sending over a context that negotiated a
  compressed syntax previously failed outright. Pixel data is now transcoded in
  both directions as the negotiated context requires — from native pixels, or by
  decoding a compressed source and re-encoding. RLE remains the only syntax this
  library compresses to; every other compressed target still fails rather than
  putting bytes on the wire described as something they are not.

- **12-bit JPEG Extended decoding**, in pure Go. The standard library handles
  SOF1 frames and rejects only the precision, which is the depth the transfer
  syntax exists to carry.

- **UPS Watch** — subscriptions and N-EVENT-REPORT. All three targets of PS3.4
  CC.2.3 are supported, including the Global and Filtered Global instances, whose
  subscribers are resolved when an event happens rather than expanded when the
  subscription is made, so they cover steps created afterwards.
  `Server.ReportUPSEvent` delivers events over an association the SCP opens back
  to the subscriber. A subscriber that cannot be reached does not fail the
  N-ACTION: the transition is already stored, and refusing it would leave the SCP
  and the performer disagreeing about who owns the step.

- **The DICOM JSON Model of PS3.18 Annex F** — `ToDICOMJSON`, `FromDICOMJSON`
  and their string forms, with bulk data URIs. The README claimed this and the
  `jsonrep` package's documentation claimed to implement it; `jsonrep` is a
  struct of twenty-five named fields and cannot represent an arbitrary data set,
  and `Dataset.ToJSON` produces a readable rendering nothing outside this library
  can consume. Both now say what they are. Verified against pydicom's `to_json`
  across its corpus.

- **DICOMDIR reading and writing.** Directory records are stored in one flat
  sequence and describe a tree linked by byte offsets, so the tree is built from
  the offsets rather than from record order — a conforming file may store them in
  any order, which is what `DICOMDIR-reordered` exists to demonstrate. Writing
  computes those offsets by laying the file out twice and re-reads its own output
  before returning it, because a file with wrong offsets is worse than no file: a
  reader accepts it and follows it into a tree that is not there.

- **The SR content tree of PS3.3 C.17** — `ReadContentTree` and
  `WriteContentTree`, including by-reference relationships, whose Referenced
  Content Item Identifier is UL rather than the text most multi-valued attributes
  use. The package could not read a content item: pydicom sees 28 in
  `test-SR.dcm` and this saw none.

- **SV, UV and OV**, the 64-bit value representations DICOM added in 2018. An
  unrecognized VR is not a small problem in explicit encoding, because the VR
  decides the shape of the header.

- **Private attributes take their VR from the shipped vendor dictionary.** The
  6883-attribute private dictionary was never consulted. A lookup requires the
  file's own private creator, since PS3.5 7.8.1 lets a vendor claim any block
  from 0x10 to 0xFF and the same attribute is at a different tag in every file.

- **nibabel joins the interoperability suite**, alongside pynetdicom, dcmtk and
  pydicom.

### Security

- **A deflated file could force an allocation 50,000x its own size.** The 256 MiB
  decompression-bomb ceiling bounded the output but let the attacker choose the
  cost: a 300 KB file produced a measured **603 MiB peak heap** before being
  rejected, because `io.ReadAll` grows its buffer by doubling. The allowance is
  now the smaller of the ceiling and 1000x the compressed size, with an 8 MiB
  floor — DEFLATE reaches its theoretical maximum ratio on genuinely blank
  medical images, so a ratio alone would reject an all-black frame. Both the
  file and network paths share one implementation.
- **The security policy named a reporting channel that did not exist.** It
  forbade public issues and asked for an email that appeared nowhere in the
  repository. Reports now go through GitHub private vulnerability reporting,
  which has been enabled.

### Changed

- **The JPEG-LS, JPEG 2000, and JPEG Lossless errors no longer give advice that
  does not work.** They named a C library and told the caller to rebuild with
  `CGO_ENABLED=1`; there is no CGO implementation in this module, so following
  the instruction produced the same error. The messages, and the installation
  text `GetExternalCompressionStatus` returns, now say plainly that no decoder
  is bundled and show how to register one. An example demonstrates it.

- The README transfer syntax table separated data set support, pixel decoding,
  and network transfer into distinct columns. A compressed syntax marked
  "Read/Write" had implied its pixels were usable when only the data set parsed.
  No compressed syntax claims pixel decoding — including RLE, whose decoder
  returns 8736 bytes where 8192 is correct.
- CI runs on Node 24 actions throughout, and lints with golangci-lint v2.

### Known limitations

Six, all documented in CONFORMANCE section 8. Two are gaps; four are deliberate,
and removing them would make the library worse or wrong.

- **JPEG 2000 has no bundled decoder.** No implementation ships one in pure
  language — pydicom needs pylibjpeg or GDCM, dcmtk needs extra modules. Supply
  one through `compress.GetExternalRegistry().RegisterExternalDecoder`;
  `examples/jpeg2000` is a working decoder verified sample-for-sample against
  pydicom.
- **RLE Lossless is the only syntax this library compresses to.** Decoders exist
  for JPEG Lossless, JPEG-LS and 12-bit JPEG Extended; the encoders do not.
- `PixelArray` flattens color samples into the column dimension, so a 100x100
  RGB frame is reported as 100x300. The values and their order are correct.
  `PixelArrayBySample` returns the four-dimensional shape.
- Samples are returned in the color space the Photometric Interpretation names,
  so a `YBR_FULL` instance yields YBR rather than RGB — the same as pydicom.
  Converting while the attribute still says YBR would have the next reader
  convert again.
- Compressed transfer syntaxes are not negotiated by default, as in pynetdicom.
  Pass `AllTransferSyntaxes()` to accept them.
- A C-FIND, C-GET or C-MOVE handler that returns a complete result set cannot
  observe a cancellation, having finished before the first result was sent. The
  streaming interfaces — `CFindStreamer`, `CGetStreamer`, `CMoveStreamer` —
  receive a context that is canceled when a C-CANCEL naming the message arrives.

## [1.3.0] - 2026-07-27

> **Upgrade from 1.2.0 without delay.** The `ItemTag` constant in 1.2.0 was wrong, so the
> nested sequence parsing introduced in that release failed on every real DICOM file
> containing a sequence. 1.2.0 should be skipped.

### Added

- **C-GET sub-operations** — a C-GET previously invoked the handler and returned a status
  but transferred nothing. The SCP now sends matching instances back as C-STORE
  sub-operations over the same association (PS3.4 Annex C.4.3), each on the presentation
  context negotiated for its own SOP Class, with pending responses carrying the
  remaining/completed/failed/warning counts. The SCU dispatches incoming C-STORE-RQ
  messages to `SCUConfig.OnCStore` and acknowledges each one.
  - `CGetResponse.Instances` supplies the instances to transfer
  - `SCUConfig.OnCStore` receives them on the requesting side
  - `qrscp` retains received datasets and serves them, making it a working
    in-memory query/retrieve server
- **C-MOVE sub-operations** — the SCP now opens an association to the move destination and
  sends the matching instances there as C-STORE sub-operations (PS3.4 Annex C.4.2),
  reporting progress back to the requestor. This completes query/retrieve: C-FIND,
  C-GET, and C-MOVE all work as both SCU and SCP.
  - `CMoveResponse.Instances` supplies the instances to move
  - `QueryRetrieveHandler.OnMoveInstances` returns them from a handler; the older
    `OnMove`, which could not transfer anything, is deprecated but still honored
  - `SCPConfig.MoveDestinations` and `SCPConfig.ResolveMoveDestination` resolve a
    destination AE title to an address; an unresolvable title is answered with
    `StatusMoveDestUnknown`
  - `qrscp -move-dest AETITLE=host:port` configures destinations from the CLI
- **Sequence writing in `filewriter`** — `DataElement.Items` holds nested
  `SequenceItem` values, closing the read → write → read round trip. Items are written
  with explicit lengths and implicit-style item headers as PS3.5 Section 7.5 requires.
- **Raw DICOM data sets without a file meta header** — `ReadDICOMFile` required the
  128-byte preamble and DICM prefix, so a raw stream, which is what modalities produce and
  what travels on the network, could not be read despite the README listing it as
  supported. The reader now detects which form the stream is and falls back to implicit VR
  little endian per PS3.5 Section 10.1, recording the outcome in `DICOMFile.HasPreamble`.
- **`DICOMFile.MetaElements`** — the group-0002 elements as they appeared in the file,
  for callers that need to display the header verbatim.
- **Interoperability testing against pynetdicom and dcmtk** — `scripts/interop-test.sh`
  plus a CI job. Exercises C-ECHO and C-STORE in both directions and C-GET
  sub-operations, using pydicom's `CT_small.dcm` as the fixture and pydicom as the
  verifier rather than this library's own reader. Fails when no third-party peer is
  available, so a broken install cannot pass by skipping.

### Fixed

- **The CLI parsed files with a second, broken parser** — `show`, `info`, `convert`, and
  `codify` used a parser in `cli/helpers.go` separate from `filereader`, which received
  none of this cycle's fixes. It read the file in 64 KiB chunks and parsed each
  independently, so an element straddling a boundary desynchronized the stream: on a
  268 KB file where pydicom reports 258 elements it printed roughly 38 and ended with an
  invented element whose VR was two arbitrary bytes. It also never descended into
  sequences, and classified SQ and UT as short-form VRs. The CLI now uses `filereader`,
  reports 269 elements for the same file, and indents sequence contents by nesting depth.
- **`ItemTag` was `0xFFFE0000`, not `0xFFFEE000`** *(critical)* — the constant was missing
  a digit and decoded as (FFFE,0000). Sequence parsing, added in 1.2.0, therefore failed
  on every real DICOM file containing a sequence, rejecting the correct item tag as
  unexpected. The unit tests passed because they built their fixtures with the same wrong
  constant.
- **`tag.FromBytes` and `tag.ToBytes` transposed group and element** — both treated the
  4-byte tag as a single uint32 rather than two consecutive 16-bit values. Undetected
  because the only test case was PatientName (0010,0010), where group equals element, and
  because the two functions were each other's inverse.
- **Sequences were lost over the network** — `EncodeDataset` skipped sequence elements,
  and `storescu` built its dataset from `elem.Value`, which is nil for a sequence. An
  instance sent to a peer arrived with its sequence present but empty.
- **An empty data set sent no PDU at all** — `SendPData` looped over the payload, so a
  zero-length data set produced nothing after the command had already announced one,
  leaving the peer blocked until the DIMSE timeout. Reachable with any keyless C-FIND or
  C-GET identifier.
- **`QueryRetrieveHandler.OnGet` results are now transferred** rather than only counted.

## [1.2.0] - 2026-07-26

### Security

- **SCP crash on malformed association request** — a peer proposing a presentation
  context with zero Transfer Syntax sub-items caused an index-out-of-range panic in
  `NegotiatePresentationContexts`, terminating the whole server process. Rejected
  contexts now fall back to a valid Transfer Syntax UID as PS3.8 9.3.3.2 requires.
- **Unbounded allocation from the PDU length field** — `DecodePDU` allocated a buffer
  from a peer-controlled 32-bit length before reading any payload, so a declared
  ~4 GiB PDU forced a 4 GiB allocation. Declared lengths are now capped at
  `MaxPDULengthLimit` (128 MiB) and PDV lengths are validated against the enclosing PDU.
- **Unbounded allocation from element length fields** — the file reader allocated
  directly from the declared Value Length, so an element claiming 0xFFFFFFFF (or any
  oversized value) triggered a multi-gigabyte allocation. Lengths above 16 MiB are now
  verified against the bytes actually remaining in the stream.
- **Out-of-bounds reads in extended negotiation decoders** — `DecodeSCPSCURoleSelection`
  and `DecodeUserIdentityNegotiation` trusted peer-supplied length fields. Both now
  bounds-check against the sub-item before slicing.
- **Truncated DIMSE command values** — `DecodeCommandDataset` used `Read` instead of
  `io.ReadFull`, silently producing zero-padded values on a short read, and did not
  validate declared lengths against the remaining buffer.

### Added

- **Nested sequence (SQ) parsing** — the file reader now parses sequences recursively
  instead of stopping at the first delimiter. Supports defined- and undefined-length
  sequences and items, sequences under implicit VR (VR recovered from the dictionary),
  empty sequences, and encapsulated (fragmented) pixel data. Nesting is bounded by
  `MaxSequenceDepth` (64) so a crafted file cannot drive unbounded recursion.
  - `DataElementValue.Items` holds parsed sequence items
  - `DataElementValue.UndefinedLength` reports delimited elements
  - `SequenceItemValue` holds the elements nested within one item
- **`DICOMFile.GetDataset()`** — converts a parsed file into a `Dataset`, materializing
  nested sequences as `sequence.Sequence` values holding child `Dataset`s with parent
  pointers wired. This API was documented in the README but did not exist.
- **`DICOMFile.Warnings`** — non-fatal parse issues (unknown tags, retired tags, VR
  mismatches, truncated meta elements) are collected instead of printed.
- **Extended negotiation on the wire** — async operations window, SCP/SCU role
  selection, user identity, and SOP Class extended negotiation are now encoded into
  and parsed from the A-ASSOCIATE User Information item. Previously these types
  existed as a codec that nothing called.
  - `SCUConfig.ExtendedNegotiation` proposes items during association
  - `Association.RequestAssociationWithNegotiation` for direct control
  - `Association.PeerUserInformation()` and `Association.RoleSelectionFor()` inspect results
  - The SCP echoes back role selections for supported SOP Classes
  - `DecodeSOPClassExtendedNegotiation` completes the codec (the encoder had no counterpart)
- **`Association.TransferSyntaxFor(contextID)`** — reports the syntax negotiated per
  presentation context.
- **`SCU.Association()`** — exposes the active association for inspecting negotiated
  parameters.
- **Exported dataset codec** — `EncodeDataset` / `DecodeDataset` handle implicit VR LE,
  explicit VR LE, explicit VR BE, and Deflated Explicit VR LE.

### Fixed

- **Written DICOM files were not valid DICOM** *(critical)* — `WriteFileMetaInfo` used the
  wrong group-0002 tags: the SOP Class UID went to (0002,0010) (Transfer Syntax UID), the
  SOP Instance UID to (0002,0012) (Implementation Class UID), and so on down the list.
  Every file this library produced was unreadable by conforming DICOM software, and could
  not even be read back by this library's own reader. Tags now follow PS3.6:
  (0002,0002) SOP Class, (0002,0003) SOP Instance, (0002,0010) Transfer Syntax,
  (0002,0012) Implementation Class, (0002,0013) Implementation Version,
  (0002,0016..0018) AE titles. The Type 1 (0002,0001) File Meta Information Version is
  now always written.
- **Odd-length values corrupted written files** — `WriteDataElement` wrote values without
  padding them to even length, and a single odd value misaligns every element after it.
  Padding is now applied centrally in the writer using the VR's designated character,
  rather than being left to callers.
- **Reader looked for AE titles at the wrong tags** — (0002,0100..0102) instead of
  (0002,0016..0018); the former range belongs to Private Information attributes.
- **`QueryRetrieveHandler.OnGet` was never called** — the struct exposed the field but had
  no `HandleCGet` method, so setting it silently did nothing and C-GET fell through to
  `BaseHandler`'s not-implemented error.
- **`SCPConfig.MaxAssociations` was ignored** — the field was documented but never read, so
  the server accepted unbounded concurrent associations. The limit is now enforced, and
  connections over it receive an A-ASSOCIATE-RJ with reason "local-limit-exceeded"
  rather than a silently dropped socket.
- **C-STORE/C-FIND data sets ignored the negotiated transfer syntax** — data sets were
  always encoded as Implicit VR Little Endian regardless of what was agreed. Since
  Explicit VR Little Endian is proposed first by default, any peer accepting it
  received an unparsable data set. All DIMSE data set encode/decode paths now use the
  transfer syntax negotiated for the presentation context in use.
- **Odd-length values violated PS3.5 Section 7.1.1** — values are now padded to even
  length with the VR's designated character (NUL for UI and binary VRs, space for text
  VRs). Odd-length values are rejected by conforming PACS implementations.
- **`SCU.NEventReport` reported the wrong message ID** and consumed an extra ID by
  calling `nextMessageID()` a second time to derive `MessageIDRespondedTo`.
- **Library wrote warnings to stdout** — `dataset.Add`, the file reader, and the file
  writer's validation path used `fmt.Printf`. All now route through the configurable
  `config.Logger` (slog, stderr, WARN level), which callers can redirect via
  `config.SetLogger`.

### Changed

- **Version** bumped to 1.2.0

## [1.1.1] - 2026-03-20

### Added
- **Association context info** (`network.AssociationInfo`) — Handlers can now access full association details via `AssociationInfoFromContext(ctx)`:
  - `CallingAE` / `CalledAE` — peer and local AE titles
  - `RemoteAddr` / `LocalAddr` — network addresses (IP:port)
  - `MaxPDUSize` — negotiated maximum PDU size
  - `AcceptedContexts` — negotiated presentation contexts
  - `PeerImplementationClassUID` / `PeerImplementationVersion` — peer's DICOM implementation info
- **Networking example** updated with `associnfo` subcommand demonstrating association context usage

## [1.1.0] - 2026-03-18

### Added
- **DICOM Networking module** (`network/`) - Complete DICOM Upper Layer Protocol implementation
  - **SCU (Client)**: `NewSCU()` with `Echo()`, `Store()`, `Find()`, `Move()`, `Release()`, `Abort()`
  - **SCP (Server)**: `NewSCP()` with `ListenAndServe()`, goroutine-per-association concurrency
  - **C-DIMSE services**: C-ECHO, C-STORE, C-FIND, C-MOVE, C-GET with full encode/decode
  - **N-DIMSE services**: N-EVENT-REPORT, N-GET, N-SET, N-ACTION, N-CREATE, N-DELETE
  - **PDU encoding/decoding**: A-ASSOCIATE-RQ/AC/RJ, P-DATA-TF, A-RELEASE-RQ/RP, A-ABORT
  - **Association state machine**: Full DICOM Part 8 state transitions with context-aware timeouts
  - **Presentation context negotiation**: Abstract syntax + transfer syntax matching
  - **Extended negotiation**: Async operations window, SCP/SCU role selection, user identity (username/password, Kerberos, SAML, JWT)
  - **TLS support**: `DialTLS()` and `ListenTLS()` for encrypted DICOM communication
  - **80+ Storage SOP Classes**: CT, MR, US, PET, NM, RT, XR, CR, DX, MG, VL, SR, waveforms, encapsulated documents (PDF, CDA, STL, OBJ), segmentation, parametric maps
  - **15 Transfer Syntaxes**: All uncompressed + JPEG, JPEG-LS, JPEG 2000, RLE, Deflated
  - **Query/Retrieve**: Patient Root and Study Root models (Find, Move, Get)
  - **Modality Worklist**: MWL SOP Class with `WorklistHandler`
  - **MPPS**: Modality Performed Procedure Step via N-CREATE/N-SET
  - **Print Management**: Film Session, Film Box, Image Box SOP Classes
  - **Handler system**: `BaseHandler` (embeddable defaults), `EchoHandler`, `StorageHandler`, `QueryRetrieveHandler`, `WorklistHandler`, `CompositeHandler`
  - **71 tests** with race detection, covering PDU encode/decode, DIMSE messages, association negotiation, SCU/SCP integration
  - Inspired by [pynetdicom](https://github.com/pydicom/pynetdicom), reimplemented with Go idioms (goroutines, channels, context.Context)

- **Network CLI commands** — equivalent to pynetdicom's CLI tools
  - `echoscu` — DICOM Echo verification (ping)
  - `storescu` — Send DICOM files (.dcm, .ima, any DICOM format)
  - `storescp` — Receive and save DICOM files
  - `findscu` — Query for patients/studies/series with wildcards
  - `movescu` — Retrieve studies to a destination AE

- **Networking example** (`examples/networking/`) — SCU/SCP usage, handler patterns, supported modalities

### Changed
- **Version** bumped to 1.1.0
- **README** rewritten with networking documentation, pynetdicom feature parity table, handler patterns, CLI network commands
- **CLI help** updated to show file and network command categories

## Unversioned — predates 1.1.0

<!-- These entries predate the 1.1.0 release and were never assigned a version.
     They are kept in place rather than folded in, since which release shipped
     each one cannot now be determined from the history.

     This section was previously headed "[Unreleased]", which collided with the
     real Unreleased section at the top of the file: an edit intended for one
     matched both, and release-note extraction had two candidate ranges. -->

### Added
- **Anonymization module** (`anonymize/`) - DICOM de-identification per PS3.15 Annex E
  - Multiple profiles: Basic, Clean Descriptors, Retain Dates, Retain Patient Chars, etc.
  - Consistent UID remapping across anonymization sessions
  - Custom per-tag action overrides
- **Private tag dictionary** - 10,500+ private tags from major vendors (GE, Siemens, Philips, Toshiba, and more)
- **Project infrastructure** - CONTRIBUTING.md, CODE_OF_CONDUCT.md, SECURITY.md, Makefile, .golangci.yml
- **GitHub templates** - Issue templates (bug report, feature request), PR template

### Changed
- **Test organization** - Moved tests from `tests/` subdirectories to same directory as source (idiomatic Go)
- **Go version** - Minimum Go version set to 1.22 (aligned across go.mod, README, and CI)
- **CI/CD** - Updated GitHub Actions to latest versions (setup-go@v5, golangci-lint-action@v6)
- **README** - Complete rewrite with accurate feature matrix, examples, and architecture overview

### Fixed
- **Build error** - Added missing `privateDictionary` variable that prevented compilation
- **Deprecated API** - Replaced `ioutil.TempFile` with `os.CreateTemp` in tests
- **VM validation** - Implemented full Value Multiplicity range validation (1-n, 2-2n, etc.)
- **External codecs** - JPEG-LS, JPEG-2000, JPEG Lossless now return proper errors instead of nil
- **Waveform serialization** - Implemented sequence serialization in filewriter

## [1.0.0] - 2024-10-24

### Added

#### Core Features
- **27 Specialized DICOM Modules** organized by responsibility
  - **Core I/O**: filebase, filereader, filewriter, fileutil, fileset
  - **Data Model**: dataset, dataelem, tag, element, sequence, uid, valuerep, values, multival
  - **Encoding**: charset (30+ encodings), compress, encaps
  - **Imaging**: pixels, overlays, waveforms
  - **Clinical**: sr (structured reports)
  - **Serialization**: jsonrep (DICOM JSON Model)
  - **Infrastructure**: config, errors, hooks, util
  - **CLI**: 7 commands (show, info, convert, codify, tag-doc, help, version)

#### DICOM Standards Compliance
- DICOM PS3.5 - Data Structures and Encoding
- DICOM PS3.6 - Data Dictionary (5,000+ standard tags)
- DICOM PS3.10 - Media Storage and File Format
- ISO 2022 - Character set escape sequences
- DICOM JSON Model (Part 18)

#### Key Features
- Thread-safe operations with `sync.RWMutex`
- O(1) tag dictionary lookup
- Streaming I/O for large files
- Buffer pooling for reduced allocations
- Pixel data extraction (8/16/32-bit, multi-frame)
- Windowing and color space conversion
- Decompression: DEFLATE, RLE, JPEG
- Physiological waveform support (ECG, EEG)
- Structured report handling with coded concepts
- Overlay management with ROI analysis
- Hook/plugin system for extensibility
- 30+ international character encodings

### License

MIT License - See [LICENSE](./LICENSE) for details.

---

[Unreleased]: https://github.com/amrshadid/go-dicom/compare/v1.13.0...HEAD
[1.13.0]: https://github.com/amrshadid/go-dicom/compare/v1.12.1...v1.13.0
[1.12.1]: https://github.com/amrshadid/go-dicom/compare/v1.12.0...v1.12.1
[1.12.0]: https://github.com/amrshadid/go-dicom/compare/v1.11.0...v1.12.0
[1.11.0]: https://github.com/amrshadid/go-dicom/compare/v1.10.0...v1.11.0
[1.10.0]: https://github.com/amrshadid/go-dicom/compare/v1.9.1...v1.10.0
[1.9.1]: https://github.com/amrshadid/go-dicom/compare/v1.9.0...v1.9.1
[1.9.0]: https://github.com/amrshadid/go-dicom/compare/v1.8.0...v1.9.0
[1.8.0]: https://github.com/amrshadid/go-dicom/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/amrshadid/go-dicom/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/amrshadid/go-dicom/compare/v1.5.0...v1.6.0
[1.5.0]: https://github.com/amrshadid/go-dicom/compare/v1.4.0...v1.5.0
[1.4.0]: https://github.com/amrshadid/go-dicom/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/amrshadid/go-dicom/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/amrshadid/go-dicom/compare/v1.1.1...v1.2.0
[1.1.1]: https://github.com/amrshadid/go-dicom/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/amrshadid/go-dicom/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/amrshadid/go-dicom/releases/tag/v1.0.0
