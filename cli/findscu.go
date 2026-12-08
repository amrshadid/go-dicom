package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// FindSCUCommand implements the findscu CLI command.
type FindSCUCommand struct {
	tls         tlsFlags
	identity    identityFlags
	events      eventsFlag
	callingAE   string
	calledAE    string
	timeout     int
	level       string
	patientID   string
	patientName string
	sopClass    string
	model       string
	keys        queryKeys

	// worklist queries Modality Worklist with its own keys; modality, date
	// and stationAET are matched inside its Scheduled Procedure Step.
	worklist   bool
	modality   string
	date       string
	stationAET string

	view viewFlag
}

// queryKeys collects repeated -key flags.
//
// A model outside the patient hierarchy has its own matching keys — Hanging
// Protocol Name, Content Label — and no fixed set this command could hardcode, so
// the caller names them.
type queryKeys []string

func (k *queryKeys) String() string { return strings.Join(*k, ",") }

func (k *queryKeys) Set(value string) error {
	*k = append(*k, value)
	return nil
}

func (c *FindSCUCommand) Name() string        { return "findscu" }
func (c *FindSCUCommand) Description() string { return "DICOM Find SCU (query)" }

func (c *FindSCUCommand) AddFlags(fs *flag.FlagSet) {
	addClientTLSFlags(fs, &c.tls)
	c.identity.add(fs)
	c.events.add(fs)
	fs.StringVar(&c.callingAE, "aet", "FINDSCU", "Calling AE title")
	fs.StringVar(&c.calledAE, "aec", "ANY-SCP", "Called AE title: the peer's own AE title. "+
		"Many servers, go-dicom's among them, refuse any other, ANY-SCP included")
	fs.IntVar(&c.timeout, "timeout", 30, "Connection timeout in seconds")
	fs.StringVar(&c.level, "level", "STUDY", "Query retrieve level (PATIENT, STUDY, SERIES, IMAGE)")
	fs.StringVar(&c.patientID, "patient-id", "", "Patient ID to search")
	fs.StringVar(&c.patientName, "patient-name", "", "Patient name to search (wildcards: * ?)")
	fs.StringVar(&c.sopClass, "sop-class", "",
		"Information model UID to query (default: whichever of Patient Root, Study Root, "+
			"Patient/Study Only or Modality Worklist the peer accepted). Naming one is the "+
			"only way to reach a model outside that set, such as Hanging Protocol or "+
			"Relevant Patient Information")
	fs.StringVar(&c.model, "model", "", "Information model to query, by name, in place of -sop-class: "+
		modelNames(findClass)+". Composite Instance Root and Without Bulk Data have no C-FIND (movescu, getscu)")
	fs.Var(&c.keys, "key",
		"Additional query key as GGGG,EEEE[=value], repeatable. An empty value requests the "+
			"attribute without matching on it")
	fs.BoolVar(&c.worklist, "worklist", false,
		"Query Modality Worklist with the keys a modality asks for: the patient, the order and "+
			"the requested procedure, and the Scheduled Procedure Step Sequence. -patient-name and "+
			"-patient-id match as usual; -level does not apply")
	fs.StringVar(&c.modality, "modality", "", "With -worklist: the scheduled step's Modality (e.g. MR)")
	fs.StringVar(&c.date, "date", "",
		"With -worklist: the scheduled step's start date, YYYYMMDD, a range YYYYMMDD-YYYYMMDD, or today")
	fs.StringVar(&c.stationAET, "station-aet", "", "With -worklist: the Scheduled Station AE Title")
	c.view.add(fs)
}

