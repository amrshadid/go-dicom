package cli

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// StoreSCUCommand implements the storescu CLI command.
type StoreSCUCommand struct {
	tls          tlsFlags
	identity     identityFlags
	events       eventsFlag
	tlsConfig    *network.TLSConfig
	userIdentity *network.UserIdentityNegotiation
	// eventLog is where each association reports, nil with no -events.
	eventLog  *network.EventManager
	callingAE string
	calledAE  string
	timeout   int
	// jpegQuality is the quality to send 8-bit images as JPEG Baseline at,
	// or 0 to send nothing that way.
	jpegQuality int

	// -syntax and the parameters of a lossy one, as compress takes them.
	syntax  string
	quality int
	near    int
	ratio   float64
	psnr    float64
	dist    float64
	chroma  string
	// target is -syntax read, nil without it.
	target *storeTarget
}

func (c *StoreSCUCommand) Name() string        { return "storescu" }
func (c *StoreSCUCommand) Description() string { return "DICOM Store SCU (send files)" }

func (c *StoreSCUCommand) AddFlags(fs *flag.FlagSet) {
	addClientTLSFlags(fs, &c.tls)
	c.identity.add(fs)
	c.events.add(fs)
	fs.StringVar(&c.callingAE, "aet", "STORESCU", "Calling AE title")
	fs.StringVar(&c.calledAE, "aec", "ANY-SCP", "Called AE title: the peer's own AE title. "+
		"Many servers, go-dicom's among them, refuse any other, ANY-SCP included")
	fs.IntVar(&c.timeout, "timeout", 60, "Connection timeout in seconds")
	fs.IntVar(&c.jpegQuality, "jpeg-quality", 0,
		"Send uncompressed 8-bit images as JPEG Baseline at this quality, 1 to 100, when the peer accepts it. Lossy; the SOP Instance UID is kept")
	fs.StringVar(&c.syntax, "syntax", "",
		"Send images in this transfer syntax when the peer accepts it: a name compress -syntax takes ("+targetNames()+
			"), "+nativeTargetNames+", or a UID. Others go as they are")
	fs.IntVar(&c.quality, "quality", 0, "With -syntax jpeg or jpeg-extended, which are lossy: quality from 1 to 100")
	fs.IntVar(&c.near, "near", 0, "With -syntax jpeg-ls-near: the error allowed on each sample, 0 to 255 (0 is lossless)")
	fs.Float64Var(&c.ratio, "ratio", 0, "With -syntax jpeg2000-lossy or htj2k-lossy: the compression ratio to meet, such as 10")
	fs.Float64Var(&c.psnr, "psnr", 0, "With -syntax jpeg2000-lossy or htj2k-lossy: the PSNR to meet, in decibels, such as 45")
	fs.Float64Var(&c.dist, "distance", 0, "With -syntax jpeg-xl-lossy: how much may be lost, 0 to 25 (below 0.5 is lossless)")
	fs.StringVar(&c.chroma, "chroma", "", "With -syntax jpeg: 422 halves color resolution across (YBR_FULL_422); 444, the default, keeps it")
}

func (c *StoreSCUCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("storescu", flag.ExitOnError)
	c.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	tlsCfg, err := c.tls.config()
	if err != nil {
		return err
	}
	if c.userIdentity, err = c.identity.negotiation(); err != nil {
		return err
	}
	events, closeEvents, err := c.events.open()
	if err != nil {
		return err
	}
	defer closeEvents()
	c.eventLog = events
	c.tlsConfig = tlsCfg

	if c.jpegQuality < 0 || c.jpegQuality > 100 {
		return fmt.Errorf("-jpeg-quality runs from 1 to 100, got %d", c.jpegQuality)
	}
	if c.target, err = c.readTarget(fs); err != nil {
		return err
	}

	if fs.NArg() < 2 {
		return fmt.Errorf("usage: storescu [options] host:port file-or-directory [...] (a directory is walked)")
	}

	address := fs.Arg(0)
	files := fs.Args()[1:]

	sent, failed := 0, 0

	// Each file's SOP class and syntax decide what is proposed, so read the
	// headers first. A file that cannot be read is reported and counted, and
	// the rest still go.
	var readable []storeFile
	for _, path := range files {
		// A directory is walked, as stow walks one: its DICOM files are
		// sent and anything else in it is passed over.
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			found, err := storeFilesUnder(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", path, err)
				failed++
			}
			if len(found) == 0 && err == nil {
				fmt.Fprintf(os.Stderr, "No DICOM files in %s\n", path)
			}
			readable = append(readable, found...)
			continue
		}
		sf, err := scanForStore(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", path, err)
			failed++
			continue
		}
		readable = append(readable, sf)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.timeout)*time.Second)
	defer cancel()

	batches := planStoreBatches(readable, c.jpegQuality > 0)
	if c.target != nil {
		batches = planStoreOffer(readable, c.target.uid, func(f storeFile) bool { return f.syntax != c.target.uid })
	}
	for _, batch := range batches {
		s, f := c.sendBatch(ctx, address, batch)
		sent += s
		failed += f
	}

	fmt.Printf("\nResults: %d sent, %d failed\n", sent, failed)
	if failed > 0 {
		return fmt.Errorf("%d file(s) failed to send", failed)
	}
	return nil
}

