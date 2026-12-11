package cli

import (
	"bytes"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// AnonymizeCommand de-identifies DICOM files with the PS3.15 Annex E profiles.
type AnonymizeCommand struct {
	profile       string
	uidMap        string
	seedUIDMap    string
	uids          string
	keyFile       string
	pseudonymize  string
	dateShift     string
	dateFixed     string
	weekday       bool
	redact        redaction
	keepJPEGText  bool
	requireClean  bool
	detect        bool
	allowBurnedIn bool
	cleanText     string
	choices       string
	explain       bool
	encryptFor    stringList
	keyTransport  string
	cipher        string
	overlay       overlayRedaction
	help          bool

	// stderr is where warnings go; nil is the standard error.
	stderr io.Writer
}

// anonymizeProfiles names the option each -profile value applies on top of the
// Basic Profile.
var anonymizeProfiles = map[string]anonymize.Profile{
	"basic":                          anonymize.BasicProfile,
	"clean-descriptors":              anonymize.CleanDescriptorsProfile,
	"clean-graphics":                 anonymize.CleanGraphicsProfile,
	"clean-structured-content":       anonymize.CleanStructuredContentProfile,
	"retain-dates":                   anonymize.RetainLongFullDatesProfile,
	"retain-patient-characteristics": anonymize.RetainPatientCharsProfile,
	"retain-device-identity":         anonymize.RetainDeviceIdentProfile,
	"retain-uids":                    anonymize.RetainUIDsProfile,
	"retain-safe-private":            anonymize.RetainSafePrivateProfile,
	"retain-institution-identity":    anonymize.RetainInstitutionIdentityProfile,
	"retain-dates-full":              anonymize.RetainLongFullDatesProfile,
	"retain-dates-modified":          anonymize.RetainLongModifiedDatesProfile,
}

// anonymizeOptions reads -profile: one name, or several separated by commas,
// each adding its option to those of the others. The two date options are
// mutually exclusive (PS3.15 E.3.6), and a list naming both is refused:
// letting the last one win would decide, unseen, whether the output keeps
// the real dates.
func anonymizeOptions(list string) (anonymize.Options, error) {
	var o anonymize.Options
	dateName := ""
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		p, ok := anonymizeProfiles[name]
		if !ok {
			return o, fmt.Errorf("unknown profile %q; the profiles are %s", name, profileNames())
		}
		one := p.Options()
		if one.Dates != anonymize.DatesBasic {
			if o.Dates != anonymize.DatesBasic && o.Dates != one.Dates {
				return o, fmt.Errorf("-profile names two date options, %s and %s: they cannot be combined", dateName, name)
			}
			o.Dates, dateName = one.Dates, name
		}
		o.RetainSafePrivate = o.RetainSafePrivate || one.RetainSafePrivate
		o.RetainUIDs = o.RetainUIDs || one.RetainUIDs
		o.RetainDeviceIdentity = o.RetainDeviceIdentity || one.RetainDeviceIdentity
		o.RetainInstitutionIdentity = o.RetainInstitutionIdentity || one.RetainInstitutionIdentity
		o.RetainPatientCharacteristics = o.RetainPatientCharacteristics || one.RetainPatientCharacteristics
		o.CleanDescriptors = o.CleanDescriptors || one.CleanDescriptors
		o.CleanStructuredContent = o.CleanStructuredContent || one.CleanStructuredContent
		o.CleanGraphics = o.CleanGraphics || one.CleanGraphics
	}
	return o, nil
}

