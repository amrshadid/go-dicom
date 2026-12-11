package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/validate"
)

// The parity harness: go-dicom validate and David Clunie's dciodvfy are run
// over the same files, what each reports is brought to one form (where, what
// kind of rule, how severe), and what one reports and the other does not is
// a disagreement. Each disagreement of severity Error must be explained in
// testdata/dciodvfy/exceptions.txt: our checker is wrong (and the line says
// what is left to fix), dciodvfy is wrong (the line cites the standard), or
// the two differ by policy (the line says how). Warnings are counted, not
// gated: dciodvfy warns about much the standard does not ask (DICOMDIR
// readiness, the ACR-NEMA person name form), and they are reported so the
// counts can be followed.

// parityFile is one file of the corpus: a name to report it by, which the
// exceptions match, and where it is.
type parityFile struct{ name, path string }

// parityCorpus is every file with a DICOM preamble in pydicom's test files
// (GODICOM_PYDICOM_DATA, at any depth) and in this repository's testdata
// directories.
func parityCorpus(t *testing.T) (files []parityFile, full bool) {
	t.Helper()
	collect := func(prefix, root string, keep func(string) bool) {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if d.Name() == "node_modules" || d.Name() == "website" || strings.HasPrefix(d.Name(), ".") && p != root {
					return filepath.SkipDir
				}
				return nil
			}
			if !keep(p) || !hasPreamble(p) {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			files = append(files, parityFile{prefix + filepath.ToSlash(rel), p})
			return nil
		})
	}
	if corpus := outsidetools.PydicomDataDir(); corpus != "" {
		collect("pydicom/", corpus, func(string) bool { return true })
		full = true
	}
	collect("repo/", filepath.Join("..", ".."), func(p string) bool {
		return strings.Contains(filepath.ToSlash(p), "/testdata/")
	})
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return files, full
}

// hasPreamble reports whether a file has "DICM" after the 128-byte preamble
// (PS3.10 7.1).
func hasPreamble(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [132]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return false
	}
	return string(head[128:]) == "DICM"
}

// parityKey is a finding in the form both tools are compared in.
type parityKey struct {
	Path     string // "(0008,1140)[1] (0008,1155)", or "" for the data set
	Class    string // "type", "enumerated", "defined", "vm", "vr", "cid", ...
	Severity string // "error" or "warning"
}

func (k parityKey) String() string {
	p := k.Path
	if p == "" {
		p = "-"
	}
	return k.Severity + " " + k.Class + " " + p
}

var (
	dvLine = regexp.MustCompile(`^(Error|Warning) - (?:</([^>]*)> - )?(.*)$`)
	// A component of dciodvfy's path: a keyword or nothing, the tag, a
	// private creator for a private tag, and an item or value number.
	dvComponent = regexp.MustCompile(`\(([0-9a-fA-F]{4}),([0-9a-fA-F]{4})(?:,"[^"]*")?\)(\[\d+\])?`)
)

