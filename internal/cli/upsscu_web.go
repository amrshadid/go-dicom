package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dicomweb"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/sequence"
)

// upsscu -web works the same steps over the Worklist Service, UPS-RS (PS3.18
// 11), instead of DIMSE: each action is the transaction that corresponds to
// its DIMSE operation (Table 11.1.1-2), and -watch subscribes and reads the
// events from the notification WebSocket (8.10). The bearer token is read
// from DICOMWEB_TOKEN, as the DICOMweb commands read it.

// webClient is the client of -web: the token from the environment, and
// -tls-ca or -tls-insecure for an https service.
func (c *UPSSCUCommand) webClient() (*dicomweb.Client, error) {
	flags := webFlags{ca: c.tls.ca, insecure: c.tls.insecure}
	return flags.client(c.web)
}

// webResult prints what a transaction answered beside its status.
func webResult(operation string, result *dicomweb.WorkitemResult) {
	fmt.Printf("%s: HTTP %d\n", operation, result.StatusCode)
	for _, warning := range result.Warnings {
		fmt.Printf("  Warning: %s\n", warning)
	}
}

// runWeb does one action over UPS-RS.
func (c *UPSSCUCommand) runWeb(act upsAction, ds *dataset.Dataset) error {
	client, err := c.webClient()
	if err != nil {
		return err
	}
	if act.name == "watch" {
		return c.runWebWatch(client, act.uid, ds)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.timeout)*time.Second)
	defer cancel()
	if c.verbose && ds != nil {
		fmt.Println("Sending:")
		printDataSet(os.Stdout, ds, "  ")
	}
	var result *dicomweb.WorkitemResult
	switch act.name {
	case "create":
		uid := c.uid
		if uid == "" {
			uid = network.GenerateUID()
		}
		if result, err = client.CreateWorkitem(ctx, uid, ds); err == nil {
			webResult("Create", result)
			fmt.Printf("Procedure step %s is SCHEDULED\n", uid)
		}
	case "query":
		var found []*dataset.Dataset
		if found, err = client.SearchForWorkitems(ctx, webQuery(ds)); err == nil {
			for i, item := range found {
				fmt.Printf("\n--- Result %d ---\n", i+1)
				printDataSet(os.Stdout, item, "  ")
			}
			fmt.Printf("\nFound %d procedure step(s)\n", len(found))
		}
	case "get":
		var item *dataset.Dataset
		if item, err = client.RetrieveWorkitem(ctx, act.uid); err == nil {
			if len(c.attrs) > 0 {
				item = selectTags(item, c.attrs)
			}
			printDataSet(os.Stdout, item, "  ")
		}
	case "set":
		ds.Remove(tagTransactionUID)
		if result, err = client.UpdateWorkitem(ctx, act.uid, c.transaction, ds); err == nil {
			webResult("Update", result)
			fmt.Printf("Procedure step %s is updated\n", act.uid)
		}
	case "claim", "complete", "cancel":
		transaction := upsText(ds, tagTransactionUID)
		state := network.UPSState(upsText(ds, tagProcedureStepState))
		if result, err = client.ChangeWorkitemState(ctx, act.uid, c.callingAE, transaction, state); err == nil {
			webResult("Change State", result)
			fmt.Printf("Procedure step %s is %s\n", act.uid, state)
			if act.name == "claim" {
				fmt.Printf("Transaction UID %s: give it to -set, -complete or -cancel\n", transaction)
			}
		}
	case "request-cancel":
		if result, err = client.RequestWorkitemCancellation(ctx, act.uid, c.callingAE, ds); err == nil {
			webResult("Request Cancellation", result)
			fmt.Printf("Cancellation of procedure step %s is requested; its performer decides\n", act.uid)
		}
	}
	return err
}

// selectTags is the attributes of ds that tags names.
func selectTags(ds *dataset.Dataset, tags upsTagList) *dataset.Dataset {
	out := dataset.NewDataset()
	for _, t := range tags {
		if elem, ok := ds.Get(t); ok {
			_ = out.Add(elem)
		}
	}
	return out
}