func profileNames() string {
	names := make([]string, 0, len(anonymizeProfiles))
	for name := range anonymizeProfiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// Name returns the command name.
func (ac *AnonymizeCommand) Name() string {
	return "anonymize"
}

// Description returns the command description.
func (ac *AnonymizeCommand) Description() string {
	return "De-identify a DICOM file or directory (PS3.15 Annex E)"
}

// AddFlags adds command flags to the flag set.
func (ac *AnonymizeCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&ac.help, "h", false, "Show help for this command")
	fs.BoolVar(&ac.help, "help", false, "Show help for this command")
	fs.StringVar(&ac.profile, "profile", "basic", "Profile: "+profileNames())
	fs.StringVar(&ac.uidMap, "uid-map", "", "Write the original-to-new UID mapping to this file as JSON")
	fs.StringVar(&ac.seedUIDMap, "seed-uid-map", "", "Start from the UID mapping in this file, as -uid-map writes it")
	fs.StringVar(&ac.uids, "uids", "random", "New UIDs: random (kept in a map for the run) or keyed (derived from -key-file)")
	fs.StringVar(&ac.keyFile, "key-file", "", "The secret key for -uids keyed, -pseudonymize, the keyed date shift and the AE titles of retain-device-identity: at least 16 bytes, raw or as hex")
	fs.StringVar(&ac.pseudonymize, "pseudonymize", "", "Write keyed pseudonyms for id, name, accession, study-id (a list; needs -key-file)")
	fs.StringVar(&ac.dateShift, "date-shift", "", "With retain-dates-modified and -key-file: the range of days, min:max, a patient's shift is taken from (default -3650:-365)")
	fs.StringVar(&ac.dateFixed, "date-shift-fixed", "", "With retain-dates-modified: move every date by this many days, not by a keyed shift")
	fs.BoolVar(&ac.weekday, "preserve-weekday", false, "With retain-dates-modified and -key-file: shift by whole weeks, keeping the day of the week")
	fs.Var(&ac.redact, "redact", "Fill the rectangle x,y,width,height with black in every frame (repeatable), or auto for what a detector finds")
	fs.BoolVar(&ac.keepJPEGText, "keep-jpeg-text", false, "Leave the comment and application segments of JPEG, JPEG 2000, HTJ2K and JPEG XL pixel data in the output")
	fs.BoolVar(&ac.requireClean, "require-text-clean", false, "Skip a file whose pixel data is in a syntax searched for no text (video) instead of writing it with a warning")
	fs.BoolVar(&ac.detect, "detect", false, "Print the regions in which a detector finds text in one file, and write nothing")
	fs.BoolVar(&ac.allowBurnedIn, "allow-burned-in", false, "Write images that may hold burned-in text without -redact")
	fs.StringVar(&ac.cleanText, "clean-text", "replace", "How text marked C is cleaned: replace (the whole text becomes CLEANED) or scrub (remove the identifiers the file itself names)")
	fs.StringVar(&ac.choices, "choices", "keep", "How the choice codes (X/Z, X/D, X/Z/D, Z/D, X/Z/U*) are resolved: keep (keep the attribute) or iod (for each instance's SOP class)")
	fs.BoolVar(&ac.explain, "explain", false, "Print what is done to each attribute of one file, and write nothing")
	fs.Var(&ac.encryptFor, "encrypt-for", "Keep the original of every attribute changed, encrypted for the certificates in this PEM file (repeatable); go-dicom reidentify restores them")
	fs.StringVar(&ac.keyTransport, "key-transport", "pkcs1", "With -encrypt-for: how the content key is wrapped for each recipient, pkcs1 or oaep")
	fs.StringVar(&ac.cipher, "cipher", "aes128", "With -encrypt-for: the content encryption, aes128 or aes256")
	fs.Var(&ac.overlay, "overlay-redact", "With clean-graphics: fill the rectangle in the overlay of a group, as group:x,y,width,height, group in hex (repeatable), or auto for what a detector finds")
}

// Execute runs the anonymize command.
func (ac *AnonymizeCommand) Execute(args []string) error {
	flags := flag.NewFlagSet("anonymize", flag.ContinueOnError)
	ac.AddFlags(flags)
	positional, err := ParseArgs(flags, args)
	if err != nil {
		return fmt.Errorf("anonymize: failed to parse flags: %v", err)
	}
	if ac.help {
		ac.showHelp()
		return nil
	}
	if ac.detect {
		if len(positional) != 1 {
			return fmt.Errorf("anonymize: -detect takes one file and writes nothing")
		}
		if err := printDetected(positional[0]); err != nil {
			return fmt.Errorf("anonymize: %w", err)
		}
		return nil
	}
	if ac.explain {
		if len(positional) != 1 {
			return fmt.Errorf("anonymize: -explain takes one file, or a directory whose first DICOM file it reads, and writes nothing")
		}
	} else if len(positional) != 2 {
		return fmt.Errorf("anonymize: expected an input and an output\nRun 'go-dicom anonymize -h' for usage")
	}
	if ac.keepJPEGText && ac.requireClean {
		return fmt.Errorf("anonymize: -keep-jpeg-text leaves the text in, and -require-text-clean asks for none; give one")
	}
	options, err := anonymizeOptions(ac.profile)
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	input := positional[0]
	info, err := os.Stat(input)
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	// Before anything is written: a key or map that cannot be used stops the
	// run, rather than leaving some files with UIDs the next run will not
	// give again.
	var dates anonymize.DateShifter
	if ac.explain && options.Dates == anonymize.DatesModified && ac.keyFile == "" && ac.dateFixed == "" {
		// What is done to each attribute does not depend on the shift, so
		// -explain needs none given.
		dates = anonymize.FixedDateShift(1)
	} else if dates, err = ac.dateShifter(options); err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}
	uids, uidMap, err := ac.uidMapper(ac.usesKey(options))
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	pseudonyms, err := ac.pseudonyms()
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	// One Anonymizer for the whole run: its UID mapping is what keeps the
	// instances of a study in one study once their UIDs are replaced.
	cleaner, err := ac.textCleaner()
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}
	policy, err := ac.choicePolicy()
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}
	certs, transport, cipher, err := ac.recipients()
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}
	detector, err := ac.overlayDetector(options)
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}
	anonymizer, err := anonymize.New(anonymize.Config{
		Options: options, UIDs: uids, Pseudonyms: pseudonyms, Dates: dates,
		TextCleaner: cleaner, Choices: policy,
		Recipients: certs, KeyTransport: transport, Cipher: cipher,
		OverlayDetector: detector,
	})
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	if ac.explain {
		if err := ac.explainFile(os.Stdout, anonymizer, input); err != nil {
			return fmt.Errorf("anonymize: %w", err)
		}
		return nil
	}
	output := positional[1]

	var done, skipped, failed int
	if info.IsDir() {
		done, skipped, failed, err = ac.anonymizeDirectory(anonymizer, input, output)
		if err != nil {
			return err
		}
	} else {
		// An existing directory as the output takes the file under its own name.
		if out, statErr := os.Stat(output); statErr == nil && out.IsDir() {
			output = filepath.Join(output, filepath.Base(input))
		}
		if sameFile(input, output) {
			return fmt.Errorf("anonymize: the output is the input; the original would be lost")
		}
		if err := ac.anonymizeFile(anonymizer, input, output); err != nil {
			return fmt.Errorf("anonymize: %s: %w", input, err)
		}
		done = 1
	}

	if ac.uidMap != "" {
		if err := writeUIDMap(ac.uidMap, uidMap); err != nil {
			return fmt.Errorf("anonymize: %w", err)
		}
	}

	fmt.Printf("De-identified %d file(s)", done)
	if skipped > 0 {
		fmt.Printf(", skipped %d", skipped)
	}
	fmt.Println()
	if failed > 0 {
		return fmt.Errorf("anonymize: %d file(s) failed and were not written", failed)
	}
	return nil
}

