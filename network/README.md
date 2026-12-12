# network — DICOM Networking for Go

The `network` package implements the DICOM Upper Layer Protocol (DICOM PS3.7/PS3.8), providing both client (SCU) and server (SCP) capabilities. It is the Go equivalent of Python's [pynetdicom](https://github.com/pydicom/pynetdicom), redesigned with native Go concurrency (goroutines, channels, `context.Context`).

## Features

- **All 11 DIMSE services**: C-ECHO, C-STORE, C-FIND, C-MOVE, C-GET, N-EVENT-REPORT, N-GET, N-SET, N-ACTION, N-CREATE, N-DELETE
- **SCU (client)**: Connect to PACS, modalities, and other DICOM nodes
- **SCP (server)**: Accept associations with goroutine-per-connection concurrency
- **180+ Storage SOP Classes**: CT, MR, US, PET, NM, RT, XR, CR, DX, MG, VL, SR, waveforms, encapsulated documents
- **Transfer syntaxes**: the uncompressed and deflated ones, RLE, JPEG, JPEG-LS, JPEG 2000 and HTJ2K, transcoded as a peer requires (twelve compressed syntaxes written); video carried as it is
- **TLS encryption**: For HIPAA-compliant communication
- **Extended negotiation**: Async operations, SCP/SCU role selection, user identity (username/password, Kerberos, SAML, JWT)
- **Handler system**: Composable handlers — embed `BaseHandler` and override only what you need
- **File-format agnostic**: Works with any DICOM source (.dcm, .ima, DICOMDIR, raw/extensionless)
- **Close to 500 tests** with race detection, including full end-to-end integration tests

## Quick Start

### C-ECHO (Verification / Ping)

```go
ctx := context.Background()

scu := network.NewSCU(network.SCUConfig{
    CallingAE: "MY_APP",
    CalledAE:  "PACS",
    Address:   "pacs.hospital.com:11112",
})

err := scu.Associate(ctx, network.DefaultVerificationContexts())
if err != nil {
    log.Fatal(err)
}
defer scu.Release(ctx)

err = scu.Echo(ctx)  // Success = server is reachable
```

### C-STORE (Send DICOM Data)

```go
// dataset can come from any source: .dcm, .ima, DICOMDIR, in-memory
err := scu.Associate(ctx, nil) // nil = propose all default contexts
if err != nil {
    log.Fatal(err)
}
defer scu.Release(ctx)

err = scu.Store(ctx, dataset)
```

### C-FIND (Query)

```go
// Build query
query := dataset.NewDataset()
query.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0052), dataelem.CS, []byte("STUDY")))
query.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte("Smith*")))
query.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte{})) // request Patient ID

// Results stream on a Go channel
results, err := scu.Find(ctx, query)
if err != nil {
    log.Fatal(err)
}

for result := range results {
    if result.Err != nil {
        log.Printf("error: %v", result.Err)
        break
    }
    fmt.Println(result.DataSet) // each matching study
}
```

### C-MOVE (Retrieve)

```go
err = scu.Move(ctx, queryDataset, "DEST_AE")
```

### SCP Server (Receive Files)

```go
scp := network.NewSCP(network.SCPConfig{
    AETitle: "MY_SCP",
    Port:    11112,
})

scp.SetHandler(&network.StorageHandler{
    OnStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
        // Save to disk, database, forward to another PACS, etc.
        log.Printf("Received %s", sopInstance)
        return network.StatusSuccess
    },
})

// Blocks. Each incoming association runs in its own goroutine.
// Cancel ctx for graceful shutdown.
log.Fatal(scp.ListenAndServe(ctx))
```

What the server accepts is set in the configuration, so it holds from the
first association. Left nil, `AbstractSyntaxes` and `TransferSyntaxes` keep the
defaults, which include query and retrieve; a list is used exactly as given,
and an empty one accepts nothing:

```go
server, err := network.StartServer(ctx, network.SCPConfig{
    AETitle:          "ARCHIVE",
    Port:             11112,
    AbstractSyntaxes: network.StorageAndVerificationSyntaxes(),
}, storeHandler)
```

`SetSupportedAbstractSyntaxes` and `SetSupportedTransferSyntaxes` still work,
for associations negotiated after they are called; on a `Server` that is after
`StartServer` has begun accepting.

