# service

The DICOM service classes of PS3.4 as models that know no transport: the
status codes, the SOP Class and Transfer Syntax UIDs, Unified Procedure Step
with its Watch subscriptions and events, Modality Performed Procedure Step,
Storage Commitment, Instance
Availability Notification, Modality Worklist matches streamed one at a time,
and the Query/Retrieve extended negotiation.

`import "github.com/amrshadid/go-dicom/service"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/service)

## When to use it

When you write code about a service class that should not care how the
request arrived. [network](network.md) serves these models over DIMSE and
[dicomweb](dicomweb.md) serves the same ones over HTTP (UPS-RS, the worklist,
MPPS, storage commitment), so one `UPSService` behind both transports sees a
step claimed over one as claimed over the other. Neither transport is imported
here: a program that only keeps procedure steps, builds a commitment request
or reads a status does not link the network stack.

network keeps every name it had for these models as an alias of the one
here: `network.UPSService` is `service.UPSService`, and code written against
network compiles unchanged.

## Key types and functions

| Name | What it is for |
|---|---|
| [`UPSService`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#UPSService) | Every rule of Unified Procedure Step (PS3.4 Annex CC): legal transitions, the Transaction UID lock, Watch subscriptions and their events. Each method answers with the DIMSE status of the outcome. |
| [`UPSStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#UPSStore), [`UPSMemoryStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#UPSMemoryStore), [`UPSFileStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#UPSFileStore) | Where the steps are kept: in memory, or one file per step in a directory. |
| [`UPSSubscriptionStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#UPSSubscriptionStore), [`UPSEventNotifier`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#UPSEventNotifier), [`UPSNotifiers`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#UPSNotifiers) | Who watches which step, and how an event reaches them: network's `*SCP` and `*Server` over DIMSE, dicomweb's WebSocket channel over HTTP. |
| [`MPPSService`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#MPPSService), [`MPPSStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#MPPSStore), [`MPPSMemoryStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#MPPSMemoryStore) | Modality Performed Procedure Step (PS3.4 F.7): a step created IN PROGRESS and made COMPLETED or DISCONTINUED, after which it is final. `network.MPPSHandler` answers N-CREATE and N-SET with it; `dicomweb.WithPerformedProcedureStepService` answers PS3.18 15 with the same one. |
| [`StorageCommitmentRequest`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#StorageCommitmentRequest), [`StorageCommitmentResult`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#StorageCommitmentResult), [`BuildStorageCommitmentRequest`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#BuildStorageCommitmentRequest) and the rest | Storage Commitment (PS3.4 Annex J) and the data sets of its N-ACTION and N-EVENT-REPORT. |
| [`InstanceAvailability`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#InstanceAvailability), [`BuildInstanceAvailability`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#BuildInstanceAvailability), [`ParseInstanceAvailability`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#ParseInstanceAvailability) | Instance Availability Notification (PS3.4 Annex R). |
| [`WorklistStreamer`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#WorklistStreamer), [`WorklistMatch`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#WorklistMatch) | Modality Worklist matches sent as they are found. |
| [`QueryExtendedNegotiation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#QueryExtendedNegotiation), [`RetrieveExtendedNegotiation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#RetrieveExtendedNegotiation) | The Query/Retrieve extended negotiation (PS3.4 C.5) and the matching it agrees to. |
| [`StatusError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#StatusError), [`StatusDetail`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#StatusDetail), the `Status...` constants, [`IsPending`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#IsPending) | The status a handler answers with, and the codes of PS3.7 Annex C and PS3.4. |
| [`WithRequestingAE`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#WithRequestingAE) | Names the AE a request is made for, as UPS-RS's requester parameter does; over DIMSE the association's calling AE title is used. |

## See also

[network](network.md) · [dicomweb](dicomweb.md) · [dcmstore](dcmstore.md) ·
[Workflow services](../guides/workflow-services.md)
