# Workflow services: MPPS, UPS, storage commitment and IAN

The services built on the N-DIMSE messages: Modality Performed Procedure
Step, Unified Procedure Step, Storage Commitment and Instance Availability
Notification, each as an SCU (in Go and with `mppsscu`, `upsscu`,
`commitscu` and `ianscu`) and as an SCP. It assumes
[Writing an SCU](network-scu.md) and [Building an SCP](network-scp.md).

## Overview

| Service | SOP class | Messages | SCU | SCP |
|---|---|---|---|---|
| MPPS | `1.2.840.10008.3.1.2.3.3` | N-CREATE, N-SET | `SCU.CreateMPPS`, `SetMPPS`; `mppsscu` | `MPPSHandler` |
| UPS Push, Pull, Watch, Event, Query | `1.2.840.10008.5.1.4.34.6.{1,3,2,4,5}` | N-CREATE, N-SET, N-GET, N-ACTION, N-EVENT-REPORT, C-FIND | `SCU.NCreate`, `ChangeUPSState`, `SubscribeUPS`, ...; `upsscu` | `UPSHandler`, `UPSService` |
| Instance Availability Notification | `1.2.840.10008.5.1.4.33` | N-CREATE | `SCU.NotifyInstanceAvailability`; `ianscu` | `InstanceAvailabilityReceiver` |
| Storage Commitment Push Model | `1.2.840.10008.1.20.1` | N-ACTION, then N-EVENT-REPORT | `SCU.RequestStorageCommitment`, `ReceiveStorageCommitmentResult`, `CommitAndWait`, `CommitmentWaiter`; `commitscu` | `StorageCommitmentProvider`, `StorageCommitmentHandler` |

The N-service calls return the response with its `Status` and `Detail`
([`StatusDetail`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StatusDetail):
Error Comment, Error ID, Offending Element, Attribute Identifier List); the
error is only for an exchange that failed. Check the status yourself.

The examples come from one program, compiled and run, that serves MPPS on
port 41010, UPS on 41011 and storage commitment on 41012, and from the
commands run against it.

## Modality Performed Procedure Step

A modality tells the department what it performed: it creates a step when it
starts, and sets it to COMPLETED or DISCONTINUED when it ends.

```mermaid
stateDiagram-v2
    [*] --> InProgress: N-CREATE (status IN PROGRESS)
    InProgress --> InProgress: N-SET (attributes)
    InProgress --> Completed: N-SET (COMPLETED)
    InProgress --> Discontinued: N-SET (DISCONTINUED)
    Completed --> [*]
    Discontinued --> [*]
```