// sendBatch sends one batch of files over its own association.
func (c *StoreSCUCommand) sendBatch(ctx context.Context, address string, batch storeBatch) (sent, failed int) {
	scu := network.NewSCU(network.SCUConfig{
		ExtendedNegotiation: extendedNegotiation(c.userIdentity),
		TLS:                 c.tlsConfig,
		Events:              c.eventLog,
		CallingAE:           c.callingAE,
		CalledAE:            c.calledAE,
		Address:             address,
		Network: network.NetworkConfig{
			NetworkTimeout: time.Duration(c.timeout) * time.Second,
		},
	})

	fmt.Printf("Requesting Association with %s (AE: %s)\n", address, c.calledAE)
	if err := scu.Associate(ctx, batch.contexts); err != nil {
		fmt.Fprintf(os.Stderr, "Association failed: %v\n", err)
		return 0, len(batch.files)
	}
	if err := checkIdentityResponse(c.userIdentity, scu); err != nil {
		_ = scu.Abort(ctx)
		fmt.Fprintf(os.Stderr, "Association failed: %v\n", err)
		return 0, len(batch.files)
	}
	defer func() { _ = scu.Release(ctx) }()
	fmt.Println("Association accepted")

	for _, sf := range batch.files {
		f, err := os.Open(sf.path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error opening %s: %v\n", sf.path, err)
			failed++
			continue
		}
		dicomFile, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
		_ = f.Close()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", sf.path, err)
			failed++
			continue
		}

		// GetDataset materializes nested sequences as child datasets; building
		// one by hand from DataElements drops them, because a sequence element
		// carries its content in Items rather than Value.
		ds := dicomFile.GetDataset()
		fmt.Printf("Sending: %s\n", sf.path)
		if c.jpegQuality > 0 && isNativeSyntax(sf.syntax) {
			c.compressForPeer(scu, ds, sf)
		}
		if c.target != nil && sf.syntax != c.target.uid {
			ds = c.target.convertForPeer(scu, ds, sf)
		}
		resp, err := scu.StoreWithResponse(ctx, ds)
		if err != nil {
			fmt.Fprintf(os.Stderr, "C-STORE failed for %s: %v\n", sf.path, err)
			failed++
			continue
		}
		sent++
		if network.IsWarning(resp.Status) {
			// A warning stored the instance with a deviation the peer names
			// (PS3.4 B.2.3): counted as sent, and said.
			fmt.Printf("  Stored with a warning: %s\n", network.FormatStatus(resp.Status))
			if resp.Detail.ErrorComment != "" {
				fmt.Printf("  The peer said: %s\n", resp.Detail.ErrorComment)
			}
			continue
		}
		fmt.Printf("  Stored successfully\n")
	}
	return sent, failed
}

// compressForPeer makes ds a JPEG Baseline image when the peer accepted that
// syntax for its class, and says what it did. Store then sends it on that
// context, since a data set goes out on the context of its own syntax first.
//
// The choice is made here and not left to the association: offered beside
// the uncompressed syntaxes in one context, which of them is used would be
// the peer's to pick.
func (c *StoreSCUCommand) compressForPeer(scu *network.SCU, ds *dataset.Dataset, sf storeFile) {
	if _, hasPixels := ds.Get(tag.New(0x7FE0, 0x0010)); !hasPixels {
		return
	}
	accepted := false
	if assoc := scu.Association(); assoc != nil {
		for _, pc := range assoc.AcceptedContexts() {
			if pc.AbstractSyntax == sf.sopClass && pc.TransferSyntax == network.JPEGBaselineUID {
				accepted = true
			}
		}
	}
	if !accepted {
		fmt.Println("  The peer does not accept JPEG Baseline for it; sending it as it is")
		return
	}
	// On an error the data set is unchanged.
	if err := ds.CompressJPEGBaselineInPlace(c.jpegQuality); err != nil {
		fmt.Printf("  Not sent as JPEG Baseline, as it is instead: %v\n", err)
		return
	}
	fmt.Printf("  As JPEG Baseline, quality %d\n", c.jpegQuality)
}

// isNativeSyntax reports whether a transfer syntax holds pixel data
// uncompressed.
func isNativeSyntax(uid string) bool {
	switch uid {
	case network.ImplicitVRLittleEndianUID, network.ExplicitVRLittleEndianUID,
		network.ExplicitVRBigEndianUID, network.DeflatedExplicitVRLittleEndianUID:
		return true
	}
	return false
}

// storeFile is what the proposal needs to know about a file before sending it.
type storeFile struct {
	path, sopClass, syntax string
}