func (c *FindSCUCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("findscu", flag.ExitOnError)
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
		return fmt.Errorf("usage: findscu [options] host:port")
	}

	if c.model != "" {
		if c.sopClass != "" {
			return fmt.Errorf("-model and -sop-class both name the model; pass one")
		}
		m, err := lookupModel(c.model, findClass, "C-FIND")
		if err != nil {
			return err
		}
		c.sopClass = m.find
	}

	// Naming Modality Worklist by its UID is a worklist query too. It used to
	// send the patient hierarchy's keys, a Query/Retrieve Level among them,
	// which Basic Worklist does not have (PS3.4 K.6.1.2.2).
	if c.sopClass == network.ModalityWorklistInformationModelFindUID {
		c.worklist = true
	}
	if c.worklist {
		if c.sopClass != "" && c.sopClass != network.ModalityWorklistInformationModelFindUID {
			return fmt.Errorf("-worklist queries Modality Worklist; drop -sop-class %s", c.sopClass)
		}
		levelGiven := false
		fs.Visit(func(f *flag.Flag) { levelGiven = levelGiven || f.Name == "level" })
		if levelGiven {
			return fmt.Errorf("-level has no meaning in a worklist query: Basic Worklist has no " +
				"Query/Retrieve Level (PS3.4 K.6.1.2.2)")
		}
		c.sopClass = network.ModalityWorklistInformationModelFindUID
	} else if c.modality != "" || c.date != "" || c.stationAET != "" {
		return fmt.Errorf("-modality, -date and -station-aet need -worklist")
	}

	hierarchy := !c.worklist && (c.sopClass == "" || isPatientHierarchyModel(c.sopClass))
	if err := c.view.parse(hierarchy); err != nil {
		return err
	}
	findClasses := []string{network.PatientRootQueryRetrieveFind, network.StudyRootQueryRetrieveFind,
		network.PatientStudyOnlyQueryRetrieveFind}
	if c.sopClass != "" {
		findClasses = []string{c.sopClass}
	}

	address := fs.Arg(0)

	scu := network.NewSCU(network.SCUConfig{
		ExtendedNegotiation: c.view.propose(extendedNegotiation(userIdentity), true, findClasses...),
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

	// A model outside the default set has no context unless one is proposed for
	// it, so naming a SOP class has to change what is negotiated as well as what
	// is sent.
	var contexts []network.PresentationContextItem
	if c.sopClass != "" {
		contexts = []network.PresentationContextItem{{
			ID:               1,
			AbstractSyntax:   c.sopClass,
			TransferSyntaxes: network.DefaultTransferSyntaxes(),
		}}
	}

	if err := scu.Associate(ctx, contexts); err != nil {
		return fmt.Errorf("association failed: %w", err)
	}
	if err := checkIdentityResponse(userIdentity, scu); err != nil {
		_ = scu.Abort(ctx)
		return err
	}
	defer func() { _ = scu.Release(ctx) }()

	// Build query dataset
	queryDS := dataset.NewDataset()
	if c.worklist {
		queryDS, err = worklistIdentifier(c.patientName, c.patientID, c.modality,
			worklistDate(c.date, time.Now()), c.stationAET)
		if err != nil {
			return fmt.Errorf("building the worklist query: %w", err)
		}
	}

	// The patient hierarchy keys are only sent for a model that has one. A
	// non-patient model — Hanging Protocol, Color Palette — has a single level and
	// no QueryRetrieveLevel at all (PS3.4 GG.2), and sending patient keys to it
	// would be asking about attributes its objects do not carry.
	if !c.worklist && (c.sopClass == "" || isPatientHierarchyModel(c.sopClass)) {
		_ = queryDS.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0052), dataelem.CS, []byte(c.level)))

		if c.patientName != "" {
			_ = queryDS.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte(c.patientName)))
		} else {
			_ = queryDS.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, []byte{}))
		}

		if c.patientID != "" {
			_ = queryDS.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte(c.patientID)))
		} else {
			_ = queryDS.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, []byte{}))
		}

		_ = queryDS.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000D), dataelem.UI, []byte{}))
		_ = queryDS.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0020), dataelem.DA, []byte{}))
	}

	// Then whatever the caller named.
	for _, spec := range c.keys {
		t, value, err := parseQueryKey(spec)
		if err != nil {
			return err
		}
		_ = queryDS.Add(dataelem.NewDataElement(t, dataelem.VR(t.GetVR()), []byte(value)))
	}

	// The unique key of the level queried, and of the levels between it and
	// the study, are asked for unless -key named them (PS3.4 C.4.1.2.1): an
	// SCP that returns only what is asked gave no SOP Instance UID at IMAGE
	// level, and dcmtk's dcmqrscp refused such a query outright.
	if !c.worklist && (c.sopClass == "" || isPatientHierarchyModel(c.sopClass)) {
		for _, k := range levelUniqueKeys(c.level) {
			if _, present := queryDS.Get(k.tag); !present {
				_ = queryDS.Add(dataelem.NewDataElement(k.tag, k.vr, nil))
			}
		}
	}

	if queryDS.Length() == 0 {
		return fmt.Errorf("the query is empty; pass -key GGGG,EEEE to name an attribute to " +
			"return, or drop -sop-class to query a patient hierarchy model")
	}
	viewModel, _ := firstAccepted(scu.Association(), findClasses...)
	if err := c.view.name(scu.Association(), viewModel, true, queryDS); err != nil {
		return err
	}

	if c.worklist {
		fmt.Printf("Querying %s (Modality Worklist)\n", address)
	} else if c.sopClass != "" {
		fmt.Printf("Querying %s (SOP class: %s)\n", address, c.sopClass)
	} else {
		fmt.Printf("Querying %s (level: %s)\n", address, c.level)
	}

	var results <-chan *network.CFindResult
	if c.sopClass != "" {
		results, err = scu.FindWithSOPClass(ctx, c.sopClass, queryDS)
	} else {
		results, err = scu.Find(ctx, queryDS)
	}
	if err != nil {
		return fmt.Errorf("C-FIND failed: %w", err)
	}

	count := 0
	for result := range results {
		if result.Err != nil {
			return fmt.Errorf("query error: %w", result.Err)
		}
		count++
		fmt.Printf("\n--- Result %d ---\n", count)
		if result.DataSet != nil {
			printDataSet(os.Stdout, result.DataSet, "  ")
		}
	}

	fmt.Printf("\nFound %d result(s)\n", count)
	return nil
}

