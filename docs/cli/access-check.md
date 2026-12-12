# access-check

Reads the access policy a server would be given (`-access`, `-allow`,
`-allow-file`), prints what each rule admits and grants, and reports the
rules no server answering `-aet` can ever match. With `-caller` it says how
one caller would be answered. Nothing is listened on.

## When to use it

Use `access-check` before starting a server with a new policy file, to see
that each rule admits whom you meant and grants what you meant: a rule
scoped to an AE title the server does not answer, or one asking for a user
identity the servers of this command line do not verify, refuses every
caller it was written for. The same flags as the servers take are read, so
the policy checked is the one a server would serve.

## Examples

### Print what a policy does

```bash
go-dicom access-check -access access.json -aet ARCHIVE,ARCHIVE_QR
```

With this `access.json`:

```json
{
  "rules": [
    {
      "description": "modalities",
      "calledAE": ["ARCHIVE"],
      "callingAE": ["CT01", "MR01"],
      "address": ["10.0.0.0/8", "127.0.0.1"],
      "services": ["storage", "verification", "commitment"]
    },
    {
      "description": "workstations",
      "calledAE": ["ARCHIVE_QR"],
      "callingAE": ["WS01"],
      "services": ["find", "move", "get", "verification"],
      "moveDestinations": ["WS01", "WS01_STORE"],
      "maxAssociations": 4
    },
    {
      "description": "the router, by its certificate",
      "certificateSubject": ["CN=router.hospital.example,O=Hospital"],
      "services": ["all"]
    }
  ],
  "limits": { "perCallingAE": 2, "perAddress": 8 }
}
```

```
Rule 1 (modalities)
  Calls to:   ARCHIVE
  Admits:     calling AE CT01, MR01; from 10.0.0.0/8, 127.0.0.1/32
  Proof:      none: a calling AE title and an address are whatever the caller sends
  Grants:     storage, verification, commitment
Rule 2 (workstations)
  Calls to:   ARCHIVE_QR
  Admits:     calling AE WS01
  Proof:      none: a calling AE title and an address are whatever the caller sends
  Grants:     find, move, get, verification
  C-MOVE to:  WS01, WS01_STORE
  Limit:      4 association(s) at once, its callers together
Rule 3 (the router, by its certificate)
  Admits:     every caller
  Proof:      certificate subject CN=router.hospital.example,O=Hospital
  Grants:     all
  C-MOVE to:  any destination the server knows
Limits: 2 per calling AE title, 8 per address, at once
```

### Try a caller

```bash
go-dicom access-check -access access.json -aet ARCHIVE,ARCHIVE_QR -caller WS01@10.1.2.3 -called ARCHIVE
```

```
…
WS01 calling ARCHIVE from 10.1.2.3:
  refused, rejected-permanent, service-user: no-reason-given (no rule admits it)
```

`-caller TITLE@ADDRESS` is the caller's AE title and IP address, and
`-called` the title it calls (default: the first of `-aet`). The answer is
the A-ASSOCIATE-RJ the server would send (PS3.8 Table 9-21) and why, or the
rules that admit it. A rule asking for a certificate or a user is compared
as for a caller that has proved neither.

## Notes

- The command fails (exit status 1) when the file cannot be read, holds a
  field the policy does not have, or has a rule that grants nothing, and when
  a rule can never match a server answering `-aet`.
- The servers of this command line verify no user identity, so a rule that
  asks for one (`identity`, `identityTypes`, `identityClaims`) is reported as
  never matching; such rules are for programs that use the library with
  `SCPConfig.VerifyIdentity`.
- The file's format: [Access control](../guides/access-control.md).

## See also

- [storescp](storescp.md), [qrscp](qrscp.md), [wlmscp](wlmscp.md), [upsscp](upsscp.md), [echoscp](echoscp.md)
- [Access control](../guides/access-control.md)
- [TLS and security](../guides/tls-and-security.md)