// anonymizeDirectory walks input and writes each DICOM file under output at
// the same relative path.
func (ac *AnonymizeCommand) anonymizeDirectory(anonymizer *anonymize.Anonymizer, input, output string) (done, skipped, failed int, err error) {
	return walkDICOM("anonymize", input, output, func(in, out string) error {
		return ac.anonymizeFile(anonymizer, in, out)
	})
}

// walkDICOM walks input and gives each file under it to convert, with the
// path it is to be written to under output, the same relative path. A
// skipError from convert leaves the file out and is said; any other error
// fails that file and the walk goes on. command names the command in
// messages.
func walkDICOM(command, input, output string, convert func(in, out string) error) (done, skipped, failed int, err error) {
	inAbs, err := filepath.Abs(input)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("%s: %w", command, err)
	}
	outAbs, err := filepath.Abs(output)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("%s: %w", command, err)
	}
	// Inside the input, the output would be walked as input, and at the input
	// it would replace the originals.
	if rel, relErr := filepath.Rel(inAbs, outAbs); relErr == nil && !strings.HasPrefix(rel, "..") {
		return 0, 0, 0, fmt.Errorf("%s: the output directory is the input or inside it", command)
	}

	walkErr := filepath.WalkDir(inAbs, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(inAbs, path)
		if err != nil {
			return err
		}
		var skip skipError
		switch err := convert(path, filepath.Join(outAbs, rel)); {
		case err == nil:
			done++
		case errors.As(err, &skip):
			// Not copied either: whatever it holds was not processed.
			fmt.Fprintf(os.Stderr, "skipped %s: %v\n", rel, err)
			skipped++
		default:
			fmt.Fprintf(os.Stderr, "failed %s: %v\n", rel, err)
			failed++
		}
		return nil
	})
	if walkErr != nil {
		return done, skipped, failed, fmt.Errorf("%s: %w", command, walkErr)
	}
	return done, skipped, failed, nil
}

// skipError is why a file is left out of the output without the run failing.
type skipError string

func (e skipError) Error() string { return string(e) }

const (
	errNotDICOM skipError = "not a DICOM file"
	// A DICOMDIR's records name every patient, and its offsets would not
	// survive being rewritten. It is regenerated, not de-identified.
	errDICOMDIR skipError = "a DICOMDIR is not de-identified; generate a new one over the output"
)

// mediaStorageDirectory is the SOP class of a DICOMDIR.
const mediaStorageDirectory = "1.2.840.10008.1.3.10"

// leftInFileAbove is the length above which a binary value other than Pixel
// Data stays in the input file while it is de-identified. Pixel Data stays
// there whatever its length.
const leftInFileAbove = 1 << 20

// anonymizeRead is how anonymizeFile reads its input: whole, or with the
// pixels and the binary values longer than threshold left in the file. A
// threshold of math.MaxUint32 asks for every value but the top-level Pixel
// Data, which is what encrypting the originals and reidentify need: the
// reader leaves Pixel Data in the file wherever it is, so readNestedValues
// reads what it left inside a sequence (an Icon Image Sequence's).
type anonymizeRead struct {
	whole     bool
	threshold uint32
}

// anonymizeFile reads input, de-identifies it and writes it to output.
//
// The pixels are not read (#331): Pixel Data, and any binary value over a
// megabyte, stays in the input file and is copied from there into the output
// as it is written, so memory follows the attributes and not the image. The
// output is the same, byte for byte, as when the file is read whole: the
// values left behind are ones the profiles keep or remove whole, never read
// or replace, and an element the anonymizer removes or replaces takes its
// reference with it.
//
// That holds when the pixels are redacted. The regions are filled, and a
// compressed image decoded to fill them, as the output is written, a frame
// at a time, and what a detector is asked about is read from the file the
// same way: memory is a frame, not the image.
func (ac *AnonymizeCommand) anonymizeFile(anonymizer *anonymize.Anonymizer, input, output string) error {
	return ac.anonymizeFileAs(anonymizer, input, output,
		anonymizeRead{threshold: ac.leftInFile()})
}