A program that must bind the socket itself, for instance to choose which of
IPv4 and IPv6 a wildcard address covers, gives the server its listener:
`StartServerOn(ctx, config, handler, listener)`, or `scp.Serve(ctx, listener)`
for an `SCP`. There is then no moment between the bind and the serving, the
listener is wrapped for TLS when the configuration has TLS (pass the plain
one), and `Stop`, `Close` and `Shutdown` close it as they close their own.
`Port` and `BindAddress` are not used.

```go
l, err := net.Listen("tcp4", "0.0.0.0:11112") // the caller's choice of family
if err != nil {
    return err
}
server, err := network.StartServerOn(ctx, network.SCPConfig{AETitle: "ARCHIVE"}, handler, l)
```

A `Server` (from `StartServer`) can also stop without cutting the work in
progress. `Shutdown` goes on accepting connections while it drains, and
refuses every association asked for, on a new connection or one already open,
with rejected-transient, temporary-congestion, so a caller told to try again
later does; a caller met with a refused TCP connection has no such word.
It aborts an association waiting for its next request (everything it sent was
answered), lets one in the middle of an operation finish it and release, and
closes the listener when none is left. When the context ends first, what is
left is aborted, the listener is closed, and the error says how many
associations were cut short:

```go
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()
var cut *network.ShutdownError
if err := server.Shutdown(ctx); errors.As(err, &cut) {
    log.Printf("%d associations aborted at the bound", cut.Aborted)
}
```

`Stop` still cancels everything at once.

### TLS Encrypted Communication

Set `TLS` on the configuration and every association goes over TLS: `Associate`
and all the operations on an `SCU`, `ListenAndServe` and `StartServer` on an SCP.

```go
// SCU with TLS, verifying the PACS against a private CA and presenting a
// client certificate for mutual TLS
scu := network.NewSCU(network.SCUConfig{
    CallingAE: "MY_APP", CalledAE: "PACS", Address: "pacs.hospital.com:2762",
    TLS: &network.TLSConfig{
        CertFile: "client.crt",
        KeyFile:  "client.key",
        CAFile:   "hospital-ca.crt",
    },
})

// SCP with TLS. With CAFile set, a client must present a certificate issued
// by that CA. OutboundTLS covers the associations the SCP opens itself:
// C-MOVE sub-operations, storage commitment results and UPS events.
scp := network.NewSCP(network.SCPConfig{
    AETitle: "ARCHIVE", Port: 2762,
    TLS:         &network.TLSConfig{CertFile: "server.crt", KeyFile: "server.key", CAFile: "hospital-ca.crt"},
    OutboundTLS: &network.TLSConfig{CertFile: "server.crt", KeyFile: "server.key", CAFile: "hospital-ca.crt"},
})
```

`DialTLS` and `ListenTLS` remain for code that works with a `Transport` directly.

### Refusing Callers

An SCP admits every caller that asks for its AE title unless `Admit` says
otherwise. It is asked once per association, before anything is negotiated,
so a caller it refuses learns nothing of what the SCP supports; the peer is
told the result, source and reason chosen (PS3.8 Table 9-21).

```go
known := map[string]bool{"CT_SCANNER": true, "MR_SCANNER": true}

scp := network.NewSCP(network.SCPConfig{
    AETitle: "ARCHIVE", Port: 11112,
    Admit: func(ctx context.Context, req *network.AssociationRequest) *network.AssociationRejection {
        if !known[req.CallingAE] {
            return network.RejectCallingAE()
        }
        return nil // admitted
    },
})
```

The SCP still checks the called AE title itself: a caller the function admits
is refused when it asked for a title other than `AETitle`, so a function added
only to log or to filter by address does not open the SCP to every title. Set
`AcceptAnyCalledAE` for one SCP to answer to several, and have the function
refuse the titles it should not answer to with `RejectCalledAE`.

The function is asked only about well-formed AE titles (PS3.5 6.2), and is given
them without their leading and trailing spaces. A request whose calling or
called title holds a control character, a backslash or a byte outside the
default repertoire, or is nothing but spaces, is refused by the SCP before the
function is asked. Case is kept as sent.

A calling AE title is whatever the caller sends: to admit by identity, use
mutual TLS and check `req.VerifiedChains`, which holds a certificate only when
the handshake verified it, or check `req.UserIdentity`, the request's User
Identity Negotiation item, which the SCP passes on unchecked. The function has
`ARTIMTimeout` to answer, after which the caller is refused as busy; the caller
also has `ARTIMTimeout` to send its request, so a connection can be held for up
to twice that. A panic in the function refuses the caller without stopping the
server.