// dciodvfyClasses sorts dciodvfy's messages into the classes compared, the
// first that matches. What is not listed is "other".
var dciodvfyClasses = []struct {
	class string
	rx    *regexp.Regexp
}{
	{"read", regexp.MustCompile(`read failed|Tag read failed|Tags out of order|Information Object Not found|Metaheader present|Seek failed|Illegal zero bytes|Bad Explicit Value Length|Bad group length`)},
	{"type", regexp.MustCompile(`^(Missing attribute for Type|Empty attribute \(no value\)|Attribute present when condition unsatisfied|Shall not be present when)`)},
	{"enumerated", regexp.MustCompile(`^Unrecognized enumerated value`)},
	{"defined", regexp.MustCompile(`^Unrecognized defined term`)},
	{"vm", regexp.MustCompile(`Value Multiplicity|Bad attribute VM|value multiplicity`)},
	{"retired", regexp.MustCompile(`^Retired attribute`)},
	{"not-in-iod", regexp.MustCompile(`not present in standard DICOM IOD`)},
	{"private", regexp.MustCompile(`[Pp]rivate (tag|owner)|Unrecognized tag|Bad private owner`)},
	{"cid", regexp.MustCompile(`CodingSchemeDesignator|Context Group|[Cc]ode [Mm]eaning|Code Value`)},
	{"dicomdir", regexp.MustCompile(`needed to build DICOMDIR`)},
	{"vr-dictionary", regexp.MustCompile(`Explicit value representation doesn't match data dictionary`)},
	{"vr", regexp.MustCompile(`for this VR|exceeds maximum length|Illegal root for UID|UID .* too long|Value length .* not even|[Ii]nvalid .* VR`)},
	{"consistency", regexp.MustCompile(`MediaStorageSOP|has same value as|incorrect value length|Shall not be present|does not reference Instances|BasicOffsetTable|encapsulated compressed PixelData|not listed in CurrentRequestedProcedureEvidenceSequence|FileMetaInformationVersion|SOC marker|Bits ?Stored|High ?Bit|Bits ?Allocated|LookupTableData (has wrong length|bad)`)},
	{"items", regexp.MustCompile(`does not match NumberOfFrames`)},
	{"value", regexp.MustCompile(`^Value is zero|^A value is required|only permitted to be empty`)},
}

// runDciodvfy runs dciodvfy on a file and returns what it found, and
// whether it knew the file's IOD.
func runDciodvfy(t *testing.T, bin, file string) (keys map[parityKey]string, known bool) {
	t.Helper()
	out, err := exec.Command(bin, "-new", file).CombinedOutput() // it exits non-zero for any error found
	// A failed assertion aborts it part-way, and what it printed before is
	// not the whole check. macOS words the message "Assertion failed: ...",
	// glibc "...: Assertion `...' failed."; the signal is the same on both.
	var exit *exec.ExitError
	if errors.As(err, &exit) && !exit.Exited() {
		t.Logf("%s: dciodvfy stopped by a signal (%v): %s", file, exit, lastLine(out))
		return nil, false
	}
	keys = map[parityKey]string{}
	known = true
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		m := dvLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		msg := m[3]
		class := "other"
		for _, c := range dciodvfyClasses {
			if c.rx.MatchString(msg) {
				class = c.class
				break
			}
		}
		if strings.Contains(msg, "Information Object Not found") {
			known = false
		}
		k := parityKey{parityPath(m[2]), class, strings.ToLower(m[1])}
		if _, ok := keys[k]; !ok {
			keys[k] = msg
		}
	}
	return keys, known
}

// lastLine is the last non-empty line of a program's output.
func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return lines[len(lines)-1]
}

// parityPath turns "/ReferencedImageSequence(0008,1140)[1]/
// ReferencedSOPInstanceUID(0008,1155)" into the path validate reports,
// "(0008,1140)[1] (0008,1155)". The number dciodvfy gives after the last
// attribute is of a value, not an item, and is dropped.
func parityPath(p string) string {
	parts := dvComponent.FindAllStringSubmatch(p, -1)
	var b strings.Builder
	for i, c := range parts {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "(%s,%s)", strings.ToUpper(c[1]), strings.ToUpper(c[2]))
		if i < len(parts)-1 {
			b.WriteString(c[3])
		}
	}
	return b.String()
}

// validateClasses sorts validate's rules into the classes compared.
func validateClass(f validate.Finding) string {
	switch {
	case strings.HasPrefix(f.Rule, "Type "):
		return "type"
	case strings.HasPrefix(f.Rule, "Usage "):
		return "module"
	}
	switch f.Rule {
	case "Enumerated Values":
		return "enumerated"
	case "Defined Terms":
		return "defined"
	case "Value Multiplicity":
		return "vm"
	case validate.RuleVR:
		return "vr"
	case validate.RuleContextGroup:
		return "cid"
	case validate.RuleConsistency:
		return "consistency"
	case validate.RuleRetired:
		return "retired"
	case validate.RuleNotInIOD:
		return "not-in-iod"
	case validate.RulePrivate:
		return "private"
	case "Items", "Functional Groups":
		return "items"
	}
	return "other"
}