[`MPPSHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#MPPSHandler)
enforces that state machine (PS3.4 F.7.2) before its store or callbacks see a
request. The rules are package `service`'s
([`MPPSService`](https://pkg.go.dev/github.com/amrshadid/go-dicom/service#MPPSService)),
which knows no transport, so the DICOMweb form below answers with them too:

| Request | Answer |
|---|---|
| N-CREATE without Performed Procedure Step Status | `0120` Missing attribute |
| N-CREATE with a status other than IN PROGRESS | `0106` Invalid attribute value |
| N-CREATE for a UID already held | `0111` Duplicate SOP Instance |
| N-CREATE with no SOP Instance UID | a UID is assigned and returned |
| N-SET to a UID not held | `0112` No such SOP Instance |
| N-SET to a step COMPLETED or DISCONTINUED | `0110` Processing failure, Error ID `A710` |

```go
mpps, err := network.StartServer(ctx, network.SCPConfig{
	AETitle:     "MPPS",
	Port:        41010,
	BindAddress: "127.0.0.1",
}, &network.MPPSHandler{
	OnCreate: func(ctx context.Context, inst *network.MPPSInstance) uint16 {
		log.Printf("step %s started", inst.SOPInstanceUID)
		return network.StatusSuccess
	},
	OnSet: func(ctx context.Context, inst *network.MPPSInstance, mod *dataset.Dataset) uint16 {
		log.Printf("step %s is now %s", inst.SOPInstanceUID, inst.Status)
		return network.StatusSuccess
	},
})
```

`Store` is an [`MPPSStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#MPPSStore);
left nil it is an `MPPSMemoryStore`. On the default abstract syntaxes an SCP
accepts the MPPS SOP class when its handler is, or embeds, an `MPPSHandler`.
A handler given a `service.MPPSService` in its `Service` field answers with
it, and a DICOMweb server given the same service serves the same steps.

As an SCU:

```go
scu := network.NewSCU(network.SCUConfig{CallingAE: "MODALITY", CalledAE: "MPPS", Address: "127.0.0.1:41010"})
if err := scu.Associate(ctx, network.ModalityPerformedProcedurePresentationContexts()); err != nil {
	return err
}
defer scu.Release(ctx)

step := dataset.NewDataset()
if err := step.AddByKeyword("PerformedProcedureStepStatus", dataelem.CS, []byte("IN PROGRESS")); err != nil {
	return err
}
created, err := scu.CreateMPPS(ctx, "", step) // "": the SCP assigns the UID
if err != nil {
	return err
}
if !network.IsSuccess(created.Status) {
	return fmt.Errorf("N-CREATE refused: %s %s", network.FormatStatus(created.Status), created.Detail.ErrorComment)
}
uid := created.AffectedSOPInstance
```

and later `scu.SetMPPS(ctx, uid, done)` with a data set whose Performed
Procedure Step Status is `COMPLETED`. A second N-SET after that came back
`0x0110 (Failure), error ID A710`. `CreateMPPS` refuses, before sending, a
data set whose status is not IN PROGRESS.

```console
$ go-dicom mppsscu -aec MPPS -patient-name "Doe^Jane" -patient-id P1 -modality CT 127.0.0.1:41010
Requesting Association with 127.0.0.1:41010 (AE: MPPS)
N-CREATE Success (status 0x0000)
Performed Procedure Step 2.25.330650434600354095511471779614059663081 is IN PROGRESS
End it with: mppsscu -complete 2.25.330650434600354095511471779614059663081 (or -discontinue) 127.0.0.1:41010
$ go-dicom mppsscu -aec MPPS -complete 2.25.330650434600354095511471779614059663081 -series 1.2.3.4.5 -protocol "CT HEAD" -instance 1.2.840.10008.5.1.4.1.1.2:1.2.3.4.5.6 127.0.0.1:41010
Requesting Association with 127.0.0.1:41010 (AE: MPPS)
N-SET Success (status 0x0000)
Performed Procedure Step 2.25.330650434600354095511471779614059663081 is COMPLETED
$ go-dicom mppsscu -aec MPPS -discontinue 2.25.330650434600354095511471779614059663081 127.0.0.1:41010
Requesting Association with 127.0.0.1:41010 (AE: MPPS)
N-SET Failure (status 0x0110)
Error: the SCP refused the N-SET: status 0x0110
```

`mppsscu` builds the step from flags (`-patient-name`, `-patient-id`,
`-accession`, `-modality`, `-scheduled-step-id`, ...) and `-json`, a DICOM
JSON object added on top; `-complete` takes `-series`, `-protocol` and
`-instance` for the Performed Series Sequence.

## Unified Procedure Step

A UPS is a work item any performer can claim. Claiming it takes a lock, the
Transaction UID, which every later change must present. A step is created
SCHEDULED; an N-CREATE in any other state fails with C309 (PS3.4 CC.2.5.3).
A SCHEDULED step may be updated by N-SET with no Transaction UID (one sent
anyway is not refused); an IN PROGRESS step only with its own.

```mermaid
stateDiagram-v2
    [*] --> Scheduled: N-CREATE
    Scheduled --> InProgress: N-ACTION change state (Transaction UID)
    InProgress --> Completed: N-ACTION (same Transaction UID)
    InProgress --> Canceled: N-ACTION (same Transaction UID)
    Completed --> [*]
    Canceled --> [*]
```

[`UPSHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#UPSHandler)
answers N-CREATE, N-SET, N-GET and N-ACTION, and C-FIND on UPS Pull, Watch
and Query, over a
[`UPSStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#UPSStore)
(three methods: `FindUPS`, `CreateUPS`, `UpdateUPS`).
[`NewUPSMemoryStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NewUPSMemoryStore)
keeps steps in memory, and
[`NewUPSFileStore`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#NewUPSFileStore)
one JSON file per step in a directory, so they outlive the process. Your own
store is searched when it also lists its steps (`UPSQueryStore`) or matches a
query itself (`UPSMatcher`, for a database). A request to cancel is passed to
`OnCancelRequested`: the performer decides, with its own state change.

The rules (the transitions, the Transaction UID lock, the subscriptions)
live in
[`UPSService`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#UPSService),
which knows no transport. Set `UPSHandler.Service` to share one service with
another transport; left nil, the handler builds it from its own fields.

```go
ups := &network.UPSHandler{
	Store:         network.NewUPSMemoryStore(),
	Subscriptions: network.NewUPSMemorySubscriptions(),
	OnStateChange: func(ctx context.Context, step *network.UPSStep, from, to network.UPSState) {
		log.Printf("UPS %s: %s -> %s", step.SOPInstanceUID, from, to)
	},
	OnEventReportError: func(ctx context.Context, sub *network.UPSSubscription, ev *network.UPSEvent, err error) {
		log.Printf("event to %v not delivered: %v", sub, err)
	},
}
upsServer, err := network.StartServer(ctx, network.SCPConfig{
	AETitle:     "UPS",
	Port:        41011,
	BindAddress: "127.0.0.1",
	// Where subscribers are reached: the same map storage commitment uses.
	CommitmentRequestors: map[string]string{"WATCHER": "127.0.0.1:41013"},
	AbstractSyntaxes: []string{
		network.VerificationSOPClassUID,
		network.UnifiedProcedureStepPushUID, network.UnifiedProcedureStepPullUID,
		network.UnifiedProcedureStepWatchUID, network.UnifiedProcedureStepEventUID,
		network.UnifiedProcedureStepQueryUID,
	},
}, ups)
if err != nil {
	return err
}
defer upsServer.Stop()
ups.Notifier = upsServer // events to subscribers on associations it opens
upsServer.SetHandler(ups) // hands the change over under the server's lock
```

- **`Subscriptions`** enables UPS Watch (subscribe, unsubscribe, suspend);
  without it those N-ACTIONs are refused.
- **C-FIND** matches the query's keys against each step, with its state as
  it is now, and answers with the keys asked for (PS3.4 CC.2.8, the Worklist
  Search Method). The Transaction UID is never matched or returned, and a
  query with no keys finds nothing (CC.2.8.3.1). A C-CANCEL stops the search.
- **`Notifier`** delivers N-EVENT-REPORTs. A `*Server` delivers each on a new
  association to the subscriber's AE title, resolved through
  `CommitmentRequestors` or `ResolveCommitmentRequestor`. A failure to
  deliver does not fail the N-ACTION; `OnEventReportError` hears of it.
- **`ReportSCPStatus`** sends the SCP Status Change event (PS3.4 CC.2.4.3)
  to `FallbackAEs` and every subscribed AE. The standard requires one,
  `RESTARTED`, each time the SCP starts, and allows one, `GOING DOWN`,
  before it stops; the server cannot tell a start from a restart, so call
  it yourself:

```go
svc := &network.UPSService{Store: store, Subscriptions: subs, Notifier: upsServer,
	FallbackAEs: []string{"WATCHER"}}
_ = svc.ReportSCPStatus(ctx, network.UPSSCPStatusChange{SCPStatus: network.UPSSCPRestarted,
	SubscriptionListStatus: network.UPSListColdStart, UPSListStatus: network.UPSListColdStart})
// ... and before upsServer.Shutdown(ctx), the same with network.UPSSCPGoingDown.
```

On the command line, a step is created, claimed, watched and completed:

```console
$ go-dicom upsscu -aec UPS -create -patient-name "Doe^Jane" -patient-id P1 -label "CAD analysis" 127.0.0.1:41011
Requesting Association with 127.0.0.1:41011 (AE: UPS)
N-CREATE Success (status 0x0000)
Procedure step 2.25.333620337586942980735718631622079457991 is SCHEDULED
$ go-dicom upsscu -aec UPS -claim 2.25.333620337586942980735718631622079457991 127.0.0.1:41011
Requesting Association with 127.0.0.1:41011 (AE: UPS)
N-ACTION Success (status 0x0000)
Procedure step 2.25.333620337586942980735718631622079457991 is IN PROGRESS
Transaction UID 2.25.172877807215439431847192438397410679983: give it to -set, -complete or -cancel
$ go-dicom upsscu -aec UPS -complete 2.25.333620337586942980735718631622079457991 -transaction 2.25.172877807215439431847192438397410679983 127.0.0.1:41011
Requesting Association with 127.0.0.1:41011 (AE: UPS)
N-ACTION Success (status 0x0000)
Procedure step 2.25.333620337586942980735718631622079457991 is COMPLETED
```

A watcher subscribes and receives the reports on an association the SCP
opens to it, here on port 41013 under the title `WATCHER`:

```console
$ go-dicom upsscu -aec UPS -aet WATCHER -port 41013 -watch 2.25.130342006050906090723309308936015324233 -max-events 1 127.0.0.1:41011
Receiving event reports for WATCHER on port 41013 as well
Requesting Association with 127.0.0.1:41011 (AE: UPS)
N-ACTION subscribe Success (status 0x0000)
Subscribed to 2.25.130342006050906090723309308936015324233; waiting for event reports (interrupt to stop)

--- Event report 1: UPS State Report (1) for procedure step 2.25.130342006050906090723309308936015324233 ---
  Procedure Step State                     IN PROGRESS
...
Unsubscribed from 2.25.130342006050906090723309308936015324233 after 1 event report(s)
```

Other `upsscu` actions: `-get` (with `-attrs`), `-set` with `-json`,
`-cancel`, `-request-cancel`, `-query` (C-FIND on UPS Query) and
`-watch global`. In Go the same are `SCU.NCreate` on
`UnifiedProcedureStepPushUID`, `ChangeUPSState`, `NGetAttributes`, `NSet`,
`RequestUPSCancel`, `SubscribeUPS`, `SubscribeUPSFiltered`, `UnsubscribeUPS`,
and `ReceiveUPSEvent` or `ServeUPSEvents` for reports sent on the SCU's own
association.

## Storage commitment

A sender asks an archive to take responsibility for instances it stored, so
it may delete its own copies. The answer is a separate message, which may
come at once, later on the same association, or on a new association the
archive opens back.

```mermaid
sequenceDiagram
    participant M as Requestor (SCU)
    participant A as Archive (SCP)
    M->>A: N-ACTION-RQ (Transaction UID, instances)
    A-->>M: N-ACTION-RSP (request received)
    Note over A: verify the instances are kept
    alt same association
        A->>M: N-EVENT-REPORT-RQ (committed, failed)
        M-->>A: N-EVENT-REPORT-RSP
    else later, new association
        A->>M: A-ASSOCIATE-RQ (archive opens it, SCP role)
        A->>M: N-EVENT-REPORT-RQ
        M-->>A: N-EVENT-REPORT-RSP
    end
```

An SCP answers with a handler that implements
[`StorageCommitmentProvider`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StorageCommitmentProvider),
or a
[`StorageCommitmentHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StorageCommitmentHandler)
with an `OnCommit` function. Without one, Storage Commitment is withdrawn
during negotiation. A handler that is not sure yet returns a result marked
`Deferred` and reports later, on the same association with the
[`StorageCommitmentReporter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StorageCommitmentReporter)
from its context:

```go
commit, err := network.StartServer(ctx, network.SCPConfig{
	AETitle:          "ARCHIVE",
	Port:             41012,
	BindAddress:      "127.0.0.1",
	AbstractSyntaxes: []string{network.VerificationSOPClassUID, network.StorageCommitmentPushModelUID},
}, &network.StorageCommitmentHandler{
	OnCommit: func(ctx context.Context, req *network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {
		reporter := network.StorageCommitmentReporterFromContext(ctx)
		go func() {
			// Check the instances are durably kept, then report.
			time.Sleep(100 * time.Millisecond)
			result := &network.StorageCommitmentResult{
				TransactionUID: req.TransactionUID,
				Successful:     req.Instances,
			}
			if err := reporter.Report(context.Background(), result); err != nil {
				log.Printf("report: %v", err)
			}
		}()
		return &network.StorageCommitmentResult{Deferred: true}, nil
	},
})
```

- **Taking the reporter holds the association open** until `Report`
  delivers the result, the requestor ends the association, `Release` is
  called, or `SCPConfig.StorageCommitmentReportWait` (one minute) passes.
- **`Server.ReportStorageCommitment(ctx, requestorAE, result)`** sends a
  deferred result on a new association instead, to the address
  `CommitmentRequestors`, `ResolveCommitmentRequestor` or `ResolveOutbound`
  gives for the requestor's AE title. It proposes the SCP role for Storage
  Commitment.
- **Every failure after the result is checked is a
  [`*StorageCommitmentReportError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#StorageCommitmentReportError)**,
  whose `Stage` says where (unreachable, not associated, not sent, refused);
  a requestor that refused the report gives a `*StatusError` inside it.
- **Put every instance you do not commit in `Failed` with a reason.** One in
  neither list leaves the requestor with no answer about it.

The requestor sends the N-ACTION and waits for the report on its association:

```go
rsp, err := c.RequestStorageCommitment(ctx, &network.StorageCommitmentRequest{
	TransactionUID: network.GenerateUID(),
	Instances: []network.SOPInstanceReference{{
		SOPClassUID:    network.CTImageStorageSOP,
		SOPInstanceUID: "1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322",
	}},
})
if err != nil {
	return err
}
if !network.IsSuccess(rsp.Status) {
	return fmt.Errorf("N-ACTION refused: %s", network.FormatStatus(rsp.Status))
}
waitCtx, cancel := context.WithTimeout(ctx, time.Minute)
defer cancel()
result, err := c.ReceiveStorageCommitmentResult(waitCtx)
if err != nil {
	return err
}
fmt.Printf("committed %d, failed %d\n", len(result.Successful), len(result.Failed))
```

`c` is an `SCU` associated with `network.StorageCommitmentPresentationContexts()`
(or the defaults, which include it). A wait canceled before the report
arrives leaves the association usable, and a later wait still receives it.
`SCUConfig.OnStorageCommitmentResult` chooses the status each report is
answered with. To receive a report on a new association, run an SCP whose
handler implements `StorageCommitmentResultReceiver`, or use
`StorageCommitmentResultHandler`.

When the archive may report on either association, a
[`CommitmentWaiter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#CommitmentWaiter)
is the handler of your SCP, and `CommitAndWait` sends the N-ACTION and
waits for the result by Transaction UID, whichever association brings it:

```go
waiter := network.NewCommitmentWaiter()
receiver, err := network.StartServer(ctx, network.SCPConfig{AETitle: "MODALITY", Port: 11113}, waiter)
if err != nil {
	return err
}
defer receiver.Stop()

result, err := c.CommitAndWait(waitCtx, &network.StorageCommitmentRequest{
	TransactionUID: network.GenerateUID(),
	Instances:      instances,
}, waiter)
```

A result that arrives before anyone waits for it is kept for ten minutes,
and at most 1024 of them. `AwaitStorageCommitmentResult` is the waiting half,
for a request already sent. A request that fails or is refused leaves
nothing expected on the waiter; if you call `Expect` yourself before
`RequestStorageCommitment`, call `Unexpect` when the request fails.

`qrscp` commits an instance when it holds it under the SOP class named and
its file is on disk, and reports on the same association:

```console
$ go-dicom commitscu -aec QRSCP -wait -instance 1.2.840.10008.5.1.4.1.1.2:1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 -instance 1.2.840.10008.5.1.4.1.1.2:1.2.3.4.5 127.0.0.1:41003
Requesting Association with 127.0.0.1:41003 (AE: QRSCP)
Association accepted
N-ACTION accepted (status 0x0000), transaction 2.25.149253148839082152189043741077863880733
Requested commitment for 2 instance(s)

Result for transaction 2.25.149253148839082152189043741077863880733
  committed: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322
  FAILED:    1.2.3.4.5 (reason 0x0112)
Error: 1 instance(s) were not committed
```

0112 is "no such object instance". Without `-wait`, `commitscu` sends the
request and exits; the result then needs a server of your own to arrive on.

## Instance Availability Notification

An archive tells a RIS or a viewer which instances of a study it can now
retrieve, and from where (PS3.4 Annex R). The SCU sends an
[`InstanceAvailability`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#InstanceAvailability),
and makes the notification's SOP Instance UID itself:

```go
n, err := store.InstanceAvailability(studyUID, "ARCHIVE") // every instance, ONLINE at ARCHIVE
if err != nil {
	return err
}
rsp, err := c.NotifyInstanceAvailability(ctx, n) // c associated with InstanceAvailabilityPresentationContexts()
if err != nil {
	return err
}
fmt.Println(network.FormatStatus(rsp.Status))
```

Each instance has an `Availability` (`AvailabilityOnline`, `Nearline`,
`Offline`, `Unavailable`) and somewhere to retrieve it from: retrieve AE
titles, a Retrieve Location UID, or the storage media it is on.
`BuildInstanceAvailability` refuses a notification without them.

A handler that implements
[`InstanceAvailabilityReceiver`](https://pkg.go.dev/github.com/amrshadid/go-dicom/network#InstanceAvailabilityReceiver)
receives them parsed; the SCP accepts the class by default only then:

```go
type ris struct{ network.BaseHandler }

func (ris) HandleInstanceAvailability(ctx context.Context, uid string, n *network.InstanceAvailability) uint16 {
	for _, s := range n.Series {
		log.Printf("study %s series %s: %d instances", n.StudyInstanceUID, s.SeriesInstanceUID, len(s.Instances))
	}
	return network.StatusSuccess
}
```

A notification that lacks a Type 1 attribute is answered 0120H (0106H for an
availability that is none of the four) without the handler being asked.
`ianscu` sends one for each study among a set of files; see
[ianscu](../cli/ianscu.md).

## Over DICOMweb

Each of these services has an HTTP form in PS3.18, served by package
`dicomweb` over the same Go handlers, so a step or a commitment is one thing
whichever protocol reaches it:

| Service | PS3.18 | Server option | Client calls | Command |
|---|---|---|---|---|
| UPS-RS, the Worklist Service | 11 | `WithWorklist(NewWorklist(upsService, …))` | `CreateWorkitem`, `ChangeWorkitemState`, `SubscribeToWorkitems`, `OpenEventChannel`, … | `upsscp -web`, `upsscu -web` |
| Storage Commitment | 13 | `WithCommitments(NewCommitments(provider, …))` | `RequestStorageCommitment`, `CheckStorageCommitment` | `qrscp -web` |
| Modality Scheduled Procedure Steps | 14 | `WithScheduledProcedureSteps(streamer, max)` | `SearchForScheduledProcedureSteps` | `wlmscp -web` |
| Modality Performed Procedure Steps | 15 | `WithPerformedProcedureStepService(mppsService)` | `CreatePerformedProcedureStep`, `UpdatePerformedProcedureStep`, `RetrievePerformedProcedureStep` | |

```go
ups := &network.UPSService{Store: network.NewUPSMemoryStore(), Subscriptions: network.NewUPSMemorySubscriptions()}
worklist := dicomweb.NewWorklist(ups, dicomweb.WorklistOptions{})
ups.Notifier = worklist // or network.UPSNotifiers{worklist, scp} beside a DIMSE SCP

server := dicomweb.NewServer(nil, // no archive: these services alone
	dicomweb.WithWorklist(worklist),
	dicomweb.WithCommitments(dicomweb.NewCommitments(provider, dicomweb.CommitmentOptions{})),
	dicomweb.WithScheduledProcedureSteps(scheduled, 0),
	dicomweb.WithPerformedProcedureStepService(mpps)) // the service.MPPSService a network.MPPSHandler's Service is
```

UPS events reach a subscriber over a WebSocket it opens at
`/subscribers/{AE}`; with `network.UPSNotifiers{worklist, scp}` an AE with
one open hears over it and any other by N-EVENT-REPORT. A client of
another server opens the connection where that server's Subscribe answer
says it is, which need not be under the service URL (dcm4chee-arc serves
it at `.../ws/subscribers/{AE}`):

```go
sub, err := client.SubscribeToWorkitems(ctx, step, "WATCHER", dicomweb.WorkitemSubscription{})
// ...
events, err := client.OpenEventChannelAt(ctx, sub.ContentLocation)
```
 A commitment the
provider defers is answered 202 until `Commitments.Complete` gives its
result, which is then kept for 24 hours (`CommitmentOptions.Retention`).
The server authenticates no one: mount it behind the handler that does, as
`qrscp -web` does with `-web-token`.

## Limits and gotchas

- **The N-service calls do not turn a failure status into an error.** Read
  `Status` on every response.
- **There is no MPPS server command.** It is a Go handler; `mppsscu` is a
  client. [upsscp](../cli/upsscp.md) serves UPS over DIMSE and UPS-RS.
- **`UPSHandler` sends event reports on new associations only**, through its
  `Notifier`. A subscriber whose AE title the SCP cannot resolve gets none:
  against it, `upsscu -watch` needs `-port`, and the SCP an address for the
  watcher's title. Other SCPs may report on the subscription's own
  association, which `upsscu -watch` also reads. That association proposes
  the UPS Event SOP Class with role selection, SCP role only (PS3.7
  D.3.3.4), which a receiver such as dcm4che's `upsscu -O receive`
  requires.
- **A Push SCU hears nothing unless it subscribes.** Creating a step does
  not subscribe its creator (PS3.4 CC.2.4.2, CC.2.4.3); subscribe to the step
  or globally to hear of it.
- **A deferred commitment nobody reports leaves the requestor waiting.**
- [CONFORMANCE.md §2.6](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#26-storage-commitment)
  describes storage commitment, and
  [§8.5](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#85-service-classes)
  the service classes' limits.

## See also

- [Writing an SCU](network-scu.md) and [Building an SCP](network-scp.md)
- [Network concepts](network-concepts.md) for statuses and roles
- [`network` on pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/network)
