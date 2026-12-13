package network_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/network"
)

// channelNotifier is a recordingNotifier that holds channels to some AEs.
type channelNotifier struct {
	recordingNotifier
	holds map[string]bool
}

func (c *channelNotifier) Holds(aet string) bool { return c.holds[aet] }

// TestUPSNotifiers: an AE a channel notifier holds hears through it alone;
// any other through the first other notifier that delivers, the ones that
// fail before it tried in order; none that can is ErrNoUPSChannel, and
// every failure is in the error.
func TestUPSNotifiers(t *testing.T) {
	ctx := context.Background()
	event := &network.UPSEvent{SOPInstanceUID: "1.2.3", EventTypeID: network.UPSEventStateReport}
	web := &channelNotifier{holds: map[string]bool{"WEB": true}}
	refusing := &recordingNotifier{failFn: func(string) error { return errors.New("no address") }}
	dimse := &recordingNotifier{}
	notifiers := network.UPSNotifiers{refusing, web, dimse}

	if err := notifiers.ReportUPSEvent(ctx, "WEB", event); err != nil {
		t.Fatalf("to WEB: %v", err)
	}
	if len(web.events()) != 1 || len(dimse.events()) != 0 || len(refusing.events()) != 0 {
		t.Fatalf("an AE with a channel was told %d, %d, %d times", len(web.events()), len(dimse.events()), len(refusing.events()))
	}
	if err := notifiers.ReportUPSEvent(ctx, "DIMSE", event); err != nil {
		t.Fatalf("to DIMSE: %v", err)
	}
	if got := dimse.events(); len(got) != 1 || got[0].receivingAE != "DIMSE" || len(web.events()) != 1 {
		t.Fatalf("an AE with no channel: dimse %+v, web %d", got, len(web.events()))
	}

	onlyChannels := network.UPSNotifiers{web}
	if err := onlyChannels.ReportUPSEvent(ctx, "NOBODY", event); !errors.Is(err, network.ErrNoUPSChannel) {
		t.Fatalf("nobody to tell: %v, want ErrNoUPSChannel", err)
	}
	failing := network.UPSNotifiers{refusing, &recordingNotifier{failFn: func(string) error { return errors.New("refused") }}}
	err := failing.ReportUPSEvent(ctx, "X", event)
	if err == nil || !strings.Contains(err.Error(), "no address") || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("every notifier failing: %v", err)
	}
}
