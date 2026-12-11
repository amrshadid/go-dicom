package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/fileutil"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
)

// GetSCUCommand implements the getscu CLI command.
type GetSCUCommand struct {
	tls       tlsFlags
	identity  identityFlags
	events    eventsFlag
	callingAE string
	calledAE  string
	timeout   int
	studyUID  string
	seriesUID string
	level     string
	outputDir string
	models    retrieveModelFlags
	view      viewFlag
	classes   getClassFlag
}

func (c *GetSCUCommand) Name() string        { return "getscu" }
func (c *GetSCUCommand) Description() string { return "DICOM Get SCU (retrieve on same association)" }

func (c *GetSCUCommand) AddFlags(fs *flag.FlagSet) {
	addClientTLSFlags(fs, &c.tls)
	c.identity.add(fs)
	c.events.add(fs)
	fs.StringVar(&c.callingAE, "aet", "GETSCU", "Calling AE title")
	fs.StringVar(&c.calledAE, "aec", "ANY-SCP", "Called AE title: the peer's own AE title. "+
		"Many servers, go-dicom's among them, refuse any other, ANY-SCP included")
	fs.IntVar(&c.timeout, "timeout", 120, "Connection timeout in seconds")
	fs.StringVar(&c.studyUID, "study", "", "Study Instance UID")
	fs.StringVar(&c.seriesUID, "series", "", "Series Instance UID")
	fs.StringVar(&c.level, "level", "STUDY", "Query retrieve level")
	fs.StringVar(&c.outputDir, "output", ".", "Directory to write retrieved instances to")
	c.models.add(fs, getClass)
	c.view.add(fs)
	fs.Var(&c.classes, "class", "Storage SOP class to propose besides those the archive's C-FIND names, by UID "+
		"or by the UID registry's keyword or name; repeat it or separate with commas. Needed only for an "+
		"archive that answers no C-FIND and holds a class outside the registry, such as a private one")
}

func (c *GetSCUCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("getscu", flag.ExitOnError)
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
	events, closeEvents, err := c.events.open()
	if err != nil {
		return err
	}
	defer closeEvents()

	if fs.NArg() < 1 {
		return fmt.Errorf("usage: getscu [options] host:port")
	}

	address := fs.Arg(0)

	if err := os.MkdirAll(c.outputDir, 0o755); err != nil {
		return fmt.Errorf("cannot create the output directory: %w", err)
	}

	var model qrModel
	if c.models.model != "" {
		if model, err = lookupModel(c.models.model, getClass, "C-GET"); err != nil {
			return err
		}
	}
	queryDS, err := c.models.identifier(model, c.level, c.studyUID, c.seriesUID)
	if err != nil {
		return err
	}
	if err := c.view.parse(model.get == "" || model.hierarchy); err != nil {
		return err
	}
	// Study Root first: the identifier names a study, series or instance
	// and never a patient, and a Patient Root C-GET without a Patient ID is
	// not hierarchical (PS3.4 C.4.1.3.1.1), so DCMTK's archive matched
	// nothing and getscu reported success with no instance.
	getClasses := []string{network.StudyRootQueryRetrieveGet, network.PatientRootQueryRetrieveGet,
		network.PatientStudyOnlyQueryRetrieveGet}
	if model.get != "" {
		getClasses = []string{model.get}
	}
	named := []string(c.classes)
	if c.view.view == multiframe.EnhancedView {
		// The view sends Legacy Converted Enhanced images, which the
		// archive's own classes do not name.
		for _, kind := range []multiframe.Kind{multiframe.CT, multiframe.MR, multiframe.PET} {
			named = append(named, kind.LegacyConvertedSOPClass())
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.timeout)*time.Second)
	defer cancel()

	received := 0
	newSCU := func(ext *network.ExtendedNegotiation) *network.SCU {
		return network.NewSCU(network.SCUConfig{
			ExtendedNegotiation: ext,
			TLS:                 tlsCfg,
			Events:              events,
			CallingAE:           c.callingAE,
			CalledAE:            c.calledAE,
			Address:             address,
			Network: network.NetworkConfig{
				NetworkTimeout: time.Duration(c.timeout) * time.Second,
			},
			// C-GET sends the instances back on this same association as
			// C-STORE sub-operations. Each is written as the bytes the
			// archive sent, after File Meta Information made from the
			// C-STORE command, as storescp writes one. Taking it decoded
			// (OnCStore) and writing it again lost how it was encoded: the
			// network decoder keeps no length forms, so every sequence of
			// undefined length came back with an explicit one.
			OnCStoreStream: func(ctx context.Context, sopClassUID, sopInstanceUID, transferSyntax string,
				data io.Reader) uint16 {
				// The UID comes from the archive we queried, so it decides the
				// filename. Validate it before it becomes a path.
				filename, err := fileutil.InstanceFilePath(c.outputDir, sopInstanceUID)
				if err != nil {
					fmt.Printf("Refused an instance from the peer: %v\n", err)
					return network.StatusUnableToProcess
				}
				req := &network.CStoreRequest{AffectedSOPClass: sopClassUID, AffectedSOPInstance: sopInstanceUID}
				if err := writeReceivedFile(ctx, filename, atomicfile.Mode(filename, 0o644), req, transferSyntax,
					data); err != nil {
					fmt.Printf("Error writing %s: %v\n", filename, err)
					return network.StatusUnableToProcess
				}
				received++
				fmt.Printf("Received: %s -> %s\n", sopInstanceUID, filename)
				return network.StatusSuccess
			},
		})
	}

	// Which storage classes to propose: see getscu_plan.go.
	var classes []getStorageClass
	if storage, ok := network.NonPatientStorageSOPClasses(model.get); ok {
		// A non-patient model sends its own classes and no others.
		classes = foundGetClasses(storage, map[string][]string{}, named)
		for i := range classes {
			classes[i].extras = nil
		}
	} else {
		found, syntaxes, err := c.askClasses(ctx, newSCU, model, userIdentity, queryDS)
		if err == nil && len(found) > 0 {
			fmt.Printf("The archive holds %d SOP class(es) for this request\n", len(found))
			classes = foundGetClasses(found, syntaxes, named)
		} else {
			if err == nil {
				err = errors.New("no match")
			}
			fmt.Printf("A C-FIND did not name the SOP classes (%v): proposing the UID registry's "+
				"storage classes\n", err)
			classes = fallbackGetClasses(named)
		}
	}
	batches := planGetBatches(getClasses, classes, getscuContextLimit)

	if model.get != "" {
		fmt.Printf("C-GET from %s (model: %s)\n", address, model.name)
	} else {
		fmt.Printf("C-GET from %s (level: %s)\n", address, c.level)
	}

	// Each association repeats the C-GET; the archive sends what it has a
	// context for there. Done once the responses' counts say every
	// matching instance has arrived.
	total, arrived := -1, 0
	var last *network.RetrieveResult
	for i, batch := range batches {
		if total >= 0 && arrived >= total {
			break
		}
		if len(batches) > 1 {
			fmt.Printf("Association %d of %d: %d presentation context(s)\n", i+1, len(batches), len(batch.contexts))
		}
		scu := newSCU(c.view.propose(&network.ExtendedNegotiation{
			RoleSelections: batch.roles,
			UserIdentity:   userIdentity,
		}, false, getClasses...))
		result, err := c.getOn(ctx, scu, batch, userIdentity, getClasses, queryDS)
		if err != nil {
			return fmt.Errorf("C-GET failed: %w", err)
		}
		last = result
		if total < 0 && result.Completed+result.Failed+result.Warning > 0 {
			total = int(result.Completed) + int(result.Failed) + int(result.Warning)
		}
		arrived += int(result.Completed) + int(result.Warning)
		switch result.Status {
		case network.StatusSuccess:
			total = arrived
		case network.StatusGetWarningPartial, network.StatusOutOfResourcesSubOperations:
			// Instances of classes this association did not propose: the
			// next one proposes others.
		default:
			return fmt.Errorf("C-GET failed: %w", result.Err())
		}
	}
	if last != nil && last.Status != network.StatusSuccess && (total < 0 || arrived < total) {
		missing := "some"
		if total >= 0 {
			missing = fmt.Sprintf("%d of %d", total-arrived, total)
		}
		return fmt.Errorf("C-GET failed: %w (%s instance(s) were not sent; %d received)",
			last.Err(), missing, received)
	}

	fmt.Printf("C-GET completed: %d instance(s) retrieved to %s\n", received, c.outputDir)
	return nil
}

