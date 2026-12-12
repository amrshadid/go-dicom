// Package service holds the DICOM service classes of PS3.4 as models that
// know no transport: the status codes of PS3.7 Annex C and PS3.4, the SOP
// Class and Transfer Syntax UIDs, Unified Procedure Step (Annex CC) with its
// Watch subscriptions and events, Storage Commitment (Annex J), Instance
// Availability Notification (Annex R), Modality Worklist matches streamed
// one at a time, and the Query/Retrieve extended negotiation (Annex C.5).
//
// The name is the standard's: PS3.4 is "Service Class Specifications", and
// what a service class defines (which state changes a procedure step allows,
// what a commitment request names, which status answers a refusal) is the
// same whether the request arrives over DIMSE or over HTTP. Package network
// serves these models over DIMSE, and package dicomweb serves the same ones
// over DICOMweb (UPS-RS, the worklist and the commitment endpoints), so a
// step claimed over one is seen claimed over the other. Neither transport is
// imported here.
//
// Package network keeps every name it had for these models, as aliases of
// the ones here, so code written against network compiles unchanged and a
// network.UPSService is a service.UPSService.
//
// A request's AE titles reach the models through its context: the calling
// title of a DIMSE association, which network puts there, or the requester
// a DICOMweb server names with [WithRequestingAE].
package service
