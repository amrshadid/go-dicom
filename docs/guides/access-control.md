# Access control

How an SCP decides who may associate, which services each caller may use,
where a C-MOVE may send, and how many associations a caller may hold; and
how one SCP answers to several AE titles. The same policy is a Go value
(`SCPConfig.Access`) and a JSON file (`-access` on the server commands).

## Overview

| Question | Where it is decided | What a caller refused is told |
|---|---|---|
| May this caller associate at all? | before anything is negotiated | A-ASSOCIATE-RJ, rejected-permanent, service-user, reason 3 or 1 (PS3.8 Table 9-21) |
| Which services may it use? | at negotiation, context by context | the context rejected, abstract syntax not supported, result 3 (PS3.8 9.3.3.2, Table 9-18) |
| ... and again for each request | before the handler is asked | Refused: Not Authorized, 0124H (PS3.7 C.5.25); 0211H for C-ECHO and N-EVENT-REPORT, whose status tables have no 0124H |
| Where may its C-MOVE send? | before anything is matched | Move Destination Unknown, A801H (PS3.4 Table C.4-2), as for an unknown destination |
| How many associations may it hold? | after it is admitted | A-ASSOCIATE-RJ, rejected-transient, service-provider (presentation), local-limit-exceeded (PS3.8 Table 9-21) |

Nothing is granted that no rule grants: once a policy is given, every caller
and every service must be named. Without one, an SCP admits any caller that
names one of its AE titles, as it always has.