// webQuery is a C-FIND identifier as a search's parameters: a key with a
// value is matched, one without is asked for (PS3.18 8.3.4).
func webQuery(identifier *dataset.Dataset) dicomweb.Query {
	q := dicomweb.Query{Match: map[string]string{}}
	for _, elem := range identifier.GetAll() {
		t, ok := elem.Tag()
		if !ok {
			continue
		}
		value := ""
		if _, isSequence := elem.GetValue().(*sequence.Sequence); !isSequence {
			value, _ = elem.Text()
		}
		if value == "" {
			q.IncludeFields = append(q.IncludeFields, t.Hex())
		} else {
			q.Match[t.Hex()] = value
		}
	}
	return q
}

// runWebWatch subscribes aet (-aet) to target, a step or "global", opens its
// notification connection first so no event is missed, prints the events
// until interrupted or -max-events, and unsubscribes.
func (c *UPSSCUCommand) runWebWatch(client *dicomweb.Client, target string, keys *dataset.Dataset) error {
	timeout := time.Duration(c.timeout) * time.Second
	signals, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	watching, stop := context.WithCancel(signals)
	defer stop()
	c.watchMu.Lock()
	c.watchStop = stop
	c.watchMu.Unlock()

	connect, cancelConnect := context.WithTimeout(watching, timeout)
	defer cancelConnect()
	channel, err := client.OpenEventChannel(connect, c.callingAE)
	if err != nil {
		return fmt.Errorf("opening the notification connection: %w", err)
	}
	defer func() { _ = channel.Close() }()

	instance := target
	sub := dicomweb.WorkitemSubscription{DeletionLock: c.deletionLock}
	switch {
	case target == "global" && keys != nil:
		instance = network.UPSFilteredGlobalSubscriptionInstanceUID
		filter, err := webFilter(keys)
		if err != nil {
			return err
		}
		sub.Filter = filter
	case target == "global":
		instance = network.UPSGlobalSubscriptionInstanceUID
	}
	result, err := client.SubscribeToWorkitems(connect, instance, c.callingAE, sub)
	if err != nil {
		return fmt.Errorf("subscribe failed: %w", err)
	}
	webResult("Subscribe", result)
	fmt.Printf("Subscribed %s to %s; waiting for event reports (interrupt to stop)\n", c.callingAE, instance)

	for {
		event, err := channel.Next(watching)
		if err != nil {
			if watching.Err() == nil {
				return fmt.Errorf("receiving event reports: %w", err)
			}
			break
		}
		c.printEvent(watching, event)
	}

	unsubscribing, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c.watchMu.Lock()
	seen := c.watchSeen
	c.watchMu.Unlock()
	if _, err := client.UnsubscribeFromWorkitems(unsubscribing, instance, c.callingAE); err != nil {
		var refused *dicomweb.StatusError
		if !errors.As(err, &refused) || refused.StatusCode != http.StatusNotFound {
			return fmt.Errorf("unsubscribe failed: %w", err)
		}
	}
	fmt.Printf("\nUnsubscribed from %s after %d event report(s)\n", instance, seen)
	return nil
}

// webFilter is the matching keys of a Filtered Worklist Subscription as
// filter's attribute=value pairs (PS3.18 11.10.1.2): top-level attributes
// with a value; a sequence cannot be written there.
func webFilter(keys *dataset.Dataset) (map[string]string, error) {
	filter := map[string]string{}
	for _, elem := range keys.GetAll() {
		t, ok := elem.Tag()
		if !ok {
			continue
		}
		if _, isSequence := elem.GetValue().(*sequence.Sequence); isSequence {
			return nil, fmt.Errorf("-json key %s is a sequence, which a UPS-RS filter cannot carry; match it over DIMSE", t)
		}
		if value, _ := elem.Text(); strings.TrimSpace(value) != "" {
			filter[t.Hex()] = value
		}
	}
	if len(filter) == 0 {
		return nil, errors.New("-json gives no key with a value to filter on")
	}
	return filter, nil
}
