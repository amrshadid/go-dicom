# network

The DICOM upper layer protocol and DIMSE services: an SCU that associates and
sends C-ECHO, C-STORE, C-FIND, C-MOVE, C-GET and the N- services, and an SCP
that accepts associations and passes each request to a handler.

`import "github.com/amrshadid/go-dicom/network"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/network)

## When to use it

- Send images to a PACS, query it, or retrieve from it (SCU).
- Receive images, answer queries, or run a worklist, MPPS, storage commitment
  or UPS service (SCP).

The command line's `echoscu`, `storescu`, `findscu`, `movescu`, `getscu`,
`storescp` and `qrscp` are built on this package. For an archive behind the
SCP, see [dcmstore](dcmstore.md).

## How it fits together

```mermaid
flowchart LR
    subgraph scu ["SCU side"]
        SC["SCUConfig"] --> U["SCU (NewSCU)"]
        U -- "Associate(ctx, []PresentationContextItem)" --> AS["Association"]
        U -. "Echo, Store, Find, Move, Get, N-services" .-> AS
    end
    AS <-- "PDUs over TCP or TLS" --> SV
    subgraph scp ["SCP side"]
        PC["SCPConfig"] --> SV["Server (StartServer) or SCP (NewSCP)"]
        SV -- "one goroutine per association" --> H{{"Handler"}}
        H --- E["EchoHandler"]
        H --- S["StorageHandler"]
        H --- Q["QueryRetrieveHandler"]
        H --- W["WorklistHandler"]
        H --- C["CompositeHandler"]
        H --- B["BaseHandler (answers C-ECHO, refuses the rest)"]
    end