Every service is checked twice, at negotiation and at each request. A
request reaching the handler on a context negotiation should not have
accepted (an N-CREATE on a UPS Watch context, a C-STORE on a context accepted
only for a C-GET's instances) is refused there, so one fault cannot let a
service through. The role a requestor was agreed is kept with or without a
policy: a C-STORE on a context whose role selection was agreed without its
SCU role is answered 0124H (PS3.7 D.3.3.4).

> [!CAUTION]
> A calling AE title and an address are whatever the caller sends. Over
> plain TCP they are labels, not proof. A rule that must be trusted names a
> verified TLS client certificate (`certificateSubject`,
> `certificateDNSName`) or a verified user (`identity`).

## A policy in Go

```go
policy := &network.AccessPolicy{
	Rules: []network.AccessRule{
		{
			Description: "modalities",
			CalledAE:    []string{"ARCHIVE"},
			CallingAE:   []string{"CT01", "MR01"},
			Address:     mustRanges("10.0.0.0/8"),
			Services:    []network.AccessService{network.AccessStorage, network.AccessVerification},
		},
		{
			Description:      "workstations",
			CalledAE:         []string{"ARCHIVE_QR"},
			CallingAE:        []string{"WS01"},
			Services:         []network.AccessService{network.AccessFind, network.AccessMove, network.AccessGet},
			MoveDestinations: []string{"WS01", "WS01_STORE"},
		},
	},
	Limits: network.AccessLimits{PerCallingAE: 2, PerAddress: 8},
}
if err := policy.Check(); err != nil {
	return err // a rule that grants nothing, an unknown service, a bad title
}

server, err := network.StartServer(ctx, network.SCPConfig{
	AETitle:  "ARCHIVE",
	AETitles: []string{"ARCHIVE_QR"},
	Port:     11112,
	Access:   policy,
}, handler)
```

`mustRanges` stands for `network.ParseAddressRange` on each string. A
policy file is read with `network.ReadAccessPolicy`, which refuses a field
it does not know and anything that `Check` finds. `policy.CheckAgainst(config)`
reports the rules a server with that configuration can never match: one
scoped to an AE title it does not answer to, one asking for a user with no
`VerifyIdentity` to verify one. `NewSCP` logs both kinds of finding.

## Rules

A rule grants its services to the callers it matches. Every field it sets
must match, and the values within one field are alternatives: `"callingAE":
["CT01", "MR01"]` with `"address": ["10.0.0.0/8"]` matches CT01 or MR01
calling from 10.0.0.0/8. Rules add up: a caller may use what all the rules
it matches grant together.

| JSON | Go | Matches |
|---|---|---|
| `description` | `Description` | nothing; says what the rule is for, and names it in logs and events |
| `calledAE` | `CalledAE` | a call to one of these titles of the SCP; empty is every title |
| `callingAE` | `CallingAE` | these calling AE titles, without their insignificant spaces, with their case (PS3.5 6.2) |
| `address` | `Address` | these IP addresses or CIDR ranges; an IPv4 caller on a dual-stack listener is compared as IPv4. A host name is refused, not resolved |
| `certificateSubject` | `CertificateSubject` | the subject of the client certificate the TLS handshake verified, in the form `CN=prisma1.hospital,O=Hospital`, exactly |
| `certificateDNSName` | `CertificateDNSName` | a DNS name in that certificate's subject alternative names, without case |
| `identity` | `Identity` | the user `SCPConfig.VerifyIdentity` verified (PS3.7 D.3.3.7) |
| `identityTypes` | `IdentityTypes` | the type of that identity (PS3.7 Table D.3-14: 1 user name, 2 with passcode, 3 Kerberos, 4 SAML, 5 JWT) |
| `identityClaims` | `IdentityClaims` | claims the verified identity holds with these values, as a string or one string of a list |
| `services` | `Services` | (what is granted; below) |
| `moveDestinations` | `MoveDestinations` | (where a C-MOVE may send; below) |
| `maxAssociations` | `MaxAssociations` | (a limit; below) |

The policy as a whole has `limits` (`Limits`): `perCallingAE` and
`perAddress`.

### Services

| Service | Grants |
|---|---|
| `verification` | C-ECHO (PS3.4 Annex A) |
| `storage` | C-STORE of every storage SOP class, current and retired, and of classes the SCP accepts as storage (`AcceptAbstractSyntax`) |
| `find` | the C-FIND classes of the query models (PS3.4 Annex C and those built on it), the worklists apart |
| `move` | their C-MOVE classes, and Composite Instance Root Retrieve |
| `get` | their C-GET classes, and the storage contexts a C-GET's instances arrive on, when the caller proposes them in the SCP role only (PS3.7 D.3.3.4); such a caller cannot C-STORE on them |
| `worklist` | the worklist C-FIND classes (PS3.4 Annex K) |
| `commitment` | Storage Commitment Push Model (PS3.4 Annex J) |
| `mpps` | Modality Performed Procedure Step (PS3.4 F.7) |
| `ian` | Instance Availability Notification (PS3.4 Annex R) |
| `ups-push`, `ups-pull`, `ups-watch`, `ups-event`, `ups-query` | one UPS SOP class each, with the DIMSE services its table lists and no other (PS3.4 Tables CC.2-1 to CC.2-5) |
| `all` | every abstract syntax the SCP supports, and any C-MOVE destination |
| a SOP class UID | that class alone, a private one included |

The find, move, get and worklist sets are read from the UID registry by
each class's PS3.6 name, not typed out, so a model added to the standard
joins them with the registry.

Every UPS request names the UPS Push SOP Class (PS3.4 CC.3.1), so the
service is told by the context the request arrives on: an N-CREATE on a
`ups-watch` context is refused even though it names Push.

## C-MOVE destinations

A rule that grants C-MOVE lets its callers send to their own calling AE
title only, unless `moveDestinations` lists others; `"*"` is any destination
the SCP can reach, as is a rule granting `all` with no list. A destination
no matched rule allows is answered A801, Move Destination Unknown, before
anything is matched: the caller cannot tell it from a destination the SCP
does not know, so the list of destinations is not revealed, and a caller
allowed to query cannot send a study to an AE of its choosing. C-GET is not
affected: its instances come back on the caller's own association.

## Proof

A title and an address can be borrowed. Two kinds of proof can be required:

- **A TLS client certificate**, verified by the handshake against
  `TLSConfig.CAFile` (or the `ClientCAs` of your own `tls.Config`). Only a
  verified chain counts; a certificate presented and not verified is never
  compared. See [TLS and security](tls-and-security.md).
- **A user identity**, sent in the User Identity negotiation (PS3.7
  D.3.3.7) and verified by `SCPConfig.VerifyIdentity`
  (`UsernamePasswordVerifier`, `JWTVerifier` or your own). A user name
  alone (type 1) carries no secret; PS3.15 B.4 lets an acceptor take it
  unverified, so a rule accepts type 1 only when `identityTypes` lists it.

A rule asking for an identity is matched in two steps: before verification
on the type of the item the caller sent, and once verified on the identity
itself. A caller whose verified identity no rule takes is refused
rejected-permanent, service-user, no-reason-given.

The server commands of the go-dicom binary verify no user identity, so in
a policy file for them only certificate rules prove anything.

## Limits

`limits.perCallingAE` and `limits.perAddress` bound the associations one
calling title or one address may hold at once, beside
`SCPConfig.MaxAssociations`, so one misbehaving modality cannot take every
slot. A rule's `maxAssociations` bounds its callers together. A caller over
any of them is refused rejected-transient, service-provider (presentation),
local-limit-exceeded, and may try again; its slot is given back when the
association ends, or at once when it is refused after being counted.

## What the caller is told

A refusal says no more than PS3.8 Table 9-21 lets it say, and never which
rule failed:

- calling-AE-title-not-recognized (reason 3) only when every rule that
  would take the caller's address names titles, for the AE title called,
  and none names this one;
- no-reason-given (reason 1) otherwise: an address no rule admits, a title
  some rule names but not from this address, a missing certificate or
  identity, or a caller granted none of the services it proposed. The table
  has no reason for an address or a service.

The policy is asked before the called AE title is compared, so a caller it
refuses is told the same thing whichever title it called, and an SCP's
titles are never confirmed to a caller that is not let in.

## Audit events

Each decision is an event on `SCPConfig.Events`:

| Event | When |
|---|---|
| `EVTAccessGranted` | a caller admitted, with the rules it matched |
| `EVTAccessRefused` | an association, a presentation context, a request or a C-MOVE destination refused |

`Event.Access` is an `AccessDecision`: `Stage` (association, context,
request, move-destination), `Reason` in words, `Rules`, the `Rejection`
sent, the `AbstractSyntax`, `Command` and `Status` of a refused request,
the `MoveDestination`, and the `CertificateSubject` and `IdentitySubject`
the caller proved. The caller's titles and address are on the `Event`. The
same is logged. With `-events` the commands write these as
`EVT_ACCESS_GRANTED` and `EVT_ACCESS_REFUSED` lines with an `access`
object; see [The `-events` log](../events.md).

These are the inputs for an audit trail. Turning them into PS3.15 A.5 audit
messages and sending them to an audit record repository is the
application's part.

## Several AE titles

`SCPConfig.AETitles` adds titles to `AETitle`; the SCP answers to each on
one port, and refuses any other with reason 7, called-AE-title-not-recognized.
The A-ASSOCIATE-AC echoes the title called (PS3.8 Table 9-17), and
`AssociationInfo.CalledAE` tells the handler which it was. With
`calledAE`, each title can have callers and services of its own: ARCHIVE
takes storage from the modalities, ARCHIVE_QR answers queries from the
workstations.

The associations an SCP opens for a request (C-MOVE sub-operations,
storage commitment results, UPS event reports) call out under the title the
request called when it is one of the SCP's own, so a peer that admits
`ARCHIVE_QR` admits them. A title chosen by the caller under
`AcceptAnyCalledAE` is never used: the SCP then calls as `AETitle`, so a
caller cannot have it reach a peer as an AE it names.

## The command line

The server commands (`echoscp`, `storescp`, `qrscp`, `wlmscp`, `upsscp`)
take:

| Flag | |
|---|---|
| `-aet A,B` | the titles the server answers to |
| `-allow`, `-allow-file` | callers by title, address or `TITLE@ADDRESS`, each granted every service |
| `-access FILE` | a policy file as above; its rules and those of `-allow` grant together |
| `-allow-any` | start open (below) |

A server reachable from other machines over plain TCP with neither
`-allow` nor `-access` would admit anyone who names its title, so it
refuses to start. `-bind 127.0.0.1`, `-tls`, `-allow` or `-access` each let
it start; `-allow-any` starts it open on purpose. Each refusal is printed:

```
Refused "WS01" from 127.0.0.1:64259: no rule names its calling AE title on -access
Refused CT Image Storage to "WS01" from 127.0.0.1:64274: the policy does not grant it this abstract syntax on -access
Refused a C-MOVE to "OTHER" from "WS01" at 127.0.0.1:64266: the policy does not let it move to this destination on -access
```

[access-check](../cli/access-check.md) prints what a policy file admits and
grants, and tries a caller, before a server is started with it.

## See also

- [TLS and security](tls-and-security.md)
- [Running an SCP](network-scp.md)
- [storescp](../cli/storescp.md), [qrscp](../cli/qrscp.md), [access-check](../cli/access-check.md)
- [The `-events` log](../events.md)
