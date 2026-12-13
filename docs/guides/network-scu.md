# Writing an SCU

How to talk to a PACS, a modality or any DICOM peer as a client: verify it,
send it instances, query it and retrieve from it, in Go with
[`network.SCU`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU)
and on the command line. It assumes the terms of
[Network concepts](network-concepts.md).

## Overview

An `SCU` is made from an
[`SCUConfig`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCUConfig),
associates once, runs any number of operations, and releases.

| Operation | Go | Command |
|---|---|---|
| Verification (C-ECHO) | `Echo` | `go-dicom echoscu` |
| Send an instance (C-STORE) | `Store`, `StoreStream` | `go-dicom storescu` |
| Query (C-FIND) | `Find`, `FindWithSOPClass`, `FindEach` | `go-dicom findscu` |
| Retrieve to a third AE (C-MOVE) | `Move`, `MoveWithSOPClass` | `go-dicom movescu` |
| Retrieve on this association (C-GET) | `Get`, `GetWithSOPClass` | `go-dicom getscu` |
| Stop a query or retrieve (C-CANCEL) | `Cancel`, or end the context of `FindEach`, `MoveWithSOPClass`, `GetWithSOPClass` | |
| N-services, MPPS, UPS, storage commitment | `NCreate`, `NSet`, ... | see [Workflow services](workflow-services.md) |

The command lines below were run against `echoscp`, `storescp` and `qrscp`
on this machine, with `CT_small.dcm` and `MR_small.dcm` from pydicom's test
files as `study/ct.dcm` and `study/mr.dcm`.

## Connecting

```go
scu := network.NewSCU(network.SCUConfig{
	CallingAE: "MY_APP",
	CalledAE:  "QRSCP",
	Address:   "127.0.0.1:11112",
	Network: network.NetworkConfig{
		DIMSETimeout: 2 * time.Minute, // each response has this long to arrive
	},
})
if err := scu.Associate(ctx, nil); err != nil { // nil: verification, storage, query/retrieve
	return err
}
defer scu.Release(ctx)

if err := scu.Echo(ctx); err != nil {
	return err
}
```

- **`Associate(ctx, nil)` proposes a default set**: Verification, nine common
  storage classes (CT, Enhanced CT, MR, Enhanced MR, US, Secondary Capture,
  CR, DX, XA), the Query/Retrieve models and Storage Commitment, each in the
  four uncompressed transfer syntaxes. Anything else needs contexts of its
  own: pass a `[]network.PresentationContextItem`, or one of the helpers
  (`DefaultVerificationContexts`, `BasicWorklistPresentationContexts`,
  `DefaultGetContexts`, `StoreStreamContexts`, ...).