// anonymizeFileAs is anonymizeFile, reading as read says.
func (ac *AnonymizeCommand) anonymizeFileAs(anonymizer *anonymize.Anonymizer, input, output string, read anonymizeRead) error {
	in, err := os.Open(input)
	if err != nil {
		return err
	}
	// Open until the output is written: the values left in it are copied
	// from it then.
	defer in.Close()

	df, ds, source, err := readForAnonymizing(in, read)
	if err != nil {
		return errNotDICOM
	}

	// A file with no preamble is read as a bare data set, and so is anything
	// else that happens to parse. Without a SOP Class and Instance UID it is
	// not an instance.
	sopClass := ds.TextOrEmpty(tag.New(0x0008, 0x0016))
	if sopClass == "" && df.FileMetaInfo != nil {
		sopClass = df.FileMetaInfo.MediaStorageSOPClassUID
	}
	if sopClass == "" || ds.TextOrEmpty(tag.New(0x0008, 0x0018)) == "" {
		if sopClass == mediaStorageDirectory {
			return errDICOMDIR
		}
		return errNotDICOM
	}

	// The pixels before the attributes: an image that cannot be cleaned, or
	// that may hold text nobody has answered for, is not written at all.
	if _, hasPixels := ds.Get(tag.New(0x7FE0, 0x0010)); hasPixels {
		switch {
		case ac.redact.asked():
			// What is filled is native whichever way the file was read: left
			// in the file, the pixels are decoded a frame at a time as they
			// are written, so read whole they are decoded here too, where
			// CleanPixelData and RedactDetectedText would keep a lossless
			// syntax. The same file then gives the same output however it
			// was read.
			if source == nil && len(ac.redact.regions) > 0 {
				if err := ds.DecompressInPlace(); err != nil {
					return err
				}
			}
			if len(ac.redact.regions) > 0 {
				if err := anonymizer.CleanPixelData(ds, ac.redact.regions...); err != nil {
					return err
				}
			}
			if ac.redact.auto {
				// The detector's regions, filled and recorded as its own:
				// nothing here says the image is now clean.
				var regions []dataset.PixelRegion
				var err error
				if source != nil {
					// The frames are read through the source the values are
					// copied from: the file, or for a deflated data set the
					// inflating source, whose offsets are the ones the reader
					// recorded.
					var frames *filereader.FrameReader
					if frames, err = df.FrameReader(source); err == nil {
						regions, err = anonymizer.RedactDetectedTextFrom(ds, frames, nil)
					}
				} else {
					regions, err = anonymizer.RedactDetectedText(ds, nil)
					if err == nil && len(regions) > 0 {
						err = ds.DecompressInPlace()
					}
				}
				if err != nil {
					return implausibleHint(err)
				}
				fmt.Printf("  %s: %d region(s) detected and filled\n", filepath.Base(input), len(regions))
			}
		case !ac.allowBurnedIn:
			if risk, reason := anonymize.BurnedInRisk(ds); risk {
				return fmt.Errorf("it may hold text burned into the pixels: %s. "+
					"Give -redact x,y,width,height for where the text is, -redact auto "+
					"to fill what a detector finds, or -allow-burned-in if there is none", reason)
			}
		}
	}

	if !ac.keepJPEGText {
		if err := ac.removeJPEGText(ds, df, source, input); err != nil {
			return err
		}
	}

	if err := ac.cleanOverlays(anonymizer, ds); err != nil {
		return err
	}
	if err := anonymizer.Anonymize(ds); err != nil {
		return err
	}

	return writeLikeInput(output, df, ds, source, sopClass)
}

// writeLikeInput writes ds, read from df, to output as the file it was: in
// the syntax it was read in, its values as they were where they are not
// changed. The anonymize and reidentify commands both write this way.
func writeLikeInput(output string, df *filereader.DICOMFile, ds *dataset.Dataset, source io.ReaderAt, sopClass string) error {
	// The data set's own UID, not the meta's old one: the two differ in some
	// source files, and the file meta has to name the instance it holds.
	instance := ds.TextOrEmpty(tag.New(0x0008, 0x0018))

	// The syntax the file was read in. Encapsulated pixel data must keep it,
	// and nothing else needs to change, unless redacting decompressed the
	// image, which is then native and written so.
	syntax := ""
	if df.FileMetaInfo != nil {
		syntax = df.FileMetaInfo.TransferSyntaxUID
	}
	if syntax == "" || compress.IsEncapsulated(syntax) != compress.IsEncapsulated(ds.TransferSyntaxUID()) {
		syntax = filewriter.StorageTransferSyntax(ds)
	}

	// The meta every command starts from, less what says where the file
	// came from: the AE titles name the nodes it passed through and Private
	// Information is anyone's to fill, which a de-identified file does not
	// carry (FileMetaInfo.StripOrigin). reidentify writes through here too,
	// and the file it restores was a de-identified one.
	meta := filewriter.MetaForDataset(df, ds)
	meta.StripOrigin()
	meta.MediaStorageSOPClassUID, meta.MediaStorageSOPInstanceUID, meta.TransferSyntaxUID = sopClass, instance, syntax

	// writeDICOMInstance, as the other commands write: a partial file
	// would pass for a de-identified one, and none is left.
	return writeDICOMInstance(output, meta, ds,
		filewriter.WriteOptions{Source: source, SourceBigEndian: !df.IsLittleEndian, Preserve: true})
}

