# ianscu

Tells a peer which instances are available, and where to retrieve them,
with an Instance Availability Notification (N-CREATE, PS3.4 Annex R): one
for each study among the files given.

## When to use it

Use `ianscu` after a study has been stored, as an archive tells a RIS or a
viewer that it can now be retrieved (IHE Scheduled Workflow), or to test an
IAN SCP. It reads the Study, Series, SOP Class and SOP Instance UIDs of each
file, groups them by study and series, and sends every instance with the
availability and retrieve AE title given. When to send one is the
application's choice; `ianscu` sends when it is run.

dcmtk has no IAN tool; dcm4che has `ianscu`, and pynetdicom does it in a
script with `send_n_create`.

```mermaid
sequenceDiagram
    participant A as ianscu (archive)
    participant R as IAN SCP (RIS)
    A->>R: N-CREATE, Instance Availability Notification, one study
    R-->>A: Success
```

## Examples

### Announce a stored study

```bash
go-dicom ianscu -aet ARCHIVE -aec RIS ris:11112 received/1.2.826.0.1.3680043.10.511.9.100
```

```
Requesting Association with ris:11112 (AE: RIS)
Association accepted
Study 1.2.826.0.1.3680043.10.511.9.100: 1 series, 2 instance(s) ONLINE; status 0x0000 (Success)
```

The instances are announced as retrievable from `-aet` unless
`-retrieve-ae` names another AE title. A directory is walked, and what is
not a DICOM file in it is passed over.

### Near-line, with the procedure step that made it

```bash
go-dicom ianscu -aec RIS -retrieve-ae ARCHIVE -availability NEARLINE -pps 1.2.840.10008.3.1.2.3.3:1.2.826.0.1.3680043.10.511.9.399 ris:11112 study/
```

`-availability` is `ONLINE` (the default), `NEARLINE`, `OFFLINE` or
`UNAVAILABLE`. `-pps` names a performed procedure step as
`sopClassUID:sopInstanceUID`, repeated for each; without it the Referenced
Performed Procedure Step Sequence is sent empty, as Type 2 allows.

## Notes

- `-user`, `-password`, `-jwt` and `-pos-response` present a user identity
  to the peer, as for [echoscu](echoscu.md#as-a-user).
- The SOP Instance UID of each notification is made by `ianscu`, as PS3.4
  R.3.1 asks of the SCU.
- Exit status is 0 when the peer answered Success for every study, 1 on a
  refusal, a peer that does not accept the class, or a failed association.
- `-timeout` is in seconds (default 30). The `-tls…` options are those of
  [echoscu](echoscu.md); `-events` records the association
  ([Events](../events.md)).
- In Go, `network.SCU.NotifyInstanceAvailability` sends one, a handler that
  implements `network.InstanceAvailabilityReceiver` receives them, and
  `dcmstore.Store.InstanceAvailability` builds one for a stored study.

## See also

- [storescu](storescu.md), [commitscu](commitscu.md), [mppsscu](mppsscu.md)
- [Workflow services](../guides/workflow-services.md)
