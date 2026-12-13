# upsscp

Runs a Unified Procedure Step SCP: a worklist of steps that performers
claim, update and finish, served over DIMSE and, with `-web`, over UPS-RS
(DICOMweb), with event reports to the subscribers on both.

## When to use it

Use `upsscp` to test a UPS performer or a watcher, to stand in for a
workflow manager, or to give a script a worklist it can reach over HTTP. It
answers UPS Push, Pull, Watch and Query and C-ECHO, from one store kept in
memory: a step created over HTTP is claimed over DIMSE, and the other way.

The steps are kept while the server runs and are gone when it stops.

dcmtk has no UPS server; pynetdicom serves one from a script.

## Examples

### Serve DIMSE and UPS-RS

```bash
go-dicom upsscp -port 11931 -web 18931 -bind 127.0.0.1
```

```
Starting DICOM UPS SCP
  AE Title:  UPSSCP
  Port:      11931
  Address:   127.0.0.1
  Services:  Verification, UPS Push, Pull, Watch, Query
  UPS-RS:    http://127.0.0.1:18931/dicom-web/workitems, events at http://127.0.0.1:18931/dicom-web/subscribers/{AE}
Listening for associations... (Ctrl+C to stop)
  Web: POST /dicom-web/workitems -> 201
  Step 1.2.826.0.1.3680043.10.511.6.1: SCHEDULED -> IN PROGRESS
  Web: PUT /dicom-web/workitems/1.2.826.0.1.3680043.10.511.6.1/state -> 200
  Web: GET /dicom-web/workitems -> 200
```

Here [upsscu](upsscu.md) `-web` created a step, claimed it and searched the
worklist. `-web 18931` (a port alone) listens on this machine only;
`-web host:port` listens beyond it and needs `-web-token` (or
`DICOMWEB_TOKEN`), which every request, the WebSocket upgrade included, must
then carry as a bearer token.

### Tell DIMSE subscribers where to hear

```bash
go-dicom upsscp -port 11931 -subscriber WATCHER=10.0.0.7:11115 -allow 10.0.0.0/24
```

The SCP sends a DIMSE subscriber its event reports on an association it
opens to it, so it needs the subscriber's address. It proposes the UPS
Event SOP Class there with role selection, as the SCP (PS3.7 D.3.3.4), so a
receiver that holds to roles, such as dcm4che's `upsscu -O receive`, takes
it. A subscriber with a
notification connection open over UPS-RS hears over it instead.

The `-subscriber` AEs are also the SCP's fallback list (PS3.4 CC.2.4.3):
when `upsscp` starts it sends each of them, and every AE subscribed, an SCP
Status Change event `RESTARTED`, and when it is stopped (Ctrl+C) one `GOING
DOWN`, both with the subscription and step lists `COLD START`, since they
are held in memory and end with the command.

## Notes

- `-web-origin` lists the Origins (`scheme://host:port`) whose web pages may
  open a notification connection; a request with no Origin, or from the
  server's own host, is always allowed, against cross-site WebSocket
  hijacking.
- A client that only creates steps (UPS Push) hears no events unless it
  subscribes (PS3.4 CC.2.4.2, CC.2.4.3).
- Each AE holds at most 1024 subscriptions and 4 notification connections; a
  connection that falls 256 events behind is closed (1008) and may connect
  again.
- `-tls`, `-allow`, `-access`, `-allow-any` and `-events` work as for
  [storescp](storescp.md); under `-tls` UPS-RS is HTTPS with the same
  certificate. Beyond the loopback the DIMSE port needs `-allow`, `-access`,
  `-tls` or `-allow-any` to start. A policy can grant each UPS SOP class
  apart (`ups-push`, `ups-pull`, `ups-watch`, `ups-event`, `ups-query`),
  each with the DIMSE services PS3.4 Tables CC.2-1 to CC.2-5 give it.
- `-max-associations`, `-max-dataset-size` and `-write-timeout` bound it as
  they bound [storescp](storescp.md).
- What is served, transaction by transaction: [CONFORMANCE.md,
  DICOMweb](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#41-dicomweb)
  and [Service classes](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#85-service-classes).

## See also

- [upsscu](upsscu.md), [wlmscp](wlmscp.md), [mppsscu](mppsscu.md)
- [Workflow services](../guides/workflow-services.md)
- [Running an SCP](../guides/network-scp.md)
