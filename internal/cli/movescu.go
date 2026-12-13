package cli

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// MoveSCUCommand implements the movescu CLI command.
type MoveSCUCommand struct {
	tls       tlsFlags
	identity  identityFlags
	events    eventsFlag
	callingAE string
	calledAE  string
	moveDest  string
	timeout   int
	studyUID  string
	seriesUID string
	level     string
	models    retrieveModelFlags
	view      viewFlag
}

func (c *MoveSCUCommand) Name() string        { return "movescu" }
func (c *MoveSCUCommand) Description() string { return "DICOM Move SCU (retrieve)" }

func (c *MoveSCUCommand) AddFlags(fs *flag.FlagSet) {
	addClientTLSFlags(fs, &c.tls)
	c.identity.add(fs)
	c.events.add(fs)
	fs.StringVar(&c.callingAE, "aet", "MOVESCU", "Calling AE title")
	fs.StringVar(&c.calledAE, "aec", "ANY-SCP", "Called AE title: the peer's own AE title. "+
		"Many servers, go-dicom's among them, refuse any other, ANY-SCP included")
	fs.StringVar(&c.moveDest, "dest", "", "Move destination AE title (required)")
	fs.IntVar(&c.timeout, "timeout", 120, "Connection timeout in seconds")
	fs.StringVar(&c.studyUID, "study", "", "Study Instance UID")
	fs.StringVar(&c.seriesUID, "series", "", "Series Instance UID")
	fs.StringVar(&c.level, "level", "STUDY", "Query retrieve level")
	c.models.add(fs, moveClass)
	c.view.add(fs)
}

func (c *MoveSCUCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("movescu", flag.ExitOnError)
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
		return fmt.Errorf("usage: movescu [options] host:port")
	}

	if c.moveDest == "" {
		return fmt.Errorf("-dest (move destination AE title) is required")
	}

	address := fs.Arg(0)

	var named qrModel
	var contexts []network.PresentationContextItem
	if c.models.model != "" {
		if named, err = lookupModel(c.models.model, moveClass, "C-MOVE"); err != nil {
			return err
		}
		contexts = []network.PresentationContextItem{{ID: 1, AbstractSyntax: named.move,
			TransferSyntaxes: network.DefaultTransferSyntaxes()}}
	}
	if err := c.view.parse(named.move == "" || named.hierarchy); err != nil {
		return err
	}
	moveClasses := moveModels
	if named.move != "" {
		moveClasses = []string{named.move}
	}

	scu := network.NewSCU(network.SCUConfig{
		ExtendedNegotiation: c.view.propose(extendedNegotiation(userIdentity), false, moveClasses...),
		TLS:                 tlsCfg,
		Events:              events,
		CallingAE:           c.callingAE,
		CalledAE:            c.calledAE,
		Address:             address,
		Network: network.NetworkConfig{
			NetworkTimeout: time.Duration(c.timeout) * time.Second,
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.timeout)*time.Second)
	defer cancel()
	queryDS, err := c.models.identifier(named, c.level, c.studyUID, c.seriesUID)
	if err != nil {
		return err
	}

	if err := scu.Associate(ctx, contexts); err != nil {
		return fmt.Errorf("association failed: %w", err)
	}
	if err := checkIdentityResponse(userIdentity, scu); err != nil {
		_ = scu.Abort(ctx)
		return err
	}
	defer func() { _ = scu.Release(ctx) }()

	if named.move != "" {
		fmt.Printf("Moving from %s to %s (model: %s)\n", address, c.moveDest, named.name)
	} else {
		fmt.Printf("Moving from %s to %s (level: %s)\n", address, c.moveDest, c.level)
	}

	// The model Move would pick, so that the final response, and the counts
	// it carries, can be read: "completed successfully" said the same of a
	// move that matched nothing as of one that moved a study.
	model, ok := named.move, named.move != ""
	if !ok {
		model, ok = moveModel(scu.Association())
	}
	if err := c.view.name(scu.Association(), model, false, queryDS); err != nil {
		return err
	}
	if !ok {
		// Move explains which models the peer did not accept.
		if err := scu.Move(ctx, queryDS, c.moveDest); err != nil {
			return fmt.Errorf("C-MOVE failed: %w", err)
		}
		fmt.Println("C-MOVE completed successfully")
		return nil
	}
	var last network.RetrieveProgress
	result, err := scu.MoveWithSOPClass(ctx, model, queryDS, c.moveDest, network.RetrieveOptions{
		OnPending: func(p network.RetrieveProgress) { last = p },
	})
	if err != nil {
		return fmt.Errorf("C-MOVE failed: %w", err)
	}
	completed, failed, warning := result.Completed, result.Failed, result.Warning
	if completed+failed+warning == 0 {
		// A final response need not carry the counts (PS3.4 C.4.2.1.6); the
		// last pending one does, less the sub-operation still under way.
		completed, failed, warning = last.Completed, last.Failed, last.Warning
	}
	if result.Status != network.StatusSuccess && result.Status != network.StatusWarning {
		if completed+failed+warning > 0 {
			fmt.Printf("C-MOVE ended: %d instance(s) moved, %d failed, %d with a warning\n",
				completed, failed, warning)
		}
		// The command fails for every final status but success, B000
		// included: a move that left instances behind is not done, and this
		// is the exit status movescu has always had, though SCU.Move
		// returns nil for B000 since the warning rule was made one.
		return fmt.Errorf("C-MOVE failed: %w", network.NewDIMSEError("MOVE_FAILED",
			fmt.Sprintf("C-MOVE failed with status 0x%04X", result.Status), result.Status))
	}
	switch {
	case completed+failed+warning > 0:
		fmt.Printf("C-MOVE completed: %d instance(s) moved to %s\n", completed+warning, c.moveDest)
	case last.Remaining == 0 && last.Completed == 0:
		fmt.Printf("C-MOVE completed: 0 instance(s) moved; nothing matched the query " +
			"(the archive reported no sub-operation)\n")
	default:
		fmt.Println("C-MOVE completed successfully")
	}
	return nil
}

// moveModel is the C-MOVE information model SCU.Move would use on assoc:
// Patient Root, then Study Root, then Patient/Study Only, the first the peer
// accepted.
func moveModel(assoc *network.Association) (string, bool) {
	return firstAccepted(assoc, moveModels...)
}

// moveModels are the C-MOVE models SCU.Move tries, in its order.
var moveModels = []string{network.PatientRootQueryRetrieveMove, network.StudyRootQueryRetrieveMove,
	network.PatientStudyOnlyQueryRetrieveMove}