// runValidate checks a file as go-dicom validate does and returns what it
// found, and whether it has rules for the file's IOD.
func runValidate(file string) (keys map[parityKey]string, known bool, err error) {
	report, err := checkFileWith(file, true, validate.Options{NotInIOD: true})
	if err != nil {
		if strings.Contains(err.Error(), "no IOD rules") || strings.Contains(err.Error(), "no SOP Class UID") {
			return nil, false, nil
		}
		return map[parityKey]string{{"", "read", "error"}: err.Error()}, true, nil
	}
	keys = map[parityKey]string{}
	for _, f := range report.Findings {
		if f.Severity == validate.NotChecked {
			continue
		}
		k := parityKey{f.Path, validateClass(f), f.Severity.String()}
		if _, ok := keys[k]; !ok {
			keys[k] = f.Message
		}
	}
	return keys, true, nil
}

// parityException is one line of exceptions.txt: a disagreement explained.
type parityException struct {
	line                    int
	file, path, class, side string
	severity, verdict, why  string
	used                    bool
}

// parityVerdicts are what an exception may say of a disagreement.
var parityVerdicts = map[string]bool{
	"ours-wrong":   true, // our checker is wrong; the reason says what is left to do
	"theirs-wrong": true, // dciodvfy is wrong; the reason cites the standard
	"policy":       true, // both are defensible; the reason says how they differ
	"not-modeled":  true, // a rule validate does not check yet
}

// loadParityExceptions reads exceptions.txt: tab-separated fields, file
// pattern, path pattern, class, severity, side (ours or theirs, which tool
// alone reports it), verdict and reason. Patterns are path.Match patterns;
// a file pattern of "*" matches any file, at any depth, and "*" in the path
// matches any path.
func loadParityExceptions(t *testing.T) []*parityException {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "dciodvfy", "exceptions.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []*parityException
	for i, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 7 {
			t.Fatalf("exceptions.txt:%d: %d fields; want 7, tab-separated", i+1, len(f))
		}
		e := &parityException{line: i + 1, file: f[0], path: f[1], class: f[2], severity: f[3], side: f[4],
			verdict: f[5], why: f[6]}
		if !parityVerdicts[e.verdict] {
			t.Fatalf("exceptions.txt:%d: verdict %q is not one of ours-wrong, theirs-wrong, policy, not-modeled", i+1, e.verdict)
		}
		if e.side != "ours" && e.side != "theirs" {
			t.Fatalf("exceptions.txt:%d: side %q is neither ours nor theirs", i+1, e.side)
		}
		if strings.TrimSpace(e.why) == "" {
			t.Fatalf("exceptions.txt:%d: no reason given", i+1)
		}
		out = append(out, e)
	}
	return out
}

// match finds the exception explaining a disagreement.
func matchParity(exceptions []*parityException, file, side string, k parityKey) *parityException {
	for _, e := range exceptions {
		if e.side != side || e.class != k.Class && e.class != "*" || e.severity != k.Severity && e.severity != "*" {
			continue
		}
		if ok, _ := path.Match(e.file, file); !ok && e.file != "*" {
			continue
		}
		if e.path != "*" {
			if ok, _ := path.Match(e.path, k.Path); !ok && e.path != k.Path {
				continue
			}
		}
		e.used = true
		return e
	}
	return nil
}