- **A refused association is an
  [`*AssociationError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#AssociationError)**
  with `Result`, `Source` and `Reason` from the A-ASSOCIATE-RJ.
- **`Release` ends it politely, `Abort` at once.**
- **`TLS`, `DialFunc`, `Events` and `Logger`** in the config put the
  connection on TLS, make it yourself, report what happens, and log to a
  `*slog.Logger` of its own. See [TLS and security](tls-and-security.md).
- **A user identity** goes in `ExtendedNegotiation`: `UsernameIdentity`,
  `PasswordIdentity`, `JWTIdentity`, `SAMLIdentity` or `KerberosIdentity`.
  Set `PositiveResponseRequested` to have the peer confirm it, and read the
  confirmation with `scu.Association().UserIdentityResponse()`. Over a
  connection without TLS the SCU warns once, since the password crosses it in
  clear:

```go
identity := network.PasswordIdentity("alice", password)
identity.PositiveResponseRequested = true
scu := network.NewSCU(network.SCUConfig{
	CallingAE: "MY_APP", CalledAE: "ARCHIVE", Address: "pacs:2762",
	TLS:                 &network.TLSConfig{CAFile: "ca.crt"},
	ExtendedNegotiation: &network.ExtendedNegotiation{UserIdentity: identity},
})
if err := scu.Associate(ctx, nil); err != nil {
	return err // a wrong password: result 1, source 1, reason 1
}
if _, confirmed := scu.Association().UserIdentityResponse(); !confirmed {
	return errors.New("the peer did not confirm the user")
}
```

```console
$ go-dicom echoscu -aec ECHOSCP 127.0.0.1:41001
Requesting Association with 127.0.0.1:41001 (AE: ECHOSCP)
Association accepted
Sending C-ECHO...
C-ECHO response: Success (0x0000)
Releasing Association
```

## Sending instances (C-STORE)

```mermaid
sequenceDiagram
    participant SCU
    participant SCP
    SCU->>SCP: C-STORE-RQ (SOP class, SOP instance, message ID)
    SCU->>SCP: data set (P-DATA-TF fragments)
    SCP-->>SCU: C-STORE-RSP (status)
```

`Store` sends a data set. It picks the accepted context for the data set's
SOP Class UID: its own transfer syntax first, then an uncompressed one,
Explicit VR Little Endian first, then any other. It re-encodes the data set
for that context, decoding or encoding pixel data as needed.

```go
ds, err := readFile("study/ct.dcm") // filereader.ReadDICOMFile(...).GetDataset()
if err != nil {
	return err
}
if err := scu.Store(ctx, ds); err != nil {
	var dimse *network.DIMSEError
	if errors.As(err, &dimse) {
		return fmt.Errorf("the peer refused the instance: %s", network.FormatStatus(dimse.Status))
	}
	return err // no status: the association, the encoding, or no context for the class
}
```

`StoreStream` sends a stored file as it is, byte for byte, reading it as it
goes, so a large instance costs two PDUs of memory. It uses only a context
for the file's SOP class in exactly the file's transfer syntax (unless
`StoreStreamRequest.Transcode` is set), and returns the peer's status
whatever it is, with the error every store call gives (see
[Statuses and errors](#statuses-and-errors)):

```go
f, err := os.Open("study/mr.dcm")
if err != nil {
	return err
}
defer f.Close()
st, err := f.Stat()
if err != nil {
	return err
}
req, err := network.StoreStreamRequestFromFile(f, st.Size()) // UIDs and syntax from the file meta
if err != nil {
	return err
}
status, err := scu.StoreStream(ctx, req)
if err != nil {
	return err // a *DIMSEError with the refusal's status, or no status at all
}
if network.IsWarning(status) {
	fmt.Printf("stored with a warning: %s\n", network.FormatStatus(status))
}
```

In code, `network.ContextsForFiles` proposes exactly what a set of files
needs: it reads each file's SOP class and transfer syntax from its meta
header (`network.ContextOfFile`) and makes one context for each pair, in the
file's own syntax and then the extra syntaxes given, so a private class, a
retired one and a private syntax are proposed as the files hold them. More
than 128 pairs is an error wrapping `network.ErrTooManyContexts`:

```go
contexts, err := network.ContextsForFiles(paths, network.ExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID)
if err != nil {
	return err
}
if err := scu.Associate(ctx, contexts); err != nil {
	return err
}
```

On the command line, `storescu` does the same, in the file's own syntax and
uncompressed, so a compressed file is sent as it is when the peer accepts
that and decoded when it does not:

```console
$ go-dicom storescu -aec STORESCP 127.0.0.1:41002 study/ct.dcm study/mr.dcm
Requesting Association with 127.0.0.1:41002 (AE: STORESCP)
Association accepted
Sending: study/ct.dcm
  Stored successfully
Sending: study/mr.dcm
  Stored successfully

Results: 2 sent, 0 failed
$ go-dicom storescu -aec STORESCP -syntax jpeg-ls 127.0.0.1:41002 study/ct.dcm
...
Sending: study/ct.dcm
  As JPEG-LS Lossless
  Stored successfully
```

`-syntax` takes the names `go-dicom compress -syntax` takes (`rle`,
`jpeg-ls`, `jpeg2000`, `htj2k`, `jpeg-lossless`, ...), the uncompressed
`explicit`, `implicit`, `deflated` and `big-endian`, or a UID. The lossy ones
need `-quality`, `-near`, `-ratio`, `-psnr` or `-distance`; `-jpeg-quality`
offers JPEG Baseline for 8-bit images. In Go the same choices are
`NetworkConfig`'s `JPEGQuality`, `JPEGLSNear`, `JPEG2000Rate` and
`JPEGXLDistance`: without them nothing is coded lossily, and the send fails with an error that matches
[`network.ErrLossyNotAllowed`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#ErrLossyNotAllowed).
`storescu` takes files, not directories: use a shell glob (`study/*.dcm`).

## Querying (C-FIND)

```mermaid
sequenceDiagram
    participant SCU
    participant SCP
    SCU->>SCP: C-FIND-RQ (identifier)
    SCP-->>SCU: C-FIND-RSP FF00 (match 1)
    SCP-->>SCU: C-FIND-RSP FF00 (match 2)
    opt the caller stops early
        SCU->>SCP: C-CANCEL-RQ (same message ID)
        SCP-->>SCU: C-FIND-RSP FE00
    end
    SCP-->>SCU: C-FIND-RSP 0000 (final, no data set)
```

A query is a data set: keys with a value are matched, keys with no value are
returned. Build it with the VR of each attribute:

```go
query := dataset.NewDataset()
keys := []struct {
	keyword string
	vr      dataelem.VR
	value   string
}{
	{"QueryRetrieveLevel", dataelem.CS, "STUDY"},
	{"PatientName", dataelem.PN, "CompressedSamples*"}, // wildcard matching
	{"StudyDate", dataelem.DA, ""},                     // empty: match anything, return it
	{"StudyInstanceUID", dataelem.UI, ""},
}
for _, k := range keys {
	if err := query.AddByKeyword(k.keyword, k.vr, []byte(k.value)); err != nil {
		return err
	}
}
```

> [!WARNING]
> `ds.SetStringByKeyword` on a data set that does not hold the attribute yet
> adds it with VR OB, not the attribute's own VR. A query built that way
> matches nothing. Use `AddByKeyword` with the VR, as above.

`FindWithSOPClass` returns the matches on a channel, which closes after the
final response. Drain it, or cancel the context:

```go
results, err := scu.FindWithSOPClass(ctx, network.StudyRootQueryRetrieveFind, query)
if err != nil {
	return err
}
for r := range results {
	if r.Err != nil {
		return r.Err
	}
	fmt.Println(r.DataSet.GetStringByKeyword("PatientName"), r.DataSet.GetStringByKeyword("StudyInstanceUID"))
}
```

`Find` does the same on whichever information model the peer accepted,
trying Patient Root, Study Root, Patient/Study Only and Modality Worklist in
that order; name the model with `FindWithSOPClass` whenever more than one was
negotiated.

`FindEach` calls a function for each match and returns the final response.
An error from the function, or the end of the context, sends a C-CANCEL and
reads on to the peer's Cancel (FE00) response:

```go
var studies []string
final, err := scu.FindEach(ctx, network.StudyRootQueryRetrieveFind, query, network.FindOptions{},
	func(m network.FindMatch) error {
		studies = append(studies, m.DataSet.GetStringByKeyword("StudyInstanceUID"))
		if len(studies) == 100 {
			return errors.New("enough") // sends C-CANCEL; FindEach returns this error
		}
		return nil
	})
if err != nil {
	return err
}
if err := final.Err(); err != nil {
	return err // a failure status, with final.Status and final.ErrorComment
}
```

`FindMatch.Status` is `FF01` for a match where the SCP did not support some
optional keys. With a deadline instead:

```go
ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
defer cancel()
final, err := scu.FindEach(ctx, network.StudyRootQueryRetrieveFind, query, network.FindOptions{},
	func(m network.FindMatch) error { return nil })
if errors.Is(err, context.DeadlineExceeded) {
	return errors.New("stopped after 30 seconds") // a C-CANCEL was sent for it
}
```

To cancel from another goroutine, take the message ID from
`FindOptions.OnStart` and call `scu.Cancel(ctx, messageID)`.

On the command line:

```console
$ go-dicom findscu -aec QRSCP -level STUDY -patient-name "CompressedSamples*" 127.0.0.1:41003
Querying 127.0.0.1:41003 (level: STUDY)

--- Result 1 ---
  Study Date                               20040119
  Query/Retrieve Level                     STUDY
  Patient's Name                           CompressedSamples^CT1
  Patient ID                               1CT1
  Study Instance UID                       1.3.6.1.4.1.5962.1.2.1.20040119072730.12322
...
Found 2 result(s)
$ go-dicom findscu -aec QRSCP -level SERIES -key 0020,000D=1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 -key 0008,0060 -key 0020,000E 127.0.0.1:41003
```

`-key GGGG,EEEE=value` adds a key, and an empty value asks for the attribute
without matching on it. `-sop-class` names the information model.
`-worklist` queries Modality Worklist; see
[Query/retrieve](query-retrieve.md#modality-worklist).

## Retrieving (C-MOVE and C-GET)

The two differ in where the instances go. C-MOVE has the SCP send them to a
third AE, named only by its AE title, over an association the SCP opens.
C-GET sends them back on the requestor's own association.

```mermaid
sequenceDiagram
    participant R as Requestor (SCU)
    participant Q as Q/R SCP
    participant D as Move destination
    R->>Q: C-MOVE-RQ (identifier, destination AE)
    Q->>D: A-ASSOCIATE-RQ (second association, opened by the SCP)
    loop each instance
        Q->>D: C-STORE-RQ (move originator AE and message ID)
        D-->>Q: C-STORE-RSP
        Q-->>R: C-MOVE-RSP FF00 (remaining, completed, failed, warning)
    end
    Q->>D: A-RELEASE-RQ
    Q-->>R: C-MOVE-RSP final (0000, B000 or a failure)
```

```go
result, err := scu.MoveWithSOPClass(ctx, network.StudyRootQueryRetrieveMove, move, "STORESCP",
	network.RetrieveOptions{
		OnPending: func(p network.RetrieveProgress) {
			fmt.Printf("remaining %d, completed %d, failed %d\n", p.Remaining, p.Completed, p.Failed)
		},
	})
if err != nil {
	return err // canceled, or the association failed
}
if err := result.Err(); err != nil {
	return err // cancel or failure; B000 is not an error here
}
fmt.Printf("moved %d, failed %d %v\n", result.Completed, result.Failed, result.FailedSOPInstanceUIDs)
```

`move` is an identifier with `QueryRetrieveLevel` and the unique key of each
level down to it (here `StudyInstanceUID`), built as the query above.
[`RetrieveResult`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#RetrieveResult)
holds the final status, the four sub-operation counts and the Failed SOP
Instance UID List. `Move` is the older form: it returns only an error, nil
for success and for a warning such as `B000`, and a `*DIMSEError` for a
failure or a cancel.

```mermaid
sequenceDiagram
    participant R as Requestor (SCU)
    participant Q as Q/R SCP
    R->>Q: C-GET-RQ (identifier)
    loop each instance, same association
        Q->>R: C-STORE-RQ
        R-->>Q: C-STORE-RSP (what OnCStore returned)
        Q-->>R: C-GET-RSP FF00 (counts)
    end
    Q-->>R: C-GET-RSP final
```

For C-GET the requestor is the storage SCP of the instances coming back, so
it has to propose storage contexts for them and say what to do with each:

```go
contexts := network.DefaultGetContexts(network.StudyRootQueryRetrieveGet)
scu := network.NewSCU(network.SCUConfig{
	CallingAE: "MY_APP",
	CalledAE:  "QRSCP",
	Address:   "127.0.0.1:11112",
	ExtendedNegotiation: &network.ExtendedNegotiation{
		RoleSelections: network.DefaultGetRoleSelections(contexts),
	},
	OnCStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
		kept++ // write ds somewhere; say Success only once it is kept
		return network.StatusSuccess
	},
})
if err := scu.Associate(ctx, contexts); err != nil {
	return err
}
defer scu.Release(ctx)

result, err := scu.GetWithSOPClass(ctx, network.StudyRootQueryRetrieveGet, get, network.RetrieveOptions{})
if err != nil {
	return err
}
if err := result.Err(); err != nil {
	return err
}
```

- **Without `OnCStore` (or `OnCStoreStream`) the instances are acknowledged
  with Success and discarded**: the C-GET completes having kept nothing.
- **`OnCStoreStream`** receives each instance as the bytes the peer sent,
  for an instance too large to hold decoded.
- **`DefaultGetContexts`** proposes 119 contexts: document classes
  uncompressed and image classes uncompressed and in each compressed syntax,
  each alone, so an instance can come back as stored. `GetContexts` takes
  the classes you expect.

```console
$ go-dicom movescu -aec QRSCP -dest STORESCP -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 127.0.0.1:41003
Moving from 127.0.0.1:41003 to STORESCP (level: STUDY)
C-MOVE completed: 1 instance(s) moved to STORESCP
$ go-dicom movescu -aec QRSCP -dest NOWHERE -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 127.0.0.1:41003
Moving from 127.0.0.1:41003 to NOWHERE (level: STUDY)
Error: C-MOVE failed: DIMSE error [MOVE_FAILED]: C-MOVE failed with status 0xA801 (status=0xA801)
$ go-dicom getscu -aec QRSCP -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 -output retrieved 127.0.0.1:41003
C-GET from 127.0.0.1:41003 (level: STUDY)
Received: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 -> retrieved/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm
C-GET completed: 1 instance(s) retrieved to retrieved
```

`movescu` and `getscu` take `-level`, `-study` and `-series`; `movescu`
needs `-dest`. A801 means the SCP cannot resolve the destination title to an
address.

## Statuses and errors

Store, StoreStream, Move and Get follow one rule: **the error is nil exactly
when the status is Success or a Warning** (PS3.7 Annex C: `0001`, `Bxxx`,
`0107`, `0116`), since a warning means the operation was performed (PS3.4
B.2.3 for a C-STORE; C.4.2.1.5 and C.4.3.1.4 for `B000` on a retrieve). A
Failure or Cancel status is a `*DIMSEError` carrying it. Any other error
means no status was obtained, which `network.IsTransportError(err)` reports.

| Call | Success | Warning | Failure or cancel | No status at all |
|---|---|---|---|---|
| `Echo` | `nil` | | error | error |
| `Store` | `nil` | `nil` | `*DIMSEError` | error |
| `StoreWithResponse` | `StoreResponse`, `nil` | `StoreResponse`, `nil` | `StoreResponse`, `*DIMSEError` | zero response, error |
| `StoreStream`, `StoreStreamWithResponse` | status, `nil` | status, `nil` | status, `*DIMSEError` | `0`, error |
| `Find` channel | closes | | `CFindResult.Err` | `CFindResult.Err` |
| `FindEach` | `FindResult`, `nil` | | `FindResult.Err()` is a `*DIMSEError` | error (the context's, the callback's, the association's) |
| `Move`, `Get` | `nil` | `nil`, `B000` included | `*DIMSEError` | error |
| `MoveWithSOPClass`, `GetWithSOPClass` | `RetrieveResult`, `Err()` nil | `Err()` nil; `B000`: see `Failed` | `Err()` is a `*DIMSEError` | error |

`StoreResponse` carries the status, the Error Comment and Offending Element
the peer sent beside it (`Detail`), and the transfer syntax the data set
went out in.

- **Typed errors.** `*AssociationError` (negotiation, rejection, no context),
  `*DIMSEError` (a status, in `Status`), `*TimeoutError`, `*CommunicationError`
  (unwraps to the network error) and `*PDUError` (unwraps to the coder's
  error on a failed transcode). All implement
  [`NetworkError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NetworkError).
- **`errors.Is`** finds `network.ErrLossyNotAllowed`, `dataset.ErrNoEncoder`
  and `network.ErrStoreStreamTooLarge` in a failed send.
- **`network.IsCanceled(err)`** is true for a `*DIMSEError` with status
  `FE00`: a canceled `Find`, `Move` or `Get`.

## Concurrency

An `SCU` is safe for concurrent use. Operations on one are serialized: one is
in flight at a time unless the peer agreed to an asynchronous operations
window (`ExtendedNegotiation.AsyncOperations`), so sharing one `SCU` between
goroutines bounds the number of associations rather than raising throughput.
C-MOVE and C-GET take the association alone. `Cancel`, `Release` and `Abort`
do not wait their turn.

## Limits and gotchas

- **The default contexts cover nine storage classes.** Storing a PET, NM, RT
  or SR instance needs a context for its class; `storescu` builds them from
  the files.
- **A warning is not an error.** `Store` returns nil for `B000`, `B006` and
  `B007`, and `Move` and `Get` for a final `B000`: the peer kept the instance,
  or sent what it could. `StoreWithResponse`, `StoreStream` and the
  `*WithSOPClass` calls give the status and the counts when the warning
  matters. Before 1.13 `Store` and `Move` returned a `*DIMSEError` for these,
  and `StoreStream` returned a nil error for every status.
- **A C-GET receives only the classes it proposed.** Propose each storage
  class with the SCP role (PS3.7 D.3.3.4), as the Go code above does.
  `getscu` asks the archive's C-FIND which classes the request holds, or
  proposes the registry's, over several associations when they do not fit
  in one ([getscu, Any storage class](../cli/getscu.md#any-storage-class)).
- **A canceled operation is still an error.** It did not deliver what was
  asked; `IsCanceled` tells it apart.
- [CONFORMANCE.md §2.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#21-sop-classes-supported-as-scu)
  lists the SOP classes supported as an SCU, and
  [§2.5](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#25-cancellation)
  the cancellation behavior.

## See also

- [Network concepts](network-concepts.md)
- [Building an SCP](network-scp.md)
- [Query/retrieve and worklist](query-retrieve.md)
- [Coming from dcmtk](../coming-from-dcmtk.md): the dcmtk commands and their equivalents
- [`network.SCU` on pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU)
