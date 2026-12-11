package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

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

	// The instances come back on storage contexts this side proposed, as their
	// SCP, so the classes it can receive are those it proposes. The SCU's
	// default contexts held nine image classes and no role selection, and a
	// study with an SR or a Key Object Selection failed 0xA702. These are the
	// C-GET contexts, document and image classes each in the syntaxes an
	// archive most often holds, with the SCP role proposed for each class
	// (PS3.7 D.3.3.4); Study Root is proposed after Patient Root, which Get
	// prefers, as the defaults did.
	contexts, roles := getscuContexts()
	var model qrModel
	if c.models.model != "" {
		if model, err = lookupModel(c.models.model, getClass, "C-GET"); err != nil {
			return err
		}
		// Only the model named, and the storage classes it sends: a
		// non-patient model's own, or the default C-GET classes.
		if storage, ok := network.NonPatientStorageSOPClasses(model.get); ok {
			contexts = network.GetContexts(model.get, storage, nil)
		} else {
			contexts = network.DefaultGetContexts(model.get)
		}
		roles = network.DefaultGetRoleSelections(contexts)
	}
	queryDS, err := c.models.identifier(model, c.level, c.studyUID, c.seriesUID)
	if err != nil {
		return err
	}
	if err := c.view.parse(model.get == "" || model.hierarchy); err != nil {
		return err
	}
	getClasses := []string{network.PatientRootQueryRetrieveGet, network.StudyRootQueryRetrieveGet,
		network.PatientStudyOnlyQueryRetrieveGet}
	if model.get != "" {
		getClasses = []string{model.get}
	}
	if c.view.view == multiframe.EnhancedView {
		// The view sends Legacy Converted Enhanced images, which the
		// default contexts do not receive.
		contexts, roles = legacyConvertedContexts(contexts, roles)
	}
	received := 0
	scu := network.NewSCU(network.SCUConfig{
		ExtendedNegotiation: c.view.propose(&network.ExtendedNegotiation{
			RoleSelections: roles,
			UserIdentity:   userIdentity,
		}, false, getClasses...),
		TLS:       tlsCfg,
		Events:    events,
		CallingAE: c.callingAE,
		CalledAE:  c.calledAE,
		Address:   address,
		Network: network.NetworkConfig{
			NetworkTimeout: time.Duration(c.timeout) * time.Second,
		},
		// C-GET sends the instances back on this same association as C-STORE
		// sub-operations. Without a handler for them the retrieval succeeds and
		// every instance is discarded — the command would report success having
		// saved nothing.
		//
		// Each instance is written as the bytes the archive sent, after File
		// Meta Information made from the C-STORE command, as storescp writes
		// one. Taking it decoded (OnCStore) and writing it again lost how it
		// was encoded: the network decoder keeps no length forms, so every
		// sequence of undefined length came back with an explicit one.
		OnCStoreStream: func(ctx context.Context, sopClassUID, sopInstanceUID, transferSyntax string, data io.Reader) uint16 {
			received++
			// The UID comes from the archive we queried, so it decides the
			// filename. Validate it before it becomes a path.
			filename, err := fileutil.InstanceFilePath(c.outputDir, sopInstanceUID)
			if err != nil {
				fmt.Printf("Refused an instance from the peer: %v\n", err)
				return network.StatusUnableToProcess
			}
			req := &network.CStoreRequest{AffectedSOPClass: sopClassUID, AffectedSOPInstance: sopInstanceUID}
			err = atomicfile.Write(ctx, filename, "."+filepath.Base(filename)+".*.tmp", atomicfile.Mode(filename, 0o644),
				func(f *os.File) error {
					_, err := network.WriteCStoreFile(ctx, f, req, transferSyntax, data)
					return err
				})
			if err != nil {
				fmt.Printf("Error writing %s: %v\n", filename, err)
				return network.StatusUnableToProcess
			}
			fmt.Printf("Received: %s -> %s\n", sopInstanceUID, filename)
			return network.StatusSuccess
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.timeout)*time.Second)
	defer cancel()

	if err := scu.Associate(ctx, contexts); err != nil {
		return fmt.Errorf("association failed: %w", err)
	}
	if err := checkIdentityResponse(userIdentity, scu); err != nil {
		_ = scu.Abort(ctx)
		return err
	}
	defer func() { _ = scu.Release(ctx) }()

	viewModel, _ := firstAccepted(scu.Association(), getClasses...)
	if err := c.view.name(scu.Association(), viewModel, false, queryDS); err != nil {
		return err
	}

	if model.get != "" {
		fmt.Printf("C-GET from %s (model: %s)\n", address, model.name)
	} else {
		fmt.Printf("C-GET from %s (level: %s)\n", address, c.level)
	}

	// C-GET, not C-MOVE. This called Move with an empty destination, which is a
	// C-MOVE naming nowhere to send to — the SCP answered 0xA801, Move
	// Destination Unknown, and the command had never performed a C-GET at all.
	// The comment that used to sit here said C-GET uses the same association,
	// which is exactly right and exactly what the call did not do.
	get := func() error { return scu.Get(ctx, queryDS) }
	if model.get != "" {
		get = func() error {
			result, err := scu.GetWithSOPClass(ctx, model.get, queryDS, network.RetrieveOptions{})
			if err != nil {
				return err
			}
			// Nil for B000, as for Get.
			return result.Err()
		}
	}
	if err := get(); err != nil {
		var dimse *network.DIMSEError
		if errors.As(err, &dimse) && dimse.Status == network.StatusOutOfResourcesSubOperations {
			return fmt.Errorf("C-GET failed: %w (the archive could not send some instances, "+
				"most likely of a storage class getscu does not propose; %d received)", err, received)
		}
		return fmt.Errorf("C-GET failed: %w", err)
	}

	fmt.Printf("C-GET completed: %d instance(s) retrieved to %s\n", received, c.outputDir)
	return nil
}

// getscuContexts proposes Patient Root C-GET and the storage contexts of
// network.DefaultGetContexts, then Study Root and Patient/Study Only C-GET,
// which SCU.Get falls back to in that order. roles proposes the SCP role for
// the storage classes alone: this side is the SCU of the retrieve classes.
func getscuContexts() (contexts []network.PresentationContextItem, roles []network.SCPSCURoleSelection) {
	contexts = network.DefaultGetContexts(network.PatientRootQueryRetrieveGet)
	roles = network.DefaultGetRoleSelections(contexts)
	for _, class := range []string{network.StudyRootQueryRetrieveGet, network.PatientStudyOnlyQueryRetrieveGet} {
		contexts = append(contexts, network.PresentationContextItem{
			ID:               byte(2*len(contexts) + 1),
			AbstractSyntax:   class,
			TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID},
		})
	}
	return contexts, roles
}