// isPatientHierarchyModel reports whether a query model organizes its objects
// under a patient, and so uses QueryRetrieveLevel and the patient keys.
//
// The three query/retrieve roots do. The non-patient object models and Relevant
// Patient Information Query do not: they have a single level, so a
// QueryRetrieveLevel in the identifier is meaningless and the patient keys name
// attributes their objects do not carry. Modality Worklist is never asked: it
// has patients and no levels, and keys of its own (worklistIdentifier).
func isPatientHierarchyModel(sopClassUID string) bool {
	switch sopClassUID {
	case network.PatientRootQueryRetrieveFind,
		network.StudyRootQueryRetrieveFind,
		network.PatientStudyOnlyQueryRetrieveFind:
		return true
	default:
		return false
	}
}

// levelUniqueKeys returns the unique keys below the study that a query at
// level asks for: Series Instance UID at SERIES level, and that and SOP
// Instance UID at IMAGE level. PATIENT and STUDY level need none beyond the
// keys always sent.
func levelUniqueKeys(level string) []worklistKey {
	seriesKey := worklistKey{tag: tag.New(0x0020, 0x000E), vr: dataelem.UI}
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "SERIES":
		return []worklistKey{seriesKey}
	case "IMAGE":
		return []worklistKey{seriesKey, {tag: tag.New(0x0008, 0x0018), vr: dataelem.UI}}
	default:
		return nil
	}
}

// parseQueryKey parses a -key value of the form GGGG,EEEE[=value].
func parseQueryKey(spec string) (tag.Tag, string, error) {
	tagPart, value, _ := strings.Cut(spec, "=")

	group, element, found := strings.Cut(strings.TrimSpace(tagPart), ",")
	if !found {
		return 0, "", fmt.Errorf("invalid -key %q, want GGGG,EEEE[=value]", spec)
	}

	g, err := strconv.ParseUint(strings.TrimSpace(group), 16, 16)
	if err != nil {
		return 0, "", fmt.Errorf("invalid group in -key %q: %w", spec, err)
	}
	e, err := strconv.ParseUint(strings.TrimSpace(element), 16, 16)
	if err != nil {
		return 0, "", fmt.Errorf("invalid element in -key %q: %w", spec, err)
	}

	return tag.New(uint16(g), uint16(e)), value, nil
}
