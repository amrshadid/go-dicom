package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/fileutil"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/network"
)

// StoreSCPCommand implements the storescp CLI command.
type StoreSCPCommand struct {
	tls       tlsFlags
	events    eventsFlag
	access    accessFlags
	accept    acceptUnknownFlags
	aeTitles  aeTitlesFlag
	port      int
	bind      string
	outputDir string
}

func (c *StoreSCPCommand) Name() string        { return "storescp" }
func (c *StoreSCPCommand) Description() string { return "DICOM Store SCP (receive files)" }

func (c *StoreSCPCommand) AddFlags(fs *flag.FlagSet) {
	addServerTLSFlags(fs, &c.tls)
	c.events.add(fs)
	c.access.add(fs)
	c.accept.add(fs)
	c.aeTitles = newAETitles("STORESCP")
	c.aeTitles.add(fs)
	fs.IntVar(&c.port, "port", 11112, "Listen port")
	addBindFlag(fs, &c.bind)
	fs.StringVar(&c.outputDir, "output", ".", "Output directory for received files")
}

func (c *StoreSCPCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("storescp", flag.ExitOnError)
	c.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	tlsCfg, err := c.tls.config()
	if err != nil {
		return err
	}
	events, closeEvents, err := c.events.open()
	if err != nil {
		return err
	}
	defer closeEvents()

	// Ensure output directory exists
	if err := os.MkdirAll(c.outputDir, 0755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	cfg := network.SCPConfig{
		TLS:         tlsCfg,
		Events:      events,
		AETitle:     c.aeTitles.primary(),
		AETitles:    c.aeTitles.others(),
		Port:        c.port,
		BindAddress: bindHost(c.bind),
	}
	c.accept.apply(&cfg)
	if err := c.access.apply(&cfg); err != nil {
		return err
	}
	scp := network.NewSCP(cfg)

	// Accept compressed pixel data as well as the four uncompressed syntaxes the
	// library proposes by default.
	//
	// A storage SCP's job is to keep what it is sent, and it does not have to
	// decode an instance to store it — CONFORMANCE.md §8.2 makes that point about
	// archives and routers. Refusing every compressed syntax meant a modality
	// storing JPEG-LS or JPEG 2000 natively, which is most modern equipment, could
	// not store here at all.
	//
	// The library default stays as it is, matching pynetdicom. This is a decision
	// about a server whose purpose is known, not about the default for every caller.
	scp.SetSupportedTransferSyntaxes(network.AllTransferSyntaxes())

	handler := &receivedFiles{dir: c.outputDir, events: &c.events}
	scp.SetHandler(handler)

	ctx, cancel := scpShutdownContext(scp)
	defer cancel()

	fmt.Printf("Starting DICOM Store SCP\n")
	fmt.Printf("  AE Title: %s\n", c.aeTitles.describe())
	fmt.Printf("  Port:     %d\n", c.port)
	printBind("Address:  ", c.bind)
	fmt.Printf("  Output:   %s\n", c.outputDir)
	c.access.print(10)
	if accepted := c.accept.describe(); accepted != "" {
		fmt.Printf("  Accept:   %s\n", accepted)
	}
	fmt.Println("Listening for associations... (Ctrl+C to stop)")

	if err := scp.ListenAndServe(ctx); err != nil && ctx.Err() == nil {
		return err
	}

	fmt.Printf("Received %d file(s)\n", handler.received.Load())
	return nil
}

// receivedFiles is storescp's handler: each C-STORE is written to a file in
// dir as the bytes the peer sent, after File Meta Information made from the
// command (network.WriteCStoreFile), in the transfer syntax it arrived in.
// Nothing is decoded, so an instance is kept as it was sent whatever its
// class or syntax, and memory does not grow with its size. A file appears
// whole or not at all.
type receivedFiles struct {
	network.BaseHandler
	dir      string
	events   *eventsFlag
	received atomic.Int64
}

// HandleCStoreStream writes one instance to dir, named by its SOP Instance
// UID.
func (h *receivedFiles) HandleCStoreStream(ctx context.Context, req *network.CStoreRequest, transferSyntax string,
	data io.Reader) (*network.CStoreResponse, error) {
	response := &network.CStoreResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		AffectedSOPInstance:  req.AffectedSOPInstance,
		Status:               network.StatusSuccess,
	}
	// The UID comes from the peer, so it decides the filename. Validate it
	// before it becomes a path: joining it unchecked let a UID of
	// "../../etc/cron.d/pwn" write outside the output directory.
	filename, err := fileutil.InstanceFilePath(h.dir, req.AffectedSOPInstance)
	if err != nil {
		fmt.Printf("Refused an instance from the peer: %v\n", err)
		response.Status = network.StatusInvalidObjectInstance
		return response, nil
	}
	err = writeReceivedFile(ctx, filename, req, transferSyntax, data)
	switch {
	case err == nil:
	case errors.Is(err, io.ErrUnexpectedEOF):
		// The data set did not arrive whole: the association is over.
		fmt.Printf("Error receiving %s: %v\n", req.AffectedSOPInstance, err)
		return nil, err
	default:
		fmt.Printf("Error writing %s: %v\n", filename, err)
		response.Status = network.StatusUnableToProcess
		if errors.Is(err, network.ErrInvalidSOPInstanceUID) {
			response.Status = network.StatusInvalidObjectInstance
		}
		return response, nil
	}
	h.received.Add(1)
	fmt.Printf("Received: %s (SOP Class: %s) -> %s\n", req.AffectedSOPInstance, req.AffectedSOPClass, filename)
	h.events.stored(ctx, req.AffectedSOPClass, req.AffectedSOPInstance, filename)
	return response, nil
}

// writeReceivedFile writes an instance received by C-STORE to filename as
// the bytes the peer sent, after File Meta Information made from the command
// (network.WriteCStoreFile), in the transfer syntax it arrived in. Nothing is
// decoded, so it is kept as sent whatever its class or syntax, and the file
// appears whole or not at all. storescp and getscu both write this way.
func writeReceivedFile(ctx context.Context, filename string, req *network.CStoreRequest, transferSyntax string,
	data io.Reader) error {
	return atomicfile.Write(ctx, filename, "."+filepath.Base(filename)+".*.tmp", 0o600, func(f *os.File) error {
		_, err := network.WriteCStoreFile(ctx, f, req, transferSyntax, data)
		return err
	})
}

// writeDICOMFile writes a data set received from a peer to a DICOM Part 10
// file, through filewriter.WriteFile: whole or not at all, so a reader of
// the output directory never meets half an instance. What the data set
// was received as is kept where it can be (WriteOptions.Preserve).
func writeDICOMFile(filename, sopClassUID, sopInstanceUID string, ds *dataset.Dataset) error {
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    sopClassUID,
		MediaStorageSOPInstanceUID: sopInstanceUID,
		TransferSyntaxUID:          filewriter.StorageTransferSyntax(ds),
		ImplementationClassUID:     network.DefaultImplementationClassUID,
		ImplementationVersionName:  network.DefaultImplementationVersionName,
	}
	if err := filewriter.WriteFile(fileContext(), filename, meta, ds, filewriter.WriteOptions{Preserve: true}); err != nil {
		return fmt.Errorf("write DICOM: %w", err)
	}
	return nil
}