// removeJPEGText takes the comment and application segments of JPEG, the COM
// segments of JPEG 2000 and HTJ2K, and the metadata boxes of JPEG XL out of
// the pixel data, without decoding it, as the pixel data is read: from the
// file when the data set does not hold it. Pixel data in a syntax whose
// segments are not searched (video) is said so on the standard error, and
// written; with -require-text-clean the file is skipped instead.
func (ac *AnonymizeCommand) removeJPEGText(ds *dataset.Dataset, df *filereader.DICOMFile, source io.ReaderAt, input string) error {
	var err error
	if source != nil {
		var frames *filereader.FrameReader
		if frames, err = df.FrameReader(source); err == nil {
			_, err = anonymize.RemoveJPEGTextFrom(ds, frames)
		} else {
			// No frames to read one at a time: video, which is not
			// searched, a data set with no pixel bytes to search, or pixel
			// data that is not encapsulated. Ask for the answer that says
			// which, not the reader's refusal.
			_, err = anonymize.RemoveJPEGText(ds)
		}
	} else {
		_, err = anonymize.RemoveJPEGText(ds)
	}
	if !errors.Is(err, anonymize.ErrJPEGSegmentsNotSearched) {
		return err
	}
	if ac.requireClean {
		return skipError(fmt.Sprintf("%v; -require-text-clean skips it", err))
	}
	fmt.Fprintf(os.Stderr, "warning: %s: %v; written with its pixel data as it is\n", input, err)
	return nil
}

// readForAnonymizing reads the input as read asks. It returns the source the
// values left in the file are copied from, or nil when none were: the file
// itself, or for a deflated data set, whose offsets count inflated bytes, a
// source that inflates the stream as the writer asks for each value in turn
// (DICOMFile.GetDatasetWithValuesIn). A file that cannot be read the other way
// is read whole, so it fails, or not, as it always did.
func readForAnonymizing(in *os.File, read anonymizeRead) (*filereader.DICOMFile, *dataset.Dataset, io.ReaderAt, error) {
	if !read.whole {
		df, err := filereader.ReadContext(fileContext(), filebase.NewFileReader(in),
			filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: read.threshold})
		if err == nil {
			if ds, source, err := df.GetDatasetWithValuesIn(in); err == nil {
				if read.threshold == math.MaxUint32 {
					if err := readNestedValues(ds, source, df.IsLittleEndian); err != nil {
						return nil, nil, nil, err
					}
				}
				return df, ds, source, nil
			}
		}
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return nil, nil, nil, err
		}
	}
	df, err := filereader.ReadContext(fileContext(), filebase.NewFileReader(in), filereader.ReadOptions{})
	if err != nil {
		return nil, nil, nil, err
	}
	return df, df.GetDataset(), nil, nil
}

// readNestedValues reads into memory every value the reader left in the file
// inside a sequence of ds, at any depth, from source. The reader leaves Pixel
// Data in the file wherever it is, and an Icon Image Sequence item has its
// own (PS3.3 F.7): left there, encrypting the originals, which encodes them,
// refused the file. Values are held in little endian, as a data set holds
// them, so a big endian file's are reversed as the reader reverses them.
func readNestedValues(ds *dataset.Dataset, source io.ReaderAt, littleEndian bool) error {
	for _, elem := range ds.ElementsInTagOrder() {
		seq, ok := elem.GetValue().(*sequence.Sequence)
		if !ok {
			continue
		}
		for _, it := range seq.Items() {
			item, ok := it.(*dataset.Dataset)
			if !ok {
				continue
			}
			if err := readValuesIn(item, source, littleEndian); err != nil {
				return err
			}
		}
	}
	return nil
}

// readValuesIn reads into memory the values of item left in the file, and
// those of the sequences in it.
func readValuesIn(item *dataset.Dataset, source io.ReaderAt, littleEndian bool) error {
	for _, elem := range item.ElementsInTagOrder() {
		ref, ok := elem.GetValue().(dataelem.ValueInFile)
		if !ok {
			continue
		}
		value := make([]byte, ref.Length)
		if _, err := source.ReadAt(value, ref.Offset); err != nil {
			return fmt.Errorf("reading %s inside a sequence: %w", ref, err)
		}
		if !littleEndian {
			if t, _ := elem.Tag(); t.IsPixelData() {
				bits, _ := item.Uint(tag.New(0x0028, 0x0100))
				dataelem.SwapBytes(value, dataelem.PixelDataSwapWidth(elem.GetVR(), int(bits)))
			} else {
				dataelem.SwapByteOrder(elem.GetVR(), value)
			}
		}
		elem.SetValue(value)
	}
	return readNestedValues(item, source, littleEndian)
}