## Handler Patterns

A panic in a handler ends the association it happened on: it is logged with its stack, the peer is sent an A-ABORT, and the server goes on serving its other associations. Goroutines a handler starts itself are its own to guard.

The `Handler` interface defines methods for all DIMSE services. Embed `BaseHandler` and override only what you need:

### Echo-Only Server

```go
scp.SetHandler(&network.EchoHandler{})
```

### Storage Server with Callback

```go
scp.SetHandler(&network.StorageHandler{
    OnStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
        // Works with ALL DICOM modalities: CT, MR, US, XR, PET, RT, SR, etc.
        // Works with ALL file types: .dcm, .ima, DICOMDIR, raw DICOM
        return network.StatusSuccess
    },
})
```

### Storage Server that Streams

`HandleCStore` gets a decoded data set, which the SCP builds by holding the whole
instance in memory. For an archive that writes what it receives, implement
`CStoreStreamer` as well: the handler gets the bytes as the peer sent them, read
from the association as it reads, so a multi-gigabyte instance costs two PDUs of
memory, and `WriteCStoreFile` writes them as a Part 10 file without decoding them.

```go
type Archive struct{ network.BaseHandler }

func (a *Archive) HandleCStoreStream(ctx context.Context, req *network.CStoreRequest,
    transferSyntax string, data io.Reader) (*network.CStoreResponse, error) {
    f, err := os.CreateTemp("incoming", "*.part")
    if err != nil {
        return nil, err // drained, then answered 0xC000
    }
    defer os.Remove(f.Name()) // a no-op once renamed
    // The UIDs come from the peer. WriteCStoreFile checks them before it
    // writes, so the one that names the file below is a UID and nothing else.
    _, err = network.WriteCStoreFile(ctx, f, req, transferSyntax, data)
    if closeErr := f.Close(); err == nil {
        err = closeErr
    }
    if errors.Is(err, network.ErrInvalidSOPInstanceUID) {
        return &network.CStoreResponse{Status: network.StatusInvalidObjectInstance}, nil
    }
    if err != nil {
        return nil, err // not whole: never kept as the instance
    }
    if err := os.Rename(f.Name(), filepath.Join("archive", req.AffectedSOPInstance+".dcm")); err != nil {
        return nil, err
    }
    return &network.CStoreResponse{Status: network.StatusSuccess}, nil
}
```

A read error means the data set did not arrive whole (the peer aborted, closed
the connection, sent too much, went quiet, or the context was canceled); the
association is over and no response is sent. Such an error is never `io.EOF`,
by `==` or by `errors.Is`: it is `io.ErrUnexpectedEOF` with the cause in its
text. A handler that returns before reading to the end has the rest read and
discarded, then its status sent; set `MaxDataSetSize` so that a refused instance
is not received without bound. `HandleCStore` is not called for a handler that
implements `CStoreStreamer`, and a `CompositeHandler` passes the stream on when
its store handler implements it.

The command's UIDs are not compared with the data set's own SOP Class and SOP
Instance UIDs: the data set is copied, not parsed. An archive that indexes the
file finds a disagreement there. The SCP puts no timeout on the handler, so one
that waits on a disk or a database waits on `ctx` as well.

### Sending a Stored File as It Is

`SCU.Store` encodes a data set and may transcode it to what the peer accepted.
An archive that sends the bytes it stored wants neither. `SCU.StoreStream` sends
the data set from a reader, as it is, on the presentation context for the SOP
class in exactly that transfer syntax (the error names both when the peer
accepted none), and holds two PDUs of it however large it is. It returns the
peer's status word, a warning or a refusal included. The error follows the rule
every store, move and get call follows: nil for Success and Warning, a
`*DIMSEError` carrying the status for a Failure or Cancel, and any other error
when no status was obtained (`network.IsTransportError`): a failed transport or
a failed reader. A reader that fails before its end gets an A-ABORT, never a
last fragment, so the peer is not handed a data set cut short.