// askClasses is step 1 of getscu_plan.go: a C-FIND on an association of its
// own for the SOP classes the C-GET will send. A model with no C-FIND of its
// own is not asked.
func (c *GetSCUCommand) askClasses(ctx context.Context, newSCU func(*network.ExtendedNegotiation) *network.SCU,
	model qrModel, userIdentity *network.UserIdentityNegotiation, queryDS *dataset.Dataset) (
	[]string, map[string][]string, error) {
	findClass := network.StudyRootQueryRetrieveFind
	if model.get != "" {
		if !model.hierarchy || model.find == "" {
			return nil, nil, errors.New("the model is not asked")
		}
		findClass = model.find
	}
	scu := newSCU(c.view.propose(&network.ExtendedNegotiation{UserIdentity: userIdentity}, true, findClass))
	if err := scu.Associate(ctx, []network.PresentationContextItem{{ID: 1, AbstractSyntax: findClass,
		TransferSyntaxes: uncompressedGetSyntaxes}}); err != nil {
		return nil, nil, err
	}
	defer func() { _ = scu.Release(ctx) }()
	if err := checkIdentityResponse(userIdentity, scu); err != nil {
		return nil, nil, err
	}
	query := queryDS.Clone()
	if err := c.view.name(scu.Association(), findClass, true, query); err != nil {
		return nil, nil, err
	}
	return queriedClasses(ctx, scu, findClass, query)
}

// getOn runs the C-GET on one association that proposes batch.
func (c *GetSCUCommand) getOn(ctx context.Context, scu *network.SCU, batch getBatch,
	userIdentity *network.UserIdentityNegotiation, getClasses []string, queryDS *dataset.Dataset) (
	*network.RetrieveResult, error) {
	if err := scu.Associate(ctx, batch.contexts); err != nil {
		return nil, fmt.Errorf("association failed: %w", err)
	}
	if err := checkIdentityResponse(userIdentity, scu); err != nil {
		_ = scu.Abort(ctx)
		return nil, err
	}
	defer func() { _ = scu.Release(ctx) }()

	retrieveClass, ok := firstAccepted(scu.Association(), getClasses...)
	if !ok {
		return nil, fmt.Errorf("the peer accepted none of the C-GET models proposed")
	}
	identifier := queryDS.Clone()
	if err := c.view.name(scu.Association(), retrieveClass, false, identifier); err != nil {
		return nil, err
	}
	// C-GET, not C-MOVE. This called Move with an empty destination, which
	// is a C-MOVE naming nowhere to send to: the SCP answered 0xA801, Move
	// Destination Unknown, and the command had never performed a C-GET.
	return scu.GetWithSOPClass(ctx, retrieveClass, identifier, network.RetrieveOptions{})
}
