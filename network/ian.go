package network

import (
	"context"
)

// InstanceAvailabilityReceiver is implemented by a handler that takes
// Instance Availability Notifications. An SCP accepts the SOP class by
// default only when its handler implements it, and gives it each N-CREATE of
// the class parsed; a notification that lacks a Type 1 attribute is answered
// 0120H, or 0106H for an availability that is none of the four, without the
// handler being asked. The status returned is the N-CREATE-RSP's.
// sopInstanceUID is the one the SCU made for the notification.
type InstanceAvailabilityReceiver interface {
	HandleInstanceAvailability(ctx context.Context, sopInstanceUID string, n *InstanceAvailability) uint16
}

// NotifyInstanceAvailability sends an Instance Availability Notification:
// an N-CREATE of the class, with an SOP Instance UID it makes (PS3.4 R.3.1).
// The association needs a context for InstanceAvailabilityNotificationUID
// (InstanceAvailabilityPresentationContexts). n is checked as
// BuildInstanceAvailability checks it before anything is sent.
func (s *SCU) NotifyInstanceAvailability(ctx context.Context, n *InstanceAvailability) (*NCreateResponse, error) {
	ds, err := BuildInstanceAvailability(n)
	if err != nil {
		return nil, err
	}
	return s.NCreate(ctx, InstanceAvailabilityNotificationUID, GenerateUID(), ds)
}

// instanceAvailability answers an N-CREATE of Instance Availability
// Notification for a receiver, or reports false for a handler that is none.
func instanceAvailability(ctx context.Context, handler Handler, req *NCreateRequest) (*NCreateResponse, bool) {
	receiver, ok := handler.(InstanceAvailabilityReceiver)
	if !ok || req.AffectedSOPClass != InstanceAvailabilityNotificationUID {
		return nil, false
	}
	n, err := ParseInstanceAvailability(req.DataSet)
	if err != nil {
		status, detail := nStatusOf(err)
		return &NCreateResponse{Status: status, Detail: detail}, true
	}
	return &NCreateResponse{Status: receiver.HandleInstanceAvailability(ctx, req.AffectedSOPInstance, n),
		AffectedSOPInstance: req.AffectedSOPInstance}, true
}
