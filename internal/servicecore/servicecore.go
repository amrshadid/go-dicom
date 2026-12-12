// Package servicecore holds what the service models (package service) and
// their DIMSE transport (package network) share and neither exports: the AE
// titles a request's context carries, the attributes both read and write,
// and the reader of a text value.
//
// The titles travel in the context because the service models know no
// transport: network puts in it the titles of the association a request
// arrived on, and the service reads them without knowing what an association
// is.
package servicecore

import (
	"context"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Attributes both packages read or write.
var (
	SOPClassUID        = tag.New(0x0008, 0x0016)
	SOPInstanceUID     = tag.New(0x0008, 0x0018)
	TransactionUID     = tag.New(0x0008, 0x1195)
	ProcedureStepState = tag.New(0x0074, 0x1000)
)

type associationKey struct{}

type associationTitles struct{ calling, called string }

// WithAssociation is ctx for a request that arrived on an association
// between calling and called. called is empty when it is not a title the
// SCP can call out under (an invalid one).
func WithAssociation(ctx context.Context, calling, called string) context.Context {
	return context.WithValue(ctx, associationKey{}, associationTitles{calling, called})
}

// Association is the calling and called AE titles WithAssociation put in
// ctx, empty when ctx carries no association.
func Association(ctx context.Context) (calling, called string) {
	t, _ := ctx.Value(associationKey{}).(associationTitles)
	return t.calling, t.called
}

type reportingKey struct{}

// WithReportingAE is ctx for reporting an event under title, empty for the
// SCP's AETitle. It stands in for the association the context may carry,
// which is the performer's whose request raised the event, not the
// subscriber's.
func WithReportingAE(ctx context.Context, title string) context.Context {
	return context.WithValue(ctx, reportingKey{}, title)
}

// ReportingAE is the title WithReportingAE put in ctx, and whether it put
// one.
func ReportingAE(ctx context.Context) (string, bool) {
	title, ok := ctx.Value(reportingKey{}).(string)
	return title, ok
}

// TextValue reads a string value, without its padding or leading spaces, or
// "" when absent. UPS, MPPS and Instance Availability Notification read
// their attributes with it.
func TextValue(ds *dataset.Dataset, t tag.Tag) string {
	if ds == nil {
		return ""
	}
	elem, ok := ds.Get(t)
	if !ok {
		return ""
	}
	value, ok := elem.Text()
	if !ok {
		return ""
	}
	// Text keeps a leading space, which is not significant in the CS, UI, DA, TM,
	// LO and SH values read here (PS3.5 Table 6.2-1), so it is dropped.
	return strings.TrimLeft(value, " \x00")
}

// PadText pads a text value to an even length with a space, as PS3.5 7.1.1
// requires.
func PadText(s string) string {
	if len(s)%2 == 1 {
		return s + " "
	}
	return s
}

// CommitmentFailure is why a Storage Commitment request or result cannot be
// built or read. The network package reports it as the *network.PDUError
// with the code STORAGE_COMMITMENT it has always returned.
type CommitmentFailure struct{ Message string }

func (e *CommitmentFailure) Error() string { return "storage commitment: " + e.Message }

// CommitmentError is a *CommitmentFailure saying message.
func CommitmentError(message string) error {
	return &CommitmentFailure{Message: message}
}

// CommitmentErrorf is a *CommitmentFailure saying what format and args say.
func CommitmentErrorf(format string, args ...any) error {
	return &CommitmentFailure{Message: fmt.Sprintf(format, args...)}
}