// TestValidateAgreesWithDciodvfy runs both checkers over the corpus and
// requires every disagreement of severity Error to be explained in
// testdata/dciodvfy/exceptions.txt. It prints the counts by class, side and
// verdict: the published measure of how far validate is from dciodvfy.
// GODICOM_DCIODVFY_REPORT names a file to write every disagreement to.
func TestValidateAgreesWithDciodvfy(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dciodvfy on every file of the corpus")
	}
	if runtime.GOOS == "windows" {
		t.Skip("dicom3tools is not built on Windows")
	}
	bin := outsidetools.Dciodvfy(t)
	files, full := parityCorpus(t)
	if full {
		files = append(files, parityFile{"made/vr-violations.dcm", vrViolations(t)})
	}
	exceptions := loadParityExceptions(t)

	type count struct{ agree, ours, theirs int }
	byClass := map[string]*count{}
	verdicts := map[string]int{}
	compared, oursOnlyFiles, theirsOnlyFiles := 0, 0, 0
	var detail strings.Builder
	for _, f := range files {
		theirs, theirsKnown := runDciodvfy(t, bin, f.path)
		ours, oursKnown, err := runValidate(f.path)
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		switch {
		case !oursKnown && !theirsKnown:
			continue
		case !oursKnown:
			theirsOnlyFiles++
			continue
		case !theirsKnown:
			oursOnlyFiles++
			continue
		}
		compared++
		classes := map[string]bool{}
		for k := range ours {
			classes[k.Class] = true
		}
		for k := range theirs {
			classes[k.Class] = true
		}
		for c := range classes {
			if byClass[c] == nil {
				byClass[c] = &count{}
			}
		}
		for k, msg := range ours {
			if _, ok := theirs[k]; ok {
				byClass[k.Class].agree++
				continue
			}
			byClass[k.Class].ours++
			e := matchParity(exceptions, f.name, "ours", k)
			verdict := "unexplained"
			if e != nil {
				verdict = e.verdict
			}
			verdicts["ours/"+k.Severity+"/"+verdict]++
			fmt.Fprintf(&detail, "%s\tours\t%s\t%s\t%s\n", f.name, k, verdict, msg)
			if e == nil && k.Severity == "error" {
				t.Errorf("%s: only validate reports %s: %s", f.name, k, msg)
			}
		}
		for k, msg := range theirs {
			if _, ok := ours[k]; ok {
				continue
			}
			byClass[k.Class].theirs++
			e := matchParity(exceptions, f.name, "theirs", k)
			verdict := "unexplained"
			if e != nil {
				verdict = e.verdict
			}
			verdicts["theirs/"+k.Severity+"/"+verdict]++
			fmt.Fprintf(&detail, "%s\ttheirs\t%s\t%s\t%s\n", f.name, k, verdict, msg)
			if e == nil && k.Severity == "error" {
				t.Errorf("%s: only dciodvfy reports %s: %s", f.name, k, msg)
			}
		}
	}
	if compared < 120 && full {
		t.Errorf("compared %d files; the corpus should give at least 120", compared)
	}

	var table strings.Builder
	fmt.Fprintf(&table, "dciodvfy parity: %d files compared (%d only dciodvfy knows the IOD of, %d only validate)\n",
		compared, theirsOnlyFiles, oursOnlyFiles)
	fmt.Fprintf(&table, "%-14s %7s %9s %12s\n", "class", "agree", "ours only", "theirs only")
	var names []string
	for c := range byClass {
		names = append(names, c)
	}
	sort.Strings(names)
	for _, c := range names {
		n := byClass[c]
		fmt.Fprintf(&table, "%-14s %7d %9d %12d\n", c, n.agree, n.ours, n.theirs)
	}
	var vs []string
	for v := range verdicts {
		vs = append(vs, v)
	}
	sort.Strings(vs)
	for _, v := range vs {
		fmt.Fprintf(&table, "  %-36s %d\n", v, verdicts[v])
	}
	t.Log("\n" + table.String())
	if out := os.Getenv("GODICOM_DCIODVFY_REPORT"); out != "" {
		if err := os.WriteFile(out, []byte(table.String()+"\n"+detail.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if full {
		for _, e := range exceptions {
			if !e.used {
				t.Errorf("exceptions.txt:%d explains nothing any more: %s %s %s", e.line, e.file, e.path, e.class)
			}
		}
	}
}