```

`Handler` has one method per DIMSE service. Embed `BaseHandler` and override
what you serve, use a ready-made handler, or route services to several with
`CompositeHandler`.

## Key types and functions

| Name | What it is for |
|---|---|
| [`NewSCU`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NewSCU), [`SCUConfig`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCUConfig) | A client: AE titles, address, timeouts, TLS, what it accepts for C-GET. |
| [`SCU.Associate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.Associate), [`SCU.Release`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.Release) | Open and close an association; nil contexts proposes the defaults. |
| [`UsernameIdentity`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#UsernameIdentity), [`PasswordIdentity`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#PasswordIdentity), [`JWTIdentity`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#JWTIdentity), [`Association.UserIdentityResponse`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#Association.UserIdentityResponse) | Present a user identity and read the peer's confirmation. |
| [`ContextsForFiles`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#ContextsForFiles), [`ContextOfFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#ContextOfFile) | Propose exactly the contexts a set of files needs, private and retired classes included. |
| [`SCU.Echo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.Echo), [`SCU.Store`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.Store), [`SCU.StoreWithResponse`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.StoreWithResponse), [`SCU.StoreStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.StoreStream) | Verification and storage, from a data set or a stream. A warning status is not an error; a failure is a `*DIMSEError` with the status. |
| [`IsTransportError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#IsTransportError), [`CategorizeStatus`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#CategorizeStatus) | Tell a peer's refusal from no answer at all; the status class of PS3.7 Annex C. |
| [`SCU.Find`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.Find), [`CFindResult`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#CFindResult) | A query; matches arrive on a channel. |
| [`SCU.MoveWithSOPClass`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.MoveWithSOPClass), [`SCU.GetWithSOPClass`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.GetWithSOPClass), [`RetrieveResult`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#RetrieveResult) | Retrieval, with the counts and failed instances. |
| [`StartServer`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StartServer), [`Server`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#Server), [`SCPConfig`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCPConfig) | A server in the background; `Stop` or `Shutdown` it. |
| [`NewSCP`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NewSCP), [`SCP`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCP) | The same, blocking in `ListenAndServe`. |
| [`Handler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#Handler), [`BaseHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#BaseHandler) | One method per DIMSE service; the base answers C-ECHO and refuses the rest. |
| [`StorageHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StorageHandler), [`EchoHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#EchoHandler) | C-STORE and C-ECHO from a function. |
| [`SCPConfig.VerifyIdentity`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCPConfig), [`UsernamePasswordVerifier`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#UsernamePasswordVerifier), [`JWTVerifier`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#JWTVerifier), [`VerifiedIdentity`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#VerifiedIdentity) | Verify the caller's user identity; handlers see it in `AssociationInfo.Identity`. |
| [`SCPConfig.AcceptAbstractSyntax`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCPConfig), [`AcceptStorageLike`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#AcceptStorageLike), [`RetiredStorageSOPClassUIDs`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#RetiredStorageSOPClassUIDs) | Accept, for C-STORE alone, a class or transfer syntax the SCP does not list; the retired storage classes, accepted by default. |
| [`QueryRetrieveHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#QueryRetrieveHandler), [`WorklistHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#WorklistHandler) | C-FIND, C-MOVE, C-GET, and Modality Worklist. |
| [`NonPatientStorageSOPClasses`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NonPatientStorageSOPClasses), [`InstanceRetrieveSOPClassUIDs`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#InstanceRetrieveSOPClassUIDs), [`WithoutBulkData`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#WithoutBulkData) | For an SCP of the non-patient models, Composite Instance Root and Without Bulk Data: the storage classes a non-patient model holds, the instance-rooted retrieval classes, and an instance without the attributes of PS3.4 Table Z.1-1. |
| [`CompositeHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#CompositeHandler) | Route each service to its own handler. |
| [`QueryExtendedNegotiation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#QueryExtendedNegotiation), [`AnswerQueryRetrieveNegotiation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#AnswerQueryRetrieveNegotiation), [`QueryExtendedNegotiation.MatchingOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#QueryExtendedNegotiation.MatchingOptions) | C-FIND extended negotiation: propose it, answer it in no more bytes than proposed, and turn what was agreed into `matching.Options`. |
| [`MPPSHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#MPPSHandler), [`UPSHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#UPSHandler), [`StorageCommitmentHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StorageCommitmentHandler) | The workflow services. |
| [`UPSService`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#UPSService), [`NewUPSMemoryStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NewUPSMemoryStore), [`NewUPSFileStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NewUPSFileStore) | The Unified Procedure Step rules apart from any transport, with C-FIND (`Search`), and two stores. |
| [`SCU.NotifyInstanceAvailability`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.NotifyInstanceAvailability), [`InstanceAvailabilityReceiver`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#InstanceAvailabilityReceiver), [`InstanceAvailability`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#InstanceAvailability) | Send and receive Instance Availability Notifications. |
| [`SCU.CommitAndWait`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#SCU.CommitAndWait), [`CommitmentWaiter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#CommitmentWaiter) | Ask for storage commitment and wait for the result on whichever association it comes. |
| [`TLSConfig`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#TLSConfig) | Certificates and peer verification for either side. |
| [`StatusSuccess`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StatusSuccess), [`IsSuccess`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#IsSuccess), [`FormatStatus`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#FormatStatus) | DIMSE statuses. |
| [`StatusError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StatusError), [`AssociationError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#AssociationError), [`TimeoutError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#TimeoutError) | What went wrong, for `errors.As`. |

## Example

```go
// Start a storage SCP, then associate to it, verify it, send it a file and
// release. Both ends run in one program; normally the peer is a PACS.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/network"
)

func main() {
	ctx := context.Background()

	server, err := network.StartServer(ctx,
		network.SCPConfig{AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: 43112, MaxAssociations: 8},
		&network.StorageHandler{
			OnStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
				fmt.Println("SCP kept", sopInstance) // keep it somewhere first
				return network.StatusSuccess
			},
		})
	if err != nil {
		log.Fatal(err)
	}
	defer server.Stop()

	scu := network.NewSCU(network.SCUConfig{
		CallingAE: "MY_APP",
		CalledAE:  "ARCHIVE",
		Address:   server.Addr(),
	})
	if err := scu.Associate(ctx, nil); err != nil { // nil: the default presentation contexts
		log.Fatal(err)
	}
	defer scu.Release(ctx)

	if err := scu.Echo(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Println("C-ECHO ok")

	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	if err := scu.Store(ctx, df.GetDataset()); err != nil {
		log.Fatal(err)
	}
	fmt.Println("C-STORE ok")
}
```

It starts a storage SCP on 127.0.0.1:43112, echoes, stores `CT_small.dcm`, and
prints `C-ECHO ok`, the SCP's line and `C-STORE ok`.

## Notes

- An `SCU` is safe for concurrent use: operations on one association run one
  at a time.
- Handlers run on the association's goroutine and may be called concurrently
  for different associations. Hand long work to a queue.
- Drain the channel `Find` returns, or cancel the context.
- Which syntaxes are proposed and accepted, and how extended negotiation is
  answered, is in [CONFORMANCE.md §3.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#31-transfer-syntaxes-negotiated-by-default)
  and [§3.3](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#33-extended-negotiation);
  limits are in [§8.2](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#82-network)
  and [§7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#7-security-and-enforced-limits);
  the services in [§8.5](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#85-service-classes).

> [!WARNING]
> Handlers must be safe for concurrent use. Two associations can store or
> query at the same moment.

> [!CAUTION]
> DICOM over TCP is unauthenticated and unencrypted. A called AE title is a
> name, not a password. On a reachable network use TLS with client
> certificates, `SCPConfig.Admit`, `SCPConfig.Access` or
> `SCPConfig.VerifyIdentity`, and set `SCPConfig.MaxAssociations`. An
> `AccessPolicy` grants services per caller, by called and calling AE title,
> address, verified certificate and user, with C-MOVE destinations and
> limits per caller; see [Access control](../guides/access-control.md).

## See also

[service](service.md) · [dcmstore](dcmstore.md) · [matching](matching.md) ·
[dicomweb](dicomweb.md) ·
[Network concepts](../guides/network-concepts.md) ·
[Network SCU](../guides/network-scu.md) · [Network SCP](../guides/network-scp.md) ·
[Query and retrieve](../guides/query-retrieve.md) ·
[Workflow services](../guides/workflow-services.md) ·
[TLS and security](../guides/tls-and-security.md) ·
[Coming from pydicom](../coming-from-pydicom.md)
