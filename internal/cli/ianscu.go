package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// IANSCUCommand implements the ianscu CLI command: it tells a peer which
// instances are available, and where to retrieve them, with an Instance
// Availability Notification (PS3.4 Annex R) for each study among the files.
type IANSCUCommand struct {
	tls          tlsFlags
	identity     identityFlags
	events       eventsFlag
	callingAE    string
	calledAE     string
	retrieveAE   string
	availability string
	steps        instanceList
	timeout      int
}

func (c *IANSCUCommand) Name() string { return "ianscu" }

func (c *IANSCUCommand) Description() string {
	return "DICOM Instance Availability Notification SCU (N-CREATE)"
}

func (c *IANSCUCommand) AddFlags(fs *flag.FlagSet) {
	addClientTLSFlags(fs, &c.tls)
	c.identity.add(fs)
	c.events.add(fs)
	fs.StringVar(&c.callingAE, "aet", "IANSCU", "Calling AE title")
	fs.StringVar(&c.calledAE, "aec", "ANY-SCP", "Called AE title: the peer's own AE title")
	fs.StringVar(&c.retrieveAE, "retrieve-ae", "", "AE title the instances can be retrieved from (default: -aet)")
	fs.StringVar(&c.availability, "availability", network.AvailabilityOnline,
		"Instance Availability: ONLINE, NEARLINE, OFFLINE or UNAVAILABLE")
	fs.Var(&c.steps, "pps", "Performed procedure step that made the instances, as sopClassUID:sopInstanceUID (repeatable)")
	fs.IntVar(&c.timeout, "timeout", 30, "Connection timeout in seconds")
}

func (c *IANSCUCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("ianscu", flag.ExitOnError)
	c.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	tlsCfg, err := c.tls.config()
	if err != nil {
		return err
	}
	userIdentity, err := c.identity.negotiation()
	if err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return errors.New("usage: ianscu [options] host:port FILE-OR-DIRECTORY [...]")
	}
	retrieveAE := c.retrieveAE
	if retrieveAE == "" {
		retrieveAE = c.callingAE
	}
	notes, err := availabilityOfFiles(fs.Args()[1:], strings.ToUpper(c.availability), retrieveAE, c.steps)
	if err != nil {
		return err
	}
	events, closeEvents, err := c.events.open()
	if err != nil {
		return err
	}
	defer closeEvents()

	address := fs.Arg(0)
	scu := network.NewSCU(network.SCUConfig{
		ExtendedNegotiation: extendedNegotiation(userIdentity),
		TLS:                 tlsCfg,
		Events:              events,
		CallingAE:           c.callingAE,
		CalledAE:            c.calledAE,
		Address:             address,
		Network:             network.NetworkConfig{NetworkTimeout: time.Duration(c.timeout) * time.Second},
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.timeout)*time.Second)
	defer cancel()

	fmt.Printf("Requesting Association with %s (AE: %s)\n", address, c.calledAE)
	if err := scu.Associate(ctx, network.InstanceAvailabilityPresentationContexts()); err != nil {
		return fmt.Errorf("association failed: %w", err)
	}
	if err := checkIdentityResponse(userIdentity, scu); err != nil {
		_ = scu.Abort(ctx)
		return err
	}
	defer func() { _ = scu.Release(ctx) }()
	if _, ok := scu.Association().AcceptedContexts()[1]; !ok {
		return errors.New("the peer does not accept Instance Availability Notification")
	}
	fmt.Println("Association accepted")

	failed := 0
	for _, n := range notes {
		instances := 0
		for _, s := range n.Series {
			instances += len(s.Instances)
		}
		rsp, err := scu.NotifyInstanceAvailability(ctx, n)
		if err != nil {
			return fmt.Errorf("study %s: %w", n.StudyInstanceUID, err)
		}
		fmt.Printf("Study %s: %d series, %d instance(s) %s; status %s\n", n.StudyInstanceUID, len(n.Series), instances,
			n.Series[0].Instances[0].Availability, network.FormatStatus(rsp.Status))
		if !network.IsSuccess(rsp.Status) && !network.IsWarning(rsp.Status) {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d notification(s) were refused", failed)
	}
	return nil
}

// availabilityOfFiles reads the study, series, class and instance of each
// DICOM file under paths, and returns one notification for each study, in
// the order the files first name them.
func availabilityOfFiles(paths []string, availability, retrieveAE string, steps []network.SOPInstanceReference) ([]*network.InstanceAvailability, error) {
	var notes []*network.InstanceAvailability
	studies := map[string]*network.InstanceAvailability{}
	seriesAt := map[[2]string]int{}
	for _, path := range paths {
		files, err := dicomFilesUnder(path)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			study, series, ref, err := instanceOfFile(file)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
			n, ok := studies[study]
			if !ok {
				n = &network.InstanceAvailability{StudyInstanceUID: study, PerformedProcedureSteps: steps}
				studies[study] = n
				notes = append(notes, n)
			}
			i, ok := seriesAt[[2]string{study, series}]
			if !ok {
				i = len(n.Series)
				seriesAt[[2]string{study, series}] = i
				n.Series = append(n.Series, network.AvailableSeries{SeriesInstanceUID: series})
			}
			n.Series[i].Instances = append(n.Series[i].Instances, network.AvailableInstance{
				SOPInstanceReference: ref, Availability: availability, RetrieveAETitles: []string{retrieveAE}})
		}
	}
	if len(notes) == 0 {
		return nil, errors.New("no DICOM files")
	}
	for _, n := range notes {
		if _, err := network.BuildInstanceAvailability(n); err != nil {
			return nil, fmt.Errorf("study %s: %w", n.StudyInstanceUID, err)
		}
	}
	return notes, nil
}

// instanceOfFile reads the UIDs an Instance Availability Notification names
// a file's instance by.
func instanceOfFile(path string) (study, series string, ref network.SOPInstanceReference, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", ref, err
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		return "", "", ref, err
	}
	ds := df.GetDataset()
	get := func(group, element uint16) string {
		v, _ := ds.GetTextValue(tag.New(group, element))
		return strings.TrimRight(v, " \x00")
	}
	study, series = get(0x0020, 0x000D), get(0x0020, 0x000E)
	ref = network.SOPInstanceReference{SOPClassUID: get(0x0008, 0x0016), SOPInstanceUID: get(0x0008, 0x0018)}
	if study == "" || series == "" || ref.SOPClassUID == "" || ref.SOPInstanceUID == "" {
		return "", "", ref, errors.New("lacks its Study, Series, SOP Class or SOP Instance UID")
	}
	return study, series, ref, nil
}