// storeFilesUnder walks a directory and returns its DICOM files, in the
// subdirectories too, in lexical order. A file that is not DICOM, and a
// DICOMDIR, which indexes the media it is on and is no instance, are passed
// over, as dicomFilesUnder passes them over for stow.
func storeFilesUnder(dir string) ([]storeFile, error) {
	var files []storeFile
	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		if sf, err := scanForStore(p); err == nil && sf.sopClass != mediaStorageDirectory {
			files = append(files, sf)
		}
		return nil
	})
	return files, err
}

// scanForStore reads a file's SOP class and transfer syntax, as
// network.ContextOfFile reads them: from the meta header, or from the data
// set of a file without one.
func scanForStore(path string) (storeFile, error) {
	c, err := network.ContextOfFile(path)
	if err != nil {
		return storeFile{}, err
	}
	return storeFile{path, c.SOPClassUID, c.TransferSyntaxUID}, nil
}

// maxContexts is how many presentation contexts one association can carry: IDs
// are odd numbers from 1 to 255 (PS3.8 9.3.2.2).
const maxContexts = 128

// storeBatch is the files sent over one association and what it proposes.
type storeBatch struct {
	contexts []network.PresentationContextItem
	files    []storeFile
}

// planStoreBatches proposes what the files hold, and nothing else.
//
// storescu used to propose the library's default set, whatever it was sending.
// That set is short, so an RT Dose, RT Plan, Structured Report or ECG failed
// with "not among the presentation contexts proposed" against an SCP that
// supports them. Widening the default is not the answer: an association carries
// at most 128 contexts, and there are more storage classes than that. dcmtk
// and pynetdicom read the files first and propose what they contain, and so
// does this.
//
// One context per SOP class and syntax, offering the file's own syntax and the
// two uncompressed Little Endian ones, so an SCP that will not take the
// compressed form can still take the instance decoded: the contexts of
// network.ContextsForFiles. A class held in two syntaxes gets two contexts, and
// SCU.Store sends each file on the one matching it. More than 128 contexts are
// split over several associations, with a warning.
//
// With jpeg, each class held uncompressed also gets a context offering JPEG
// Baseline alone, so that whether the peer takes it is known before a file
// is compressed for it.
func planStoreBatches(files []storeFile, jpeg bool) []storeBatch {
	if !jpeg {
		return planStoreOffer(files, "", nil)
	}
	return planStoreOffer(files, network.JPEGBaselineUID, func(f storeFile) bool { return isNativeSyntax(f.syntax) })
}

// planStoreOffer is planStoreBatches with offer, when not empty, proposed
// alone in a context of its own for the class of each file offerFor
// chooses: JPEG Baseline for -jpeg-quality, the -syntax target for -syntax.
func planStoreOffer(files []storeFile, offer string, offerFor func(storeFile) bool) []storeBatch {
	type key struct{ class, syntax string }
	var keys []key
	byKey := map[key][]storeFile{}
	for _, f := range files {
		k := key{f.sopClass, f.syntax}
		if _, seen := byKey[k]; !seen {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], f)
		if jk := (key{f.sopClass, offer}); offer != "" && offerFor(f) {
			if _, seen := byKey[jk]; !seen {
				keys = append(keys, jk)
				byKey[jk] = nil
			}
		}
	}

	var batches []storeBatch
	if len(keys) > maxContexts {
		fmt.Fprintf(os.Stderr, "Warning: the files need %d presentation contexts and an association carries %d; "+
			"sending them over %d associations\n", len(keys), maxContexts, (len(keys)+maxContexts-1)/maxContexts)
	}
	for start := 0; start < len(keys); start += maxContexts {
		end := min(start+maxContexts, len(keys))
		var batch storeBatch
		for _, k := range keys[start:end] {
			batch.files = append(batch.files, byKey[k]...)
		}
		if offer == "" {
			// Exactly what the files hold, as the library proposes it.
			paths := make([]string, len(batch.files))
			for i, f := range batch.files {
				paths[i] = f.path
			}
			contexts, err := network.ContextsForFiles(paths, network.ExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID)
			if err == nil {
				batch.contexts = contexts
				batches = append(batches, batch)
				continue
			}
			// A file changed since it was read: proposed from what was read.
		}
		batch.contexts = nil
		for i, k := range keys[start:end] {
			syntaxes := []string{k.syntax}
			// A context with no file of its own is the offer, alone.
			for _, s := range []string{network.ExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID} {
				if s != k.syntax && (len(byKey[k]) > 0 || offer == "") {
					syntaxes = append(syntaxes, s)
				}
			}
			batch.contexts = append(batch.contexts, network.PresentationContextItem{
				ID:               byte(2*i + 1),
				AbstractSyntax:   k.class,
				TransferSyntaxes: syntaxes,
			})
		}
		batches = append(batches, batch)
	}
	return batches
}