// sameFile reports whether two paths name one file, existing or not.
func sameFile(a, b string) bool {
	if x, err := os.Stat(a); err == nil {
		if y, err := os.Stat(b); err == nil {
			return os.SameFile(x, y)
		}
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && absA == absB
}

// writeUIDMap writes the mapping readable by its owner alone: it is the link
// from the de-identified data back to the original.
func writeUIDMap(path string, mapping *anonymize.UIDMap) error {
	var data bytes.Buffer
	if err := mapping.Save(&data); err != nil {
		return err
	}
	return atomicfile.WriteFile(path, data.Bytes(), 0o600)
}

// uidMapper returns the mapper -uids, -key-file and -seed-uid-map ask for,
// and the map it keeps, which is nil for keyed UIDs.
//
// Keyed UIDs keep no map: the key gives every UID again, so there is none
// to write with -uid-map or to start from with -seed-uid-map, and either
// flag with -uids keyed is refused rather than ignored. A -key-file without
// -uids keyed is refused too, unless something else uses it (keyUsed, from
// usesKey: -pseudonymize, the keyed date shift, retain-device-identity), so
// that nobody believes a run keyed that was not.
func (ac *AnonymizeCommand) uidMapper(keyUsed bool) (anonymize.UIDMapper, *anonymize.UIDMap, error) {
	switch ac.uids {
	case "random":
		if ac.keyFile != "" && !keyUsed {
			return nil, nil, errors.New("-key-file is used by " + keyConsumers + "; add one, or leave the key out")
		}
		m := anonymize.NewRandomUIDMap()
		if ac.seedUIDMap != "" {
			f, err := os.Open(ac.seedUIDMap)
			if err != nil {
				return nil, nil, fmt.Errorf("-seed-uid-map: %w", err)
			}
			defer f.Close()
			if err := m.Load(f); err != nil {
				return nil, nil, fmt.Errorf("-seed-uid-map %s: %w", ac.seedUIDMap, err)
			}
		}
		return m, m, nil
	case "keyed":
		if ac.keyFile == "" {
			return nil, nil, errors.New("-uids keyed derives the UIDs from a secret key: give it with -key-file")
		}
		if ac.uidMap != "" {
			return nil, nil, errors.New("-uids keyed keeps no UID map for -uid-map to write: the key gives every UID again")
		}
		if ac.seedUIDMap != "" {
			return nil, nil, errors.New("-uids keyed derives every UID from the key: -seed-uid-map cannot be used with it")
		}
		key, err := readKeyFile(ac.keyFile)
		if err != nil {
			return nil, nil, err
		}
		m, err := anonymize.NewKeyedUIDs(key)
		if err != nil {
			return nil, nil, fmt.Errorf("-key-file %s: %w", ac.keyFile, err)
		}
		return m, nil, nil
	}
	return nil, nil, fmt.Errorf("-uids %q: it is random or keyed", ac.uids)
}

// keyConsumers lists what -key-file is for, for the refusal of one nothing
// uses.
const keyConsumers = "-uids keyed, -pseudonymize, the keyed date shift of retain-dates-modified and the AE titles of retain-device-identity"

// defaultDateShift is the range of days a keyed date shift is taken from when
// -date-shift does not give one: one to ten years earlier. Earlier, so that
// no shifted date lies in the future; at least a year, so that no shifted
// date is the real one give or take a few days.
const defaultDateShift = "-3650:-365"

// keyedDates reports whether the run shifts dates by a keyed shift: the
// Modified Dates option without -date-shift-fixed.
func (ac *AnonymizeCommand) keyedDates(o anonymize.Options) bool {
	return o.Dates == anonymize.DatesModified && ac.dateFixed == ""
}

// dateShifter returns the shift -date-shift, -date-shift-fixed,
// -preserve-weekday and -key-file ask for, or nil without
// retain-dates-modified. A date flag without that option, or one the
// chosen shift would not use, is refused rather than ignored.
func (ac *AnonymizeCommand) dateShifter(o anonymize.Options) (anonymize.DateShifter, error) {
	if o.Dates != anonymize.DatesModified {
		for _, f := range []struct {
			name string
			set  bool
		}{{"-date-shift", ac.dateShift != ""}, {"-date-shift-fixed", ac.dateFixed != ""}, {"-preserve-weekday", ac.weekday}} {
			if f.set {
				return nil, fmt.Errorf("%s is for -profile retain-dates-modified, which is not selected", f.name)
			}
		}
		return nil, nil
	}
	if ac.dateFixed != "" {
		switch {
		case ac.dateShift != "":
			return nil, errors.New("-date-shift-fixed moves every date by one number of days: -date-shift cannot be used with it")
		case ac.weekday:
			return nil, errors.New("-preserve-weekday chooses a keyed shift: with -date-shift-fixed give a multiple of 7 instead")
		case ac.keyFile != "" && !ac.usesKey(o):
			return nil, errors.New("-date-shift-fixed uses no key, and nothing else here does: -key-file is used by " + keyConsumers + "; add one, or leave the key out")
		}
		days, err := strconv.Atoi(ac.dateFixed)
		if err != nil {
			return nil, fmt.Errorf("-date-shift-fixed %q: it is a whole number of days", ac.dateFixed)
		}
		if days == 0 {
			return nil, errors.New("-date-shift-fixed 0 would keep the real dates")
		}
		return anonymize.FixedDateShift(days), nil
	}
	if ac.keyFile == "" {
		return nil, errors.New("retain-dates-modified moves each patient's dates by a shift derived from a secret key: give it with -key-file, or give -date-shift-fixed N")
	}
	span := ac.dateShift
	if span == "" {
		span = defaultDateShift
	}
	from, to, ok := strings.Cut(span, ":")
	minDays, err1 := strconv.Atoi(from)
	maxDays, err2 := strconv.Atoi(to)
	if !ok || err1 != nil || err2 != nil {
		return nil, fmt.Errorf("-date-shift %q: it is min:max, two whole numbers of days, such as %s", span, defaultDateShift)
	}
	key, err := readKeyFile(ac.keyFile)
	if err != nil {
		return nil, err
	}
	var opts []anonymize.DateShiftOption
	if ac.weekday {
		opts = append(opts, anonymize.PreserveWeekday())
	}
	shifter, err := anonymize.KeyedDateShift(key, minDays, maxDays, opts...)
	if err != nil {
		return nil, fmt.Errorf("-key-file %s, -date-shift %s: %w", ac.keyFile, span, err)
	}
	return shifter, nil
}

// readKeyFile reads a secret key: the file's bytes, or, when its content
// less surrounding white space is an even number of hexadecimal digits, the
// bytes they spell. On a system with Unix permissions a file the group or
// others can read is refused: the key links known UIDs to their
// replacements, as a UID map does.
func readKeyFile(path string) ([]byte, error) {
	if err := refuseSharedKey("-key-file", path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("-key-file: %w", err)
	}
	if text := strings.TrimSpace(string(data)); text != "" {
		if key, err := hex.DecodeString(text); err == nil {
			return key, nil
		}
	}
	return data, nil
}

// refuseSharedKey refuses a secret key file, named by the flag that gave it,
// that the group or others can read, on a system with Unix permissions. It is
// also an error when the file cannot be read. -key-file and reidentify's -key
// both ask it.
func refuseSharedKey(flagName, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%s: %w", flagName, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o044 != 0 {
		return fmt.Errorf("%s %s is readable by others (mode %v); make it readable by its owner alone, for example with chmod 600", flagName, path, info.Mode().Perm())
	}
	return nil
}