```go
f, _ := os.Open(path)
st, _ := f.Stat()
req, err := network.StoreStreamRequestFromFile(f, st.Size()) // UIDs and syntax from the file meta
if err != nil {
    return err
}
// Propose exactly what the file is in; the peer may refuse it.
err = scu.Associate(ctx, []network.PresentationContextItem{{
    ID: 1, AbstractSyntax: req.SOPClassUID, TransferSyntaxes: []string{req.TransferSyntaxUID},
}})
status, err := scu.StoreStream(ctx, req)
```

### Query/Retrieve Server

```go
scp.SetHandler(&network.QueryRetrieveHandler{
    OnFind: func(ctx context.Context, sopClass string, query *dataset.Dataset) ([]*dataset.Dataset, error) {
        // Search your database, return matching results
        return results, nil
    },
    OnMove: func(ctx context.Context, sopClass, dest string, query *dataset.Dataset) error {
        // Send matching instances to the destination AE
        return nil
    },
})
```

### Modality Worklist Server

```go
scp.SetHandler(&network.WorklistHandler{
    OnWorklist: func(ctx context.Context, query *dataset.Dataset) ([]*dataset.Dataset, error) {
        // Return scheduled procedures for the requesting modality
        return procedures, nil
    },
})
```

### Composite Handler (Mix & Match)

```go
h := network.NewCompositeHandler()
h.SetStoreHandler(myStoreHandler)
h.SetFindHandler(myFindHandler)
scp.SetHandler(h)
```

### Custom Handler (Full Control)

```go
type MyHandler struct {
    network.BaseHandler // provides defaults for unimplemented methods
}

func (h *MyHandler) HandleCStore(ctx context.Context, req *network.CStoreRequest) (*network.CStoreResponse, error) {
    log.Printf("Received %s from %s", req.AffectedSOPInstance, req.AffectedSOPClass)
    // Custom processing...
    return &network.CStoreResponse{
        MessageIDRespondedTo: req.MessageID,
        AffectedSOPClass:     req.AffectedSOPClass,
        AffectedSOPInstance:  req.AffectedSOPInstance,
        Status:               network.StatusSuccess,
    }, nil
}

func (h *MyHandler) HandleNCreate(ctx context.Context, req *network.NCreateRequest) (*network.NCreateResponse, error) {
    // Handle MPPS N-CREATE, Print N-CREATE, etc.
    return &network.NCreateResponse{
        MessageIDRespondedTo: req.MessageID,
        AffectedSOPClass:     req.AffectedSOPClass,
        AffectedSOPInstance:  req.AffectedSOPInstance,
        Status:               network.StatusSuccess,
    }, nil
}
```

## CLI Tools

The library includes CLI tools equivalent to pynetdicom's command-line utilities:

```bash
# Build
go build -o go-dicom .

# Verification (ping)
./go-dicom echoscu pacs.hospital.com:11112

# Send DICOM files (any format: .dcm, .ima, etc.)
./go-dicom storescu -aec PACS pacs:11112 study/*.dcm

# Receive DICOM files, on this machine only (or name the callers with -allow)
./go-dicom storescp -port 11112 -bind 127.0.0.1 -output ./received/

# Query for studies
./go-dicom findscu -patient-name "Smith*" -level STUDY pacs:11112

# Retrieve studies
./go-dicom movescu -dest MY_SCP -study 1.2.3.4 pacs:11112
```

## Architecture

```
network/
├── doc.go                  # Package documentation
├── config.go               # NetworkConfig, SCUConfig, SCPConfig
├── errors.go               # PDUError, AssociationError, TimeoutError, CommunicationError, DIMSEError
├── pdu.go                  # PDU types and encoding/decoding (A-ASSOCIATE, P-DATA, A-RELEASE, A-ABORT)
├── transport.go            # TCP connection management with context-aware timeouts
├── tls.go                  # TLS encryption (DialTLS, ListenTLS)
├── presentation.go         # Transfer syntax UIDs, presentation context negotiation
├── sopclass.go             # 180+ Storage SOP Classes, Q/R, Worklist, MPPS, Print
├── extended.go             # Extended negotiation (async ops, role selection, user identity)
├── association.go          # Association state machine (DICOM Part 8)
├── dimse.go                # C-DIMSE message types (C-ECHO, C-STORE, C-FIND, C-MOVE, C-GET)
├── ndimse.go               # N-DIMSE message types (N-EVENT-REPORT, N-GET, N-SET, N-ACTION, N-CREATE, N-DELETE)
├── handlers.go             # Handler interfaces + BaseHandler, EchoHandler, StorageHandler, etc.
├── scu.go                  # Service Class User (client)
├── scp.go                  # Service Class Provider (server)
├── *_test.go               # tests, integration tests included
└── README.md               # This file
```

