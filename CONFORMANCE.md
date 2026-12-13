# DICOM Conformance Statement

For **go-dicom**, a Go library and command-line toolkit for DICOM file handling
and network communication.

This document follows the structure of DICOM PS3.2. It describes what the
library does, not what an application built with it does: go-dicom provides the
Application Entity, and the application supplies the AE title, the SOP classes
it wants negotiated, and the handlers that answer. Where behaviour depends on
configuration, that is stated rather than assumed.

Every claim here was checked against the code at the version stated below. Where
the library falls short of the standard, that appears in
[Limitations](#8-limitations) rather than being omitted.

| | |
|---|---|
| Implementation Class UID | `1.2.826.0.1.3680043.10.511` |
| Implementation Version Name | `GO-DICOM-1.13.0` |
| Either, set by the application | `NetworkConfig.ImplementationClassUID` and `ImplementationVersionName`, sent in place of the two above (PS3.7 D.3.3.2) |
| Documented against | `v1.13.0` |
| Last verified | 2026-12-04 |
| DICOM Standard edition of the generated tables (PS3.3, PS3.4, PS3.6, PS3.15) | `2026e` (`tag.Edition`, `uid.Edition`, `anonymize.Edition`, `charset.Edition`); `go-dicom version -v` prints it. The private dictionary is pydicom's, from GDCM, and has no edition (`tag.PrivateDictionarySource`). `scripts/gen/standard.sh <edition>` regenerates every table from one edition |

---

## 1. Implementation model

### 1.1 Application data flow

go-dicom provides two roles, either of which an application may use:

- **SCU** (`network.SCU`) — initiates associations. Requests verification,
  storage, query/retrieve, storage commitment, and the N-DIMSE services.
- **SCP** (`network.SCP`, `network.Server`) — accepts associations and dispatches
  to handlers the application provides.

A single process may act in both roles at once, and must for two flows: C-MOVE,
where the SCP opens an association to a third party, and deferred storage
commitment, where an archive reports back to a requestor that is itself running
a server.

### 1.2 Functional definition

An SCP accepts an association, negotiates presentation contexts against the SOP
classes it supports, and dispatches each DIMSE message to a handler. A handler
that is absent causes the service to be refused rather than silently accepted —
see [§2.4](#24-services-refused-when-unimplemented).

A C-STORE is given to the handler one of two ways. `HandleCStore` receives the
data set decoded, after the whole message has arrived and been held in memory. A
handler that also implements `CStoreStreamer` receives the bytes of the data set
exactly as the peer sent them, read from the association as it reads, so memory
stays bounded by two PDUs whatever the instance's size; `WriteCStoreFile` writes
them as a Part 10 file with File Meta Information built from the command (PS3.10
7.1), the data set untouched. A data set that does not arrive whole fails the
handler's read with an error that is never `io.EOF`, and no response is sent; one
the handler stops reading early is read to its end and discarded before the
handler's status is sent. A C-STORE-RQ that states no data set follows is
refused with C000H without the handler being called, whether it streams or is
given the decoded data set (PS3.7 9.3.1.1).

`WriteCStoreFile` checks the command's Affected SOP Class UID and Affected SOP
Instance UID, and the transfer syntax, against PS3.5 9.1 before it writes
anything, and refuses a command that fails; the handler chooses the status, and
0117H (Invalid Object Instance) is the one PS3.7 9.1.1.1.9 gives for the instance
UID. It does not compare those UIDs with the data set's own (0008,0016) and
(0008,0018), which PS3.10 7.1 requires to be equal: the data set is copied, not
parsed.

As an SCU, `SCU.StoreStream` sends a data set from an `io.Reader` as the bytes
it holds, with no encoding and no transcoding: it uses the accepted presentation
context whose abstract syntax is the SOP class and whose transfer syntax is the
one named, and fails, naming both, when the peer accepted none. The data set is
cut into P-DATA-TF fragments within the peer's Maximum Length (at most 1 MiB),
two of them held at a time. The peer's status is returned whatever it is,
warnings 0xB000, 0xB006 and 0xB007 included. A reader that fails before its end
is answered with an A-ABORT (source service-user, reason not specified) and not
with a last fragment, so the peer is never given a data set that was cut short.
`StoreStreamRequestFromFile` reads a Part 10 file's File Meta Information for the
UIDs, the transfer syntax and where the data set begins.

### 1.3 Sequencing

The library imposes no ordering beyond what the standard requires. An
association may carry any number of operations, answered in the order received.

**Asynchronous operations are negotiated and enforced as an SCU.** A window asked
for by the application is proposed as asked and bounds how many operations may be
outstanding: each waits for its own response by Message ID, so a response cannot
reach the wrong caller. A window of zero — unlimited, per PS3.7 D.3.3.3 — is
proposed as one instead, since every outstanding operation holds a goroutine and
unlimited is not a bound this implementation can keep.

Which operations may overlap:

| Operation | |
|---|---|
| C-ECHO, C-STORE, C-FIND, and all six N-services | Overlap, up to the negotiated window |
| C-MOVE, C-GET | Take the association exclusively |

C-MOVE and C-GET are exclusive because both interleave traffic that is not their
own response: a C-GET receives C-STORE sub-operation requests between its
responses, and a C-MOVE has a cancel watcher reading the association while nothing
else does. Two readers with different ideas of what belongs to them is how a
retrieval loses a sub-operation.

**As an SCP, operations of one association are performed one at a time by
default, and up to `SCPConfig.MaxOperationsPerformed` at once when it is above
one.** One at a time, the window a requestor proposes is answered as proposed,
and requests it has outstanding are read in turn and answered in the order
received. With `MaxOperationsPerformed` above one, the window of operations the
requestor may invoke is lowered to it (PS3.7 D.3.3.3), and each request is read
whole by the association's one reader and performed beside the others, each
answered as it finishes, which PS3.7 7.3.2 allows:

| Request | Performed |
|---|---|
| C-ECHO, C-FIND, C-MOVE, N-GET, N-SET, N-CREATE, N-DELETE, N-EVENT-REPORT, N-ACTION other than storage commitment | Concurrently, up to the window; a C-CANCEL reaches the operation it names |
| C-STORE | Beside them, its data set read as it arrives |
| C-GET, storage commitment N-ACTION | Alone, once the operations in flight have ended, since each reads the association itself |

Each response goes out whole: a command that announces a data set holds the
connection until that data set has gone, as PS3.8 9.3.1 requires, and an
identifier is encoded before its command is sent. What the SCP itself invokes
on the requestor (C-STORE sub-operations of a C-GET, a storage commitment
N-EVENT-REPORT) is one at a time, within any window. A C-CANCEL for an
operation in flight is read once the operations ahead of a C-GET or storage
commitment request have ended. Tested with four concurrent C-FINDs inside the
handler at once, each answered with its own matches of 40 × 64 KiB, a cancel
reaching one of three, and a C-STORE and C-ECHO answered while a C-FIND
searches.

An `SCU` is safe to share between goroutines whatever the window. With the default
window of one, operations serialize and sharing bounds the number of associations a
concurrent caller needs, which matters because association setup is the expensive
part and a peer may limit how many it accepts.

---

## 2. AE specifications

### 2.1 SOP classes supported as SCU

| SOP Class | UID | Notes |
|---|---|---|
| Verification | `1.2.840.10008.1.1` | C-ECHO |
| Storage (all classes in the dictionary) | various | C-STORE |
| Patient Root Q/R — FIND, MOVE, GET | `1.2.840.10008.5.1.4.1.2.1.{1,2,3}` | |
| Study Root Q/R — FIND, MOVE, GET | `1.2.840.10008.5.1.4.1.2.2.{1,2,3}` | |
| Patient/Study Only Q/R — FIND, MOVE, GET | `1.2.840.10008.5.1.4.1.2.3.{1,2,3}` | Retired; offered because archives still expose it |
| Modality Worklist — FIND | `1.2.840.10008.5.1.4.31` | Not proposed by default; pass `BasicWorklistPresentationContexts()`. On the command line, `findscu -worklist` sends the keys of PS3.4 Table K.6-1 with the Scheduled Procedure Step Sequence, and no Query/Retrieve Level; `wlmscp` answers them |
| Storage Commitment Push Model | `1.2.840.10008.1.20.1` | N-ACTION out, N-EVENT-REPORT in; `CommitmentWaiter` takes the result on the same association or on one the SCP opens back |
| Non-patient models — FIND, MOVE, GET: Hanging Protocol, Color Palette, Generic Implant Template, Implant Assembly Template, Implant Template Group, Defined Procedure Protocol, Protocol Approval | PS3.4 Annexes U, X, BB, HH, II | No Query/Retrieve Level in the identifier (U.4.1). `findscu`, `movescu` and `getscu -model` |
| Composite Instance Root Retrieve — MOVE, GET | `1.2.840.10008.5.1.4.1.2.4.{2,3}` | IMAGE and FRAME levels (PS3.4 Y); `-model composite-instance-root` |
| Composite Instance Retrieve Without Bulk Data — GET | `1.2.840.10008.5.1.4.1.2.5.3` | PS3.4 Z; `getscu -model without-bulk-data` |
| Instance Availability Notification | `1.2.840.10008.5.1.4.33` | N-CREATE (`SCU.NotifyInstanceAvailability`, `ianscu`) |
| Unified Procedure Step — Push, Pull, Watch, Event, Query | `1.2.840.10008.5.1.4.34.6.{1..5}` | See section 8.5 |

`SCU.Find` chooses an information model from what the peer accepted, in the order
Patient Root, Study Root, Patient/Study Only, Modality Worklist. Use
`FindWithSOPClass` to name one — the right call whenever more than one was
negotiated, since these models answer different questions and picking by
availability is a convenience rather than a substitute for saying what you meant.

### 2.2 SOP classes supported as SCP

Negotiated by default:

| SOP Class | UID | Notes |
|---|---|---|
| Verification | `1.2.840.10008.1.1` | C-ECHO |
| Every storage SOP class of PS3.4 Table B.5-1 (173 in 2026e), and the 21 retired ones it no longer lists, 194 in all: CT, MR, PET, NM, US, CR, DX, mammography, XA, RF, RT, endoscopy, microscopy, ophthalmology, waveforms, structured reports, encapsulated PDF and CDA, segmentation, and the rest; `AllStorageSOPClassUIDs()` lists them | `1.2.840.10008.5.1.4.1.1.*` and others | C-STORE |
| Patient Root Q/R — FIND, MOVE, GET | `1.2.840.10008.5.1.4.1.2.1.{1,2,3}` | |
| Study Root Q/R — FIND, MOVE, GET | `1.2.840.10008.5.1.4.1.2.2.{1,2,3}` | |
| Patient/Study Only Q/R — FIND, MOVE, GET | `1.2.840.10008.5.1.4.1.2.3.{1,2,3}` | Retired; accepted because requestors still use it |
| Storage Commitment Push Model | `1.2.840.10008.1.20.1` | Withdrawn during negotiation unless the handler implements `StorageCommitmentProvider` |

The storage classes accepted by default are the current ones and the retired
ones of PS3.6 (`RetiredStorageSOPClassUIDs`). For C-STORE alone,
`SCPConfig.AcceptAbstractSyntax` and `AcceptTransferSyntax` accept a class or
a syntax the lists do not hold, a private one included; `AcceptStorageLike`
accepts any UID the registry knows as a storage class, an unknown one under
the storage arc `1.2.840.10008.5.1.4.1.1.` (a class of a later edition), and
a private UID, and refuses everything else (`storescp
-accept-unknown-classes`, `-accept-unknown-syntaxes`). An instance received
is kept as it was sent. The default set grows by Instance Availability
Notification (`1.2.840.10008.5.1.4.33`) for a handler that implements
`InstanceAvailabilityReceiver`, as it does by MPPS for an `MPPSHandler`.
`dcmstore.SupportedSOPClasses`, which `qrscp` uses, adds the non-patient
models, Composite Instance Root Retrieve and Composite Instance Retrieve
Without Bulk Data, all answered from the store; a C-MOVE or C-GET at a level
its model does not have is refused with A900.

Modality Worklist (`1.2.840.10008.5.1.4.31`) is served by `WorklistHandler` but
is **not** in the default set, since an SCP that accepts worklist queries without
a worklist to answer them from is worse than one that declines. Add it with
`SetSupportedAbstractSyntaxes`. `WorklistHandler` does no matching of its
own; package `matching` matches a query against an entry and builds the
answer (section 2.7).

`go-dicom wlmscp` is a worklist SCP over a directory of worklist files, one
entry per file, as dcmtk's `wlmscpfs` is. It accepts Verification and
Modality Worklist FIND and refuses every other SOP class. The directory is
read again at every query; a file that is not DICOM, or holds no Scheduled
Procedure Step Sequence, is not served and is reported once. A query's
Query/Retrieve Level, which Basic Worklist does not have, is neither matched
nor returned; every other key is matched by section 2.7 and returned, so
the answers carry status FF00, never FF01. Over dcmtk's sample worklist
database, dcmtk's `findscu -W` and pynetdicom get the same entries,
attribute for attribute, from `wlmscp` as from `wlmscpfs` for queries by
modality, date and date range, time range, station AE title, patient name
with wildcards, universal matching and one that matches nothing. They
differ on a person's name in another case: `wlmscp` matches `vivaldi*` to
VIVALDI^ANTONIO and `wlmscpfs` does not.

Until this release the default storage classes were the nine image classes
CT, Enhanced CT, MR, Enhanced MR, US, Secondary Capture, CR and DX, so a default
SCP refused PET, NM, RT and the rest at negotiation. A server that should take
fewer names them in `SCPConfig.AbstractSyntaxes`.

Any other SOP class may be added with `SetSupportedAbstractSyntaxes`. The
dictionary holds UID constants for far more classes than this list; a constant is
not an implementation, and only the classes above have a service behind them.

### 2.3 DIMSE services

| Service | SCU | SCP |
|---|---|---|
| C-ECHO | yes | yes |
| C-STORE | yes | yes |
| C-FIND | yes | yes |
| C-MOVE | yes | yes, with sub-operations to a third party |
| C-GET | yes | yes, with sub-operations on the same association |
| C-CANCEL | yes | yes — see [§2.5](#25-cancellation) |
| N-EVENT-REPORT | yes | yes |
| N-GET, N-SET, N-ACTION, N-CREATE, N-DELETE | yes | yes |

### 2.4 Services refused when unimplemented

Storage Commitment is withdrawn during presentation context negotiation unless
the handler implements `StorageCommitmentProvider` or
`StorageCommitmentResultReceiver`. A requestor therefore learns at association
time that the service is unavailable, rather than after building a transaction
and sending it.

This matters more than it might appear. Accepting a commitment request and then
refusing it tells the requestor nothing until it has already committed to the
exchange; accepting it and answering with success would tell the requestor it may
delete its only copy of data nobody promised to keep.

### 2.5 Cancellation

A C-CANCEL is dispatched, not treated as an unknown command. An earlier version
fell through to a default branch that aborted the association, which destroyed
results the requestor had already received.

A C-FIND, C-GET or C-MOVE handler receives a context that is canceled when a
C-CANCEL naming its message arrives, so it can stop searching. That holds for a
handler returning a complete result set as much as for one implementing
`CFindStreamer`, `CGetStreamer` or `CMoveStreamer`; a C-FIND result set it
returned stops going out once the cancel arrives, and the final status is
Cancel (FE00).

As SCU, `FindEach`, `MoveWithSOPClass` and `GetWithSOPClass` send a C-CANCEL
when the caller's context ends, on the presentation context of the operation
being cancelled, as one whole message, and read on to its Cancel (FE00) final
response.

### 2.5.1 Retrieve responses and statuses

Final C-MOVE and C-GET responses follow PS3.4 C.4.2.1.4 to C.4.2.1.9 and
C.4.3: Success when no sub-operation failed, Warning (B000) when some did,
Failure A702 when all did. A Cancel, Failure or Warning response carries the
Failed SOP Instance UID List (0008,0058) as its only Identifier element when
any sub-operation failed; Number of Remaining Sub-operations is sent on
Pending and Cancel only. Counts above 65,535 are sent as 65,535. A list too
long for a 16-bit value length is left out, and logged.

A handler chooses a failure status and Error Comment (at most 64 characters)
with `StatusError`: A700, A701, A702, A801, A900 or Cxxx. Any other error is
C000. A C-FIND match may be pending FF01.

### 2.6 Storage commitment

Both timings in PS3.4 Annex J are implemented:

- **Same association.** The handler returns a result; the SCP sends
  N-EVENT-REPORT before the association closes.
- **Same association, later.** The handler takes the
  `StorageCommitmentReporter` from its context
  (`StorageCommitmentReporterFromContext`) and returns a result marked
  `Deferred`. The N-ACTION-RSP is sent at once, and the association is held
  for the report until the reporter's `Report` delivers it, the requestor
  ends the association, the reporter's `Release` gives it back without a
  report, or `SCPConfig.StorageCommitmentReportWait` (one minute by default)
  passes. `Report` returns once the requestor has answered,
  an error matching `ErrStorageCommitmentNotReported` when the result could not
  be sent there, and a `*StatusError` when the requestor refused it. Requests
  the requestor sends meanwhile are served after the wait.
- **Second association.** The handler returns a result marked `Deferred`; the
  N-ACTION is acknowledged with nothing promised, and
  `ReportStorageCommitment` delivers the outcome later on an association the
  archive opens back to the requestor. Its address comes from
  `SCPConfig.CommitmentRequestors` or `ResolveCommitmentRequestor`, or the
  whole outbound configuration from `ResolveOutbound`, which C-MOVE
  sub-associations use too.

`ReportStorageCommitment` proposes SCP/SCU role selection with the SCP role
only for Storage Commitment (PS3.4 J.3.3, PS3.7 D.3.3.4), and a requestor that
answers its N-EVENT-REPORT with a failure status has refused the report: the
error is a `*StatusError` carrying that status. Every failure after the
result is checked is a `*StorageCommitmentReportError`, giving the stage
(unreachable, not associated, not sent, refused), the requestor, the
Transaction UID and the cause. A refused N-ACTION carries the
status and Error Comment the handler's `*StatusError` chose, and a request
whose Referenced SOP Sequence holds an item that is not a data set is refused
as unreadable, 0110H.

An archive that verifies durability before promising it needs one of the
deferred forms. Answering immediately is a promise made before it is true.

`dcmstore`, and so `qrscp`, answers on the same association, because a C-STORE
there is complete when it is acknowledged. An instance is committed only if the
store holds it under the SOP Class named and its file is on disk. Otherwise it
fails with 0112H (not held), 0119H (held under another class) or 0110H (file
missing), the Failure Reasons of PS3.3 C.14.1.1.

### 2.7 Matching in the archive

`dcmstore`, and so `qrscp`, matches by the rules of PS3.4 C.2.2: universal,
single value, list of UID, wildcard, range, sequence, empty value (`""`) and
multiple value matching. The rules are package `matching`'s, which matches a
query against any data set, and the store runs them against its index, so
the two answer a query alike. Where the standard leaves the choice to the
SCP:

| Choice | What the archive does |
|---|---|
| Case of a person name (C.2.2.2.1) | Ignored for PN, in single value and wildcard matching: `smith*` finds `SMITH^JOHN`. Every other VR is matched as written. |
| Accents | Kept: `Jerome` does not match `Jérôme`. |
| Fuzzy matching of names (C.2.2.2.1.1) | When agreed by extended negotiation, or asked by `fuzzymatching=true` in DICOMweb: case folded and accents removed (NFD), the alphabetic, ideographic and phonetic groups compared each against each, family and given names allowed to swap, each query component a prefix or wildcard of the stored one; phonetic codes (Soundex) when `matching.Options.Phonetic` is set. Not agreed: literal matching as above. |
| Timezone adjustment, combined datetime | Done when agreed by extended negotiation (`dcmstore.QueryNegotiation`), refused otherwise. |
| Relational queries | Agreed when proposed; a query without a unique key above its level is answered whether or not they were agreed, as viewers expect. A retrieval still needs the unique key of its own level (A900 otherwise). |
| Character set of a query | The query is read in the Specific Character Set it declares, and the index is UTF-8, so a name matches however the query and the instance were each written. |
| Character set of an answer | `ISO_IR 192` when the answer holds anything outside ASCII; none when it does not (C.4.1.1.3.2). |
| A date or time in its ACR-NEMA form | `1997.04.24` and `09:30:00` are read as `19970424` and `093000`, in a stored value and in a query. The stored value is returned as it is. |
| An attribute with no value in an instance | Matches universal matching, `*` and `""` only. A range does not match a study with no date. |
| A key of more than one value (C.2.2.2.8) | Matches an instance that matches any one of its values. A key of LT, ST, UT or UR is one value: a backslash in it is text. |
| A key the index does not hold | Not matched on, and returned with no value (C.2.2.1.2). |

---

## 3. Presentation contexts and transfer syntaxes

### 3.1 Transfer syntaxes negotiated by default

| Transfer Syntax | UID |
|---|---|
| Implicit VR Little Endian | `1.2.840.10008.1.2` |
| Explicit VR Little Endian | `1.2.840.10008.1.2.1` |
| Deflated Explicit VR Little Endian | `1.2.840.10008.1.2.1.99` |
| Explicit VR Big Endian | `1.2.840.10008.1.2.2` |

These four are the same default pynetdicom uses, and all four are fully
supported: the data set codec encodes and decodes each, including the byte swap
for big endian and the deflate stream.

**Compressed syntaxes are opt-in.** `AllTransferSyntaxes()` returns 41: the
four above and 37 that carry compressed pixel data, every encapsulated syntax
of PS3.5. Pass it to `SetSupportedTransferSyntaxes` on an SCP, or use it when
building presentation contexts on an SCU. The three SMPTE ST 2110 syntaxes are
not among them: PS3.5 8.2.13 defines them for DICOM-RTV, not for a C-STORE. It is not the default for the
same reason it is not pynetdicom's: a context list grows with the product of SOP
classes and transfer syntaxes, and proposing every combination makes an
association request large enough to matter.

Negotiating a compressed syntax does **not** require being able to decode it.
An archive or router receives an instance, stores it, and forwards it later; the
pixel data travels as opaque bytes. [§8.1](#81-pixel-data) lists which of them
this library can actually decode.

**A server whose purpose is to store should accept all of them.** The library
default is deliberately conservative, because it applies to every caller
including an SCU that will try to decode what it asked for — and for that case,
a compressed syntax it cannot decode moves the failure from association time,
where the error names the cause, to pixel access, where it does not.

That reasoning does not apply to a storage SCP, so the servers in this
distribution accept everything:

| Server | Transfer syntaxes |
|---|---|
| `go-dicom storescp` | the 41 of `AllTransferSyntaxes()` |
| `go-dicom qrscp` | the same 41, via `dcmstore.SupportedTransferSyntaxes()` |
| `go-dicom echoscp` | the default four; verification carries no data set |
| `go-dicom wlmscp` | the default four; a worklist query and its answers carry no pixel data |

Before this, a modality that stores JPEG-LS or JPEG 2000 natively — most modern
equipment — could not store to either server: every compressed context was
refused, the association was established with nothing usable on it, and the
failure surfaced only on the first C-STORE.

For your own SCP, pass `AllTransferSyntaxes()` to
`SetSupportedTransferSyntaxes`, or `dcmstore.SupportedTransferSyntaxes()` if you
are using that package.

### 3.2 Transfer syntaxes supported for files

| Transfer Syntax | Data set | Pixel data |
|---|---|---|
| Implicit VR Little Endian | read/write | yes |
| Explicit VR Little Endian | read/write | yes |
| Explicit VR Big Endian | read/write | yes |
| Deflated Explicit VR Little Endian | read/write | yes |
| RLE Lossless | read/write | **yes** |
| JPEG Baseline | read/write | **yes**, in pure Go: 8-bit frames entropy-decoded by Go's `image/jpeg`, their color conversion and chroma upsampling this module's own (§8.1) |
| JPEG Extended, Lossless, JPEG-LS, JPEG 2000 | read/write | **yes**, all in pure Go |
| High-Throughput JPEG 2000 (`.201`, `.202`, `.203`) | read/write | **yes**, in pure Go, decoded and encoded |
| JPEG 2000 Part 2 Multi-component (`.92`, `.93`) | read/write | **yes**, in pure Go, decoded and encoded |
| JPEG XL (`.110`, `.111`, `.112`) | read/write | **yes**, in pure Go, frames in Modular (lossless) and VarDCT (lossy) mode, recompressed JPEG; `.110` and `.112` encoded |
| MPEG-2 video (`.100` to `.101.1`) | read/write | **yes**, in pure Go, every frame (§8.6) |
| MPEG-4 AVC/H.264 video (`.102` to `.106.1`), HEVC/H.265 video (`.107`, `.108`) | read/write | **yes**, in pure Go, intra and inter frames, every view and layer of a multilayer stream (§8.6) |

Values in a big endian file are normalized to little endian while parsing and
converted back on write, so byte order does not reach code above the reader.

High-Throughput JPEG 2000 pixel data decodes like any other compressed
syntax: rendering, the samples, `decompress`, `convert`, redaction, DICOMweb
frames (as stored, typed `image/jphc`), and sending to a peer that accepts
only uncompressed syntaxes, which decodes it on the way. It is encoded too,
in all three syntaxes (§8.2): `compress`, a send to a peer that
accepts only HTJ2K, and a DICOMweb frame asked for as `image/jphc`, which
is HTJ2K Lossless by default. pydicom-data's
`.201` file decodes to pydicom 3's samples (pydicom decodes HTJ2K through
OpenJPEG), and its `.203` file within the tolerance of §8.1; no third-party
file in `.202` exists, so the tests carry a generated one, an RPCL codestream
wrapped by pydicom 3, and decode it to pydicom's samples too.

JPEG 2000 Part 2 Multi-component pixel data decodes through the JPEG 2000
decoder. PS3.5 A.4.4 allows of Part 2 only the multiple component
transformations of its Annex J, and those are what is read: Rsiz and CAP's
Part 2 bits, the CBD, MCT, MCC and MCO segments, and SGcod's array and
wavelet transformation types; dependency and decorrelation transforms,
reversible and irreversible, with offsets, and the 5/3 and 9/7 wavelet across
components, in the stages MCO orders, in the main header or a tile's. Every
other Part 2 extension is refused by name (`JPEG 2000 Part 2 <extension>`),
as is an arbitrary transformation kernel (ATK). ISO/IEC 15444-2 is not freely
available; the arithmetic follows Kakadu's documentation of the segments, and
each transform is tested by building codestream components with its forward
form and decoding them exactly (`TestPart2*`), since neither OpenJPEG 2.5.4
(which refuses SGcod's transformation type 2, and whose own MCT encoder
writes code-blocks no decoder accepts) nor Apple's ImageIO (which refuses
Rsiz's transformation bit) decodes them. A multi-frame image held as one
codestream whose components are its frames decodes too, the components
split into frames of Samples per Pixel each, wherever the whole Pixel Data is
decoded (`DecodedPixelData`, `DecompressInPlace`, a transcode); a single frame
of it cannot be decoded alone (`DecodeFrame`, a DICOMweb frame), and is refused
as a frame whose components are not the data set's. One frame per codestream decodes
as `.90` does. It is encoded a frame a codestream, with Part 1's tools under
Part 2's Rsiz and no Annex J segment (RGB becomes YBR_RCT or YBR_ICT as in
`.90` and `.91`): for one or three components an Annex J transform gains
nothing over Part 1's RCT and ICT, and the codestream stays readable by
OpenJPEG and ImageIO, which both decode it. Lossy `.93` is written only with
a rate given, never from pixels coded lossily before, and records the method
ISO_15444_1, PS3.3 C.7.6.1.1.5.1 having no term for Part 2.

JPEG XL pixel data (PS3.5 8.2.15) decodes in pure Go, `compress/jpegxl`,
for frames in Modular mode: the container or a bare codestream, prefix
and ANS entropy coding, every predictor and transform (RCT, Palette, Squeeze),
extra channels, groups, progressive passes and patches. That is everything
libjxl writes for JPEG XL Lossless (`.110`). The decode is checked sample for sample against libjxl
0.13's `djxl` on files from `cjxl -d 0` at every effort, at 1, 8, 12 and 16
bits, gray, gray and alpha, RGB and RGBA; the samples of 23 such files are
committed as digests. Color comes out RGB and alpha is left out, as DICOM has
no place for it; with Pixel Representation 1 the Bits Stored bits are read as
two's complement, as PS3.5 allows.

Frames in VarDCT mode, which lossy `.112` uses and so does the pixel decode
of a recompressed JPEG (`.111`), decode too, with the frame pipeline still
images use: chroma from luma, adaptive LF smoothing, chroma upsampling,
Gaborish, the edge-preserving filter, 2x to 8x upsampling, photon noise, LF
frames, and the XYB and YCbCr color transforms. They are checked against
djxl's floating point output rounded to the image's depth on 20 committed
files from `cjxl` at distances 0.5 to 4, efforts 1 to 9, 8 and 16 bits, gray,
RGB, alpha, progressive, several groups, with and without filters, resampled,
lossy modular, with noise, and JPEG files recompressed: no sample differs by
more than one level at 8 bits or four at 16 (the largest measured difference
is one level in both), the difference float32 arithmetic in another order
explains; alpha matches exactly. A recompressed JPEG decodes to RGB, as the
JPEG XL decoder converts its YCbCr, so a data set that says `YBR_FULL_422` or
`YBR_FULL` says `RGB` once decompressed, and renders without a second
conversion.

JPEG XL Lossless (`.110`) is encoded in pure Go too (`jpegxl.EncodeLossless`,
`compress.EncodeJPEGXLLossless`, `Dataset.CompressJPEGXLLosslessInPlace`): a
bare codestream (no container) of one frame in Modular mode, not XYB, gray or
RGB at 1 to 16 bits per sample, 8 or 16 bits allocated. RGB is coded through
the YCoCg reversible color transform (RCT type 6) and stays RGB in the data
set, since every decoder undoes it; each sample is predicted with the clamped
gradient predictor, the residuals coded with prefix codes, a code for each
channel, and runs of a repeated value as LZ77 copies. A frame larger than
256 by 256 is coded group by group, so memory stays one group's residuals
however large the frame. The depth coded is Bits Stored, or Bits Allocated
when a sample uses the bits above it, and at least 9 bits for an unsigned
16-bit image, as for JPEG-LS. A signed image is coded as its samples' Bits
Stored bit patterns, which the decoder above, told Pixel Representation 1,
reads back as the signed values; a signed sample that does not fit in Bits
Stored is refused, since a decoder would read its upper bits as the sign.
Other channel counts and Bits Allocated are refused. A YBR_FULL image is
coded as its samples are, with no YCbCr transform in the frame, so it decodes
to the same samples and stays YBR_FULL; only a recompressed JPEG (`.111`)
decodes to RGB. *Verified:* libjxl
0.13's `djxl` decodes every generated test image (1x1, 3x5, 255x257,
300x700, 1024x1024 and more, gray at 1, 8, 12 and 16 bits, RGB at 8 and 16,
one group and many, more than one LF group) to exactly the samples given,
and CI runs that check. Sizes are those of JPEG-LS and of `cjxl -d 0 -e 1`,
within a few per cent either way: pydicom's `CT_small.dcm` codes to 13,878
bytes, JPEG-LS 14,146, `cjxl -e 1` 14,773 and `cjxl -e 7` 13,340.

JPEG XL (`.112`) is encoded in pure Go as well (`jpegxl.EncodeLossy`,
`compress.EncodeJPEGXL`, `Dataset.CompressJPEGXLInPlace`, `go-dicom compress
-syntax jpeg-xl-lossy -distance`): the same Modular frame as `.110`, each
residual quantized, a near-lossless DPCM and not cjxl's VarDCT or Squeeze. Its
one setting, the distance (0 to 25), is named after cjxl's but is not cjxl's
perceptual distance nor on its scale: it sets the quantization step, 3 at
distance 1 for 8 bits and growing with the bit depth, and below 0.5 nothing is
lost. A gray sample decodes to within half a step of its value and a color one
to within two steps; distance 1 keeps an 8-bit image above 45 dB PSNR. A signed
image is coded only losslessly, since an error on its two's complement bits
would carry a sample from one end of its range to the other. A coding that
loses sets Lossy Image Compression `01` and adds the ratio and the method
`ISO_18181_1`; pixel data coded lossily before is not coded again
(`ErrLossyNotAllowed`). `djxl` decodes what it writes to what this decoder
gives. On a send it is used only when `NetworkConfig.JPEGXLDistance` is set
(zero codes losslessly under `.112`), and a DICOMweb frame asked for as `.112`
at `dicomweb.FrameEncoding.JPEGXLDistance`, 1 by default. JPEG XL JPEG
Recompression (`.111`) is not written.

Every codestream feature is decoded: besides the above, splines, cropped,
blended and layered frames, animation (the first frame shown, as `djxl`
gives it, or any other through `jpegxl.DecodeWith`), the alpha-weighted
patch modes, Modular chroma subsampling, the PQ and HLG transfer functions,
primaries and white points other than sRGB's, and XYB images with an ICC
profile, of colorants and tone curves or of lookup tables. One XYB image is
refused rather than decoded wrongly: one whose ICC profile has no way into it
(lookup tables from the device to the PCS only). Floating point samples
decode in the codec (`jpegxl.DecodeFloat`), and are refused in Pixel Data,
which holds integers (PS3.5 8.1.1). A file using one of these is read,
stored, de-identified and sent as it is, to a peer that accepts its syntax;
rendering, reading the samples, redacting, and sending it over a context that
needs it decoded are refused by an error that is `dataset.ErrUndecodedSyntax`
to `errors.Is`, naming the syntax and the feature.

### 3.3 Extended negotiation

Supported in both directions: asynchronous operations window, SCP/SCU role
selection, user identity negotiation, and SOP Class Extended Negotiation. The
window defaults to one. As an SCP, the window agreed is at most
`SCPConfig.MaxOperationsPerformed`, and 1 for an SCP that performs one
operation at a time (the default). A C-STORE on a context whose role
selection was agreed without the requestor's SCU role is refused 0124H,
with or without an access policy.

As a C-GET SCP, this library sends its C-STORE sub-operations on any storage
context the requestor proposed and it accepted, whether or not the requestor
proposed SCP/SCU role selection for that class. PS3.7 D.3.3.4 allows treating
a requestor without role selection as SCU only, and some archives refuse such
a C-GET; viewers such as Horos propose none and expect the instances. Each
context is accepted in the first proposed transfer syntax this SCP supports.
A stored-bytes retrieval sends an instance on a context of exactly its own
syntax, or, with `RetrievePlan.Transcode`, re-encodes it into the syntax that
was accepted.

A request whose SOP class is not the abstract syntax of the presentation
context it was sent on is answered 0122H, SOP Class not supported, before its
data set is read, and the data set is then read past without being kept; the
association continues. A print management Meta SOP Class context and its
member classes, and the Unified Procedure Step classes among themselves, are
taken to fit, as PS3.4 Annexes H and CC use them.

`SCPConfig.NarrowAbstractSyntaxes` may narrow the abstract syntaxes accepted
for one caller after admission; the others are rejected with result 3,
abstract syntax not supported (PS3.8 9.3.3.2).

SOP Class Extended Negotiation (PS3.7 D.3.3.5): an SCU proposes sub-items in
`ExtendedNegotiation.SOPClassExtended`, and reads the acceptor's answer with
`Association.AgreedSOPClassExtended`; an answer for a class it did not propose
is ignored. An SCP answers through `SCPConfig.AnswerSOPClassExtended`, for
classes it accepts, and leaves every sub-item unanswered without it, which
agrees to none of the behaviors proposed. For Query/Retrieve,
`QueryExtendedNegotiation` holds the seven C-FIND fields of PS3.4 Tables C.5-1
and C.5-2 (relational queries, combined datetime, fuzzy semantic person name
matching, timezone adjustment, enhanced multi-frame conversion, empty value
and multiple value matching) and `RetrieveExtendedNegotiation` the two C-MOVE
and C-GET fields of Tables C.5-3 and C.5-4; a field a sub-item leaves out
reads as 0. `AnswerQueryRetrieveNegotiation` agrees to each behavior both
proposed and supported, and the outcome reaches the handler in the request's
`ExtendedNegotiation`. A panic while answering leaves that class unanswered.
`qrscp` agrees to relational queries, combined datetime matching, fuzzy
semantic matching of person names, timezone adjustment, Enhanced Multi-Frame
Image Conversion, empty value and multiple value matching
(`dcmstore.QueryNegotiation`), and to relational retrieval and Enhanced
Multi-Frame Image Conversion (`dcmstore.RetrieveNegotiation`).
Checked against pynetdicom 2.1.0 in both directions.

**Query/Retrieve View.** On an association that agreed Enhanced Multi-Frame
Image Conversion (byte 5 of the C-FIND field, Table C.5-1; byte 2 of the
C-MOVE and C-GET field, Table C.5-3), `dcmstore` answers a C-FIND, C-MOVE or
C-GET whose identifier names Query/Retrieve View (0008,0053) `CLASSIC` or
`ENHANCED` from the instances as `multiframe.ApplyView` presents them
(C.4.1.2.2.2, C.4.2.2.2.2, C.4.3.2.2.2): each patient's view made from every
instance of the patient (C.3.5), so the instances that refer to a converted
one are in it with their references updated; kept until the store changes,
so a C-FIND and the C-MOVE after it name the same instances; a patient none
of whose instances the view converts answered from the index alone. A view is
made only for the patients the identifier names by Patient ID or Study
Instance UID, or every patient when it names neither. It is made from the
instances' headers, their Pixel Data left in the files
(`multiframe.Options.WithoutPixelData`); a C-FIND reads no pixels, and the
pixels of an instance the view made are made from the full files it was made
from only when a C-MOVE or C-GET sends it. The work is bounded
(`Store.SetViewLimits`): one request reads the headers of at most 2000
instances (`DefaultViewInstances`) and 256 MiB of them
(`DefaultViewCacheBytes`, counted as `filereader.ReadOptions.MaxHeaderBytes`
counts a parsed tree), the views kept hold at most those 256 MiB, the oldest
dropped first, and the instances one conversion makes are kept while a
retrieval sends them only within that bound. A request past a bound is
refused, a C-FIND with A700 (Table C.4-1, "Refused: Out of resources") and a
C-MOVE or C-GET with A701 (Tables C.4-2 and C.4-3, "Refused: Out of resources
- Unable to calculate number of matches"), with the Error Comment "View too
large: name a Patient ID or Study Instance UID". Query/Retrieve View is
not a matching key and is not returned. A value other than `CLASSIC` or
`ENHANCED` is A900. Named on an association that did not agree, it is
ignored and the default view answers. An instance the view made is sent in
Explicit VR Little Endian. Checked against pynetdicom 2.1.0 proposing both
bytes: a Classic CT series is found as one Legacy Converted Enhanced CT image
and retrieved by C-GET, which pydicom reads as three frames; the image the
view sends has no error from dciodvfy. `findscu`, `movescu` and `getscu
-view classic|enhanced` propose the conversion for the Query/Retrieve models
and name the view only when it is agreed, failing otherwise (C.4.1.1.3.1);
`getscu -view enhanced` proposes the Legacy Converted Enhanced CT, MR and
PET classes with the SCP role. dcm4che 5.35.2 and DCMTK have no view
option, so pynetdicom is the only outside peer.
`matching.Options.CombinedDateTime` is for a handler that has agreed to
combined datetime matching.

---

## 4. Communication profiles

- **Physical media:** not applicable; this is a network and file library.
- **Transport:** TCP/IP. DICOM Upper Layer Protocol per PS3.8.
- **TLS:** `SCUConfig.TLS` puts an SCU's associations on TLS, `SCPConfig.TLS`
  an SCP's, and `-tls` does the same for every network command. A
  `TLSConfig.CAFile` makes each side authenticate the other: a server requires
  a client certificate issued by that CA, and a client verifies the server
  against it. The associations an SCP opens itself (C-MOVE sub-operations,
  storage commitment results, UPS event reports) use `SCPConfig.OutboundTLS`,
  plain TCP when it is unset, since a peer the SCP calls need not be reached
  the way the SCP is; its certificate must then allow client authentication.
  Verified against pynetdicom over TLS in both directions. Plain DICOM over TCP is neither authenticated nor encrypted, and
  checking a called AE title is a naming convention rather than authentication.
- **TLS profiles (PS3.15 Annex B):** `TLSConfig.Profile` (`-tls-profile` on
  every network command, and the HTTPS of `-web`) keeps the BCP 195 RFC 8996,
  9325 TLS Secure Transport Connection Profile (B.12,
  `TLSProfileBCP195RFC8996`) or the Modified one (B.13,
  `TLSProfileModifiedBCP195RFC8996`). Both: TLS 1.2 and 1.3, 1.3 preferred
  when the peer offers it, 1.0 and 1.1 refused (RFC 8996); in TLS 1.2 the
  cipher suites TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
  TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
  TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
  TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
  TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256 and
  TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256 only (RFC 9325 4.2; B.13's list); in
  TLS 1.3 TLS_AES_128_GCM_SHA256, TLS_AES_256_GCM_SHA384 and
  TLS_CHACHA20_POLY1305_SHA256; no renegotiation. B.13 adds ECDHE on
  P-256, P-384 and P-521 (X25519, of 255 bits, is left out: "the key length
  shall be 256 bits or more"), and refuses a certificate, its own when the
  configuration is built and the peer's in the handshake, whose RSA key is
  under 2048 bits, ECC key under 256 bits, or signature hash MD5 or SHA-1.
  Key exchange ECDHE; signatures ECDSA, RSASSA PKCS#1 v1.5 and RSASSA-PSS,
  as crypto/tls negotiates them. Key management: PEM certificate and key
  files (`CertFile`, `KeyFile`) and a PEM CA file (`CAFile`); a server with
  `CAFile` requires the client's certificate (mutual authentication, which
  both profiles have servers support). The default, with no profile,
  satisfies B.12's version and NULL rules ("Servers and clients shall
  support TLS 1.2 and may support TLS 1.3"; "shall not use NULL key
  exchange, cipher, or signature/hash protocols") with crypto/tls's suite
  list, which also has ECDHE suites with AES-CBC. Ports: the one configured
  (`SCPConfig.Port`, `-port`); 2762 is the registered dicom-tls port, and
  the DICOMweb HTTPS port is a separate one (`-web`), as both profiles
  require. A failed handshake or integrity check drops the connection, and
  the SCP reports it as `EVTTLSHandshakeFailed` with a `TLSHandshakeError`
  whose `Check` is the provider reason: `not-tls`, `no-client-certificate`,
  `unknown-authority`, `certificate-invalid`, `peer-alert`, `protocol` (a
  version or cipher suite the profile refuses), `connection`. Checked with
  OpenSSL 3 `s_client` (`-tls1_1` and a CBC suite refused, `-tls1_2` and
  `-tls1_3` accepted) and DCMTK 3.6.9 `echoscu +pm` and `+pg` against
  `echoscp -tls-profile modified-bcp195-rfc8996`, our `echoscu` with that
  profile against DCMTK `storescp +pm`, and DCMTK's retired AES profile
  (`+pa`) refused. Not offered, as crypto/tls lacks them: the CCM and CCM_8
  suites B.13 lists as required of a server (TLS 1.2 and TLS 1.3), Camellia
  and DHE. The retired profiles (B.1, B.3, B.9, B.10, B.11) are not offered.
  testssl.sh 3.2.5 against `storescp -tls`: under either profile only TLS
  1.2 and 1.3 and AEAD suites with forward secrecy are offered (no CBC);
  under B.13 the groups are P-256, P-384 and P-521 only, with no X25519 or
  hybrid key exchange, and an RSA certificate signs with RSA-PSS SHA-384 or
  SHA-512. Without a profile the server keeps Go's default set, which still
  offers the CBC suites of TLS 1.2 (testssl.sh flags them for LUCKY13); a
  deployment that wants neither should choose a profile.

### 4.1 DICOMweb

The `dicomweb` package and the `qido`, `wado` and `stow` commands are a user
agent for the HTTP services of PS3.18. `dicomweb.Server`, and `qrscp -web`
over its store, are an origin server for the same three services and for
WADO-URI; see below.

| Service | Supported | Not supported |
|---------|-----------|---------------|
| QIDO-RS | Search for studies, series and instances, with matching, `includefield`, `limit`, `offset` and `fuzzymatching`; results as DICOM JSON, or as DICOM XML (`EncodingXML`, PS3.19 A.1) | |
| WADO-RS | Study, series and instance as `application/dicom` in `multipart/related`, in a named transfer syntax or as stored; metadata as DICOM JSON. Each buffered call has a streaming twin that hands each item over as it arrives under a bound for one item (`RetrieveEach`, `RetrieveStream`, `RetrieveMetadataEach`, `RetrieveFramesStream`, `RetrieveBulkDataStream`, `RetrieveRenderedStream`), each checked part for part against its buffered call. Frames (`Client.RetrieveFrames`, `…/frames/{list}`) as `application/octet-stream`, uncompressed by default or as stored with `transfer-syntax=*`, or a compressed type with its transfer syntax, a part a frame and the count checked. Rendered study, series, instance and frames (`RetrieveRendered`) and thumbnails (`RetrieveThumbnail`) as `image/jpeg`, `image/png` or another type, with `quality`, `window`, `viewport`, `iccprofile` and `annotation`. Bulk data by BulkDataURI, absolute or relative (`RetrieveBulkData`), and metadata with every BulkDataURI fetched into its element, in sequences too (`RetrieveMetadataWithBulkData`), the values together held to the response limit. Checked byte for byte against dicomweb-client 0.61.2 on nine pydicom files | A BulkDataURI on another scheme, host or port than the service, refused before any request so the client's credentials go nowhere else; bulk data fetched compressed |
| STOW-RS | `application/dicom` parts, to the service or into a study; the response's stored and failed instances, with their reasons. `Client.Store` builds the body in memory; `Client.StoreStream` writes it through a pipe as it reads each instance from a reader (`Client.StoreDatasetsStream` encodes each data set into it as it goes: 1,000 of 1 MB with the heap near 20 MiB), a part for each and no Content-Length (chunked), so memory does not grow with the study: 2,000 instances of 1 MB are sent with the heap under 16 MiB. An error from a reader ends the body without its closing boundary, so the server never takes it for a whole request. `Client.StoreMetadata`: metadata and separate bulk data (PS3.18 10.5.1.4), the metadata as one DICOM JSON array or a Native DICOM Model document an instance, all of it before any bulk data (8.6.1.2), each bulk part with its BulkDataURI as Content-Location and its own type and transfer-syntax parameter | |
| Retrieve Capabilities (PS3.18 8.9) | `Client.Capabilities` sends OPTIONS to the service's base URL asking for `application/vnd.sun.wadl+xml` and reads the WADL document (`dicomweb.ParseCapabilities`): its base, and with `Methods`/`Supports` the methods of the resource at a path, a `{template}` segment standing for any one segment and a literal preferred to it. The document is kept as sent. | The JSON form (Annex G) is not asked for. |
| WADO-URI (PS3.18 9) | `Client.RetrieveWADOURI` sends `requestType=WADO` with the study, series and object UIDs and any of `contentType`, `charset`, `anonymize`, `transferSyntax`, `annotation`, `frameNumber`, `rows`, `columns`, `region`, `windowCenter`, `windowWidth`, `imageQuality`, `presentationSeriesUID`, `presentationUID` (`WADOURIRequest`), to the service's base URI or one given (`/wado`); Accept is the contentType, or `*/*`; the body is returned to be read as it arrives, under the response bound | |
| UPS-RS, the Worklist Service (PS3.18 11) | `CreateWorkitem`, `RetrieveWorkitem`, `UpdateWorkitem`, `ChangeWorkitemState`, `RequestWorkitemCancellation`, `SearchForWorkitems`, `SubscribeToWorkitems` (with Deletion Lock, and the filter of the Filtered Worklist), `UnsubscribeFromWorkitems`, `SuspendWorklistSubscription`; payloads in DICOM JSON, or with `EncodingXML` as `multipart/related; type="application/dicom+xml"`. `WorkitemResult` gives the status, the Warning texts, Location and Content-Location. A Change State success is taken as 200 with or without a Status Report (11.7.3.1 and 11.7.3.3 differ). `OpenEventChannel` opens the notification connection (8.10.4) over `ws` or `wss` with the client's headers and TLS, at the service's `/subscribers/{aet}`, and `OpenEventChannelAt` at the URL a Subscribe answered with (Content-Location), for a server that serves it elsewhere (dcm4chee-arc: `…/ws/subscribers/{aet}` beside `…/rs`); `EventChannel.Next` reads each event as a `network.UPSEvent` (`ParseUPSEvent`), and answers pings. `upsscu -web URL` does every upsscu action over UPS-RS, `-watch` through the event channel. Checked against dcm4chee-arc 5.36.0 (in its containers, started by `scripts/tools/dcm4chee-arc.sh`, in the interop CI job): Create, Retrieve, Search, Subscribe, the notification connection, a claim and its IN PROGRESS State Report, Cancel and Unsubscribe; dcm4chee-arc assigns a Workitem UID of its own in place of the `?{workitem}` one (11.4.1.1), so its Location is read | |
| Storage Commitment (PS3.18 13) | `RequestStorageCommitment` (Referenced SOP Sequence) and `SendCommitmentRequest` with any request module (`BuildStudyCommitmentRequest` for the Referenced Study Sequence); `CheckStorageCommitment`. `CommitmentResult` is 200 with the result or 202 with Retry-After; `ParseCommitmentResult` reads either form of Table J.2-1 into one list of committed and one of failed instances | |
| Modality Scheduled and Performed Procedure Steps (PS3.18 14, 15) | `SearchForScheduledProcedureSteps`, a key in the step's sequence named through it (`ScheduledProcedureStepSequence.Modality`); `CreatePerformedProcedureStep`, `UpdatePerformedProcedureStep` (`?update`), `RetrievePerformedProcedureStep` with `includefield` | |

As an origin server (`dicomweb.NewServer`, `qrscp -web`):

| Service | Supported | Not supported |
|---------|-----------|---------------|
| QIDO-RS | `/studies`, `/series`, `/instances` and the same within a study or a series. Matching is the archive's own (section 2.7), so a search matches what a C-FIND does: single value, wildcard, range, list of UID, and `Sequence.Attribute` for an attribute inside a sequence. `includefield`, `limit`, `offset`. Results as DICOM JSON in UTF-8, each with the attributes of PS3.18 10.6.3.3 the archive holds a value for; 200 and an empty list when nothing matches (PS3.18 10.6.3, CP-2473; an empty multipart body for XML). At most 10,000 results a search (`WithMaxSearchResults`), with the Warning of PS3.18 8.3.4.4 when there were more; the client asks for the rest with `offset`. DICOM XML as `multipart/related; type="application/dicom+xml"` when asked for, for searches and metadata. `fuzzymatching=true` matches person names as section 2.7 says |  `includefield=all` asks the archive for every attribute of the levels returned, so the answer is bounded by what the archive indexes |
| WADO-RS | Study, series and instance as `multipart/related; type="application/dicom"`. `transfer-syntax=*`, or a request that accepts anything: each instance as the archive holds it, byte for byte. No transfer syntax named: Explicit VR Little Endian, an instance held compressed being decoded for it. Any other syntax, chosen per instance with `dicomweb.ChooseInstances`: an instance already in it as stored; otherwise a native syntax, or RLE, JPEG-LS Lossless, JPEG 2000 Lossless, JPEG 2000 Part 2 Lossless, HTJ2K Lossless or RPCL, JPEG Lossless (Process 14 or SV1), JPEG XL Lossless or Deflated Image Frame Compression, transcoded losslessly (`Dataset.Transcode`); a lossy syntax only to instances already in it, since coding an instance lossily makes a new instance and the server gives no new SOP Instance UID, and pixels held lossy are not coded into another compressed syntax; an instance that cannot be given is left out, 206 when some are sent and 406 when none is, with the reason. One instance as `application/dicom`: the file itself. `/metadata` as DICOM JSON. Frames, `…/frames/{list}`: one part a frame, in the order asked; by default, or for `application/octet-stream`, uncompressed in Explicit VR Little Endian, a compressed frame decoded for it; for `application/octet-stream; transfer-syntax=*`, or the frame's own type (`image/jpeg`, `image/jls`, `image/jp2`, `image/jpx`, `image/jphc`, `image/jxl`, `image/dicom-rle`, `image/x-dicom-rle` accepted for it), as stored. A frame or instance in JPEG XL whose pixels are not decoded here (floating point samples, an XYB image whose ICC profile has no way into it), asked for decoded, encoded or rendered: 406. A video's frames, asked for as anything but the video's own media type, are its decoded frames (§8.6), a frame that does not decode 406 before any part, naming the nearest frames that do. Each frame read from the file by its position, through the Extended or Basic Offset Table, a frame over several fragments joined. Frames of Float and Double Float Pixel Data, their floats little endian. A frame of a 1-bit image that starts inside a byte (frames are packed with no padding between them, PS3.5 8.1.1) sent as a 1-bit frame on its own is laid out: from the lowest bit of its first byte, zero bits after its last. A frame number not in the image: 404; a list that is not frame numbers counted from 1: 400; a compressed type or syntax the frame is not held in: the frame encoded into it (PS3.18 8.7.3.3.2), into RLE Lossless, JPEG-LS Lossless or Near-Lossless, JPEG Lossless (Process 14 or SV1), JPEG Baseline or Extended, JPEG 2000 Lossless or lossy, JPEG 2000 Part 2 Lossless or lossy, HTJ2K Lossless, Lossless RPCL or lossy, or JPEG XL Lossless or lossy (`.112`, at `FrameEncoding.JPEGXLDistance`, 1 by default); a type named alone is its lossless default of Table 8.7.3-5 (`image/jpeg` JPEG Lossless SV1, `image/jls` JPEG-LS Lossless, `image/jp2` JPEG 2000 Lossless, `image/jpx` JPEG 2000 Part 2 Lossless, `image/jphc` HTJ2K Lossless, `image/jxl` JPEG XL Lossless, `image/dicom-rle` RLE), and a lossy syntax is used only when named, at what `dicomweb.WithFrameEncoding` sets (JPEG quality 90, JPEG-LS NEAR 2, JPEG 2000 and HTJ2K at 10:1 by default); 406 with the reason for JPEG XL JPEG Recompression (`.111`, which is not encoded), an image the coder does not take, and a frame held lossy, which is not coded again. Bulk data, `…/instances/{instance}/bulkdata/{tag}[/{item}/{tag}…]`: each value metadata leaves out (binary values over 1 KiB, Pixel Data at any length), read from the file by its position, as `application/octet-stream` in little endian; Pixel Data as its frames are sent, every frame in one part when uncompressed. `/metadata` gives a `BulkDataURI` for each, inside sequences too. The bulk data of a study, a series or an instance, `…/bulkdata` (PS3.18 Table 10.4.1.5-1): every value metadata names, a part each with its `BulkDataURI` as `Content-Location`, instance by instance in the archive's order; Pixel Data uncompressed in one part, or, for `transfer-syntax=*`, compressed frames as stored, a part a frame at its frame resource; only `multipart/related; type="application/octet-stream"` (406 otherwise), 204 when there is no bulk value. Rendered, `…/instances/{instance}/rendered` and `…/frames/{list}/rendered`, and thumbnails of an instance, frames, a series and a study (the first instance with an image, its first frame): `image/jpeg` (the default) or `image/png`, one picture bare, several in `multipart/related`; `window=center,width,function`, `viewport=vw,vh[,sx,sy,sw,sh]` and `quality` applied; a thumbnail fitted to 128 pixels when no viewport is given. A frame whose pixels are not square (`Dataset.PixelAspect`: Pixel Measures, Pixel Spacing, Imager or Nominal Scanned Pixel Spacing, else Pixel Aspect Ratio, PS3.3 C.7.6.3.1.7) is stretched along its longer side until they are, after the viewport's region, which is in the frame's own pixels, is cut and before the picture is fitted, as dcmtk's dcm2img draws it. `iccprofile=yes`: the instance's own ICC profile embedded, the pixels unchanged (PS3.3 C.11.15), with `Warning: 299` when it has none or the picture cannot carry it; no `iccprofile`, or `no`: none. `iccprofile=srgb`, `adobergb`, `rommrgb` or `displayp3`: the pixels converted from the instance's profile (from sRGB when it has none) and that space's profile embedded, gray for a grayscale picture; a profile that cannot be applied (a device link, an abstract or named color profile, malformed): 400 with the reason. The instance's overlay planes are drawn in white over the picture unless `WithRenderedOverlays(false)`. `annotation=patient,technique`: that text burned into the picture, the layout the server's (PS3.18 8.3.5.1.1), a keyword `WithRenderedAnnotation` does not allow (patient, by default) left out with `Warning: 299`, and `Warning: 299` for what could not be drawn (a picture under 64 pixels on a side, lines that do not fit, characters the font lacks). Float and Double Float Pixel Data is drawn as grayscale: with no `window`, over the range its Real World Value Mapping declares when every frame has the same one, else the range of its values, the same for every frame. A video's frames are its decoded frames. A presentation state's rendered resource (8.3.5.1) is every frame of every image it refers to with the state applied, in the order of its references and their frames unless they carry the keys 8.3.5.1 orders by; `viewport=vw,vh` alone, since its Displayed Area is the region; `window`, a viewport region or a frame list with a state: 400. A Blending or Advanced Blending state is drawn on the images it is drawn on (§8.11), 501 when the server does not hold a series or registration it names, 500 when the archive fails while it reads them; a Planar MPR state: 501. Its thumbnail is the first of those pictures. A study or a series rendered whole (10.4.1.1.3): every frame of every instance, ordered as 8.3.5.1 orders frames: by Dimension Index Values, then Image Position (Patient) along the normal, then Image Position (Volume), each key used only when every frame has it, then in the archive's order; a video as its stream when the request accepts its type, else its first frame; an encapsulated document as itself; a structured report as text through `WithRenderText`; any other instance left out and counted in a `Warning: 299`; nothing to render: 406. One of more parts than `WithRenderLimit` allows (10,000 frames and 2 GiB by default) is 413 before the first part, and a response is broken off past the bytes, or when the client goes away; a rendered instance, or a WADO-URI multi-frame picture, of more frames than the bound is 413 too. Refused: a malformed parameter, a flipped viewport region: 400; another media type: 406; an instance with no Pixel Data that is not a presentation state: 501. With no `window` and none in the image, a frame is drawn over the range its Bits Stored can hold through its rescale, the identity VOI LUT of PS3.3 C.11.2.1.2.2, the same for every frame (Orthanc 1.13 stretches each frame to its own values); an image whose values fill little of that range, such as 32-bit RT Dose, comes out dark, and `window` draws it otherwise | Frames sent outside a multipart body. |
| STOW-RS | `application/dicom` parts in `multipart/related`, to `/studies` or into a study. Each instance kept or refused on its own: 200 when all were kept, 202 when some were, 409 when none was, with Referenced SOP Sequence and Failed SOP Sequence in the answer; 400 with the reason when no part could be read as an instance, or as metadata naming one, for what it held (bad syntax, PS3.18 Table 10.5.3-1) rather than for a bound of the server. Failure reasons: A900H for an instance sent into a study it is not of, C000H for metadata and bulk data that do not make an instance, 0110H when the archive could not keep it, A700H for a part the server holds whole (a Part 10 file to a backend that does not stream, any part of metadata and bulk data) larger than `WithMaxPartBytes`, 1 GiB by default, the other parts read on. A compressed instance is kept in the syntax it came in. A request is bounded (4 GiB unless set), 413 beyond. The cause of every 500 and of every instance not kept is logged at error level, to `WithLogger`'s logger or else the one the request's context carries (`config.Logger` by default), never with the query string. Over a backend that streams (`dicomweb.StreamBackend`; `dcmstore.Store` is one), each part is read only as far as its SOP Class, SOP Instance, Study and Series Instance UIDs (64 MiB at most unless set; a part whose UIDs lie past it is refused unlisted), refused A900H there when of another study, and handed to the archive byte for byte as it arrives: three instances of 128 MiB are stored with the heap under 64 MiB, and `dcmstore` spools each to disk and renames it into place Metadata and separate bulk data (PS3.18 10.5.1.4), `type=` `application/dicom+json`, `application/dicom+xml`, `application/octet-stream` or a compressed bulk data type (Table 10.5.4-1): DICOM JSON (an array, or one object) and Native DICOM Model parts (one instance each), every value they hold by BulkDataURI taken from the part whose Content-Location resolves to the same URI (8.6.1.2, RFC 3986 5.1). Uncompressed values from `application/octet-stream`, parts under one URI joined; an Encapsulated Document from a part in its document's type; Group 0002 in the metadata dropped and File Meta Information made for the syntax. Compressed pixel data a part a frame (a video one part) in the types of Table 8.7.3-5 (also `image/jph` of Table 10.5.2-1 and `image/x-dicom-rle`, `image/x-jls`), encapsulated a fragment a frame as it came, a JP2 file's codestream taken out of it (PS3.5 A.4.4); its syntax the part's `transfer-syntax` parameter, else the one its stream is read to be in (`compress.DescribeFrame`: the JPEG process of its SOF and predictor, JPEG-LS NEAR, JPEG 2000 Part 1 or 2, HT, and the 9-7 wavelet, JPEG XL lossless only when it decodes losslessly here), else the type's default; the Image Pixel Description read from the first frame for any attribute the metadata leaves out (10.5.2), every frame held to it and to what the metadata gives, Number of Frames given or checked. `image/png` and `image/gif` made native pixels (Table 10.5.2-1 Transform): a palette made RGB, transparency dropped with a transparent pixel black, an animated GIF's frames drawn whole, at most 2^28 pixels an instance read from headers before decoding; the Palette Color Lookup Table (PS3.3 Table C.7-22a) removed, and on an RGB image Pixel Padding Value and Pixel Padding Range Limit too. Pixel Padding Value is not written for a transparent pixel made black (10.5.2 suggests it): a picture with transparency is made RGB, and PS3.3 C.7.5.1.1.2 gives a padding value only to MONOCHROME1, MONOCHROME2 and PALETTE COLOR. Whatever the metadata gave that the server replaced or removed is kept in an item of the Original Attributes Sequence (0400,0561), after any already there (10.5.2, PS3.3 C.12.1.1.9): Modified Attributes Sequence with the given values, Attribute Modification DateTime, Modifying System (the implementation version name), Source of Previous Values empty, and Reason for the Attribute Modification `COERCE` for the picture transform and `CORRECT` for a corrected Lossy Image Compression; metadata the server writes as given has no item. Pixel data kept in a syntax that may be lossy (`uid.TransferSyntaxFacts.LossyMethod`) is marked as PS3.3 C.7.6.1.1.5 has it, unless its stream says it is lossless (a reversible JPEG 2000 codestream sent as .91): Lossy Image Compression (0028,2110) absent becomes `01`, with Lossy Image Compression Method (0028,2114) the syntax's Defined Term of C.7.6.1.1.5.1 when the metadata gives none; `00` is corrected to `01` and recorded; `01` is kept; no Lossy Image Compression Ratio is written. Bits Allocated read from a stream is 8, 16 or 32, the least that holds its precision; a precision above 32 is refused C000H. Failure reason C000H for an instance whose bulk data is missing, of a type its element cannot hold, or does not fit its metadata. Bulk data waits for the end of the request in temporary files (`os.TempDir`), each part read back only when an instance that references it is put together, so memory holds one instance's values at a time; a part nothing references is never read back, and all are removed when the request is answered. Checked against dcm4che 5.35.2 `stowrs` sending a JPEG (with and without `--pixel-header`), a PNG and a PDF in JSON and XML | The Image Pixel Description of a video is not read from its stream: its metadata must give it (C000H otherwise). `application/octet-stream; transfer-syntax=1.2.840.10008.1.2.1.98` is taken as native. A Native DICOM Model BulkData named by uuid alone is not matched. A part that is not a DICOM file, or metadata naming no instance, has no UID to be listed under, and shows in the status alone |
| Retrieve Capabilities (PS3.18 8.9) | OPTIONS on the base URI, and on any resource under it, answers 200 with a Capabilities Description of that resource and every resource under it (Annex H): one `application` element, one `resources` element whose `base` is the service's URL, and a `resource` for the target with its methods, each with its query parameters (a search's as B.26 lists them: `limit`, `offset`, `includefield`, the matching options and each attribute returned by default, by keyword and by tag), request and response media types and statuses. The resources are Table H-1's that the server answers: the studies tree (store, retrieve, metadata, rendered, thumbnail, bulk data, frames), the three search resources, the Non-Patient Instance categories (store; search and retrieve only when the archive is a `NonPatientBackend`), and the URI service on the base. `application/vnd.sun.wadl+xml` by default and for `*/*`, `application/json` in the JSON form of Annex G (attributes `@name`, unique elements objects, repeatable ones and `doc` arrays) when Accept asks for it, any other type 406 (8.9.4); an unknown resource 404. An ETag, and 304 for an If-None-Match naming it (8.9.3.1). The response's Allow header, and the Allow of every 405, is the resource's methods from the same table plus OPTIONS; a test sends every method of every resource to the server, so what is described is what is served. | The document is not checked against the WADL schema (no validator offline); it parses as XML and the client reads it back. Table H-1 names two categories `defined-procedure-protocol` and `hanging-protocol`, in the singular; the server describes them by the plural names it serves, Table 12.1.1-1's. MPR, 3D and pixeldata are not served and not described. |
| WADO-URI (PS3.18 9) | Answered on the server's base URI when `requestType` is given (9.1.1), and at a path of its own through `Server.WADOURI` (`qrscp -web`: `/wado`). Bad requests are 400 as chapter 9 lists them (`dicomweb.ParseWADOURI`): requestType absent or not `WADO`, a study, series or object UID absent or not a UID, any parameter given twice, a `contentType` with a `transfer-syntax` or `charset` parameter or naming `application/dicom` beside a rendered type (9.1.2.2.1), `anonymize` other than `yes`, `transferSyntax` not a UID, `frameNumber`, `rows` or `columns` not a positive integer (or past the instance's frames, 9.5.2.1, or a single-frame instance), `region` not four fractions with xmin < xmax and ymin < ymax, one of `windowCenter`/`windowWidth` alone or not decimal or with a presentation state or with `application/dicom` (9.5.1.2.6), one of the presentation UIDs alone, `imageQuality` outside 1 to 100, an empty or non-keyword `annotation`. An instance not held: 404. `contentType=application/dicom` (Retrieve DICOM Instance, 9.4): the file in the syntax `transferSyntax` names, else in Explicit VR Little Endian, the default of 9.4.2.4; with no `transferSyntax`, an instance held lossy or in a syntax not decoded here is sent as stored (8.7.3.5.2); a syntax that is not one, or one the instance cannot be given in losslessly, 406; the response's type is `application/dicom` with no parameter (9.1.3) and a Content-Location. `anonymize=yes` (9.4.2.3): package `anonymize`'s Basic Profile with a UID map of its own for each request, so the SOP Instance UID is new each time, and the comment and application segments of JPEG-family fragments removed; an image whose Burned In Annotation is not `NO` is refused 406, as the Clean Pixel Data Option cannot be met; an instance whose Patient Identity Removed is `YES` is sent as it is. A rendered type (Retrieve Rendered Instance, 9.5), chosen from `contentType`, else Accept, by the instance's Resource Category (Table 8.7.2-1) as Table 8.7.4-1's URI column lists: a single frame (or the frame `frameNumber` names) `image/jpeg`, the default, `image/png` or `image/gif`; several frames `image/gif`, every frame (2^28 pixels at most); a structured report `text/html`, the default, or `text/plain`, in UTF-8, through `sr.RenderHTML` and `sr.RenderText` (a `charset` without UTF-8: 406); an encapsulated document as itself in its MIME Type of Encapsulated Document, its padding byte removed. `windowCenter`/`windowWidth` linear; a presentation state (`presentationSeriesUID`, `presentationUID`, in the image's study) drawn by `pstate.Render`; then `region` as fractions of that picture (9.5.2.4), then `rows`/`columns` as a box the picture is made as large as fits, one alone the other in proportion (9.5.2.5); `imageQuality` the JPEG quality. A frame drawn without a presentation state is first made of square pixels, as on the rendered resources; a presentation state's Displayed Area gives its own aspect. `annotation=patient,technique`: that text burned into the picture as on the rendered resources, patient only when `WithRenderedAnnotation` allows it, and any other value ignored with `Warning: 299 {host}: The following annotation values are not supported: ...` (8.3.5.1.1); overlay planes drawn as on the rendered resources; `imageAnnotation`, Table 9.5.1-1's name for it, is read too. Checked against pydicom over HTTP: a JPEG-LS file whose syntax and pixels it reads, a windowed PNG within 1 level of its `apply_windowing`, and an anonymized file with no Patient Name and a new SOP Instance UID | `anonymize` with a rendered type (400: it is a parameter of Retrieve DICOM Instance, and a picture is not de-identified here). `frameNumber` is accepted beside a presentation state, which 9.5.1.2.7 does not list. Video, `text/xml`, `image/jp2`, `image/jph` and `image/jxl` are not rendered (406). A request with no Accept header is taken as `*/*` (9.3). |
| Non-Patient Instance (PS3.18 12) | Search, retrieve and store by resource category of Table 12.1.1-1 at `/{npi-name}` and `/{npi-name}/{uid}`, answered from the store (`dcmstore.Store.QueryNonPatient`): each instance read and matched whole, so any attribute is a key, sequences included. Retrieve as `application/dicom`, DICOM JSON (the default) or DICOM XML. An instance of another category is not found | A backend that does not implement `NonPatientBackend`: 404 |
| UPS-RS, the Worklist Service (PS3.18 11) | `dicomweb.NewWorklist` over a `network.UPSService`, mounted with `WithWorklist` or served alone: the same store, rules and subscriptions as the DIMSE UPS SCP (section 8.5), so a Workitem created over one is claimed over the other. Create (`?{workitem}`, or the payload's SOP Instance UID; 201 and Location), Retrieve (without the Transaction UID), Update (`?{transaction}`), Change State (`PUT …/state`; success 200 with no payload, 11.7.3.3), Request Cancellation (202), Search (matching, `includefield`, `limit`, `offset`; 413 past `MaxSearchResults`), Subscribe (201, Content-Location the `ws`/`wss` URL of the connection), Unsubscribe, Suspend Global Subscription, and the Open Notification Connection (8.10.4) as a WebSocket at `/subscribers/{AE}`. The query forms are the bare UIDs of the text (`/workitems?1.2.3`), and `requester=` names the Requesting AE (11.7.1.2). Every DIMSE status is answered through one table, cited row by row to Tables 11.4.3-1 to 11.12.3-1, with the Warning texts the chapter fixes (`Warning: 299 {host}: "…"`); an unlisted warning is the transaction's success and an unlisted failure 500. JSON, and XML as `multipart/related; type="application/dicom+xml"` of one part, in requests and answers (Table 11.1.3-1). Events (8.10.5) are DICOM JSON text frames with Affected SOP Class (UPS Push: 11.13 sends them "as described in" PS3.4 CC.2.4.3, which names Push; the example in 11.13 shows the UPS Event class), Message ID, Affected SOP Instance and Event Type ID in group 0000. `network.UPSNotifiers{worklist, scp}` delivers to an AE with an open connection over it and to any other by N-EVENT-REPORT. `upsscp` serves one store over DIMSE and, with `-web`, UPS-RS, behind `-web-token` (the WebSocket upgrade included) and an Origin check (`-web-origin`). Checked against Python's requests and websockets as the user agent, and against pynetdicom on the same store in both directions | The SCP Status Change event (event type 4) goes over the WebSocket like the others (section 8.5). The chapter's standard errata (missing warn-codes in 11.8.3.2, no status for a per-AE bound) are answered as recorded in the source: 299 for every Warning, 403 for a bound. A browser cannot send a bearer token on a WebSocket upgrade, and no `access_token` query is read |
| Storage Commitment (PS3.18 13) | `dicomweb.NewCommitments` over a `network.StorageCommitmentProvider`, the one that answers N-ACTION (`dcmstore.Handler`; `qrscp -web` answers it from its store), mounted with `WithCommitments`. Commit (`POST /commitment-requests/{TransactionUID}`): the Referenced SOP Sequence read as the N-ACTION's, or the Referenced Study Sequence flattened, both at once allowed, each instance once; 200 with the Storage Commitment Response Module in the form the request named each instance in (the Study Sequences regrouped by study, series and SOP class), every instance committed or failed, one the provider left out failed with 0110H (13.4.3.3), and no Transaction UID (13.4.1.1); 202, with Retry-After when `CommitmentOptions.RetryAfter` is set, for a result the provider defers, which `Commitments.Complete` later gives; 409 for a Transaction UID in use or remembered; 503 when the provider fails. Check Commit Result (`GET`): 200, 202, 404 for a Transaction UID never seen or forgotten, 410 for a result no longer kept. **A result is kept for `CommitmentOptions.Retention`, 24 hours by default, after it is decided (a commitment not decided is waited for as long), and at most `MaxResults`, 10,000 by default; past that the oldest decided result is dropped, and a new request when none is decided is 503 (13.2).** The Transaction UIDs of dropped results are remembered, as many again, for 410 and 409. `application/dicom+json` (the default), `application/dicom+xml`, and either as `multipart/related`, in requests and answers (Table 13.1.3-1); a payload is bounded at 16 MiB (413). The commitment itself is the provider's: `dcmstore` commits an instance it holds with the SOP Class asked, for as long as it holds it | No implementation of chapter 13 was found to check against; the payloads are checked against pydicom's DICOM JSON |
| Modality Scheduled Procedure Steps (PS3.18 14) | `WithScheduledProcedureSteps` over a `network.WorklistStreamer` (`network.WorklistFunc` for an `OnWorklist` function): Search (`GET /modality-scheduled-procedure-steps`) made into the C-FIND identifier a modality sends (PS3.4 K.6.1), with no Query/Retrieve Level, every attribute of Table K.6-1 of Return Key Type 1, 2, 1C or 2C asked for (the step's own inside the Scheduled Procedure Step Sequence), and the matching keys, `includefield`, `offset` and `limit`; 200 with an empty list for no match; 413 past the bound (10,000 by default), the source stopped there rather than held in memory; 503 for A700H or a source that fails, 400 for any other failure; FF01H (an optional key not supported) and `fuzzymatching` answered with `Warning: 299`. `wlmscp -web` serves its directory this way. Checked against pydicom and requests | |
| Modality Performed Procedure Steps (PS3.18 15) | `WithPerformedProcedureSteps` over a `network.MPPSHandler`, the one an MPPS SCP serves, so a step created over HTTP is set over DIMSE and the other way: Create (`POST …/{mppsUID}`, 201, 409 for a UID in use, 400 for a payload the N-CREATE refuses), Update (`?update`, 200, 404 for a step not held, 409 for one COMPLETED or DISCONTINUED, F.7.2.2.2), Retrieve (200 with the step or the fields `includefield` names, 404). A success has no payload; a warning is `Warning: 299` naming the DICOM status. Checked against pynetdicom (N-SET on a step created over HTTP) and requests | 410 is never answered: the store has no deletion |

What a request accepts is read from its `accept` query parameter when it has one (PS3.18 8.3.3.1), else from its Accept header, ranked by q and then by specificity (RFC 9110 12.5.1); a media range with q=0 is never sent, and each instance is sent in the first form it fits. A store or a search may be sent and answered as DICOM XML (`application/dicom+xml`, PS3.19 A.1); the STOW-RS response to an XML store is one XML document.

`qrscp -web` serves under `/dicom-web`, and WADO-URI at `/wado`. A port alone listens on this machine
only. An address other machines can reach is refused without `-web-token` (or
`DICOMWEB_TOKEN`), which every request must then carry as a bearer token.
Under `-tls` the service is HTTPS with the same certificate, and asks for a
client certificate when `-tls-ca` is given. Checked in
`scripts/check/interop.sh`: files stored by pynetdicom over DIMSE are searched
for over HTTP by a client that is not this library, and the answers held
against pydicom's reading of the files, a C-FIND on the same archive, and
Orthanc holding the same files. Frames are checked the same way: every file
of pydicom's corpus with pixel data is stored, and each of its frames is the
bytes pydicom divides out of the file and the bytes Orthanc sends, except
32-bit big endian, which Orthanc 1.13 reverses in two-byte words. Float and Double Float images, little and big endian, and a packed 1-bit image, written by pydicom, have each frame equal to pydicom's `pixel_array`; Orthanc 1.13 refuses all three (400). A frame encoded on request is decoded by pylibjpeg (libjpeg, OpenJPEG) or pydicom: seven corpus images in every syntax, lossless ones to the stored pixels, JPEG-LS near-lossless within 2, JPEG and lossy JPEG 2000 at 38 dB or better.

`RetrieveMetadata`
keeps an element held by URI empty; `RetrieveMetadataWithBulkData` fetches it
from the service's host, the values together bounded as one response.

The notification connection is a WebSocket (RFC 6455) of this module's
own (`internal/websocket`), server and client: a client frame not masked is
closed 1002 and a server frame is never masked; fragments, ping and pong and
the closing handshake; text checked as UTF-8 (1007) when the message is
whole; a message past its bound (1 MiB by default, 4 KiB on the event
channel, which reads nothing but control frames) closed 1009; an idle
connection closed after five minutes, a quiet one pinged every 30 seconds.
Origin is checked against `WorklistOptions.OriginAllowed` (by default no
Origin, or the host asked). Each AE holds at most `MaxConnectionsPerAE`
connections (4) and `network.UPSService.MaxSubscriptionsPerAE`
subscriptions (1024; past it 0213H over DIMSE, 403 over UPS-RS); a
connection queues at most `MaxQueuedEvents` events (256), and a subscriber
that falls that far behind is closed 1008 rather than let memory grow.
Against the Autobahn test suite's fuzzing client (cases 1 to 13, 504): 281
OK, 4 non-strict (6.4.1 to 6.4.4: invalid UTF-8 is found at the message's
end, not within the fragment), 3 informational, 0 failed; 12.* and 13.*
(216) unimplemented, since permessage-deflate is not offered.

Authentication is whatever header the caller supplies: a bearer token, Basic
credentials, or another. TLS is the HTTP client's, with the system roots
unless a CA is given. A response is read up to a bound, 4 GiB by default,
and one that runs past it is an error.

Search and retrieve are checked against a public Orthanc server, read-only,
and return what Python's requests and pydicom do for the same requests, the
retrieved file byte for byte. Store, search and retrieve are checked against
Orthanc in continuous integration, by `scripts/check/interop.sh`: files of
several transfer syntaxes are stored, found, and come back byte for byte, the
search agrees with Python's reading of the same server, and a refusal is
reported instance by instance. Orthanc answers 400 for a request it kept part
of, and does not name a file it could not read; both are counted as refused.

---

## 5. Configuration

| Setting | Where |
|---|---|
| AE title | `SCPConfig.AETitle` and `AETitles` (several titles on one port; the A-ASSOCIATE-AC echoes the title called), `SCUConfig.CallingAE` / `CalledAE`. The CLI servers' `-aet` takes a list |
| Port and bind address | `SCPConfig.Port`, `SCPConfig.BindAddress`. A program that must decide how the socket is made (which of IPv4 and IPv6 a wildcard covers, a descriptor handed to it) binds it itself and gives it to `SCP.Serve(ctx, listener)` or `StartServerOn(ctx, config, handler, listener)`: Port and BindAddress are then not used, a TLS configuration wraps the listener as it does one the server made, and `Close`, `Stop` and the end of a `Shutdown` drain close it |
| Maximum PDU size | `SCPConfig.Network.MaxPDUSize` |
| Concurrent association limit | `SCPConfig.MaxAssociations`, 32 when zero (`DefaultMaxAssociations`), `network.Unlimited` for none; a caller over it is refused rejected-transient, service-provider (presentation), local-limit-exceeded. A connection counts against it once its A-ASSOCIATE-RQ has arrived; until then it waits with at most 256 others, 64 from one address, and past that is closed unanswered, so connections that send nothing cannot keep callers out. `-max-associations` on the CLI servers |
| After a rejection | An A-ASSOCIATE-RJ is followed by a wait for the caller to close the connection, up to `NetworkConfig.ARTIMTimeout` (PS3.8 9.2, AE-8 and AA-2); nothing that arrives meanwhile is answered |
| Before an association | A connection whose first PDU is not an A-ASSOCIATE-RQ is answered as Sta2 answers it (PS3.8 Table 9-10, AA-1): an A-ABORT with the service-provider as source, reason 1 (unrecognized PDU) for a PDU type that is not defined, 2 (unexpected PDU) for an A-ASSOCIATE-AC, A-ASSOCIATE-RJ, P-DATA-TF, A-RELEASE-RQ or A-RELEASE-RP, and 6 (invalid PDU parameter value) for an A-ASSOCIATE-RQ whose items, length or fixed fields cannot be accepted. The same at the association limit. An A-ABORT received is not answered (AA-2). A PDU cut short by the connection closing, or never completed before ARTIM, gets nothing: there is no complete PDU to call invalid. dcmtk 3.7 `storescp` answers an A-ASSOCIATE-AC, P-DATA-TF or A-RELEASE-RQ with an A-ABORT (source 0, reason 0) and an unrecognized or malformed PDU with no PDU, leaving the connection open; pynetdicom 2.1 answers all of these with an A-ABORT (source 0, reason 0) |
| After an abort | An A-ABORT this side sends is followed by up to one second in which the peer may close the connection, what arrives being read and dropped (PS3.8 9.2, AA-1, AA-6, AA-8); the standard's timer for this is ARTIM, and one second is kept so that a peer that does not close holds only the connection |
| Who may associate | `SCPConfig.Access`, an access policy (section 7). `SCPConfig.Admit`: called before anything is negotiated, with the calling and called AE titles, the remote address and the verified TLS chains; refuses with the result, source and reason it chooses (PS3.8 Table 9-21). A request whose calling or called AE title is not well formed (PS3.5 6.2) is refused before it is asked, and the called AE title must still be `AETitle` unless `SCPConfig.AcceptAnyCalledAE` is set. Without `Admit`, any caller asking for `AETitle` is admitted. On the command line, `echoscp`, `storescp`, `qrscp`, `wlmscp` and `upsscp` take `-allow` (calling AE titles, IP addresses, CIDR ranges, and `TITLE@ADDRESS` to admit a title only from an address), `-allow-file` (the same entries, one to a line, `#` for comments) and `-access` (a JSON policy), which build `SCPConfig.Access`; `access-check` prints what a policy admits |
| AE title padding | Leading and trailing spaces of the calling and called AE titles are not significant (PS3.8 Table 9-11) and are removed from both ends before a title is compared |
| Stopping a server | `Server.Shutdown(ctx)`, and `SCP.Shutdown(ctx)` for an SCP served by `ListenAndServe` or `Serve`: connections are still accepted while it drains, and each A-ASSOCIATE-RQ, on a new connection or one already open, is refused rejected-transient, service-provider (presentation), temporary-congestion (PS3.8 Table 9-21), an association waiting for its next request is aborted at once (A-ABORT source 0, service-user), and one in an operation finishes it, has its next PDU waited for (an A-RELEASE-RQ is answered, anything else aborted unstarted), all until `ctx` ends; the listener is closed when no association is left, or at `ctx`, and what is left then is aborted and counted in the `*ShutdownError` returned. `Server.Stop` cancels at once. The CLI servers drain this way on SIGTERM or Ctrl-C, for up to 30 seconds; a second signal stops them at once |
| A failed TLS handshake | Reported to `SCPConfig.Events` as `EVTTLSHandshakeFailed`, with the client's address and a `*TLSHandshakeError` naming the check that failed; nothing of the client's certificate is carried |
| A fault in a handler | A panic in a DIMSE handler ends that association with an A-ABORT (source 2, service-provider; reason 0) and is logged; no status is sent for the message in progress. Other associations are not affected |
| Why this side aborted | The events of an A-ABORT this side sends carry `Event.LocalAbort`: the cause (`AbortCauseTimeout`, `AbortCauseProtocolViolation`, `AbortCauseHandlerPanic`, `AbortCauseStopping`, `AbortCauseRequested`) and the error behind it. The PDU is unchanged |
| Timeouts | `NetworkConfig`: `ARTIMTimeout` (30 s) for association setup and release, `DIMSETimeout` (60 s) for each PDU after it; an SCP aborts an association idle for longer. `WriteTimeout` for each PDU written: 60 s on an SCP when zero (`DefaultWriteTimeout`), none on an SCU; `-write-timeout` on the CLI servers |
| Supported SOP classes | `SCPConfig.AbstractSyntaxes`, read before the listener opens (nil keeps the defaults, which include query and retrieve; a non-nil list is used as given, so an empty one accepts nothing; `StorageAndVerificationSyntaxes()` is the storage-only list), or `SetSupportedAbstractSyntaxes` for associations from then on |
| Supported transfer syntaxes | `SCPConfig.TransferSyntaxes`, the same way, or `SetSupportedTransferSyntaxes` |
| C-MOVE destinations | `MoveDestinations`, `ResolveMoveDestination` |
| Commitment requestors | `CommitmentRequestors`, `ResolveCommitmentRequestor` |
| Logging destination and format | `config.SetLogger`, for the whole library; `SCPConfig.Logger` and `SCUConfig.Logger` (a `*slog.Logger`, nil meaning the global one) for one server or client, which then logs nothing to the global one, the validation warnings of the data sets it decodes included |
| Network log verbosity | `network.SetDefaultLogLevel`, `network.DebugLogger` |

Everything the library reports goes through `config.Logger`, so one call
redirects or silences all of it, but for a server, a client or a read
(`filereader.ReadOptions.Logger`) given a logger of its own. Network messages carry a `component=network`
attribute for filtering, and default to warnings and errors only.

---

## 6. Support of character sets

Specific Character Set (0008,0005) is applied when a file is read. Text values
reach the caller as UTF-8 through the ordinary accessors — `Get`, `GetValue`,
`GetAll` — with no separate decoding step, and the data set's own Specific
Character Set reads `ISO_IR 192` to match the values it now describes.

An item may declare its own character set, and it applies to that item and
everything below it, as PS3.5 allows.

A file that declares nothing, declares an empty value, or names a term this
build does not know is decoded as ISO-8859-1, with a warning on
`DICOMFile.Warnings` saying a guess was made. PS3.5 6.1.2.3 makes the default
repertoire ASCII, so non-ASCII text under no declaration is non-conformant, and
common from older equipment; pydicom reads it the same way. The data set then
declares `ISO_IR 192`, and gains that declaration if the file had none, so
writing it back does not hand the next reader UTF-8 bytes described as
something else.

The declaration is written only when every text value in scope really is UTF-8.
If a value did not decode, the file's own Specific Character Set is kept and a
warning says why: a data set that is wrong is better than one that says it is
right.

Bytes the declared set cannot decode follow the reading validation mode
(package `config`): under WARN, the default, the value is decoded with U+FFFD
in their place and a warning is logged; under RAISE, decoding the value is an
error, and a file read that way keeps that value as stored, with its own
Specific Character Set and a warning on `DICOMFile.Warnings`. Text the declared
set cannot encode, given to `charset.EncodeString`, follows the writing
validation mode: under WARN and IGNORE each character the set cannot hold is
written as "?" (under WARN with a warning that does not include the text), as
pydicom does, and under RAISE it is an error; `EncodeToBytes`,
`EncodeElement` and `BatchEncodeStrings` do the same. Both accept the defined
terms of PS3.3 C.12.1.1.2 (`ISO_IR 100`, `ISO 2022 IR 87`) as well as the names
`ConvertEncodings` returns.

The file writer encodes text held as Go text in the character set its scope
declares, and `filewriter.WriteOptions.UnencodableText` says what it does with
text that set cannot hold: `UpgradeToUTF8`, the default, re-declares the scope
`ISO_IR 192` and writes all its text in UTF-8, with one warning; `Replace` keeps
the declaration and writes "?" for each such character; `Fail` refuses the data
set. `charset.CanEncode` reports whether text fits the sets a declaration names,
and `charset.Terms` lists every defined term of PS3.3 C.12.1.1.2 (edition
2026e). `go-dicom create` and `modify` take `-unencodable upgrade|replace|fail`.

`ISO_IR 203` and `ISO 2022 IR 203` (Latin alphabet No. 9) are read and written,
and `ISO 2022 IR 159` (JIS X 0212) is written. The encoders keep to the sets the
terms name: `ISO_IR 13` writes JIS X 0201 only (kanji need `ISO 2022 IR 87`),
`ISO 2022 IR 149` writes KS X 1001 only, and `ISO 2022 IR 58` writes GB2312 as
EUC-CN. Under `ISO 2022 IR 13\ISO 2022 IR 87`, Kanji and full-width kana are
written as JIS X 0208 inside an `ESC $ B` run, with no escape repeated to a set
that is already active, each run returned to JIS X 0201 Roman with `ESC ( J`
before a `^`, a `=` and the end of the value (PS3.5 6.1.2.5.3, H.3.1).
`charset.EncodePersonName` writes a Person Name through the same encoder.

Over 30 encodings are supported: the single-byte ISO_IR sets, and ISO 2022
escape sequences for Japanese, Chinese and Korean. Measured against pydicom's
seventeen character set fixtures — Arabic, Greek, Hebrew, Japanese, Korean,
Russian, Chinese and accented Latin — every patient name matches what pydicom
reads, and every file survives a round trip through this writer. dcmtk 3.7.0
reading the result (`dcmdump`, and `dcmconv +U8` keeping the names) was
checked once by hand; the CI runs the pydicom comparison.

`DICOMFile.DataElements` still holds the bytes exactly as stored, for a caller
who needs them.

Written in preserve mode (`filewriter.WriteOptions.Preserve`, §8.3), which is
how `go-dicom modify`, `anonymize` and `convert-multiframe` write, a data set
keeps the Specific Character Set its file declared: an unchanged text value is
written as the bytes read, and a changed one is encoded in the declared set. The
scope is re-declared `ISO_IR 192`, under `UnencodableText`, only when a changed
value holds a character that set cannot. The `ISO_IR 192` declaration the reader
puts over text it decoded from a guess is not written in this mode. So an ASCII
edit to a Latin-1 file leaves its declaration and every other byte of its text
as they were.

A writer that encodes text in a non-default set declares it; one that reverts to
the default removes the declaration. A file whose text is encoded in a set it
does not declare cannot be read correctly by anything, since a reader has no
other way to know.

---

## 7. Security and enforced limits

These bound what a peer or a crafted file can cost. They are enforced, not
advisory.

| Limit | Value | Guards against |
|---|---|---|
| `network.MaxPDULengthLimit` | 128 MiB | A PDU declaring a huge length before sending any payload |
| `network.MaxAssociatePDULength` | 1 MiB | An A-ASSOCIATE-RQ or -AC declaring a huge length, before the caller is known; the four-byte PDUs are held to four bytes |
| The Maximum Length advertised in the A-ASSOCIATE-RQ or -AC | `NetworkConfig.MaxPDUSize` | A P-DATA-TF longer than the receiver agreed to; aborted (PS3.8 D.1) |
| Command set being assembled | 1 MiB | Command fragments never marked last; aborted |
| `SCPConfig.MaxAssociations` | 32 (`DefaultMaxAssociations`); `network.Unlimited` (−1) for none | Associations held without end; a caller over it is refused A-ASSOCIATE-RJ rejected-transient, source 3, reason 2 (local-limit-exceeded, PS3.8 Table 9-21). Counted from the A-ASSOCIATE-RQ: a connection waiting for its request is held with at most 256 others, 64 from one address, and past that closed unanswered |
| `SCPConfig.Access` limits: `perCallingAE`, `perAddress`, a rule's `maxAssociations` | none unless set | One caller holding every association slot; refused rejected-transient, source 3, reason 2 (local-limit-exceeded) |
| Server commands (`echoscp`, `storescp`, `qrscp`, `wlmscp`, `upsscp`) on plain TCP beyond the loopback with no `-allow` or `-access` | refuse to start (`-allow-any` to open) | An SCP open to anyone who names its title |
| `NetworkConfig.MaxDataSetSize` | 2 GiB on an SCP (`DefaultMaxDataSetSize`; `network.Unlimited` for none); no limit on an SCU unless set | A data set larger than the receiver will hold in memory, or will take from a stream; aborted |
| `NetworkConfig.WriteTimeout` | 60 s on an SCP (`DefaultWriteTimeout`; `network.Unlimited` for none); none on an SCU unless set | A peer that stops reading, holding a PDU being written |
| Draining a CLI server on SIGTERM or Ctrl-C | 30 s; a second signal stops at once | An association that never ends holding a shutdown |
| `NetworkConfig.MaxNonStoreDataSetSize` | `MaxDataSetSize` unless set | On an SCP, the data set of a request other than a C-STORE (an identifier, an N-service attribute list), held whole before the handler runs: an SCP that admits large images need not admit a 256 MiB query; aborted once that much has arrived |
| `NetworkConfig.ARTIMTimeout` / `DIMSETimeout` | 30 s / 60 s | A peer that connects and sends nothing, or stops partway through a PDU |
| `network.MaxInflatedDatasetSize` | 256 MiB | Decompression bombs in a deflated data set received over an association |
| `filereader.MaxInflatedDatasetSize` | 256 MiB | Decompression bombs in a deflated file, a read that leaves its bulk values in the file measured against it first and then not holding the inflated bytes |
| `compress.MaxDecompressedSize` | 256 MiB | Decompression bombs in stored pixel data |
| `compress.MaxInflateRatio` / `MinInflateAllowance` | 1000:1, 8 MiB floor | A *small* input claiming a large expansion |
| A compressed frame's size | the data set's Rows, Columns and Samples per Pixel, compared before decoding | A small codestream describing a large image in a small data set (§8.1) |
| Number of Frames, in `Dataset.PixelArray` | the frames the Pixel Data holds, compared before the frames are allocated | A small file declaring a billion frames (a 24 GB allocation) |
| `multiframe.Options.MaxCopiedElements` | the larger of 1,000,000 and one for every 16 bytes of Pixel Data; negative is no limit | `ToClassic` repeating an instance's attributes for each frame a small file declares (3.4 GB from 200 kB) |
| `filereader.MaxSequenceDepth` | 64 | Unbounded recursion from deeply nested sequences |
| `valuerep.MaxUIDLength` | 64 characters | A UID longer than PS3.5 §9.1 permits |
| Element length verification | every element | An element declaring more bytes than the stream holds; from a stream of unknown size, each value is allocated as its bytes arrive |
| `filereader.ReadOptions.MaxValueLength` | no limit unless set | A value longer than the reader will hold, refused by tag and length before it is allocated |
| `filereader.ReadOptions.MaxHeaderBytes` | no limit unless set | A parsed tree larger than the bound, counted per element, item and value held, refused before the value that would pass it is allocated |
| `filereader.ReadOptions.Visit` | not set | A header of any size read element by element: what Visit discards is not kept and gives its cost back, so memory follows what is kept |
| `dicomweb.WorklistOptions.MaxBodyBytes` / `MaxSearchResults` | 4 MiB / 10,000 | A UPS-RS payload or a Worklist search larger than the server holds (413) |
| `dicomweb.WorklistOptions.MaxConnectionsPerAE` / `MaxQueuedEvents` | 4 / 256 | An AE opening notification connections without end (403), or one that reads none of its events (closed 1008) |
| `network.UPSService.MaxSubscriptionsPerAE` | 1024 | Subscriptions without end from one AE (0213H, 403 over UPS-RS) |
| WebSocket message, idle time (`internal/websocket`) | 1 MiB (4 KiB on the event channel), 5 minutes | A frame or fragmented message declaring a huge length (closed 1009), a connection that sends nothing |
| `dicomweb.CommitmentOptions.Retention` / `MaxResults` / `MaxBodyBytes` | 24 hours / 10,000 / 16 MiB | Storage Commitment results kept without end (dropped, then 410), a Commit larger than the server holds (413) |
| `WithScheduledProcedureSteps` bound | 10,000 | A worklist search holding every match in memory (stopped, 413) |
| `dicomweb.WithMaxSearchResults` | 10,000 | A QIDO-RS search answered whole; the rest is asked for with `offset` (Warning, PS3.18 8.3.4.4) |
| `dicomweb.WithMaxPartBytes` | 1 GiB | A STOW-RS part held whole (A700H): a Part 10 file to a backend that does not stream, or a part of metadata and bulk data (bulk data in a temporary file) |
| `dicomweb.WithRenderLimit` | 10,000 parts, 2 GiB | A rendered study, series or presentation state, or a rendered instance or WADO-URI picture of many frames (413 before the first part; broken off past the bytes) |
| `dcmstore.Store.SetViewLimits` (`qrscp -view-instances`, `-view-cache-bytes`) | 2,000 instances, 256 MiB | A Query/Retrieve View made of a whole patient (A700 for C-FIND, A701 for C-MOVE and C-GET) |
| `pstate.RenderOptions.MaxVoxels` | 2^26 voxels | A blended or MPR picture reading a whole series; refused before a pixel is read |
| A video's frame size | the largest picture of the codec's levels (H.264 and H.265 level 6.2); the layers of a multilayer stream together within what one layer at that level may hold | A small stream describing huge pictures, or many layers |

The parsers that consume untrusted input have fuzz targets: PDU, DIMSE command
and data set decoding, file reading and writing, DICOM JSON and XML, DICOMweb
requests and responses, DICOMDIR, character sets, matching, value
representations, the codecs (JPEG 2000 and HTJ2K, JPEG XL, the others in
`compress`), structured reports, waveforms, multi-frame conversion, the
validator, the code tables, the anonymizer, the video scanners and the MPEG-2,
H.264 and HEVC decoders, the ICC profile reader, the presentation state,
segmentation and structure set readers, and the command line's CSV reader:
107 targets in 41 packages. `scripts/lib/sh/fuzz-targets.sh` finds them, so a new one is
never left out. Every pull request into `develop` runs each for 30 seconds, in
three shards that run side by side; a target's shard is a hash of its package
and name, so adding one moves no other. Once a week (Sunday, 03:17 UTC) every
target runs for ten minutes on `develop`, in the same three shards; a crash
uploads its input as an artifact of the run and opens an issue naming the
target. That run is not a gate. An input that crashed a target is kept as one of
its seeds once the defect is fixed.

An access policy (`SCPConfig.Access`; `-allow`, `-allow-file` and `-access` on
the command line) decides admission before the called AE title is compared and
before anything is negotiated. A refused caller gets an A-ASSOCIATE-RJ,
rejected-permanent from the service user, reason 3 (calling AE title not
recognized) or 1 (no reason given), and is never told which rule failed. The
services are checked at negotiation, a context not granted being rejected with
result 3 (PS3.8 9.3.3.2), and again at each request before its handler, which
is answered 0124H (Refused: Not Authorized), or 0211H for C-ECHO and
N-EVENT-REPORT, whose status tables have no 0124H. A C-MOVE to a destination
the rule does not allow is answered A801H (PS3.4 Table C.4-2) before anything is
matched. Only a verified TLS client certificate or a verified user identity is
proof of who a caller is; titles and addresses are labels. Every decision is an
`EVTAccessGranted` or `EVTAccessRefused` event, and `-events` writes it as an
`access` object. The CLI servers verify no user identity, so rules on
`identity` take effect only through the library (`SCPConfig.VerifyIdentity`).
[docs/guides/access-control.md](./docs/guides/access-control.md) explains the
policy file.

Vulnerability reporting is described in [SECURITY.md](./SECURITY.md).

---

## 8. Limitations

Stated plainly, because a conformance statement that omits them is worth less
than none.

### 8.1 Pixel data

RLE, JPEG Baseline, JPEG Lossless (`.57` and `.70`, every prediction selection
value and point transform) and JPEG-LS (`.80` and `.81`, lossless and near-lossless, both interleave
modes, with or without restart intervals, mapping tables of one- or two-byte entries applied
as T.87 C.2.4.1.2 has them) all decode in pure Go, single or multi component,
at 1, 8, 16, 32 and 64 bits, in either planar configuration, and with
horizontally subsampled `YBR_FULL_422` expanded. A frame coded at fewer bits
than Bits Allocated, such as a JPEG-LS frame of 8 bits in an image of 16 bits
allocated, decodes at the width Bits Allocated says, as JPEG 2000 always did; a
frame coded at more bits than Bits Allocated is refused rather than cut. A
JPEG-LS scan with a point transform, or a mapping table whose entries are three
bytes or more (one index to several samples, which would change Samples per
Pixel), is refused with an error that names it; PS3.5 8.2.3 says nothing of
either, and no encoder met so far writes them.

Every file in pydicom's corpus that pydicom can decode decodes here to the same
samples: **all 50 of them**, compared whole rather than by their leading values,
with nothing skipped for want of a decoder. What follows are two differences in
how decoded samples are shaped and coloured, and the one tolerance.

- **JPEG 2000 decodes in pure Go**, `.90` and `.91`, both wavelets, 1 to 16 bits,
  signed or unsigned, single or multi component, any number of tiles and quality
  layers, in all five progression orders and with progression order changes
  in the main or a tile-part header, with the default precincts or the
  coding style's own, with any combination of the six code-block style options
  (selective arithmetic coding bypass, reset of context probabilities,
  termination on each coding pass, vertically causal context, predictable
  termination, segmentation symbols), with a region of interest coded by the
  Maxshift method in the main header or a tile-part header, and with the
  reversible and irreversible component transforms, bare or in a JP2
  container whose boxes may give their lengths in 32 or 64 bits. There is no
  CGO and nothing to register.

  pydicom's corpus uses only the defaults, so what it does not exercise is
  checked against OpenJPEG instead: `opj_compress` writes a codestream with the
  feature, `opj_decompress` decodes it, and this decoder must return the same
  samples, at 8, 12 and 16 bits, signed and unsigned, gray and color, tiled and
  not, reversible and irreversible (`TestDecodeMatchesOpenJPEG`, run in CI).
  All 63 combinations of the code-block style options are checked this way
  (`TestDecodeEveryBlockStyleMatchesOpenJPEG`).

  One combination is checked against the samples that were encoded instead: a
  region of interest with selective arithmetic coding bypass. OpenJPEG 2.5.4
  decodes its own lossless output of that combination to thousands of wrong
  samples, because its decoder starts bypass four bit planes into the block
  without counting the planes the region's shift added (D.6). This decoder
  returns every sample (`TestRegionOfInterestWithBypassIsLossless`). Its
  boundary between region and background follows H.1, 2^s, where OpenJPEG's
  decoder uses 2^(s-1). OpenJPEG's encoder never writes background that the
  difference would show, so `TestRegionOfInterestThreshold` pins H.1's rule.
  Likewise, OpenJPEG's encoder writes progression order changes whose volumes
  overlap so that a packet carried twice would read the same as one carried
  once, and B.12.2's rule that it is carried once is checked on the walk
  itself (`TestProgressionVolumesCarryEachPacketOnce`).

  OpenJPEG 2.5.4 and this decoder part on a progression order change in a
  tile-part header whose volumes leave some of the tile's packets out, as
  `opj_compress -POC T2=0,0,2,2,1,RPCL -t 48,40 -n 4 -r 10,1` writes: the
  second tile's POC holds resolutions 0 and 1 of four, and only those packets
  are written. OpenJPEG decodes such a codestream wrongly, in that tile and
  in the first, which has no POC at all. On CT_small's pixels its first tile
  is 239.65 RMSE from the source (at most 1306) where this decoder's is
  exact, and the tile with the POC 1156 where this decoder's is 49.7, the
  image of the two resolutions written. This decoder is taken to be right on
  two grounds, and not on the standard's text, which was not read: the
  clauses it follows (a POC in a tile-part header applies to that tile alone,
  A.6.6; a tile's packets are its volumes in order, none carried twice,
  B.12.2) are as this package's comments cite them. First, the first tile
  has no POC, so it must decode as the same image coded without one, which
  is lossless, and this decoder's does, sample for sample. Second, Apple's
  ImageIO, whose JPEG 2000 decoder is Kakadu's (its symbols are in the
  system's library cache and OpenJPEG's are not), decodes the whole
  codestream to this decoder's samples within its 8-bit output, half a
  level, the tile with the POC included, and is as far from OpenJPEG's as
  this decoder is. So a disagreement with OpenJPEG on such a file is not a
  fault here. Volumes that cover every packet of their tile decode alike in
  both (the matrix's `POC per tile`), and
  `TestTilePOCThatLeavesPacketsOut` pins this decoder's reading on a 64x48
  crop.

  A reversible codestream is required to match pydicom sample for sample. An
  irreversible one is held to a tolerance of one up to 12 bits and two at 16:
  the 9/7 filter is defined in real arithmetic, so two conformant decoders can
  land either side of a half, and ISO 15444-4 grades a decoder on how close it
  comes rather than on equality. Against OpenJPEG the corpus's irreversible file is 22 samples of
  262144 out by one. One is the difference from OpenJPEG up to 12 bits. At 16
  bits OpenJPEG lands up to two away, and this decoder is the nearer of the two
  to the samples that were encoded: on a generated 70×65 16-bit image written
  by `opj_compress -I`, a mean squared error of 370 against OpenJPEG's 1281.

  **High-Throughput code-blocks (Part 15, ITU-T T.814) decode too**: the HT
  cleanup pass with its MEL, VLC and MagSgn streams, the HT SigProp pass
  (with the vertically causal style) and the HT MagRef pass, the CAP marker
  that declares Part 15, and HT tile-components beside Part 1 ones. Everything
  around the code-blocks is the Part 1 decoder above, so HT codestreams have
  every tiling, precinct, progression, layer and filter it has. The CxtVLC
  tables of Annex C were read out of the ITU-T text by a script and are checked
  to be complete prefix codes with consistent patterns
  (`TestCxtVLCTablesAreCompletePrefixCodes`). The third-party HT codestreams
  that exist, pydicom-data's two HTJ2K files and openjpeg-data's four HT
  codestreams, all decode to OpenJPEG 2.5.4's samples, exactly where
  reversible. None of them has a refinement pass, a second layer, tiles, more
  than 8 bits or the vertically causal style. Nothing outside this library
  writes HT (OpenJPEG decodes it and does not encode it), and the library's
  own encoder writes only cleanup passes. So the tests add refinement passes
  of their own, written from T.814 Annex F: every codestream of an
  `opj_compress` matrix like the one above is transcoded to HT code-blocks,
  cleanup alone or with refinement passes, and OpenJPEG's decoder is the
  reference (`TestHTDecodeMatchesOpenJPEG`, 390 codestreams, run in CI).
  Refinement passes in a later layer than their cleanup pass are the one case
  OpenJPEG 2.5.4 cannot decode: its packet reader adds them to the cleanup
  segment, where T.814 B.2 makes them a segment of their own. That case is
  checked to decode exactly as the same blocks in one layer
  (`TestHTRefinementInLaterLayers`). The three HTJ2K transfer syntaxes,
  `.201`, `.202` and `.203`, decode through this decoder.

  Features outside that set are refused rather than guessed at. A decoder that
  quietly mis-decodes is worse than none — the image looks plausible and the
  numbers are wrong, and in an RT Dose that is a wrong dose. Each of these is
  refused with an `ErrUnsupported` that names it, quoted here as the error
  reads (ITU-T T.800 clauses in brackets, T.814's marked):

  - the reserved bit of the code-block style, alone or with HT's bit 6 where
    it mixes HT and Part 1 code-blocks within a tile-component, and the bits
    T.814 leaves reserved beside bit 6: `code-block style 0x80`, `0xC0`,
    `0x41` and so on [A.6.1 Table A.19; T.814 A.4];
  - an HT code-block of more than three coding passes, which placeholder
    passes or a second HT set make: `an HT code-block of N coding passes`
    [T.814 B.1, B.2];
  - a region of interest on HT code-blocks: `a region of interest in HT
    code-blocks` [T.814 A.5]; OpenJPEG refuses all three as well;
  - the capabilities of any other part in a CAP segment: `the capabilities of
    Part N` [A.5.2];
  - a region of interest coded by a method other than Maxshift, which Part 2
    defines: `region of interest style N` [A.6.3];
  - a subsampled component in a DICOM frame: `component N subsampled DXxDY
    in a DICOM frame` [PS3.5 8.2.4]. `jpeg2000.Decode` decodes components
    with any separation (XRsiz, YRsiz, T.800 A.5.1, B.2), each to a plane of
    its own size (`Image.ComponentSize`), checked component by component
    against `opj_decompress` on 54 codestreams `opj_compress` wrote with
    4:2:0, 4:2:2, 3x2, 1x4 and 4x4 separations (`TestSubsampledMatchesOpenJPEG`)
    and on imagecodecs' 4:2:2 `ycbc.j2k`. A data set cannot describe such a
    frame: PS3.5 8.2.4 allows JPEG 2000 with MONOCHROME1 and 2, PALETTE
    COLOR, YBR_RCT, YBR_ICT, RGB and YBR_FULL, and "no other Standard
    Photometric Interpretation Values shall be used", every one of them with
    each sample at every pixel; so the frame is refused rather than
    resampled into a picture the file does not describe;
  - components deeper than 16 bits: `17-bit components` and so on [A.5.1];
  - the Part 2 wavelets and quantization styles: `wavelet transform N`,
    `quantization style N`;
  - any Part 2 extension but the multiple component transformations, by
    its name in Rsiz: `JPEG 2000 Part 2 arbitrary decomposition styles` and so on
    [T.801 A.2; PS3.5 A.4.4], and an arbitrary transformation kernel in an
    MCC segment.

  Any other Part 2 marker is refused too, but as `unexpected marker` with its
  code rather than by name. Packed packet headers (PPM, PPT) decode [A.7.4,
  A.7.5], read from their own stream with EPH there and SOP left in the
  data, and are checked against OpenJPEG on codestreams it wrote and the
  tests rewrote into both forms (`TestPackedHeadersMatchOpenJPEG`).

  What a codestream may cost is bounded. The image is at most 2^16 samples on
  a side and 2^28 in all, counted over every component. A tile must hold at
  least a byte for each of its precincts, since each has a packet of at least
  a byte in every layer (T.800 B.9, B.10.3), and reading its packet headers is
  work in proportion to their bits, not to the number of code-blocks they
  name. Nothing sized by the image is allocated until every tile's packets
  have been read. A codestream within those bounds decodes at the cost of the
  image it describes, which can be large for a few bytes and honestly so:
  `opj_compress` writes a black image of 16384 by 16384 in 938 bytes.

  A codestream's own signedness may disagree with the data set's Pixel
  Representation, and real files do: the data set is the authority, so an
  unsigned sample in a data set that calls it signed is read back as two's
  complement of Bits Stored.

- **A frame is held to the image the data set describes.** PS3.5 8.2 has
  the Image Pixel Module describe the decompressed image and agree with the
  compressed stream. A frame whose columns, rows or components are not
  Columns, Rows and Samples per Pixel, or whose samples are coded wider than
  Bits Allocated, is refused with both sets of numbers, on every path that
  decodes a frame. Where the codestream's header states its size, JPEG 2000's
  SIZ, JPEG's frame header and JPEG-LS's SOF55, it is read and compared
  before the frame is decoded, so a small file whose codestream describes a
  large image costs the image its data set declares. RLE states no size: each
  segment must decode to Rows times Columns bytes (one more is taken for the
  pad of an odd count, as pydicom does), and a frame of the right length in
  another shape cannot be detected. Of the other tools, dcmdjpls refuses
  every such JPEG-LS frame; dcmdjpeg refuses a JPEG frame larger than the
  image and decodes a reshaped one; pydicom compares only the length, after
  decoding at the codestream's size.

- **`PixelArray` flattens color samples into the column dimension**, so a
  100×100 RGB frame is returned as 100 rows of 300 values. The values and their
  order are correct. `PixelArrayBySample` returns the four-dimensional shape that
  `PixelDataShape` reports.

- **`PixelArray`'s Go type follows Bits Allocated, not Pixel Representation.** A
  signed image arrives in an unsigned type, so a sample of −2016 reads as 63520.
  The values are the stored bits and are not wrong; the type does not say how to
  read them. `PixelArrayInterpreted` applies `(0028,0103)` and returns a signed
  array for a signed data set, sign-extending from Bits Stored — which matters
  when Bits Stored is narrower than Bits Allocated, where a plain conversion of
  the whole word gives the wrong number.

- **Samples are returned in the color space the Photometric Interpretation
  names.** A `YBR_FULL` instance yields YBR, not RGB, because the attribute
  describes the samples as stored and converting them while it still says YBR
  would leave a reader to convert a second time. This matches pydicom. Convert
  with the attribute, not despite it.

  For a three-component JPEG the attribute is also what says whether the
  components were transformed at all, since the JPEG Interchange Format does
  not carry a color space (PS3.5 8.2.1). RGB means they were not, YBR_FULL and
  YBR_FULL_422 that they were, and a JFIF or Adobe marker or component
  identifiers spelling R, G, B do not overrule it. This is dcmtk's default
  (`dcmdjpeg +cp`). pydicom 3 lets a marker overrule the attribute where the
  two disagree: an RGB frame with a JFIF marker or an Adobe marker saying
  YCbCr is converted there and not here, and a YBR frame with an Adobe marker
  saying RGB or identifiers R, G, B is left as stored there and converted
  here. No file in pydicom's corpus is in one of those cells. Without a data
  set, `compress.NewJPEGDecompressor` guesses from the stream as libjpeg does.

- **Subsampled JPEG chroma is filtered as libjpeg filters it.** T.81 leaves
  the filter to the decoder. A 4:2:2 or 4:2:0 frame is brought to full
  resolution with libjpeg's default "fancy upsampling", the triangle filter
  of its `jdsample.c` (3:1 between neighbors, edges repeated, a component one
  or two samples wide repeated), so a color image decodes to what dcmtk and
  pydicom show: within one level of both in YCbCr on every subsampled color
  JPEG in pydicom's corpus and on generated frames of odd sizes, the one
  level being the inverse DCT, as on frames that are not subsampled. Other
  layouts (4:4:0, 4:1:1) are repeated, as libjpeg 6b does. 12-bit frames are
  repeated too; DICOM has no 12-bit color (PS3.5 Table 8.2.1-1).

- **A JPEG decoded to RGB is converted with libjpeg's arithmetic.** JFIF gives
  the YCbCr equations and leaves the rounding to the decoder; this one rounds
  as libjpeg's `jdcolor.c` does (each coefficient scaled by 2^16, each product
  rounded, Y added after the shift), which is what dcmtk and Pillow use. On
  frames whose inverse DCT agrees the result is theirs exactly; elsewhere a
  one-level difference in the YCbCr planes can become two in RGB, since Cb
  is multiplied by 1.772. On pydicom's corpus every color JPEG decoded to RGB
  is within one level of dcmtk and Pillow except `examples_ybr_color.dcm`, at
  two for that reason.

- **`RenderFrame` renders for display, within what it knows.** It applies the
  sign of the samples, the Modality LUT Sequence or Rescale Slope and
  Intercept, the VOI LUT Sequence or a window (LINEAR, LINEAR_EXACT or
  SIGMOID) or the range of the data (its Pixel Padding Value and Range Limit
  left out, PS3.3 C.7.5.1.1.2), the Presentation LUT Sequence or
  Presentation LUT Shape, MONOCHROME1 inversion, the YBR to RGB conversion
  and the Palette Color tables, at 8 bits (PS3.3 C.11), one picture pixel to
  an image pixel whatever their shape (`PixelAspect` gives it; the DICOMweb
  rendered resources apply it, `convert` does not). Where a data set has
  both a VOI LUT Sequence and a window, which C.11.2 leaves to the viewer, the
  table is used, as pydicom does; a caller's window wins over both.
  Presentation LUT Shape decides the inversion when it is present, so
  MONOCHROME1 with INVERSE is inverted once, as dcmtk does. A Presentation LUT
  Sequence takes the VOI output range as its input range (C.11.4.1); pydicom
  scales by the image's lowest and highest values instead, which agrees when
  the image reaches both ends. `RenderOptions.ColorSpace` applies an ICC
  Profile (C.11.15), RGB or gray, version 2 or 4, of an input, display,
  output or color space class: of colorants and tone curves (curv and para
  types 0 to 4), of lookup tables (lut8, lut16, mAB and mBA, A2B0 and the
  others), whole-slide images' lut16 input profiles of C.11.15.1.1 among
  them, or of floating point tables (D2Bx and B2Dx: the cvst, matf and clut
  processing elements of mpet), converting into sRGB, Adobe RGB (1998), ROMM
  RGB or Display P3, relative colorimetric with clipping.
  `RenderOptions.ICCAbstract` and `ICCDeviceLink` put an abstract profile
  (in XYZ or Lab) or an RGB-to-RGB or gray-to-gray device link in the path.
  An RGB profile on a grayscale image converts that image's lightness, and
  the picture stays grayscale. Other color spaces, classes (a named color
  profile, a device link or abstract profile given as the image's) and
  versions are refused with the reason (`ErrUnsupportedICCProfile`). An image
  without a profile is taken to be in the space its Color Space (0028,2002)
  names, otherwise sRGB. Checked against LittleCMS 2 (Pillow 10.4) on the
  system's matrix profiles: within one level, except near black in Adobe
  RGB, where the results match LittleCMS's unoptimized pipeline. Profiles of
  lookup tables the tests build convert as their matrix profiles do, within
  what their grids hold, and agree with LittleCMS through JPEG XL's color
  check; profiles of floating point tables, and device links and an abstract
  profile LittleCMS's `linkicc` makes, give what its `transicc` gives. `go-dicom convert --icc <space>` converts
  and embeds that space's profile. Without it, `go-dicom convert` writes
  the image's own profile into the PNG (iCCP) or JPEG (APP2), the samples
  unchanged, so that a viewer that manages color shows them as the image
  means: ICC Profile (0028,2000), or that of the one optical path with one
  (`Dataset.ICCProfile`). A grayscale picture takes only a gray profile and a
  color one only an RGB profile, as PNG requires; otherwise the picture is
  written without it and a warning says so. pydicom converts only when
  `apply_icc_profile` is called, through LittleCMS; dcmtk 3.7.0 and Orthanc
  1.13 neither apply nor embed one. Segmented palettes (PS3.3 C.7.9.2) are
  expanded, their discrete, linear and indirect segments held to the
  descriptor's entries and to a bound on segments visited. Samples of any
  whole number of bytes up to 8, signed or unsigned, are read. Presentation
  LUT Shape LIN OD (C.11.4) is drawn through the Grayscale Standard Display
  Function from the image's Min and Max Density, with PS3.4 H.4.2.2.1.1's
  defaults of 2000 and 10 for Illumination and Reflected Ambient Light, and
  as IDENTITY, with a warning (`RenderOptions.Warn`), when the image has no
  densities; any other shape is refused by name. The retired color
  photometrics of PS 3.3-1998 (HSV, ARGB, CMYK, YBR_PARTIAL_422) and Samples
  per Pixel 4 are converted by that edition's definitions, HSV as Python's
  `colorsys` scaled to 0 to 255, and YBR_PARTIAL_420 outside a video with a
  warning.

  Float Pixel Data and Double Float Pixel Data (C.7.6.24, C.7.6.25) are
  drawn as grayscale: `PixelArray` and `PixelArrayBySample` give them as
  `[]float32` and `[]float64`, `StoredValues` and `RealWorldValues` give the
  stored and the mapped values of any image, and with no window the picture
  spans the range the Real World Value Mapping declares when every frame has
  the same one item, else the range of the values (`ValueRange`), NaN, the
  infinities and the padding values drawn at `RenderOptions.NotANumber`.
  The mapping itself is not applied to the picture. A VOI LUT Function of
  LINEAR_EXACT or SIGMOID takes any width above 0 (C.11.2.1.3), LINEAR one of
  1 or more.

  Overlay planes (C.9) are read by `Dataset.Overlays`: in their own groups,
  embedded in unused high bits of native Pixel Data (retired, and still
  found), and multi-frame with Image Frame Origin; `RenderOptions.Overlays`
  draws them, `go-dicom convert --overlays` chooses which (none by default),
  and the DICOMweb server draws them on its rendered pictures by default.
  Checked against DCMTK `dcm2img +O` and pydicom's `overlay_array`.
  `RenderOptions.Subtraction` subtracts the masks of a Mask Subtraction
  Sequence (C.7.6.10) after the Modality LUT (PS3.4 N.2.1).
  `go-dicom convert --format png|jpeg` is the same rendering, read from the
  file a frame at a time, and a native frame a band of rows at a time
  (`RenderFramesFrom`), a grayscale JPEG too, coded eight rows at a time
  (`compress.EncodeJPEGBaselineGray`; a 200 MB frame in 28 MB). Grayscale
  output is checked against pydicom, the lookup tables on generated files
  since no corpus file has one, and color against the lossless copy of the
  same picture.

### 8.2 Network

- **Compressed transfer syntaxes are not negotiated by default**, though all
  four uncompressed ones are. Pass `AllTransferSyntaxes()` to accept compressed
  pixel data; see [§3.1](#31-transfer-syntaxes-negotiated-by-default).
- **A handler that returns a complete result set builds all of it before the
  first result is sent.** Its context is canceled when the requestor sends
  C-CANCEL, so it can stop building, but a large result set is held in memory
  meanwhile. C-FIND, C-GET and C-MOVE each accept an optional streaming
  interface — `CFindStreamer`, `CGetStreamer`, `CMoveStreamer` — that sends
  each result as it is found.

  The sub-operations of a C-GET or C-MOVE are abandoned on cancel either way,
  slice or stream. `IsCanceled` tells a cancel apart from a failure, since a
  canceled retrieval is reported as status 0xFE00 with the number of
  sub-operations still outstanding.
- **Seventeen syntaxes are compressed *to*: RLE Lossless, JPEG-LS Lossless and
  Near-Lossless, JPEG 2000 Lossless, JPEG 2000 Part 2 Lossless, HTJ2K
  Lossless and Lossless RPCL, JPEG Lossless (`.57` and `.70`), Deflated Image
  Frame Compression, JPEG XL Lossless, and JPEG Baseline, JPEG Extended, lossy JPEG 2000, lossy
  JPEG 2000 Part 2, lossy HTJ2K and JPEG XL (`.112`, §3.2) when asked.** Pixel data is
  transcoded in both directions as the negotiated context requires.

  Sending over a context that negotiated an uncompressed syntax decodes the pixel
  data first. Sending over one that negotiated any syntax in
  `dataset.PixelEncoders` encodes it — from native pixels, or by decoding a
  compressed source and re-encoding — with the `Compress…InPlace` method that
  writes a file the same way (`go-dicom compress`); the lossy ones only when
  their `NetworkConfig` parameter is set. **RLE Lossless** and **JPEG-LS
  Lossless**, the two described here, code the samples pixel by pixel and say so: a color image becomes
  Planar Configuration 0, and a native YBR_FULL_422 image, coded with its
  chroma expanded, becomes YBR_FULL. RLE takes any whole number of bytes a
  sample (up to the fifteen segments of its header); JPEG-LS takes 8 or 16
  bits allocated, coded at Bits Stored, or at Bits Allocated when a sample
  uses the bits above it, and a 16-bit image at no less than 9 bits so that
  a decoder returns two bytes a sample.

  *Verified* over every image in pydicom's corpus that this library reads
  and decodes: dcmtk (`dcmdrle`, and `dcmdjpls`, which is CharLS) and pydicom
  return the samples that were coded, for all 56 written as RLE and all 48
  written as JPEG-LS. pydicom 2.4's own JPEG-LS path rearranges a color image
  wrongly, for dcmtk's files and the corpus's own as much as for these, so
  JPEG-LS color is checked with the libjpeg decoder it uses, called directly.

  The JPEG-LS encoder codes 2 to 16 bits, one scan per component, losslessly
  or with an allowed error. **JPEG-LS Near-Lossless (`.81`) uses the error the
  sender gives in `NetworkConfig.JPEGLSNear`**, NEAR of ITU-T T.87, 0 to 255:
  every sample arrives within that much of its value. How much error to accept
  is the caller's decision, so the default, zero, codes the image losslessly
  under `.81`, which the syntax allows, and nothing is lost unasked. Each error
  is quantized to a multiple of 2·NEAR+1 and every later sample is predicted
  from the reconstructed ones (T.87 A.4.4). With an error allowed, the data set
  is marked Lossy Image Compression `01` with its ratio and method
  `ISO_14495_1` (PS3.3 C.7.6.1.1.5), and the SOP Instance UID is the caller's
  to change. A signed image is coded only at NEAR 0: JPEG-LS codes samples as
  unsigned numbers, and an error on the two's complement bits would carry the
  top of the signed range to the bottom. dcmtk refuses the same images.
  `Dataset.CompressJPEGLSNearLosslessInPlace(near)` is the same encoder for
  files.

  *Verified:* dcmtk's `dcmdjpls` (CharLS) and libjpeg (through
  pylibjpeg-libjpeg) decode every unsigned corpus image of 8 or 16 bits
  allocated, 32 files coded here at NEAR 1, 2 and 5, and seven generated edge
  cases (1x1, odd sizes, planar configuration 1, a 6000 by 5000 image), every
  sample within NEAR, and the two return the same samples as each other and as
  this library's decoder. At NEAR 0 all 48 corpus images and ten edge cases,
  the signed ones included, come back exact. The size matches dcmtk's own
  encoder at the same NEAR to within a few hundred bytes. CI runs the dcmtk
  check at NEAR 2.

  **Below 8 bits the thresholds are T.87's, and dcmtk's are not at 6 and 7
  bits.** A frame with no LSE segment is coded with the default thresholds of
  T.87 C.2.4.1.1, which below MAXVAL 128 come from a formula of their own:
  T1, T2, T3 are 2, 3, 5 at 6 bits and 2, 3, 10 at 7 (3, 7, 21 at 8 bits). Its
  CLAMP sends a threshold above MAXVAL to the one below it, not to MAXVAL,
  which decides the thresholds of near-lossless coding with a large NEAR
  (128, 128, 128 at 8 bits and NEAR 127). Both rules are followed when coding
  and decoding, and an LSE segment that leaves a threshold at zero has that
  one defaulted on its own. CharLS before 2.1 used the 8-bit formula at every
  precision (CharLS issue 51). Losslessly that gives other thresholds at 6
  and 7 bits only (2, 3, 4); near-lossless it differs at most NEAR values
  from 2 to 7 bits: at NEAR 1 at 2 bits, 1 and 2 at 3 bits, 1 to 5 at 4 bits,
  1 to 10 at 5 bits, 22 of the 32 values at 6 bits and 43 of the 64 at 7.
  From 8 bits up the two agree. dcmtk 3.7.0 still bundles that CharLS.
  **Where the two differ, this library's encoder writes T.87's thresholds in
  an LSE segment** (T.87 C.2.4.1.1: MAXVAL, T1, T2, T3 and RESET, as CharLS
  writes one when given them), so dcmtk reads the frame with the right ones;
  everywhere else it writes none, and the frame is CharLS 2.2's. Without the
  segment dcmtk refused most of those frames ("Too much compressed data" or
  "Invalid compressed image data") and decoded the odd one to a slightly
  different image without an error. dcmtk's own frames at 6 and 7 bits carry
  no thresholds and are coded with the old ones, so this library refuses
  them, with an error that names the cause and both sets of thresholds.
  Decoding them with the old thresholds is not offered, because a stream does
  not say which it was coded with. A 7-bit dcmtk frame used to decode here
  without an error to an image up to 127 levels off: a scan whose samples are
  all decoded with more than a byte of its data unread is now refused, as
  CharLS and dcmtk refuse it. `dcmcjpls +t1 2 +t2 3 +t3 5` (or `+t3 10` at 7
  bits) writes the thresholds into an LSE segment, and that frame decodes the
  same everywhere.

  *Verified:* a 41 by 37 image at every precision from 2 to 8, coded at NEAR 0,
  1, 2 and the largest NEAR allowed: this library's frames, lossless and
  near-lossless, are byte for byte CharLS 2.2's, and every frame either of
  them codes decodes to the same samples in this library, CharLS 2.2 and
  libjpeg (pylibjpeg-libjpeg). The same holds from 9 to 16 bits, and for the
  corpus's JPEG-LS images coded again with their own NEAR, except that above
  12 bits CharLS writes an LSE segment that repeats the default parameters.
  A run that reaches the end of a line is a single 1 bit (T.87 A.7.1.2); the
  0 and a length that 1.10.0 wrote there still decode.
  dcmtk 3.7.0's `dcmdjpls` decodes this library's frames at 6 and 7 bits, at
  every NEAR (96 frames, and 224 three-component ones from 6 to 8 bits), to
  the same samples as CharLS 2.2 and libjpeg; before the LSE segment it
  refused 52 of the 65 whose thresholds differ and decoded one differently.
  dcmcjpls and dcmdjpls refuse below 6 bits. With the thresholds given
  explicitly all four decode dcmtk's 6 and 7 bit frames exactly.

  **JPEG-LS restart intervals are decoded.** A DRI segment gives Ri in 16, 24
  or 32 bits (T.87 C.2.5), counted in lines: one line of the component in a
  non-interleaved scan, of every component in a line-interleaved one. At each
  RSTm marker the decoder starts again as at the top of the scan, with the
  contexts and run index initialized, the line above taken as zeros and the
  bits read from the byte after the marker; fill bytes before a marker are
  skipped. A marker missing, out of order or at another line than Ri puts it,
  or an interval with data left over, is refused, where libjpeg decodes on.
  The encoder writes no restart intervals.

  *Verified:* CharLS's restart test files (`test8_ilv_none_rm_7.jls`,
  `test8_ilv_line_rm_7.jls`, `test8_ilv_sample_rm_7.jls`, `test16_rm_5.jls`),
  which were refused as corrupt, decode to the T.87 test images exactly, as
  libjpeg decodes them; CharLS 2.2 refuses them. 1237 more frames, at every
  precision from 2 to 16, in all three interleave modes, at NEAR 0, 2 and the
  largest, with Ri of 1, 2, 3, 7 and around the height, decode here and in
  libjpeg to the same samples. CharLS 2.2 cannot write restart intervals, so
  these were made from its coding of each interval as an image of its own,
  joined with the markers; made that way from the T.87 test images, CharLS's
  restart test files come out byte for byte.

  **JPEG Baseline (Process 1) is written only when the sender sets
  `NetworkConfig.JPEGQuality`**, for the same reason: it is lossy. It codes
  8-bit unsigned MONOCHROME1, MONOCHROME2, RGB, YBR_FULL and YBR_FULL_422
  (expanded, and written as YBR_FULL) images; a deeper
  image and PALETTE COLOR are refused. Color is coded with every component at
  full resolution and described as `YBR_FULL`, since the 4:2:0 that a common
  encoder defaults to has no Photometric Interpretation in this syntax. Each
  frame is one fragment, with a Basic Offset Table. The data set is marked
  Lossy Image Compression `01` with its ratio and method `ISO_10918_1`. The SOP
  Instance UID is not changed: a lossy copy is a different instance (PS3.3
  C.7.6.1.1.5), and saying whether a send is one is the caller's.
  `Dataset.CompressJPEGBaselineInPlace` is the same encoder for files. dcmtk
  and pydicom decode what it writes, to the quality and size libjpeg gives at
  the same setting.

  **JPEG 2000 Lossless (`.90`)** is written by `jpeg2000.Encode`, in pure Go:
  the reversible 5/3 wavelet with no quantization, every bit plane coded, one
  tile, one quality layer, code-blocks of 64 by 64, at 1 to 16 bits stored in an
  image of 8 or 16 bits allocated, signed or
  unsigned. An RGB image is coded with the reversible component transform and
  the data set then says `YBR_RCT`, with Planar Configuration 0 (PS3.5 8.2.4);
  three samples that are not red, green and blue are coded component by
  component, and a native YBR_FULL_422 image, coded with its chroma expanded,
  becomes YBR_FULL, as it does in every syntax written here. A frame is coded at Bits Stored, or at Bits Allocated when a
  sample uses the bits above Bits Stored, so that what was in the file comes
  back. `Dataset.CompressJPEG2000LosslessInPlace` is the same encoder for
  files, and it is what a send uses when a peer accepts only this syntax.

  *Verified:* OpenJPEG, which shares no code with this library, decodes what
  the encoder writes. `opj_decompress` returns every sample of 360 generated
  images of each depth, sign and shape, and of every uncompressed image in
  pydicom's corpus after it is written as `.90`; dcmtk reads each file and
  receives one over the network with its codestream intact. Both run in CI.

  **Lossy JPEG 2000 (`.91`) is written only when the sender sets
  `NetworkConfig.JPEG2000Rate`**: a compression ratio or a PSNR, one of
  them. `jpeg2000.EncodeLossy` codes the irreversible 9/7 wavelet (F.4.8.2),
  the irreversible component transform for RGB (G.3; the data set then says
  `YBR_ICT`, with Planar Configuration 0, PS3.5 8.2.4), and scalar deadzone
  quantization with a step for each subband (E.1, expounded), at 1 to 16
  bits, signed or unsigned, so a CT keeps its negative values. The steps are
  one base step over each subband's synthesis norm, measured from this
  library's own inverse filter. A ratio is met by the rate-distortion
  optimal truncation of Annex J.14: every code-block is coded once, finely,
  each coding pass is a truncation point with its bytes and the error it
  removes, and the blocks are cut where their convex hulls reach one slope,
  searched until the codestream fits, within half a percent of the ratio.
  Near lossless, where the decoder's rounding to whole samples decides the
  error more than the coding does, a search of the step with every pass
  coded is tried as well and the codestream that decodes nearer the image
  is kept. `LossyOptions.Layers` writes several quality layers, each half
  the size of the next, and `LossyOptions.Reversible` the reversible 5/3
  filter cut short (`.91` allows it, PS3.5 A.4.4); the data set path writes
  one irreversible layer. A PSNR is met by searching the step until the
  decoded image meets it. One tile. A ratio no codestream of the image can
  meet, as for a very small image, is refused rather than met with one that
  holds none of the picture, and so is PALETTE COLOR. The data set is marked
  Lossy Image Compression `01` with its ratio and method `ISO_15444_1`, and
  the SOP Instance UID is the caller's to change.
  `Dataset.CompressJPEG2000InPlace` is the same encoder for files. A ratio
  search on a 6000 by 5000 image takes about 20 seconds, a PSNR one about 4.

  **HTJ2K (`.201`, `.202`, `.203`) is written by the same encoders with the
  HT block coder of ITU-T T.814** in place of Part 1's. Each code-block is
  one cleanup pass at bit plane 0 (Annex F), which holds the whole block.
  The codestream carries bit 14 of Rsiz and a CAP marker declaring Part 15:
  every block HT, one HT set each, reversible or irreversible as the filter
  is, and the bound on the magnitude bit planes. The lossless syntaxes
  return every sample, under the same rules for depth, sign and color as
  `.90`.
  - `.202` writes the packets in RPCL order, with each resolution in a
    tile-part of its own and the tile-parts' lengths in a TLM marker, so a
    viewer can show a lower resolution from the front of the frame. PS3.5
    asks only for parameters that allow progressive rendering.
  - `.203` is the 9/7 wavelet and the quantization of `.91`, in one quality
    layer. An HT block is not cut short, so a ratio is met by searching the
    step until the codestream fits, within a percent, and a PSNR as for
    `.91`. Lossy HT is not reversible and has no layers.
  - The data set is described as for `.90` and `.91`. The lossy method is
    `ISO_15444_15`, which is PS3.3's defined term for it. A lossless send is
    made when a peer accepts only HTJ2K. A lossy send needs
    `NetworkConfig.JPEG2000Rate`.
  - The `Dataset.CompressHTJ2K…InPlace` methods and `dataset.PixelEncoders`
    are the same encoders for files.
  - Part 1 codestreams are unchanged, byte for byte. HT blocks need a
    decoder of Part 15, and are several times faster to decode.

  *Verified:* OpenJPEG 2.5, which shares no code with this library, decodes
  what the HT encoder writes. It returns every sample of generated lossless
  codestreams at 1 to 16 bits, signed and unsigned, one and three
  components, in both forms, and lossy ones within the tolerance of §8.1
  (`TestOpenJPEGDecodesWhatHTEncodeWrites`, run in CI). pydicom 3 decodes
  the corpus's CT, MR and RGB images written as `.201` and `.202` to their
  samples exactly.

  *Verified:* OpenJPEG's `opj_decompress` and pylibjpeg-openjpeg decode
  every corpus image coded here (39 at 10:1, 44 at 45 dB; three corpus
  files already `.91` are left alone, and five too small for 10:1 are
  refused) and the generated edge cases (odd sizes, 16-bit signed, the full
  16-bit range, planar configuration 1, 6000 by 5000, and at 45 dB 1x1 as
  well), the two agreeing with each other on every file. At 10:1 the corpus
  comes back at 40 dB or better, some of its simple images exactly; at a
  PSNR of 45 every file decodes at 45.0 dB or better. Against
  OpenJPEG's own encoder (`opj_compress -I -r`) at the same size the PSNR is
  the same or a few tenths of a decibel better: `CT_small.dcm` 3268 bytes at
  77.1 dB against 3140 at 76.4, `examples_rgb_color.dcm` 22964 at 40.0
  against 22887 at 39.7. OpenJPEG counts a 12-bit sample as 1.5 bytes where
  this library counts the 2 it is stored in, so `-r 7.5` is its 10:1 here.
  CI runs the `opj_decompress` check at 10:1.

  **JPEG Lossless (`.57` and `.70`)** is ITU-T T.81 Process 14, in pure Go:
  one scan with every component interleaved at full resolution, Huffman
  tables built for each frame (T.81 K.2), since the example tables of Annex K
  stop at a difference of 11 bits, at 2 to 16 bits, signed or unsigned, one
  to four components. `.70` predicts each sample from the one to its left
  (Selection Value 1); `.57` codes each frame with the predictor of the
  seven that makes it smallest. There is no point transform and no restart
  interval. Color is coded as it is, so an RGB image stays RGB, with Planar
  Configuration 0. A frame is coded at Bits Stored, or at Bits Allocated
  when a sample uses the bits above it, and at no fewer than 9 bits in an
  image of 16 bits allocated; a signed sample is coded as its two's
  complement bits (PS3.5 8.2.1). Lossy Image Compression is not touched.
  `Dataset.CompressJPEGLosslessInPlace` and `CompressJPEGLosslessSV1InPlace`
  are the same encoder for files, and what a send uses when a peer accepts
  only one of these.

  *Verified:* dcmtk's `dcmdjpeg` and libjpeg (through pylibjpeg-libjpeg),
  neither of which shares code with this library, decode every image of
  pydicom's corpus of 8 or 16 bits allocated, 48 files, written in each
  syntax, and ten generated edge cases (1x1, odd sizes, 16-bit signed, the
  full 16-bit range, 12-bit signed, planar configuration 1, a 6000 by 5000
  image), to every sample. CI runs the dcmtk half. pydicom's own pixel
  access is not the check for color: it asks pylibjpeg-libjpeg for a YCbCr to
  RGB conversion whenever the data set says RGB, which is wrong for lossless
  JPEG, and it misreads dcmtk's own lossless RGB output in the same way.

  **JPEG Extended (`.51`) is written only when the sender sets
  `NetworkConfig.JPEGQuality`**, the same quality JPEG Baseline takes: both
  scale the example tables of T.81 Annex K as libjpeg does, so the number
  means the same in either. It is T.81 Process 4 for images of 16 bits
  allocated and up to 12 stored, MONOCHROME1 or MONOCHROME2, coded at 12
  bits, and Process 2 for 8-bit images, gray or color, as for JPEG Baseline:
  SOF1, sequential DCT, one scan, every component at full resolution, 16-bit
  quantization table entries where a quality needs them, and Huffman tables
  built for each frame, since Annex K's stop below the 15-bit DC differences
  and 14-bit AC sizes of a 12-bit image. An image of fewer bits stored than
  the codestream's precision is marked with the codestream's, since a
  decoded sample may land just above the old top. The data set is marked
  Lossy Image Compression `01` with its ratio and method `ISO_10918_1`, and
  the SOP Instance UID is the caller's to change. Refused by name: a signed
  image (two's complement through a DCT puts -1 beside the top of the
  range), more than 12 bits stored, 12-bit color and PALETTE COLOR.
  `Dataset.CompressJPEGExtendedInPlace(quality)` is the same encoder for
  files.

  *Verified:* dcmtk's `dcmdjpeg` (its 12-bit build of IJG libjpeg) and the
  separate libjpeg of pylibjpeg-libjpeg decode every corpus image that fits,
  32 files, and five generated edge cases (1x1 color, odd sizes at 8 and 12
  bits, planar configuration 1, a 6000 by 5000 12-bit image). At quality 90
  the corpus's grayscale images come back between 49 and 91 dB, the color
  ones above 38, and the generated ones, which carry noise, above 36.
  Against dcmtk's own encoder at the same quality (`dcmcjpeg +ee +q 90`) the
  size is within 0.4% and the PSNR the same to a tenth of a dB. CI runs the
  dcmtk check.

  A compressed target with no encoder fails, naming the syntax asked for, and a send
  that cannot be satisfied fails rather than putting bytes on the wire
  described as something they are not, which the receiver could not detect.
  `errors.Is` tells the reasons apart: `dataset.ErrNoEncoder` when there is no
  coder for the syntax, `network.ErrLossyNotAllowed` when the coder is lossy
  and `NetworkConfig` does not allow it, and otherwise the coder's own error,
  through the `*PDUError`'s `Err`.

  *Verified:* the encoder's output is decoded by libjpeg through pylibjpeg, which
  shares no code with this library. A round trip through this package's own
  decoder would only show the two agree — which is the failure mode the RLE
  encoder shipped with in 1.3.0.

  Every compressed image syntax in the table of §3.2 decodes here, so an
  instance stored under any of them can be transcoded onto whichever context
  a peer accepts, but for the few codestream features §3.2 and §8.1 name as
  refused. The video syntaxes (MPEG-2, H.264, HEVC) are negotiated and
  carried as they are, and decoded when a transcode onto an uncompressed
  context asks for it (§8.6); a frame that does not decode fails the
  transcode with `ErrUndecodedSyntax`. JPIP carries no pixel data.

  A transcode that decodes pixels from a lossy syntax, a C-GET or C-MOVE
  sub-operation re-encoding an instance for its context among them, records
  it: Lossy Image Compression (0028,2110) `01` and the method of
  `uid.TransferSyntaxFacts.LossyMethod` added to Lossy Image Compression
  Method (PS3.3 C.7.6.1.1.5). Redacting regions of a compressed image
  (`anonymize.CleanPixelData`, `RedactDetectedText`, the `anonymize`
  command) codes the redacted frames again in the image's own syntax when it
  is lossless, JPEG-LS Near-Lossless at NEAR 0, and leaves them native
  otherwise; a recoded image has an empty Basic Offset Table (PS3.5 A.4). Deflated Image Frame Compression (`1.2.840.10008.1.2.8.1`) is
  read and written: each frame's native bytes deflated by themselves (RFC
  1951), inflated to no more than one byte past the frame's size so that a
  small fragment cannot stand for gigabytes. JPEG Baseline is written at full
  chroma as YBR_FULL, or with `JPEGChroma422` halved across as YBR_FULL_422.

- **Several AE titles on one port** (`SCPConfig.AETitles`, `-aet A,B` on the
  command line): the A-ASSOCIATE-AC echoes the title called, and an access
  rule can name it (`CalledAE`). An SCP's own associations (C-MOVE
  sub-operations, storage commitment reports, UPS events) call out under the
  title the caller called when it is one of the SCP's own titles, and under
  `AETitle` otherwise, `AcceptAnyCalledAE` having accepted a foreign one, so
  a caller cannot choose the title the SCP calls a peer under (PS3.8
  7.1.1.3).

- **A retrieval re-encoding an instance holds to
  `RetrieveItem.Request.MaxBytes`**, both the stored size and the decoded
  size of its pixels; a retrieval of stored bytes holds each instance to it
  too. An instance over it fails alone (`ErrStoreStreamTooLarge`), and the
  final status is B000 with the failed count.

- **`getscu` proposes what it will receive.** It asks C-FIND for the SOP
  classes of what it retrieves and proposes those, with the SCP role for
  each (PS3.7 D.3.3.4), the Study Root C-GET first; when the C-FIND cannot
  say, it proposes every storage class of the registry, over up to three
  associations. It keeps each instance as the bytes the archive sent: the
  data set as received, with the file meta of the C-STORE and the
  context's transfer syntax.

- **`dcmstore` keeps a directory for one `Store` at a time.** `Open` locks it
  (a `.lock` file, `flock` on Unix and `LockFileEx` on Windows; nothing on
  js, wasip1 and plan9), and a second `Open`, in the same process or another,
  fails with `ErrLocked` until the first is closed (`Store.Close`) or its
  process ends. Each file renamed into place is followed by a sync of its
  directory, so the rename survives a crash; Windows cannot sync a directory,
  and leaves the rename to the file system.

### 8.3 Writing

Files this library writes are read by dcmtk and pydicom. Structured reports
from the `sr` package pass dsrdump, which checks the relationship constraints
of Basic Text, Enhanced and Comprehensive SR, and a content tree read and
written back keeps every attribute it was read with (#216). Encapsulated pixel data
is written with undefined length and a closing sequence delimiter, as PS3.5 A.4
requires, both to a file and on the network. Native pixel data sent under a
compressed syntax is coded first (§8.2); Pixel Data that is not fragments and
has no recorded transfer syntax is refused rather than described as fragments.
In an Implicit VR file, a sequence whose tag the dictionary does not call a
sequence, a private one above all, is written with undefined length and a
Sequence Delimitation Item (PS3.5 7.5.1): nothing else tells a reader it holds
items (Note 5 below). Every other sequence and every item has an explicit length.
A data set sent on an association follows the same rule (#424).

On reading, an element encoded as UN whose tag the dictionary knows takes that
VR, and its value is read as Implicit VR Little Endian, which PS3.5 6.2.2 Note 2
allows whatever the transfer syntax; pydicom does the same by default. A private
creator is LO (PS3.5 7.8.1). Anything else private keeps UN, an ambiguous
dictionary entry keeps UN, and a UN element in a big endian file keeps UN,
because Note 2's little endian value must not be byte-swapped with the rest of
the data set. An undefined length means items whatever the dictionary says
(Note 5), and they are parsed as a sequence. A data set received on an
association is read the same way: only pixel data with undefined length is taken
for fragments, and a UN element's items are read as Implicit VR Little Endian
(#424).

On writing, a private attribute read without a VR, as every attribute of an
implicit VR file is, takes the VR GDCM's private dictionary gives it, looked up
through the file's own private creator. Where the dictionary does not know the
attribute, lists more than one VR, or lists a fixed-size VR its value is not a
whole number of, it is written as UN with its value unchanged, which PS3.5
6.2.2 provides for. Across pydicom's corpus every private attribute gets the VR
pydicom gives it. The dictionary this replaced was generated, with VRs in
rotation, and an implicit Siemens MR written through it had text relabeled as
numbers (#186, #188).

The dictionary can be extended at run time: `tag.RegisterPrivate`,
`tag.RegisterPublic`, `tag.OverridePublic` and `tag.LoadDictionary`, which reads
DCMTK's `.dic` format (its `private.dic` loads whole) and a JSON format. A
registered private entry is used by every lookup that knows the creator, the VR
of an implicit private element read afterwards among them, and by the
anonymizer when it is marked `Safe` (Retain Safe Private, PS3.15 E.3.10); a data
set read before keeps the VRs it was given. `go-dicom -dict <file> <command>`
(repeatable, given before the command's name) and the `GO_DICOM_DICT` variable
load dictionary files for the command line.

The repeating groups (50xx), (60xx) and (7Fxx) are the even groups xx00 to xx1E
(PS3.5 7.6); an odd group in them is private (PS3.5 7.8), so the private creator
(7FE1,0010) is LO, not "Variable Pixel Data".

Where the dictionary gives an attribute two VRs, the one written is the one the
data set calls for, resolved as pydicom resolves it. `US or SS` follows Pixel
Representation (PS3.3 C.7.6.3), which a sequence item takes from the image
enclosing it. Pixel Data is OB at 8 bits allocated or fewer and OW above that
(PS3.5 A.1, A.2). LUT Data is US for a single entry and OW otherwise, and any
other choice offering OW is OW. An element with no known VR is written as UN.
The same rules apply to files, to data sets sent over the network, and to DICOM
JSON.

A storage SCP built on this library (`storescp`, `qrscp`, `dcmstore`) writes an
uncompressed instance as Explicit VR Little Endian, whatever it arrived as, and a
compressed one in the syntax it arrived in, with its fragments untouched. The syntax
is the only record of which codec made the fragments.

Every file in pydicom's corpus, read and written back, is read by dcmtk. That includes `SC_rgb_jpeg.dcm`, which holds implicit VR inside a file
declaring explicit. dcmtk refuses it as supplied and reads it once rewritten.

**Preserve mode.** `filewriter.WriteOptions.Preserve` writes a data set read
from a file as the file had it, except where it was changed, which is what an
archive operator expects of an editor such as `dcmodify`. `go-dicom modify`,
`anonymize` and `convert-multiframe` write this way. In this mode:

- An element unchanged since it was read (`DataElement.Original`) is written from
  the bytes read, under the VR the file wrote: a UN stays UN (PS3.5 6.2.2), a
  text keeps its padding and its character set (§6).
- Each sequence and item keeps the length form it had, defined or undefined
  (PS3.5 7.5), its length counted again when something inside changed.
- Group lengths, (gggg,0000), are recounted from the group as written, the
  File Meta Information Group Length included; a stale one in the source is
  corrected. The (7FE0,0000) of encapsulated Pixel Data counts its Sequence
  Delimitation Item (it used to be written 8 bytes short). This holds without
  Preserve too.
- A value of odd length is padded to even length (PS3.5 7.1.1), with the pad
  character of its VR: a space for the character strings, NUL for UI and the
  binary VRs.
- The meta is the file's (`filewriter.MetaFromFile`): every element of group
  0002, those `FileMetaInfo` has no field for in `OtherElements` (Private
  Information Creator UID and Private Information, Source Application Entity
  Title), and the preamble, which can be a TIFF header or anything else; a
  preamble that is not 128 bytes is written as zeros (PS3.10 7.1). `modify`
  keeps the file's meta and preamble and names itself as the implementation;
  `anonymize` writes a meta of its own and carries no Private Information.
- Bytes are kept only in the transfer syntax the data set was read in. Written
  in another syntax, or built in memory, a data set is written as without
  Preserve. Elements are still written in ascending tag order, and a structure
  the reader had to repair (an element written implicitly in an explicit VR data
  set, an element cut short, a repeated tag) is written conformant.

Over pydicom's 78 corpus files, read and written back in preserve mode with
nothing changed (`scripts/check/roundtrip -preserve`), 66 are byte-identical.
Each of the other 12 differs for a stated reason: four have no File Meta
Information (`no_meta.dcm`, `rtstruct.dcm`, `ExplVR_LitEndNoMeta.dcm`,
`ExplVR_BigEndNoMeta.dcm`) and are written with a preamble and one; two are
truncated (`MR_truncated.dcm`, `rtplan_truncated.dcm`) and lose the element
cut short (§8.4); two have a meta that lacks a Type 1 element, its Transfer
Syntax UID (`meta_missing_tsyntax.dcm`) or its group length
(`no_meta_group_length.dcm`), which is written; one holds a private value of
odd length (`nested_priv_SQ.dcm`), padded; one holds implicit VR elements in an
explicit VR data set (`SC_rgb_jpeg.dcm`), written explicit; one is deflated
(`image_dfl.dcm`), its data set the same but compressed again to other bytes;
and one carries stale group lengths (`693_J2KI.dcm`), recounted. pydicom reads
all 78 back.

A DICOM JSON or XML element whose VR PS3.5 6.2 does not define ("ZZ", "0") is
read as UN with its value's bytes and a warning naming the tag and the VR, and
the Part 10 writer writes UN for any VR PS3.5 6.2 does not define; pydicom and
dcmdump read the result.

Every file the command line and the library write as a result, DICOM or not
(`convert`, `codify -output`, `tag-doc -output`, `wado`, `anonymize -uid-map`,
`Dataset.SaveJSON`, the image exports, bulk data files, `storescp`), is written
to a temporary file beside the destination and renamed over it once complete: a
failed or interrupted write leaves the file that was there and no temporary
file. A new file has the permission its writer asks less the umask (0644 for
most, 0600 for the UID map and `dcmstore`'s instances and index); a file written
over keeps its own. `dicomdir --copy-to` never replaces a file that is already
there.

### 8.4 Truncated files

An element declaring more bytes than the file holds is **dropped**, with the
elements before it kept and a warning naming the offset. pydicom instead returns
the element with whatever bytes were present.

This is a deliberate difference. A partially read pixel buffer handed back as
PixelData can be rendered as an image with nothing looking wrong, and for a value
the caller cannot tell is short, dropping it is safer than shortening it. Two
files in pydicom's own corpus — `MR_truncated.dcm` and `rtplan_truncated.dcm` —
show the difference: pydicom reports 72 and 32 elements, go-dicom 71 and 31, and
the missing one is incomplete in both cases.

Anyone migrating from pydicom and relying on partial values should know this
before it surprises them; the warning carries the offset needed to recover the
bytes directly.

### 8.5 Service classes

The dictionary defines UID constants for far more SOP classes than have a
service behind them, in three tiers.

**Dedicated handlers.** Verification, Storage, Query/Retrieve, Storage Commitment,
Modality Worklist and Unified Procedure Step each have a handler interface that
models the service: `StorageHandler`, `FindHandler`, `WorklistHandler`,
`UPSHandler` and so on.

Unified Procedure Step covers the **Push** and **Watch** SOP classes.

Push is N-CREATE, N-SET, N-GET, and N-ACTION for changing state and requesting
cancellation. An N-GET returns the attributes its Attribute Identifier List
names (with Specific Character Set), or every attribute when the list is empty
(PS3.7 10.1.2.1.4). `UPSHandler` enforces the transition table in PS3.4 CC.1.1 and the
Transaction UID that stops two performers claiming one step, over a `UPSStore`
the caller supplies.

Watch is subscription and event reporting. Give `UPSHandler` a
`UPSSubscriptionStore` — `NewUPSMemorySubscriptions()` is one — and N-ACTION
types 3, 4 and 5 are honored. All three targets in PS3.4 CC.2.3 are supported:
a step's own SOP Instance UID, the well-known Global Subscription instance, and
the Filtered Global instance with matching keys. A global subscription is
consulted when an event happens rather than expanded when it is made, so it
covers steps created after it.

The events are those of PS3.4 CC.2.4.3: a subscription is sent the initial UPS
State Report of its step, of every step for the Global Subscription with
Deletion Lock, and of each step the filter matches for a Filtered one; a step
created is reported SCHEDULED, with its Input Readiness State, and UPS
Assigned when it names a station or a performer (a Type 2 sequence present
but empty names none); an N-SET is reported as a State Report when it changes
Input Readiness State, UPS Assigned when it sets the station or performers,
and Progress when it sets the progress information; a Cancel Request names
the Requesting AE. Each AE holds at most `UPSService.MaxSubscriptionsPerAE`
subscriptions (1024), past which a new one is 0213H.

The SCP Status Change Event (event type 4) is sent by
`UPSService.ReportSCPStatus`. CC.2.4.3: "Each time the SCP is restarted, the
SCP shall send an SCP Status Change Event. The SCP, if it knows it is going
down, may send an additional SCP Status Change Event before it is shut
down." It goes to every AE of `UPSService.FallbackAEs` (the fallback list
CC.2.4.3 requires, since a restart may lose the subscription lists) and to
every AE holding a subscription, global or to a step, each once, with SCP
Status (0074,1242) `RESTARTED` or `GOING DOWN`, and Subscription List Status
(0074,1244) and Unified Procedure Step List Status (0074,1246) `WARM START`
or `COLD START`: all three are Usage 1 in Table CC.2.4-1, so GOING DOWN
carries the two list statuses too, saying what the SCP expects to keep. Its
SOP Instance UID is the well-known UPS Global Subscription instance, since
the event is about the SCP rather than a step. The library does not know
when an application's SCP starts or stops: the application calls it with
RESTARTED once the server listens and with GOING DOWN before
`Server.Shutdown`. `upsscp` does both, with both lists COLD START (they are
held in memory) and its `-subscriber` AEs as the fallback list; GOING DOWN
reaches a UPS-RS subscriber over its WebSocket before the connection is
closed. A delivery that fails is reported through `OnEventReportError` and
not retried ("the SCP has no obligation to queue or retry").

A UPS Push SCU receives no events unless it subscribes: CC.2.4.2 has an SCU
"that wishes to start/stop receiving N-EVENT-REPORTs about UPS instances
... subscribe/unsubscribe as described in" CC.2.3.2, and CC.2.4.3 sends
each event to the AEs whose subscription state is Subscribed, or Global
Subscription, "with Lock" or "w/o Lock". Creating a step does not subscribe
its creator: a scheduler that wants to hear of the step it pushed subscribes
to it (or globally), as any other watcher does.

Every UPS N-GET, N-SET, N-ACTION and N-EVENT-REPORT names the UPS Push SOP
Class as its Affected or Requested SOP Class UID on whichever UPS context it
is sent: "Since all UPSs are created as instances of the UPS Push SOP Class,
the Requested SOP Class UID (0000,0003) in the N-ACTION request shall be
the UID of the UPS Push SOP Class" (CC.2.1.2, CC.2.2.2, CC.2.3.2; N-SET
CC.2.6.2, N-GET CC.2.7.2, N-EVENT-REPORT CC.2.4.3), "regardless of the
negotiated Abstract Syntax UID" (CC.3.1.1). The SCU named the class of the
context instead (Pull, Watch or Event); `SCU.NGet`, `NGetAttributes`,
`NSet`, `NAction` and `NEventReport` now name Push when given a UPS class,
and the SCP, as before, accepts any UPS class on any UPS context. Checked
against pynetdicom as the SCP and as the event receiver.

Events are delivered by `Server.ReportUPSEvent`, over an association the SCP
opens back to the subscriber — the same shape as a deferred storage commitment
result, and using the same address map. Set `UPSHandler.Notifier` and a state
change or cancellation request reports itself to every subscriber. A subscriber
that cannot be reached does **not** fail the N-ACTION: the transition is already
stored, and refusing it would leave the SCP and the performer disagreeing about
the step. `OnEventReportError` is how that failure is surfaced.

That association proposes the UPS Event SOP Class alone, with SCP/SCU role
selection asking for the SCP role only: the SCP opens it but stays the side
that sends N-EVENT-REPORT, and PS3.7 D.3.3.4 otherwise takes the requestor
for the SCU, as a deferred storage commitment result does (PS3.4
J.3.3.1.2). It proposed every UPS class with no role selection before, which
pynetdicom accepted and a receiver that holds to roles refused; dcm4che's
`upsscu -O receive` refused every context. `upsscp` also accepts the UPS
Event SOP Class on an association a subscriber opens to it. Checked against
dcm4che 5.35.2 `upsscu`: it creates, reads and subscribes to a step at
`upsscp` and receives the step's State Report and, when `upsscp` is
stopped, the SCP Status Change GOING DOWN, each naming UPS Push.

Without a `UPSSubscriptionStore` the subscription actions are still **answered
as unsupported rather than accepted**, since a subscription the SCP does not
keep leaves the requestor waiting for reports that cannot arrive.

The workflow is exercised against pynetdicom in `network/interop_ndimse_test.go`,
and the event path end to end in `network/upswatch_test.go`.

As an SCU, `SCU.ChangeUPSState`, `RequestUPSCancel`, `SubscribeUPS` (one
step, or the global subscription with an empty UID), `SubscribeUPSFiltered`,
`UnsubscribeUPS` and `SuspendGlobalUPSSubscription` build the attributes of
PS3.4 CC.2 and send each on the SOP class that defines its action. Event
reports an SCP sends on the subscriber's own association are received with
`SCU.ReceiveUPSEvent` or `ServeUPSEvents`, or `SCUConfig.OnUPSEvent`, each
answered with an N-EVENT-REPORT-RSP; a wait canceled while the association is
idle leaves it usable, to unsubscribe and release. The event types are named
as PS3.4 Table CC.2.4-1 numbers them: 4 is SCP Status Change
(`UPSEventSCPStatusChange`) and 5 UPS Assigned (`UPSEventAssigned`);
`UPSEventSOPInstanceUIDAssigned`, which named 4 wrongly, is deprecated.
`upsscu` does N-CREATE, Request Cancel, N-GET (`-attrs` for an Attribute
Identifier List), N-SET, Change State and C-FIND, and `-watch UID|global`
subscribes and prints each event report until interrupted or `-max-events`,
then unsubscribes; `-port` also receives reports an SCP sends on associations
it opens to the watcher, which is how this library's UPS SCP delivers them.
The UPS SCP read Deletion Lock from (0074,1200), Scheduled Procedure Step
Priority, so a lock was never recorded and a filtered global subscription on
priority lost that key; it is now read from (0074,1230).
`scripts/check/interop.sh` runs a step's life against pynetdicom.

**MPPS has a typed handler; print management is built from the N-DIMSE
primitives.** `MPPSHandler` serves Modality Performed Procedure Step N-CREATE
and N-SET over an `MPPSStore` (`MPPSMemoryStore` by default) and keeps the
state machine of PS3.4 F.7.2: an N-CREATE must be IN PROGRESS (absent 0120H,
another value 0106H), a duplicate UID is 0111H, an N-SET to a step not held is
0112H, and one to a COMPLETED or DISCONTINUED step is 0110H with Error ID A710,
"Performed Procedure Step Object may no longer be updated" (Table F.7.2-2).
`OnCreate` and `OnSet` may refuse before anything is stored; which attributes
a final step must hold is left to `OnSet`. An SCP on its default abstract
syntaxes accepts MPPS when its handler is an `MPPSHandler` or embeds one.
`SCU.CreateMPPS` and `SetMPPS` refuse, before sending, a status the SCP would
refuse. Basic Grayscale Print Management has no dedicated abstraction, but it
is built entirely from N-CREATE, N-SET, N-ACTION and N-DELETE, all of which
are implemented in both directions; a caller adds the SOP class with
`SetSupportedAbstractSyntaxes` and implements the handlers, as pynetdicom
serves it.
Both workflows are exercised against pynetdicom — MPPS in both directions, print
management as film session, film box, image box and print action. The
`mppsscu` command reports a step as an SCU: an N-CREATE IN PROGRESS with every
attribute PS3.4 Table F.7.2-1 requires at creation, Type 2 ones empty when no
flag gives them, then an N-SET to COMPLETED or DISCONTINUED with the end date
and time and a Performed Series Sequence; a DICOM JSON object adds what the
flags do not cover. `scripts/check/interop.sh` runs it against pynetdicom's
MPPS SCP. dcmtk has no MPPS tool to compare with. dcm4che 5.35.2 is checked
both ways: its `mppsscu` reporting a CT image's step into an `MPPSHandler`
(COMPLETED, the image in the Performed Series Sequence), and `mppsscu`
reporting a step into its `mppsscp`, which keeps it.

Relevant Patient Information Query, Display System, Media Creation Management
and the two event logging classes are the same shape: C-FIND or a single
N-service against a well-known instance, with UID constants and
presentation-context helpers provided.

All of them are now exercised end to end:

| SOP class | Verified by |
|---|---|
| Relevant Patient Information Query (all three) | A C-FIND over a real association, and against pynetdicom in `scripts/check/interop.sh`, which reports the abstract syntax it received |
| Display System | An N-GET for the well-known instance `1.2.840.10008.5.1.1.40.1`, asserting the SCP is asked about that instance and not another |
| Non-patient object information models | A C-FIND for hanging protocol, color palette and generic implant template, and against pynetdicom, which confirms the identifier carries **no** QueryRetrieveLevel |
| Media Creation Management | Against pynetdicom in both directions (`network/interop_mediaevent_test.go`, run by `scripts/check/interop.sh`): N-CREATE of a request with a Referenced SOP Sequence, N-ACTION 1 to initiate it, N-GET of its Execution Status. Each side reports the instance, action type and attributes it read |
| Procedural Event Logging, Substance Administration Logging | Against pynetdicom in both directions, the same way: N-ACTION 1 to each class's well-known instance, a Content Sequence item for the procedural event and a Product Name for the substance |

pynetdicom 2.1 serves all three classes, so none of them is tested against
go-dicom alone. Writing these tests found two defects in the N-DIMSE
primitives, recorded on their own: an SCU left the data set of an N-CREATE,
N-SET, N-ACTION or N-EVENT-REPORT response unread, so the next operation
read it as its response (#379, fixed, as is the SCP's mirror of it, which
never sent the data set its handler returned, #399; the MPPS SCP test now
checks that pynetdicom receives the attribute list); and an SCP never gave an
N-GET handler the Attribute Identifier List (#380, fixed: the media creation
SCP test now asserts the handler is given the two tags pynetdicom asks for, in
order). The media creation SCP answers N-CREATE without an attribute list.
The SCU sends an Attribute Identifier List with `SCU.NGetAttributes` (#486);
pynetdicom's N-GET SCP receives the tags in the order given and returns only
those attributes. `SCU.NGet` sends none, which asks for every attribute.

Writing those tests found a defect in the documented path.
`NonPatientObjectPresentationContexts` proposed only the five *storage* classes
and none of the information models, so the helper meant for these services could
store a hanging protocol and never query for one. It now returns both halves —
see `AllNonPatientSOPClassUIDs`.

**UIDs only.** The remaining constants have no service behind them and nothing
exercising them: inventory and repository query, RT machine verification, and
the well-known instances the logging and print services are addressed through.

The non-patient object information models and the retrievals rooted at the
instance (Composite Instance Root Retrieve, Composite Instance Retrieve Without
Bulk Data) were in this tier and have moved up: `dcmstore` answers them from
the instances it holds. A non-patient C-FIND reads each stored instance of the
model's storage classes and matches it whole, so any attribute of the model's
tables is a key, sequences included; the same search answers the Non-Patient
Instance service of DICOMweb (section 4.1). Checked against pynetdicom.

They are present so a caller can name them, and the set matches pynetdicom's
exactly — 256 SOP class UIDs, each value checked against pynetdicom's own table
rather than transcribed. Treat them as a starting point rather than as support.

### 8.6 Media, Key Object Selection and video

`fileset.Builder` writes a DICOMDIR from each instance's File ID and header
alone, keeping only the record keys of PS3.3 F.5 (about 720 bytes an
instance at 50,000), through the same code as `FileSet.WriteDICOMDIR`, whose
output is byte for byte what it was; read back by pydicom's `FileSet` and
dcmtk's `dcmdump` without error. An invalid File ID (PS3.10 8.5), a missing
Study, Series, SOP Class, SOP Instance or Transfer Syntax UID, and a
duplicate File ID or SOP Instance UID are refused when added, with typed
errors. `ReadDICOMDIRWithOptions` bounds the records built
(`ErrTooManyRecords`), and `Record.HasValidFileID` says whether a record's
Referenced File ID is a valid File ID; `Record.Path` does not validate.

Each record takes the Directory Record Type PS3.3 F.5 gives its SOP class,
from a table generated from PS3.3 and PS3.4 (`scripts/gen/directory-records.py`);
a class outside those tables (DICOS, DICONDE, a class newer than them)
takes the type its registry name names, and only one whose name names no kind falls to the type most
classes of its arc take. A private class is PRIVATE, with its class as Private
Record UID (0004,1432). HANGING PROTOCOL, PALETTE, IMPLANT, IMPLANT ASSY,
IMPLANT GROUP and INVENTORY records are at the root, with no STUDY or SERIES
above them (Table F.4-1). Each record carries every Type 1 and 2 key of its
F.5 table (2026e), and its Type 1C and 2C keys when their condition holds;
numeric keys are copied as they are.

`sr.ReadKeyObjectSelection` reads a Key Object Selection Document (TID 2010):
its title, Document Title Modifiers, description, IMAGE, COMPOSITE and
WAVEFORM references with frame and segment numbers, Current Requested
Procedure Evidence Sequence and Identical Documents Sequence, bounded by a
number of references the caller gives. The CID 7010 titles are constants,
checked against PS3.16; `IsRejection` is true for 113001, 113037, 113038 and
113039, and `IsRejectionWithdrawal` for 131360, Rejection Withdrawn.

`DecodedPixelSize` and `DecodedFrameSize` give, from the header alone, the
bytes decoding produces: 1-bit images packed, YBR 4:2:2 as three samples a
pixel (what the decoders return), Float and Double Float Pixel Data;
overflow is `ErrPixelSizeOverflow`. Checked against the decoders on nine
pydicom files.

The frames of a video (MPEG-2, MPEG-4 AVC/H.264, HEVC/H.265) are one
bitstream and are not read one by one from the file: `FrameReader` and
`FrameRanges` refuse them with an error matching `filereader.ErrVideoFrames`
and `dataset.ErrUndecodedSyntax`. They are decoded from the stream instead,
in pure Go, by `dataset.DecodeVideo` and `dataset.VideoFrames`, which
`DecodedPixelData`, `DecompressInPlace`, rendering, DICOMweb and
`convert --frame` use, to RGB for YBR_PARTIAL_420 (the data set says RGB once
decoded) or to the luma for MONOCHROME2. The conversion is the one the stream
describes: for H.264 and H.265 the matrix_coefficients and
video_full_range_flag of its video usability information, for MPEG-2 the
matrix of its sequence display extension (ITU-T H.273 Table 4: BT.709, FCC,
BT.601, SMPTE 240M, BT.2020, identity and YCgCo; BT.2020 constant luminance
is converted as BT.2020). A stream that describes none, or a matrix H.273
derives from the color primaries, is converted by the inverse of PS3.3
C.7.6.3.1.2, BT.601 limited range, as FFmpeg converts it. The color
primaries and transfer function are not converted: the samples are given
in the stream's own RGB. A frame deeper than 8 bits is two
bytes a sample, at its own depth; in `.108`, whose data set says 16 bits
allocated and 10 stored, an 8-bit stream is given at 10 bits.

- MPEG-2 (`.100` to `.101.1`), and the MPEG-1 video it includes: every
  frame, I, P and B, frame and field pictures, every prediction mode, in
  4:2:0, 4:2:2 and 4:4:4. The scalable extensions (ISO/IEC 13818-2 7.7 to
  7.11), which no profile DICOM names uses, are refused.
- H.264 (`.102` to `.106.1`): I, P and B slices, CAVLC and CABAC, every
  macroblock type and partition, spatial and temporal direct prediction,
  explicit and implicit weighted prediction, long-term references and memory
  management, frame, field and MBAFF pictures, slice groups (FMO), arbitrary
  slice order, the 8x8 transform and scaling matrices. The profiles PS3.5
  names (Main, High, Stereo High, and the constrained Baseline streams
  their decoders read) and those it does not: Extended, High 10, High 4:2:2 and High 4:4:4,
  their Intra forms and CAVLC 4:4:4 Intra, in every chroma format at 8 to 14
  bits, with lossless transform bypass and 4:4:4 coded as separate color
  planes. The Extended profile decodes whole: slice data partitioning
  (7.3.2.8, 7.3.2.9), SP and SI slices, switching or not (8.6.1, 8.6.2). A
  redundant picture is skipped and its primary picture decoded (8.2.1).
- The views of an H.264 MVC stream (Stereo High, Multiview High; Annex H):
  `DecodeVideo` gives the base view, and `compress.VideoLayers` and
  `DecodeVideoLayers` (and the `Dataset` methods of the same names) list and
  decode every view.
- HEVC (`.107`, `.108`): intra pictures and those predicted from others, P
  and B slices, of version 1 (Main, Main 10, Main Still Picture), of the range
  extensions (4:0:0 to 4:4:4, 8 to 16 bits, and every tool of the range
  extension parameter sets: transform skip extensions, implicit and explicit
  residual DPCM, extended precision, persistent Rice adaptation, CABAC bypass
  alignment, cross-component prediction, chroma QP offset lists, intra
  smoothing disabled, the SAO offset scale) and of the screen content coding
  extensions (palette mode, intra block copy, adaptive motion vector
  resolution, the adaptive color transform, YCgCo-R lossless included, intra
  boundary filtering disabled). Tiles, wavefront parallel processing,
  dependent slice segments, PCM, transform skip and bypass, scaling lists,
  the deblocking filter and sample adaptive offset throughout.
- Multilayer HEVC (MV-HEVC, SHVC, and the alpha and depth layers; Annexes F
  to H): `DecodeVideo` gives the base layer, the NAL units of the other
  layers passed over as 7.4.2.2 tells a decoder of Annex A's profiles to, and
  `DecodeVideoLayers` decodes every layer, with the resampling of its
  reference layers' pictures (spatial and bit depth scalability, reference
  layer offsets and phases, H.8.1.4), the color mapping of color gamut
  scalability (H.8.1.4.3), picture order count resets (F.8.3.1) and scaling
  lists inferred from another layer. A stream with no picture of layer 0
  gives its lowest independent layer as its frames.

A frame predicted from a frame the stream does not hold (a stream that starts
at a picture that is not a random access point, the leading pictures of an
open GOP, a broken link) is never decoded wrongly: it is refused with an error
that is `dataset.ErrUndecodedSyntax` and `video.ErrInterFrame`, a
`*video.InterFrameError` naming the nearest frames that decode, and the frames
after it still read. HEVC leading pictures before the first random access
point, and RASL pictures skipped there, are not output (C.5.2), and so not
reported as undecoded. A stream that uses a
coding these decoders do not decode is refused with an error that is
`ErrUndecodedSyntax` and `compress.ErrVideoNotDecoded` naming it:

- H.264: a `profile_idc` they do not know, from the headers; an SP or SI slice
  deeper than 8 bits, in a chroma format other than 4:2:0 or in CABAC, which
  the Extended profile never codes and 8.6 has no rule for; and, at the
  first slice that uses them, two cases no reference decoder's output can
  check: an intra macroblock beside an SI macroblock in an SI slice with
  constrained intra prediction, and in a view of an MVC stream other than
  its base, a B slice that predicts from another view with temporal direct
  prediction or implicit weights.
- HEVC: a bit depth above 16, separate color planes, and a base layer outside
  the stream (`vps_base_layer_internal_flag` 0), with the layers predicted
  from it. Of the layers `DecodeVideoLayers` decodes, two are refused because
  no reference decoder decodes them, so nothing could check a decoding: a
  layer predicted from a reference layer of another chroma format, and color
  gamut scalability from a reference layer that is not 4:2:0. The HM-based
  SHVC reference software (SHM 12.4) can neither write nor decode either: its
  encoder takes one chroma format for every layer, its decoder never
  resamples for a change of chroma format and scales chroma positions by the
  luma factors, and its color mapping walks the chroma on a 4:2:0 grid
  whatever the format. No H.265.1 stream has either.

A decoder registered with `compress.RegisterVideoDecoder` (a cgo binding, an
ffmpeg process) takes the place of this module's and decodes what it can.
Before a frame is allocated, its size is checked against a bound no smaller
than the largest picture the codec's levels allow (level 6.2 for H.264 and
H.265), the layers of a multilayer stream together within what one layer at
that level may hold, and a stream of another frame size or count than the
data set says is refused for decoding (its bytes are still kept and served
whole).

DICOMweb serves a video whole, in the media type of PS3.18 Table 8.7.3-5
(`video/mpeg`, `video/mp4`, `video/H265`), as its Pixel Data bulk data, its
frames and its rendered resource for a video `Accept`. Any other form of a
frame (`application/octet-stream`, a rendered picture, a thumbnail) is made
from the decoded frames; a frame that does not decode is 406 before anything
is sent, naming the nearest frames that decode.

*Verified* against the reference decoders' output of the conformance
suites, sample for sample, and against ffmpeg (CI's video job runs every
check below, and fails if a suite was skipped):

- MPEG-2: the 43 streams of ISO/IEC 13818-4, 1,475 frames, as the MSSG
  reference decoder `mpeg2decode` decodes them (IEEE 1180 IDCT); 41 of them,
  1,379 frames, as ffmpeg decodes them with its simple IDCT (the other two,
  which ffmpeg decodes otherwise, only against `mpeg2decode`); and 42
  generated streams, 462 frames.
- H.264: all 256 streams of H.264.1, the Baseline, Extended, Main, High,
  High 10, High 4:2:2 and High 4:4:4 profiles and MVC: 3,900 intra and 21,569
  inter frames match the JM reference decoder's output, or for the
  professional profiles' streams, which carry none, the MD5 of JM's or
  ffmpeg's; JM 19.1, with a fix to the chroma DC of its SP slices,
  gives the same output for every one. The 30 views other than the base
  of the 20 MVC streams match JMVC 8.5 (15 of them JM too). Five streams JM's
  own encoder wrote for slice data partitioning, SI slices and switching SP
  slices, which no H.264.1 stream has, match JM 19.1 (`internal/h264/testdata`).
  212 streams libx264 writes match ffmpeg's frame for frame.
- HEVC: all 147 streams of H.265.1 version 1 (9,203 frames, 8,754 of them P
  or B), all 49 of the range extensions and all 15 of the screen content
  coding extensions (186 frames, against the MD5s of HM 16.21 with SCM 8.8;
  ffmpeg 9.0.1 decodes none of them) match the HM reference decoder's
  output, by the MD5 each zip gives or frame by frame against a decoder whose
  whole output matched it. Of the MV-HEVC and SHVC conformance streams, 189
  of their 190 layers, 2,477 pictures, match the reference decoder's MD5s;
  the 190th belongs to a stream whose base layer is outside it, and is
  refused. Streams libx265 writes,
  at 8 and 10 bits, monochrome, odd sizes, several slices, WPP and lossless,
  match ffmpeg's frame for frame.

### 8.7 Validation against the IOD

`go-dicom validate` and package `validate` check an instance against the IOD
of its SOP class, with tables generated from PS3.3 and PS3.4 (the edition is
printed): module usage, attribute Types 1, 2 and the value of a present 1C,
value multiplicity from PS3.6, Enumerated Values and Defined Terms where the
tables list them, and item counts where a sequence's description states them.
The Shared and Per-Frame Functional Groups of the 29 enhanced IODs with a
Functional Group Macros table are checked against it: usage, where a macro may
be, one per-frame item for each frame, and each macro's attributes. Each
overlay group (6000 to 601E, even) is checked on its own against Overlay
Plane, and against Multi-frame Overlay, Overlay Activation and the US overlay
subtype when it holds one of their attributes, its findings named by the
group's own tag; odd 60xx groups are private.

A condition PS3.3 states in one of a set of fixed sentence forms naming
attributes by their tags is evaluated: "... is present", "... is not present",
"... has a Value of X", "... Value 1 is X or Y", "... is not X", "... has a
Value other than X", "... is greater than 1", "... contains an Item with the
value (code)", "... points to (tag)", "Required for the first Item", an
attribute "of this Frame", and several of these joined by "and" or by "or",
with or without "May be present otherwise". A few are read by hand, each with
its section: Laterality for a paired structure (PS3.16 Tables L-1 and L-5),
Patient Orientation for an image whose IOD requires neither Image Orientation
(Patient) and Image Position (Patient) nor Image Orientation (Slide), Pixel
Aspect Ratio, which "shall not be present" beside a physical pixel spacing
(PS3.3 C.7.6.3), the Single-Frame CT Series module's SOP Class UID condition,
and
the conditions on something the data set records only in what the condition
is for ("Required if cardiac synchronization was applied"), which neither
require nor forbid. `go-dicom validate -coverage` prints how many are
evaluated in 2026e:

```
Conditions of PS3.3 2026e evaluated:
  Type 1C and 2C attributes     1428 of 1896 (75%), 160 of them by its own presence
  Conditional modules            233 of  323 (72%), 188 of them by its own presence
  Conditional functional groups  108 of  171 (63%), 32 of them by its own presence
```

Any other condition is prose: a Conditional module, an absent Type 1C or 2C
attribute and a macro included under a condition whose condition is prose are
reported as not checked, never passed. A Conditional or User Option module is
present when an attribute only it names is in the data set; an attribute a
Mandatory module of the IOD names too does not make it present.

Beyond the module tables, each on unless turned off (`validate.Options`, and
`-vr=false`, `-cid=false`, `-consistency=false`, `-retired=false`,
`-private=false` on the command line):

| Check | What it reports | Severity |
|---|---|---|
| Value Representation | The form of every value, at any depth: its characters, length, date, time, number and UID syntax, PN groups and components, padding (PS3.5 6.2 and Table 6.2-1); a UID under iso or itu-t whose second arc ITU-T X.660 Annex A does not assign (under iso 0 to 3, under itu-t 0 to 5 or 9); the values of the File Meta Information too | Error |
| Context Group | A code not in the context group PS3.3 names for the attribute (PS3.16 Annex B, generated); a deprecated coding scheme (PS3.16 Table 8-1) | Error for a non-extensible group the attribute is defined by, Warning otherwise |
| Consistency | Bits Allocated, Bits Stored and High Bit (PS3.5 8.1.1); Samples per Pixel for the Photometric Interpretation (PS3.3 C.7.6.3.1.2); the length of native Pixel Data; the Basic Offset Table (PS3.5 A.4); the File Meta Information against the data set (PS3.10 7.1) and each of its elements against PS3.10 Table 7.1-1 (Type 1 present with a value, the VR PS3.6 gives, the group length the length of the rest); one UID for two things (PS3.5 9); the evidence of an SR document (PS3.3 C.17.2.3); LUT Data against its LUT Descriptor in the Modality, VOI and Presentation LUTs (PS3.3 C.11.1.1.1, C.11.2.1.1, C.11.6.1.1), 8-bit data held in 16-bit words among it; a Referenced Frame Number of an instance whose IOD is not multi-frame (PS3.3 Table 10-3); a Referenced Series Sequence that references no instance (PS3.3 C.12.2) | Error |
| Retired | An attribute PS3.6 retires, and a Group Length in a data set (PS3.5 7.2) | Warning |
| Private Data Elements | A private element without the Private Creator of its block; a Private Creator that is empty, not LO, of more than one value, outside the Default Character Repertoire or the same as another in its group (PS3.5 7.8.1) | Error |
| Not in IOD (`-not-in-iod`, off by default) | A standard attribute no module of the IOD names (PS3.3 A.1.3) | Warning |

Not checked: whether the instances a reference names exist; whether an arc of
joint-iso-itu-t (2) or a deeper arc is allocated, which needs the OID registry
(the second arc under iso, 0 to 3, and under itu-t, 0 to 5 or 9, is checked);
compound prose conditions other than those read by hand; the functional
groups of Enhanced MR Color Image, whose macros table is not its own, and SR content trees nested deeper than twelve
levels of one table. Pixel Data and other bulk values are checked for presence
and length, not decoded.

**Compared with dciodvfy.** `TestValidateAgreesWithDciodvfy`
(`internal/cli/validate_dciodvfy_test.go`) runs `go-dicom validate` and David Clunie's
dciodvfy (dicom3tools) over the same files: every file with a DICOM preamble in
pydicom's test corpus and in this repository's `testdata`, 169 in all. It runs
in continuous integration. What each reports is brought to one form (the path,
the class of rule, the severity), and each finding of severity Error that one
tool reports and the other does not must be explained in
`internal/cli/testdata/dciodvfy/exceptions.txt`, as dciodvfy wrong (citing the
standard), a difference of policy (both defensible, the line says how), a rule
validate does not model yet, or validate wrong; a disagreement with no line
fails the test. Warnings are counted, not gated: dciodvfy warns of much the
standard does not ask (DICOMDIR readiness, the ACR-NEMA person name form).

```
dciodvfy parity: 169 files compared (8 only dciodvfy knows the IOD of, 10 only validate)
class            agree ours only  theirs only
cid                 55         2            0
consistency         51         0            3
defined              2         0            7
dicomdir             0         0          218
enumerated           1         0           11
items                0         0            2
not-in-iod         173         7           19
private              8         3           20
read                 0         0           43
retired             39         7            0
type              1818         4          122
value                0         0          108
vr                  26         0           47
vr-dictionary        0         0           15
  ours/error/policy                    7
  ours/warning/unexplained             16
  theirs/error/policy                  229
  theirs/error/theirs-wrong            11
  theirs/warning/unexplained           375
```

Of the Errors only one tool reports, none is validate wrong. 229 that only
dciodvfy reports are policy: among them, Laterality with no body part recorded
to look up in PS3.16 Table L-5 (validate neither requires nor forbids it), Value
3 of a CT's Image Type (PS3.3 asks only Values 1 and 2), and a UID root under
joint-iso-itu-t (2.22) whose allocation needs the OID registry. 11 are dciodvfy wrong, each with its
section: a Multiplex Group Time Offset present where PS3.3 C.10.9.1 says it may
be, YBR_FULL and YBR_FULL_422 in a Secondary Capture image (Defined Terms, PS3.3
C.7.6.3.1.2), the length of native YBR_FULL_422 Pixel Data (two samples of
every three), and a Modality LUT whose entries need not reach the top bit (PS3.3
C.11.1.1.1). None is left as a rule validate does not model. The 7 only validate reports are policy: a module present through
its Type 3 attributes, whose Type 1 and 2 attributes validate then requires and
dciodvfy does not, and a private element without its Private Creator, which
PS3.5 7.8.1 makes an error and dciodvfy a warning.

Before this comparison, validate's findings were compared with PS3.3 by hand
for fifteen corpus files of thirteen IODs (#408, #482).

### 8.8 Multi-frame conversion and the Enhanced view

Package `multiframe` and `go-dicom convert-multiframe` convert CT, MR and PET
images between the Classic single-frame IODs and the enhanced multi-frame form:

- **Classic to enhanced.** The Classic images of a series become one Legacy
  Converted Enhanced CT, MR or PET image (PS3.3 A.70, A.71, A.72), a frame for
  each image. What every frame shares is in the Shared Functional Groups
  Sequence or at the top level, what differs is per frame (C.7.6.16), and an
  attribute goes where the IOD's tables put it: to a module of the IOD, to the
  Functional Group Macro whose table holds it, or to the Unassigned Converted
  Attributes (C.7.6.16.2.25). Those tables are the ones `validate` generates
  from PS3.3; only the attributes whose tag differs between the two forms are
  written in the package, each with its section. Image Frame Conversion Source
  names each source image. MONOCHROME1 is written MONOCHROME2 with its samples
  inverted (A.70.3.1); an image whose Rescale Slope or Intercept is not the
  identity cannot be, and is refused. Compressed pixel data is decoded, and the
  result is Explicit VR Little Endian (Implicit VR Little Endian when the source
  is).
- **Enhanced to classic.** An enhanced or Legacy Converted image becomes one
  Classic image for each frame, with the top-level attributes, those of every
  Functional Group Macro in the shared item and the frame's own, and the
  Unassigned Converted Attributes, which win. A true Enhanced instance holds
  attributes with no Classic equivalent; they are left out and named
  (`Classic.Dropped`). `Options.ReuseSourceUIDs` gives the images the UIDs of
  the Classic images an instance was converted from, where it records them.

Every converted instance has a SOP Instance UID derived from what it was made
of (`uid.Derive`, a name-based UUID under `2.25`), so converting the same
images again gives the same UIDs, and a Contributing Equipment Sequence item
for the conversion, as PS3.4 C.3.5 asks of an archive's converted instances.
The command line keeps the source's Specific Character Set and the bytes of its
text (preserve mode, §8.3). A converted image passes `validate` with no new
error, and a round trip restores every attribute and pixel of the source.

`multiframe.ApplyView` presents a stored set in the Query/Retrieve View
(0008,0053) a request names (PS3.4 C.4.1.2.2.2, C.4.2.2.2.2, C.4.3.2.2.2):
`CLASSIC` converts each enhanced CT, MR or PET image to Classic images,
`ENHANCED` converts the Classic images of each series, in Instance Number order,
to a Legacy Converted Enhanced image, and other instances are in the view as
they are. The conversion is deterministic, as C.3.5 requires, so a C-FIND and
the C-MOVE after it agree on each instance; `ViewResult.Conversions` says which
UIDs replace which, and a set that cannot be converted is in the view as
received and named in `Unconverted`. An instance that refers to a converted
one, or to one so updated, is in the view as a new instance of its SOP class
(C.3.5, "The specific requirements for the conversion of other instances"):
a derived SOP Instance UID and Series Instance UID, a Conversion Source
Attributes Sequence naming it, and its references changed. A reference to an
enhanced image made Classic images becomes one to each frame's image that its
Referenced Frame Number names (every frame when it names none); one to a
Classic image made a frame becomes one to the enhanced image with the frame
number; Referenced SOP Class UID follows; a Series Instance UID all of whose
instances were replaced by one series becomes that series; Conversion Source
Attributes Sequence is not changed. Each converted instance's Contributing
Equipment Sequence item has the Purpose of Reference C.3.5 names, (109106,
DCM, "Enhanced Multi-frame Conversion Equipment"), and its Contribution
Description, "Legacy Enhanced Image created from Classic Images", "Classic
Image created from Enhanced Image" or "Updated UID references during Legacy
Enhanced Classic conversion". `Options.WithoutPixelData` makes everything
but the pixels from headers whose Pixel Data was left in the file
(`dataelem.ValueInFile`): the same instances and UIDs, with no Pixel Data,
so that a view is made without the images' memory; native Pixel Data too
short for the frames is refused as when it is read.

Not done: true Enhanced CT, MR or PET output (a converter cannot supply what
those IODs require of an acquisition, so `ToEnhanced` writes the Legacy
Converted classes), the Multi-frame Dimension and temporal macros, 1-bit and
color images. A reference by a bare UID to an enhanced image made Classic
images, outside an item with Referenced SOP Instance UID, becomes one to the
first frame's image; UIDs in private attributes are changed as any other.

### 8.9 Waveforms

Package `waveforms` reads and writes the Waveform Module (PS3.3 C.10.9) of the
16 Waveform Storage IODs and of any instance that holds a Waveform Sequence: a
multiplex group's channels, with their whole Channel Definition, and every
sample format the standard defines (SB, UB, MB and AB at 8 bits, SS and US at
16, SL and UL at 32, SV and UV at 64; MB and AB are ITU-T G.711 and expanded to
their linear values). A channel in physical units is stored value x Channel
Sensitivity x Channel Sensitivity Correction Factor + Channel Baseline, as
pydicom's `multiplex_array` gives it, to within 1e-9 across the formats tested.
Waveform Data is OW, a 2-byte VR whose bytes a byte order swaps (PS3.5 7.3,
8.3), so in Explicit VR Big Endian 32- and 64-bit samples are swapped by 16-bit
words; DCMTK's `dcmconv` produces the same bytes. A group of a format no
edition defines is kept with its Waveform Data as read and written back
unchanged. Annotations (C.10.10) and waveform presentation states (A.92) are
read. Each IOD's limits (A.34: sample interpretations, sampling frequency,
channels, items and samples) are generated from the standard and enforced when
an instance is made (`dataset.NewWaveformInstance`, `go-dicom create` from a
CSV); the rules the standard gives in prose only, such as the Channel Source
code lists, are not checked. Reading a group costs one decoded copy of its
Waveform Data beyond what the data set holds.

`go-dicom waveform` lists the groups and channels of a file and writes a group
as CSV, in physical units or as stored; `go-dicom create` makes an instance
from such a CSV, each channel stored as integers with a Channel Sensitivity
that keeps every value within half a step, its source a code in the private
scheme `99GODICOM` (PS3.16 8.2), since a CSV names no coded source.

A Waveform Annotation SR (PS3.3 A.35.23, TID 3750) is read:
`sr.ReadWaveformAnnotations` takes each CODE, NUM and TEXT item of an
annotation group (130872, DCM) as one annotation, in the fields of the
Waveform Annotation Module (C.10.10), its channels and instants from its
INFERRED FROM WAVEFORM or TCOORD item (a by-reference source followed), and
`sr.ResolveWaveformAnnotations` looks those up in the waveform instance the SR
names: the channel by multiplex group and channel number, both counted from
1, and the instants by sample position or time offset, each converted to the
other with the group's sampling frequency (position 1 is the first sample).
A reference to a group or channel the waveform does not have is an error
(`waveforms.ErrAnnotationReference`). `go-dicom waveform -annotations <sr>`
lists them.

### 8.10 De-identification (PS3.15 Annex E)

Package `anonymize` and `go-dicom anonymize` implement the Basic Application
Level Confidentiality Profile and the ten options that are columns of PS3.15
Table E.1-1, in any combination, and the Clean Pixel Data Option (E.3.1).
Tables E.1-1, E.3.4-1 and E.3.10-1 are generated from the `2026e` edition
(`anonymize.ProfileTableEdition`, `ContentItemTableEdition`,
`SafePrivateEdition`). The Clean Recognizable Visual Features Option (E.3.2)
is not implemented and is never recorded.

**Which code applies.** For each attribute, at every depth of sequence items
(up to 64): a caller's own action (`SetCustomAction`, a template,
`SetPrivateAction`) first; then the selected options' codes, where C wins over
K when two options disagree; then the Basic Profile. Two rules of E.1.1 that
the table does not carry come before the table: every element of group 0004
is removed from a data set that is not a DICOMDIR (has no Directory Record
Sequence), and an attribute of VR UI the table does not list, that can name an instance
or a frame of reference (not a class, transfer syntax, coding scheme, context
group, template, mapping resource or software version), is remapped as a U
row is, a UID the standard registers kept, since "all references to other SOP
Instances" are protected; Retain UIDs keeps them. Any other attribute the
table does not list is kept. Private attributes are removed unless Retain Safe
Private keeps them (Table E.3.10-1, looked up by group, creator and element in
whichever block the creator reserved, PS3.5 7.8.1) or the caller keeps them.
A kept private element keeps its Private Creator.

**Choices.** Where the table offers a choice (X/Z, X/D, X/Z/D, Z/D, X/Z/U\*),
the default takes the part that keeps the attribute, X/D resolving to D, so
the output stays valid for any IOD. With `ChoicesByIOD` the first part the
instance's IOD allows is taken (E.1.1): an attribute the IOD does not have,
or has as Type 3, is removed; Type 2 is emptied; Type 1 gets a dummy or a new
UID. The Type comes from the PS3.3 tables of `validate`; conditions the
standard states only in prose are not evaluated, and an unknown SOP class
falls back to the default.

**Dummies (D).** A non-empty value valid for the VR (`anonymize.DummyValue`):
`ANONYMIZED` for text, `ANONYMOUS` for PN, `19000101`, `000000` and
`19000101000000` for DA, TM and DT, `DEIDENTIFIED` for AE, `0` for numbers,
zero bytes for OB, OW and UN; a UID gets the new UID its original maps to; an
attribute that held no value stays empty, as there was nothing to hide. A
sequence whose code is D keeps its items, and every value in them gets its
dummy (PS3.15 Table E.1-1a: for a sequence "the action is applicable to the
Sequence and all of its contents").

**UIDs (U).** Each UID of a value is replaced on its own by a `2.25` UID: from
a random map held by the anonymizer (seedable, saved by `-uid-map`), or with
`NewKeyedUIDs` derived from the original by HMAC-SHA256 under a secret key, so
separate processes agree with nothing stored between them.
`AnonymizeFileMeta`, which `go-dicom anonymize` calls, gives the file meta's
Media Storage SOP Instance UID the same replacement.

**Manner of date modification (E.3.6).** Under the Modified Dates Option every
date of a data set moves by one whole number of days, never zero, given by a
`DateShifter` from the original data set; `KeyedDateShift` gives every data
set of a patient (Issuer of Patient ID and Patient ID) the same shift from a
secret key, optionally a whole number of weeks. DA moves with the calendar at
its own precision (YYYY, YYYYMM, ranges, several values); DT moves its date
and keeps time, fraction and UTC offset; TM and Timezone Offset From UTC are
kept, so no interval and no date and time pair across midnight changes (E.3.6
Notes 3 and 4); Frame Origin Timestamp moves by the shift's seconds. Certified
Timestamp, which cannot be signed again, and a value that is not a date of its
VR, take the Basic Profile's action. Dates in free text are shifted only by
`ScrubKnownIdentifiers`; dates in private attributes and in the pixels are not
shifted. Longitudinal Temporal Information Modified (0028,0303) is MODIFIED,
or UNMODIFIED under Full Dates; with neither, a value the input had becomes
REMOVED.

**Manner of cleaning (E.3.5).** C never removes or empties. A text (LO, SH,
ST, LT, UT, UC, PN) goes to a `TextCleaner`: by default `ReplaceText`, which
writes `CLEANED` and keeps nothing; `ScrubKnownIdentifiers` keeps the text and
replaces with `*` each name word, identifier, full date and place that the
same data set holds in an attribute the profile removes or replaces, matched
as whole words without regard to case, a possessive ('s) with its name, and
a name in Han, Kana or Hangul, which are written without spaces, as its run
of characters wherever it stands (a one-character family name too); dates in
five common forms. It does not find a name misspelled, abbreviated to an
initial, transliterated or written in another script than its attribute, a
two-digit year, or a person the data set does not name elsewhere; no natural-language detection is done. An AE becomes
`DEIDENTIFIED`, or a keyed pseudonym with a key; a UID is replaced; another
value gets its dummy; a sequence is kept and its items de-identified.

**Structured content (E.3.4).** Under Clean Structured Content each content
item of Content Sequence, Acquisition Context, Specimen Preparation and
Waveform Annotation Sequence is decided, at any depth, by its concept name and
value type from Table E.3.4-1: X removes the item and its subtree, D gives a
dummy of the value type, K keeps, C cleans a text or shifts a date. A concept
the table does not list is decided by its value type. A removed item is not
replaced, so a report may no longer conform to its PS3.16 template.

**Graphics, overlays and curves.** The Basic Profile removes every attribute
of a curve group (50xx) and of an overlay group whose Overlay Data it removes,
and clears an overlay held in unused bits of native Pixel Data in every frame.
Under Clean Graphics, Graphic Annotation keeps its geometry and has its text
cleaned; an overlay is kept only after the caller cleaned it (`CleanOverlay`)
or a detector searched it, and is removed otherwise; curves are removed.

**Pixels and compressed streams.** Clean Pixel Data fills regions the caller
names and sets Burned In Annotation (0028,0301) to NO. A detector
(`RedactDetectedText`) fills what it finds; that is recorded as unverified and
Burned In Annotation is not changed. Text inside compressed frames is removed
without decoding on request: JPEG COM and APPn segments (the JFIF, Adobe and
JPEG-LS `mrfx` segments that decide decoding are kept), JPEG 2000 and HTJ2K
COM markers (cut out, or zeroed in place when TLM, PLM or PLT index the
lengths), and every JPEG XL container box but the signature, `ftyp`, `jxll`,
`jxli` and the codestream. Removing `jbrd` means a JPEG Recompression frame
keeps its samples but cannot be turned back into the original JPEG bit for
bit. RLE and deflated frames hold no text. Video and JP2 containers are not
searched (`ErrJPEGSegmentsNotSearched`).

**Encrypted Attributes (E.1.1).** With recipient certificates, every top-level
attribute removed or changed is copied, as it was, into Modified Attributes
Sequence, encoded in Explicit VR Little Endian and encrypted as CMS
EnvelopedData (RFC 5652) for each recipient: RSA key transport, PKCS#1 v1.5
(RFC 2313, the standard's) by default or RSAES-OAEP; AES-128-CBC by default or
AES-256-CBC. Pixel Data and the file meta are not copied. Triple-DES is
decrypted for old data and never written. `Reidentify` and `go-dicom
reidentify` restore the originals; OpenSSL's `cms -decrypt` opens what is
written, and what OpenSSL encrypts is restored.

**What is recorded.** Patient Identity Removed (0012,0062) YES;
De-identification Method (0012,0063) and its Code Sequence (0012,0064) with
the CID 7050 code of the profile and of each option used; Longitudinal
Temporal Information Modified (0028,0303) under a date option; Burned In
Annotation (0028,0301) as above.

**Not done.** Identity outside attributes and the pixel regions named or
detected (faces in a volume, text in a video, file names); attributes the
table does not list, which are kept; and any guarantee under a regulation: the
profiles reduce risk, and the output should be checked against a site's own
policy.

These claims are checked by an oracle written from the standard's own XML
(PS3.15 Table E.1-1, read independently of the generated table) against every
option combination; by comparing shifted dates with pydicom `deid`; and, in
continuous integration, by running the Basic Profile, pydicom `deid` 0.4.13
and `dicom-anonymizer` 2.1.0 on pydicom's test files and comparing what each
did to every attribute at every depth. Every difference must be one listed
with its reason (the tools' own recipes, the choices each resolves, the
overlay group removed whole here, D on an empty value), or the check fails.

---

### 8.11 Derived objects: segmentations, structure sets, parametric maps, reports and presentation states

The packages `seg`, `rtstruct`, `pmap`, `sr/tid1500`, `pstate` and `volume`
write objects that describe images, and are written so that another tool
reads them and the images they refer to. Each writer is checked by tools that
are not this library: `dciodvfy` for the IOD, and a second reader for the
meaning. What each claims, and what it does not:

- **Volumes (`volume`).** A series is one volume when its slices lie on one line
  along the normal of the images, at equal or at unequal distances, a slice
  missing included. `Volume.Regular` says whether the distances are equal;
  `Volume.Intervals` gives them, `Grid.SliceAt` the slice at a position, and
  `Resample` reads between the real positions. A gantry-tilted series, whose
  slices lie on one line that is not the normal, is a sheared volume
  (`Volume.Sheared`, `Volume.Tilt`). A series with a slice off the line the
  others lie on (KindTilt), mixed orientations, or shapes is refused with the
  reason; per-slice work needs no volume. A multi-frame image with no
  functional groups is placed by its Grid Frame Offset Vector, as an RT Dose
  is (PS3.3 C.8.8.3.2), and refused without one. `rtstruct export` and `seg export`
  write NIfTI only for a regular volume, or with `-resample <mm>`.
- **Segmentation (`seg`).** BINARY, FRACTIONAL and LABELMAP objects, every plane
  naming the source image it lies on or the position where it lies. Read: all
  of them, and Surface Segmentation (PS3.3 A.57) read-only, with the triangle
  lists of its surfaces as stored (primitive indices counted from 0 in the
  model, from 1 in the file). Checked: `dciodvfy` finds no error; highdicom
  reads every mask bit for bit; `dcmqi` `segimage2itkimage` reads the objects
  written. A surface segmentation is checked against objects pydicom builds
  only: no public sample of the class was found.
- **RT Structure Set (`rtstruct`).** Written from masks: a contour's corners are
  the pixel corners of the mask, and filling the contours back gives the mask
  exactly (the writer refuses to return a set that does not, unless
  `Simplify` was asked for). Read: every ROI and every geometric type, against
  28 sets from other tools, whose ROI, contour and point counts equal
  pydicom's and dicompyler-core's. A voxel is in a contour when its center is;
  other systems fill sub-voxels, so counts differ at the boundary (Dice 0.95
  to 0.99, a count 1 to 5 % lower on planning-system sets). `dciodvfy`: no
  error or warning.
- **Parametric Map (`pmap`).** Float32, Float64, Unsigned and Signed 16-bit maps
  with a Real World Value Mapping. Float maps are written only in Explicit VR
  Little Endian: Float Pixel Data has no encapsulated form (PS3.5 8.2), so
  every compressed syntax is refused for them. Non-finite values are refused
  unless asked for. Checked: `dciodvfy` no error; pydicom and highdicom read the
  pixels equal and the mapping equal. dcmqi 1.5.7 `paramap2itkimage` crashes on
  every Parametric Map, highdicom's included, so that check skips itself.
- **Imaging Measurement Report (`sr/tid1500`).** Planar, volumetric and
  image-level groups, written as Enhanced SR, or Comprehensive 3D SR when a
  region is 3D, with the Current Requested Procedure Evidence, the Image
  Library and the Content Template Sequence. Read back from any TID 1500
  report. Checked: `dciodvfy`, DCMTK `dsrdump` and `dsr2html`, highdicom's
  `MeasurementReport`, dcmqi's `tid1500reader`; and in the other direction,
  `Read` of reports written by highdicom 0.29 (planar, volumetric and
  image-level groups) and by dcmqi's `tid1500writer` gives the identifiers,
  UIDs, findings, concepts, values and units they wrote. Not modelled: the TABLE value
  type of PS3.3 C.17.3.2.
- **Rendering a report (`sr.RenderText`, `sr.RenderHTML`).** A content tree as
  text, or as a page of escaped HTML with a stylesheet of its own, by-reference
  items resolved (the target is named, its children are not repeated, so a
  loop cannot occur). Checked against `dsr2html` by the presence of every
  value; `dsr2html` moves modifiers to footnotes and annexes, so the order is
  the library's own and is tested against itself.
- **Presentation states (`pstate`).** Grayscale, Color and Pseudo-Color states
  are written and read; Blending, Advanced Blending, XA/XRF, Variable
  Modality LUT and Grayscale and Compositing Planar MPR states are read (the
  objects are kept in a typed model, the rest named in `Unmodeled`). `Render`
  applies a state to one frame in the order of PS3.4 N.2: the Modality LUT
  or the Variable Modality LUT that names the frame, the mask subtraction of
  an XA/XRF state (AVG_SUB, TID and REV_TID, contrast frame averaging, pixel
  shift and its regions, a Pixel Intensity Relationship LUT applied before
  the subtraction as N.2.5.1 says), the VOI and Presentation LUTs, a
  pseudo-color palette and a Color state's ICC profile; the shutters, frame
  shutters included; the overlays the state activates (60xx,1001); the
  displayed area, scaled to a screen by its Presentation Size Mode (SCALE TO
  FIT, MAGNIFY, TRUE SIZE through `RenderOptions.DisplayPixelSpacing`) and
  the pixel aspect ratio; the rotation, then the flip; and the graphic and
  text annotations in PIXEL, MATRIX and DISPLAY units, INTERPOLATED graphics
  as a Catmull-Rom curve, text in a bitmap font cut to its box. A PIXEL
  coordinate of (0,0) is the top left corner of the image, so (c+0.5,
  r+0.5) is the center of the pixel at column c, row r, counted from 0 (PS3.3
  Table C.10-5). Checked: `dciodvfy` and DCMTK `dcmpschk` accept the written
  states; DCMTK `dcmp2pgm` and `Render` give the same picture, each pixel
  within one level (DCMTK truncates a window to eight bits where `Render`
  rounds) for windows, VOI and Presentation LUTs, inverse, rotation and flip.
  The displayed area was compared with `dcmpsprt`'s output by hand (it cuts a
  native-resolution area, corners inclusive, as `Render` does); the tests
  check the cut against the image. DCMTK's `dcmp2pgm` and `dcmpsprt` do not
  apply shutters or annotations, so those are tested against hand-worked
  geometry, and the Pixel Intensity Relationship LUT against numpy. When more than one VOI
  item applies to an image, the one that names the image wins over a
  general one (PS3.3 C.11.2.1.2); DCMTK takes the first in sequence order.
  Refused by `Render`, by name: a rotation that is not a multiple of 90
  degrees, a Pixel Intensity Relationship LUT item with no table it can use,
  and a Presentation LUT Shape other than IDENTITY, INVERSE or LIN OD.

  `RenderBlend` draws a Blending (C.11.14) or Advanced Blending (C.11.33,
  C.11.34) state, and `RenderMPR` a Grayscale Planar MPR state (C.11.26).
  Where the standard leaves a choice open, these are our readings:

  - A Blending state is drawn on the grid of the UNDERLYING frame asked for;
    C.11.14 does not say which input's grid the blend is drawn on. An
    Advanced Blending state is drawn on the input whose Geometry for Display
    is TRUE, as C.11.33 says, or else on input 1.
  - A superimposed pixel outside its series is padding, and the underlying
    image is shown alone there, as N.2.6 says for padding; C.11.14 says
    nothing of it. A pixel padding in every input is black.
  - Each input is taken at 8 bits after its Modality and VOI LUTs, as
    `RenderFrame` draws it, before it is resampled and looked up in a
    palette, so a palette of more than 256 entries is indexed in 256 steps;
    the picture is 8-bit.
  - An MPR view is drawn in pixels as fine as the finest Pixel Spacing of
    the input's first image, or as many square pixels as fit
    `RenderOptions.Width` by `Height`; C.11.26 gives the view in
    millimeters and does not say in how many pixels. The pixels tile the
    rectangle, their centers half a pixel in from its edges.

  Every other input is put on the grid through the Spatial Registration the
  state references for it, or is in the same Frame of Reference. Only the
  slices the frame or plane passes through are read, at most
  `RenderOptions.MaxVoxels` voxels as the headers describe them, and they are
  resampled trilinearly. Refused, each naming its clause: Time Series
  Blending; a Deformable Spatial Registration; two Frames of Reference no
  referenced registration relates; an MPR slab (Thickness Type SLAB), a
  reconstruction style other than PLANAR, cropping, more than one input, an
  input that is not a VOLUME (a SURFACE), and a Compositing Planar MPR state
  or TRUE_COLOR presentation. The Volume Rendering and Segmented Volume
  Rendering states are not read, and curves and volumetric annotations are
  not drawn. DCMTK draws neither blending nor MPR: the tests check the N.2.4.3
  and N.2.6 arithmetic worked by hand, and the geometry against a linear
  ramp, which trilinear interpolation reads exactly between voxels, on planes
  shifted, turned, oblique, finer than the series and registered.
- **Read-only objects (`registration`, `tractography`).** Spatial Registration,
  Deformable Spatial Registration, Spatial Fiducials and Tractography Results
  are read into typed models, with numbers as stored. Checked against objects
  pydicom builds: arrays equal exactly, and a matrix applied to a point within
  1e-9 of numpy's. No public sample of these classes was found, so a report
  from another system is not among the checks.

The checks run in continuous integration where the tool is installed and skip
themselves, saying which, where it is not. Fuzzing covers the readers of every
object above (`FuzzRead`, `FuzzReadSurfaces`, the registration and
tractography readers, the content tree renderers).

## 9. How these claims are verified

Interoperability is checked in continuous integration against **pynetdicom** and
**dcmtk**, in both directions, with transferred data verified by **pydicom**
rather than by this library's own reader. Pixel decoding is compared against
pydicom's output on its published test corpus.

That arrangement exists for a specific reason. Every serious defect found in this
project has been code that was consistently wrong *with itself*: a writer and
reader agreeing on the same incorrect meta header, an encoder and decoder both
ignoring the negotiated transfer syntax, an RLE encoder and decoder agreeing on a
frame format no DICOM tool uses, four N-DIMSE messages naming their target with
the wrong element. Each round-tripped perfectly and passed every unit test. Unit
tests compare a codebase to itself and cannot detect a shared wrong assumption
between two halves of the same library.

The checks that can are the ones documented here.
