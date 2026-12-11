package service

import (
	"context"
	"errors"
	"fmt"
)

// UPSChannelNotifier is a UPSEventNotifier that holds open channels to some
// subscribers, as a UPS-RS server holds the WebSocket of each AE that
// opened one (PS3.18 8.10.4): Holds reports whether it has one to an AE.
type UPSChannelNotifier interface {
	UPSEventNotifier
	Holds(aet string) bool
}

// UPSNotifiers delivers each event over every transport a UPS SCP serves, as
// PS3.4 CC.2.4.3 asks of an SCP that is also a UPS-RS origin server: to an AE
// with an open channel through the notifier that holds it (a
// UPSChannelNotifier), and to any other through the first notifier that is not
// one and delivers it (DIMSE, through network's *SCP or *Server, which opens an
// association to the AE's address). An event no notifier delivers is an error,
// which UPSService reports through OnEventReportError.
type UPSNotifiers []UPSEventNotifier

// ErrNoUPSChannel is the error of an event to an AE that no notifier can
// reach.
var ErrNoUPSChannel = errors.New("no notifier can reach the subscriber")

// ReportUPSEvent delivers the event to receivingAE.
func (n UPSNotifiers) ReportUPSEvent(ctx context.Context, receivingAE string, event *UPSEvent) error {
	for _, notifier := range n {
		if channel, ok := notifier.(UPSChannelNotifier); ok && channel.Holds(receivingAE) {
			return channel.ReportUPSEvent(ctx, receivingAE, event)
		}
	}
	var errs []error
	for _, notifier := range n {
		if _, ok := notifier.(UPSChannelNotifier); ok || notifier == nil {
			continue
		}
		err := notifier.ReportUPSEvent(ctx, receivingAE, event)
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return fmt.Errorf("%w %q", ErrNoUPSChannel, receivingAE)
	}
	return errors.Join(errs...)
}