## Supported SOP Classes

### Storage (180+)

CT, Enhanced CT, MR, Enhanced MR, MR Spectroscopy, US, Enhanced US, CR, DX, Digital Mammography, Intra-oral XR, Secondary Capture (all multi-frame variants), Nuclear Medicine, PET, Enhanced PET, RT Image/Dose/Structure/Plan/Beams/Ion, XA, Enhanced XA, XRF, Enhanced XRF, 3D Angiographic, Breast Tomosynthesis, VL Endoscopic/Microscopic/Photographic, Video, Ophthalmic Photography/Tomography, Whole Slide Microscopy, ECG (12-lead, General, Ambulatory), Hemodynamic, Cardiac EP, Arterial Pulse, Respiratory, Audio, EMG, EEG, Body Position, Basic/Enhanced/Comprehensive SR, Procedure Log, CAD SR (Mammography, Chest, Colon), Key Object Selection, Radiation Dose SR, Presentation States (Grayscale, Color, Pseudo-Color, Blending), Segmentation, Surface Segmentation, Parametric Map, Raw Data, Spatial Registration/Fiducials, Encapsulated PDF/CDA/STL/OBJ/MTL

### Query/Retrieve

Patient Root Q/R (Find, Move, Get), Study Root Q/R (Find, Move, Get)

### Worklist & Procedure Step

Modality Worklist (MWL) Find, Modality Performed Procedure Step (N-CREATE, N-SET), Unified Procedure Step (Push, Watch, Pull, Event, Query)

### Print Management

Basic Film Session, Basic Film Box, Basic Grayscale/Color Image Box, Print Job, Grayscale/Color Print Management, Printer, Printer Configuration Retrieval

### Other

Storage Commitment (Push Model), Instance Availability Notification, Substance Administration Logging, Hanging Protocol/Color Palette/Implant Template Storage

## Comparison with pynetdicom

| Feature | pynetdicom | go-dicom/network |
|---------|-----------|-----------------|
| Language | Python | Go |
| Concurrency | threading | goroutines (lightweight, scalable) |
| Result streaming | callbacks | Go channels |
| Cancellation | N/A | `context.Context` (timeouts, graceful shutdown) |
| Association handling | thread pool | goroutine-per-association |
| C-DIMSE | 5 services | 5 services |
| N-DIMSE | 6 services | 6 services |
| TLS | ssl.SSLContext | crypto/tls |
| CLI tools | 7 | 12 (echoscu, echoscp, storescu, storescp, findscu, movescu, getscu, commitscu, mppsscu, upsscu, qrscp, wlmscp) |
| Event system | evt_handlers | Handler interface with BaseHandler embedding |
| Testing | pytest | go test -race |

## Testing

```bash
# Unit + integration tests
go test -v ./network/...

# With race detection
go test -race ./network/...

# Integration tests only (real TCP SCP+SCU)
go test -v -run TestIntegration ./network/...

# Specific test
go test -v -run TestIntegrationCStoreRoundTrip ./network/...
```

## Status Codes

The package defines standard DICOM status codes:

| Constant | Value | Meaning |
|----------|-------|---------|
| `StatusSuccess` | 0x0000 | Operation completed successfully |
| `StatusPending` | 0xFF00 | More results to follow |
| `StatusPendingWarning` | 0xFF01 | More results, with warnings |
| `StatusCancel` | 0xFE00 | Operation cancelled |
| `StatusWarning` | 0x0001 | Coercion warning |
| `StatusOutOfResources` | 0xA700 | Out of resources |
| `StatusUnableToProcess` | 0xC000 | Unable to process |
| `StatusMoveDestUnknown` | 0xA801 | Move destination unknown |
| `StatusClassNotSupported` | 0x0122 | SOP Class not supported |

## References

- [DICOM PS3.7 — Message Exchange](https://dicom.nema.org/medical/dicom/current/output/html/part07.html)
- [DICOM PS3.8 — Network Communication Support](https://dicom.nema.org/medical/dicom/current/output/html/part08.html)
- [pynetdicom Documentation](https://pydicom.github.io/pynetdicom/)
- [pynetdicom GitHub](https://github.com/pydicom/pynetdicom)