func (ac *AnonymizeCommand) showHelp() {
	printHelp(`De-identify a DICOM file or directory

USAGE:
  go-dicom anonymize [options] <input> <output>

  <input> is a file or a directory. A directory is walked, and each DICOM file
  is written under <output> at the same relative path. The input is never
  changed.

OPTIONS:
  -profile <names>   The PS3.15 Annex E options applied on top of the Basic
                     Profile, one name or several separated by commas
                     (default: basic):
                       basic, clean-descriptors, clean-graphics,
                       clean-structured-content, retain-dates (or
                       retain-dates-full), retain-dates-modified,
                       retain-patient-characteristics,
                       retain-device-identity, retain-institution-identity,
                       retain-uids, retain-safe-private
                     Each option applies its whole column of Table E.1-1.
                     retain-dates and retain-dates-modified cannot both be
                     named.
  -uids random       Give each original UID a new random one, kept in a map
                     for the run (the default).
  -uids keyed        Derive each new UID from the original and a secret key
                     (HMAC-SHA256, as a version 8 UUID under 2.25): the same
                     key gives the same UIDs in every run and on every
                     machine, so a study de-identified in parts stays one
                     study, with no map to keep. Needs -key-file.
  -pseudonymize <fields>
                     Write keyed pseudonyms, the same for one patient in every
                     file and every run that uses the key, instead of the
                     profile's value. Fields, separated by commas: id (Patient
                     ID, from the issuer and the ID), name (ANON^ and a
                     pseudonym; a site's choice, the profile empties it),
                     accession, study-id. Needs -key-file. Anyone with the key
                     can link a known patient to the pseudonym.
  -key-file <file>   The secret key, at least 16 bytes, as the file's raw bytes
                     or as hexadecimal text. It is used by -uids keyed,
                     -pseudonymize, the keyed date shift of
                     retain-dates-modified, and the AE titles retain-device-
                     identity cleans, which are written as keyed pseudonyms
                     (16 characters, the same for one device in every file)
                     instead of "DEIDENTIFIED". A key nothing uses is
                     refused. The file must be readable by its owner alone.
                     Anyone with the key can link a known UID, patient or
                     device to its replacement, and work out a known
                     patient's real dates: keep it as you would the map,
                     apart from the output.
  -date-shift min:max
                     With retain-dates-modified: each patient's dates are
                     moved by one whole number of days in this range, never
                     0, derived from -key-file and the patient (Issuer of
                     Patient ID and Patient ID; the Study Instance UID when
                     there is no Patient ID). The same key gives a patient
                     the same shift in every run, so intervals hold across
                     studies de-identified apart. Default -3650:-365.
                     Times are not moved.
  -date-shift-fixed N
                     With retain-dates-modified: move every date of every
                     file by N days instead. Anyone who learns one real date
                     learns them all; prefer the keyed shift for data that
                     leaves the site.
  -preserve-weekday  With the keyed shift: whole weeks only, so each date
                     keeps its day of the week.
  -uid-map <file>    Write the original-to-new UID mapping as JSON. It links
                     the output back to the patient: keep it apart from the
                     output, or do not write it. Not with -uids keyed.
  -seed-uid-map <file>
                     Start from a mapping -uid-map wrote, so the UIDs an
                     earlier run gave are given again. It may be the
                     -uid-map file itself: it is read first, and written
                     with this run's UIDs added at the end. Not with
                     -uids keyed.
  -redact x,y,w,h    Fill a rectangle with black in every frame of every
                     image, counted in pixels from the top left. Repeat it
                     for more rectangles. Sets Burned In Annotation to NO and
                     records the Clean Pixel Data Option.
  -redact auto       Fill the regions in which a detector finds text. It can
                     miss: Burned In Annotation is left as it was, and the
                     method records that the redaction was automatic and
                     unverified. Look at each image before it leaves you.
                     When what is found covers more than a quarter of the
                     picture, more than text does, nothing is filled and
                     the file is not written.
  -detect            Print those regions for one file, as -redact takes
                     them, and write nothing: go-dicom anonymize -detect x.dcm
  -keep-jpeg-text    Leave the text in the pixel data. By default the comment
                     and application segments of JPEG, the COM segments of
                     JPEG 2000 and HTJ2K and the metadata boxes of JPEG XL
                     are cut out without decoding, so the samples are the
                     same. A syntax not searched for it (video) is named on
                     the standard error and written as it is.
  -require-text-clean
                     Skip a file whose pixel data is in a syntax not searched
                     for text, instead of writing it. Not with
                     -keep-jpeg-text.
  -allow-burned-in   Write images that may hold burned-in text as they are.
  -overlay-redact <group:x,y,w,h>
                     With clean-graphics: fill a rectangle with zero bits in
                     every frame of the overlay of a group (the group in hex,
                     such as 6000), counted from the overlay's top left bit.
                     Repeat it for more rectangles. The overlay is kept once
                     it is filled, and the rectangles have to cover all of
                     it: that is the claim the output makes. Without this an
                     overlay is removed, as the Basic Profile says.
  -overlay-redact auto
                     With clean-graphics: fill the regions in which a
                     detector finds text in each overlay. It can miss, and
                     the method records it as unverified. Look at each
                     overlay before the file leaves you.
  -clean-text replace
                     Text an option marks C (clean-descriptors,
                     retain-patient-characteristics, ...) becomes the word
                     CLEANED (the default).
  -clean-text scrub  Keep the text and remove from it the names, IDs, dates
                     and places the file itself names in attributes the
                     profile removes or replaces. It keeps text about anyone
                     else the file does not name: read it before the file
                     leaves you, and say so in your conformance statement.
  -choices keep      Where Table E.1-1 gives a choice (X/Z, X/D, X/Z/D, Z/D,
                     X/Z/U*), keep the attribute (the default).
  -choices iod       Resolve each choice for the SOP class of the instance
                     (PS3.15 E.1.1 and the Modules of its IOD).
  -explain           Print what is done to each top-level attribute of one
                     file (or the first DICOM file of a directory) under the
                     other options, and write nothing: go-dicom anonymize
                     -explain -profile clean-descriptors x.dcm. One line per
                     attribute, separated by tabs: tag, keyword, the code of
                     Table E.1-1 ("-" when it lists none; the attribute is
                     then kept), the column the code is from, and the action
                     (remove, empty, replace, keep, clean, uid, dummy).
  -encrypt-for <cert.pem>
                     Keep the original of every attribute the run changes or
                     removes, encrypted for the RSA certificates in this PEM
                     file (one or more), in the Encrypted Attributes Sequence
                     (PS3.15 E.1.1). Repeat it for more files. The holder of
                     a key can restore them with go-dicom reidentify; nobody
                     else can read them. The output then holds the original
                     data in a form its recipients can open: send it only
                     to them. Every value but the image's own Pixel Data is
                     read into memory, whatever its size, the Pixel Data of
                     an icon inside a sequence included.
  -key-transport pkcs1
                     With -encrypt-for: wrap the content key with
                     RSAES-PKCS1-v1_5, as the standard says (the default).
  -key-transport oaep
                     With -encrypt-for: RSAES-OAEP with SHA-256, stronger and
                     not read by every implementation.
  -cipher aes128     With -encrypt-for: encrypt the content with AES-128-CBC
                     (the default).
  -cipher aes256     With -encrypt-for: AES-256-CBC.
  -h, -help          Show this help message

WHAT IT DOES:
  Removes or replaces the attributes PS3.15 Table E.1-1 lists, replaces UIDs
  consistently across the run so a study stays one study, sets Patient
  Identity Removed, and records the method used. Unless -redact is given,
  the pixels are never read into memory: they are copied from the input as
  the output is written, so an image of any size takes the memory of its
  attributes.

BURNED-IN TEXT:
  Ultrasound, endoscopy, secondary captures and screen captures often have
  the patient's name drawn into the image, where no attribute holds it. An
  image whose Burned In Annotation is YES, or that is of such a kind and does
  not say NO, is refused unless -redact says where the text is or
  -allow-burned-in says there is none. With rectangles the command does not
  find text: they are yours to get right. -redact auto finds it for you and
  is not a promise: a detector misses text that is faint, very small, hand
  written or drawn over a busy part of the picture, and only a person
  looking confirms an image is clean. A compressed image that is redacted
  is written uncompressed: nothing is encoded again, so no quality is lost,
  and the file is larger.

WHAT IT DOES NOT DO:
  File names are kept, so a name that identifies the patient still does.
  Files that are not DICOM are left out of the output, and a DICOMDIR is
  reported and not written.

EXAMPLES:
  go-dicom anonymize scan.dcm clean.dcm
  go-dicom anonymize study/ clean-study/
  go-dicom anonymize -profile retain-dates study/ clean-study/
  go-dicom anonymize -profile retain-dates-modified -key-file site.key study/ clean-study/
  go-dicom anonymize -uids keyed -key-file site.key study/ clean-study/
  go-dicom anonymize -seed-uid-map uids.json -uid-map uids.json more/ clean-more/
  go-dicom anonymize -redact 0,0,640,40 ultrasound.dcm clean.dcm
  go-dicom anonymize -detect ultrasound.dcm
  go-dicom anonymize -redact auto ultrasound.dcm clean.dcm
`)
}
