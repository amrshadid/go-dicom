package cli

import (
	"bytes"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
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
	help          bool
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
	fs.StringVar(&ac.keyFile, "key-file", "", "The secret key for -uids keyed, -pseudonymize and the date shift: at least 16 bytes, raw or as hex")
	fs.StringVar(&ac.pseudonymize, "pseudonymize", "", "Write keyed pseudonyms for id, name, accession, study-id (a list; needs -key-file)")
	fs.StringVar(&ac.dateShift, "date-shift", "", "With retain-dates-modified and -key-file: the range of days, min:max, a patient's shift is taken from (default -3650:-365)")
	fs.StringVar(&ac.dateFixed, "date-shift-fixed", "", "With retain-dates-modified: move every date by this many days, not by a keyed shift")
	fs.BoolVar(&ac.weekday, "preserve-weekday", false, "With retain-dates-modified and -key-file: shift by whole weeks, keeping the day of the week")
	fs.Var(&ac.redact, "redact", "Fill the rectangle x,y,width,height with black in every frame (repeatable), or auto for what a detector finds")
	fs.BoolVar(&ac.keepJPEGText, "keep-jpeg-text", false, "Leave the comment and application segments of JPEG, JPEG 2000, HTJ2K and JPEG XL pixel data in the output")
	fs.BoolVar(&ac.requireClean, "require-text-clean", false, "Skip a file whose pixel data is in a syntax searched for no text (video) instead of writing it with a warning")
	fs.BoolVar(&ac.detect, "detect", false, "Print the regions in which a detector finds text in one file, and write nothing")
	fs.BoolVar(&ac.allowBurnedIn, "allow-burned-in", false, "Write images that may hold burned-in text without -redact")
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
	if len(positional) != 2 {
		return fmt.Errorf("anonymize: expected an input and an output\nRun 'go-dicom anonymize -h' for usage")
	}
	if ac.keepJPEGText && ac.requireClean {
		return fmt.Errorf("anonymize: -keep-jpeg-text leaves the text in, and -require-text-clean asks for none; give one")
	}
	options, err := anonymizeOptions(ac.profile)
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	input, output := positional[0], positional[1]
	info, err := os.Stat(input)
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	// Before anything is written: a key or map that cannot be used stops the
	// run, rather than leaving some files with UIDs the next run will not
	// give again.
	dates, err := ac.dateShifter(options)
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}
	uids, uidMap, err := ac.uidMapper(ac.keyedDates(options))
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	pseudonyms, err := ac.pseudonyms()
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

	// One Anonymizer for the whole run: its UID mapping is what keeps the
	// instances of a study in one study once their UIDs are replaced.
	anonymizer, err := anonymize.New(anonymize.Config{Options: options, UIDs: uids, Pseudonyms: pseudonyms, Dates: dates})
	if err != nil {
		return fmt.Errorf("anonymize: %w", err)
	}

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
	inAbs, err := filepath.Abs(input)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("anonymize: %w", err)
	}
	outAbs, err := filepath.Abs(output)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("anonymize: %w", err)
	}
	// Inside the input, the output would be walked as input, and at the input
	// it would replace the originals.
	if rel, relErr := filepath.Rel(inAbs, outAbs); relErr == nil && !strings.HasPrefix(rel, "..") {
		return 0, 0, 0, fmt.Errorf("anonymize: the output directory is the input or inside it")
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
		switch err := ac.anonymizeFile(anonymizer, path, filepath.Join(outAbs, rel)); {
		case err == nil:
			done++
		case errors.As(err, &skip):
			// Not copied either: whatever it holds was not de-identified.
			fmt.Fprintf(os.Stderr, "skipped %s: %v\n", rel, err)
			skipped++
		default:
			fmt.Fprintf(os.Stderr, "failed %s: %v\n", rel, err)
			failed++
		}
		return nil
	})
	if walkErr != nil {
		return done, skipped, failed, fmt.Errorf("anonymize: %w", walkErr)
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
// pixels and the binary values longer than threshold left in the file.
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
		anonymizeRead{threshold: leftInFileAbove})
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

	if err := anonymizer.Anonymize(ds); err != nil {
		return err
	}

	// The data set's new UID, not the meta's old one remapped: the two differ
	// in some source files, and the file meta has to name the instance it holds.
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

	// writeDICOMInstance, as the other commands write: a partial file
	// would pass for a de-identified one, and none is left.
	return writeDICOMInstance(output, &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    sopClass,
		MediaStorageSOPInstanceUID: instance,
		TransferSyntaxUID:          syntax,
	}, ds, filewriter.WriteOptions{Source: source, SourceBigEndian: !df.IsLittleEndian, Preserve: true})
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
// -uids keyed is refused too, unless -pseudonymize or the date shift (as
// keyDates says) uses it, so that nobody believes a run keyed that was not.
func (ac *AnonymizeCommand) uidMapper(keyDates bool) (anonymize.UIDMapper, *anonymize.UIDMap, error) {
	switch ac.uids {
	case "random":
		if ac.keyFile != "" && ac.pseudonymize == "" && !keyDates {
			return nil, nil, errors.New("-key-file is used by -uids keyed, -pseudonymize and the keyed date shift of retain-dates-modified; add one, or leave the key out")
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
		case ac.keyFile != "" && ac.uids != "keyed":
			return nil, errors.New("-date-shift-fixed uses no key: -key-file would be used by nothing; add -uids keyed, or leave the key out")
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
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("-key-file: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o044 != 0 {
		return nil, fmt.Errorf("-key-file %s is readable by others (mode %v); make it readable by its owner alone, for example with chmod 600", path, info.Mode().Perm())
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
  -key-file <file>   The key for -uids keyed and -pseudonymize: at least 16 bytes, as the
                     file's raw bytes or as hexadecimal text. The file must
                     be readable by its owner alone. Anyone with the key can
                     link a known UID to its replacement: keep it as you
                     would the map, apart from the output.
  -pseudonymize <fields>
                     Write keyed pseudonyms, the same for one patient in every
                     file and every run that uses the key, instead of the
                     profile's value. Fields, separated by commas: id (Patient
                     ID, from the issuer and the ID), name (ANON^ and a
                     pseudonym; a site's choice, the profile empties it),
                     accession, study-id. Needs -key-file. Anyone with the key
                     can link a known patient to the pseudonym.
  -key-file <file>   The key for -uids keyed and for the date shift of
                     retain-dates-modified: at least 16 bytes, as the file's
                     raw bytes or as hexadecimal text. The file must be
                     readable by its owner alone. Anyone with the key can
                     link a known UID to its replacement, and work out a
                     known patient's real dates: keep it as you would the
                     map, apart from the output.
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
