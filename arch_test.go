package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The dependency rules of the module, checked on the import graph go list
// gives. Before these tests there was one guard (that filereader/attributes
// links no codec), and every other rule held only because nobody had broken
// it yet. A rule broken here fails a test naming the import, rather than
// surfacing later as a cycle, a codec in a binary that reads tags, or a
// service model nobody can move.
//
// The packages are put in layers, each importing only its own layer or a
// lower one:
//
//	L0 foundation  tag, uid, codes, config, filebase, sequence, charset,
//	               values, valuerep, errors and the internal leaves,
//	               internal/filereader (the parser) among them
//	L1 codecs      compress, compress/*, encaps, internal/video,
//	               internal/mpeg2, internal/h264
//	L2 model       dataelem, waveforms, dataset, pixels, internal/dicomjson,
//	               internal/dicomxml, internal/attrmatch
//	L3 I/O         filereader, filereader/attributes, filewriter, fileset,
//	               fileutil, internal/dscodec, hooks
//	L4 domain      what is built on a data set: anonymize, sr, seg, volume ...
//	               and service, the service class models of PS3.4
//	L5 services    network; then dcmstore and dicomweb, which may use network
//	L6 command     cli and the go-dicom command itself
//
// A new package has no layer until it is given one in layers below, and the
// tests fail until it is: where a package sits is a decision, not a default.

const modulePath = "github.com/amrshadid/go-dicom"

// Layer numbers. Inside L2 the model has an order of its own: the model
// leaves, then dataelem, then dataset. The element model depends only on
// leaves, never on what is built from elements. A leaf is a model that
// imports only L0 and other leaves: dicomjson, dicomxml, pixels and
// waveforms, whose types (MultiplexGroup, Annotation and the rest) are named
// in dataelem's exported waveform functions, so dataelem imports it and it
// stays below dataelem (TestArchModelLeavesStayLeaves). The fractional ranks
// say that, and the layer rules compare ranks.
const (
	l0 = 0.0
	l1 = 1.0
	// L2, in its own order.
	l2Leaf    = 2.0 // codec-free model leaves: dicomjson, dicomxml, pixels, waveforms
	l2Element = 2.1 // dataelem
	l2Dataset = 2.3 // dataset and what reads a data set without I/O
	l3        = 3.0
	l4        = 4.0
	l5Network = 5.0
	l5Service = 5.1 // dcmstore, dicomweb
	l6        = 6.0
	// lTop is the examples and the scripts' Go programs: programs, not
	// library code, so no layer rule applies to them; rules 6 and 7 do.
	lTop = 99.0
)

var layers = map[string]float64{
	// L0 foundation.
	"tag": l0, "uid": l0, "codes": l0, "config": l0, "filebase": l0,
	"sequence": l0, "charset": l0, "values": l0, "valuerep": l0,
	"errors": l0, "multival": l0, "jsonrep": l0,
	"internal/vr": l0, "internal/atomicfile": l0, "internal/cms": l0,
	"internal/ctxcheck": l0, "internal/inflate": l0, "internal/original": l0,
	"internal/pixelsize": l0, "internal/icc": l0, "internal/iccembed": l0,
	"internal/gsdf":    l0, // the Grayscale Standard Display Function, math alone
	"internal/icctest": l0, "internal/fuzzseed": l0, "internal/websocket": l0,
	"internal/bitread":      l0,
	"internal/cabac":        l0,
	"internal/refpic":       l0,
	"internal/outsidetools": l0,
	"internal/repocheck":    l0, // tests of the repository as a whole; nothing imports it
	// Lines, shapes and the bitmap font that pstate and dataset draw with:
	// the standard library's image packages alone. fontgen is the program
	// that writes the font's glyph data, run by go generate, not linked.
	"internal/draw": l0, "internal/draw/fontgen": lTop,
	// The arithmetic of rendering that needs no data set (F9 of the 1.13
	// review): the standard library alone, so dataset can call it and it
	// can never reach dataset back.
	"internal/render": l0,
	// The codec steps that need neither a data set nor its image attributes
	// (F9 of the 1.13 review): the standard library and internal/render.
	"internal/pixelcodec": l0,
	// The parser under filereader and dataset reads bytes into elements of
	// its own and imports only the foundation: a leaf, below the model that
	// uses it, not a part of the I/O layer.
	"internal/filereader": l0,

	// L1 codecs.
	"compress": l1, "compress/jpeg2000": l1, "compress/jpegxl": l1, "encaps": l1,
	// The parser of the video elementary streams (H.264, HEVC, MPEG-2) that
	// dataset, filereader and dicomweb read a video's frames and facts
	// from: it works on the stream's bytes and imports only uid, so it is a
	// codec, below the model that holds the stream.
	"internal/video": l1,
	// The video decoders, which compress gives through VideoDecoderFor:
	// they read the stream through internal/video.
	"internal/mpeg2": l1, "internal/h264": l1, "internal/hevc": l1,

	// L2 model.
	"internal/dicomjson": l2Leaf, "internal/dicomxml": l2Leaf, "pixels": l2Leaf,
	"dataelem":           l2Element,
	"waveforms":          l2Leaf,
	"dataset":            l2Dataset,
	"internal/attrmatch": l2Dataset,

	// L3 I/O.
	"filereader": l3, "filereader/attributes": l3,
	"filewriter": l3, "fileset": l3, "fileutil": l3, "internal/dscodec": l3,
	"hooks": l3,

	// L4 domain.
	"anonymize": l4, "capture": l4, "derive": l4, "element": l4,
	"encapdoc": l4, "matching": l4, "multiframe": l4, "pmap": l4,
	"pstate": l4, "registration": l4, "rtstruct": l4, "seg": l4,
	"sr": l4, "sr/tid1500": l4, "tractography": l4, "util": l4,
	// overlays builds its groups from a data set (overlays.FromDataset), so
	// it sits above the model; nothing imports it (rule 8).
	"overlays": l4,
	"validate": l4, "volume": l4, "internal/planemap": l4,
	"internal/heldvalue": l4, "internal/testseries": l4,
	// video is the public face of internal/video (stream facts, remuxing)
	// for a caller with a video instance in hand: domain, like volume or sr.
	"video": l4,
	// The builder of Video Endoscopic instances for tests writes files with
	// filewriter, so it sits above I/O.
	"internal/testvideo": l4,
	// The service class models of PS3.4 (UPS, Storage Commitment, Instance
	// Availability, the statuses and UIDs), which know no transport: network
	// serves them over DIMSE and dicomweb over HTTP, so they sit below both
	// (F6 of the 1.13 review). internal/servicecore is what service and
	// network share and neither exports.
	"service": l4, "internal/servicecore": l4,

	// L5 services.
	"network":  l5Network,
	"dcmstore": l5Service,
	"dicomweb": l5Service,

	// L6 command. internal/cli is its implementation (F8 of the 1.13
	// review); cli is the deprecated aliases of the names 1.12 exported.
	"internal/cli": l6,
	"cli":          l6,
	".":            l6,
}

// layerExceptions are the imports that break rule 1 today, each with the
// reason it is allowed. This table may only shrink: an import is removed from
// it when the code stops needing it, and nothing is added to it. A new upward
// import is fixed by moving code, not by a line here.
var layerExceptions = map[[2]string]string{
	{"internal/attrmatch", "filereader"}: "attribute matching decodes text under the " +
		"Specific Character Set with filereader.TextEncodings and DecodeText, which " +
		"wrap internal/filereader (also L3); the charset rules have one implementation " +
		"and the matcher reuses it rather than keep a second",
}

// legacyImporters are the only packages that may import each legacy package
// (rule 8), counting test files. A legacy package is kept for the 1.x promise
// and gets no new user; the lists may only shrink.
var legacyImporters = map[string][]string{
	"errors":   {"charset", "encaps"},
	"hooks":    {"filereader", "filewriter"},
	"pixels":   {"dataset"},
	"overlays": nil,
	"element":  nil,
	"multival": nil,
	"util":     nil,
	"jsonrep":  nil,
}

// testOnly are the packages only test files may import (rule 7): helpers
// that build fixtures, run outside tools or hold seeds, with no place in a
// program.
var testOnly = []string{
	"internal/testseries", "internal/icctest", "internal/heldvalue",
	"internal/fuzzseed", "internal/outsidetools", "internal/testvideo",
}

// attributesNotLinked are the packages a reader of attributes must not link
// (rule 9). The point of filereader/attributes is a reader that does not pull
// the codecs into a binary that only wants tags: 4.7 MB of an archive's
// binary. dataset and dataelem are what bring the codecs in, so they are kept
// out as well: either back in the closure would bring the rest with it.
var attributesNotLinked = []string{
	"compress", "compress/jpeg2000", "compress/jpegxl", "encaps", "pixels",
	"waveforms", "dataset", "dataelem",
}

// dicomwebUsesFromNetwork are the network identifiers dicomweb uses (rule
// 10). The service models dicomweb serves are in package service, which
// network serves too (MPPS among them, service.MPPSService); what is left
// here is network's own: CleanAETitle, the check of an AE title network
// makes of its peers. A function whose doc says it is Deprecated is not
// counted: it is kept for the API, and what it names (the
// *network.MPPSHandler of WithPerformedProcedureSteps) is not used by
// anything else. A new identifier fails the test, so whether it belongs in
// network at all is decided when it is added.
var dicomwebUsesFromNetwork = []string{"CleanAETitle"}

// isDeprecated reports whether a declaration's doc has a paragraph that
// begins "Deprecated:", as Go's convention puts it.
func isDeprecated(doc *ast.CommentGroup) bool {
	if doc == nil {
		return false
	}
	for _, line := range strings.Split(doc.Text(), "\n") {
		if strings.HasPrefix(line, "Deprecated:") {
			return true
		}
	}
	return false
}

// archPackage is what go list says about one package of the module. Paths
// are relative to the module, "." for the command.
type archPackage struct {
	ImportPath   string
	Dir          string
	GoFiles      []string
	Imports      []string
	Deps         []string
	TestImports  []string
	XTestImports []string
}

// moduleGraph lists the module's packages with go list, once per test run:
// every rule reads the same graph.
func moduleGraph(t *testing.T) map[string]*archPackage {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on the PATH")
	}
	graphOnce.Do(func() { graphCache, graphErr = loadModuleGraph() })
	if graphErr != nil {
		t.Fatal(graphErr)
	}
	return graphCache
}

var (
	graphOnce  sync.Once
	graphCache map[string]*archPackage
	graphErr   error
)

func loadModuleGraph() (map[string]*archPackage, error) {
	out, err := exec.Command("go", "list", "-e",
		"-json=ImportPath,Dir,GoFiles,Imports,Deps,TestImports,XTestImports", "./...").Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v\n%s", err, out)
	}
	graph := map[string]*archPackage{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p archPackage
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("reading go list output: %v", err)
		}
		p.ImportPath = rel(p.ImportPath)
		p.Imports = ours(p.Imports)
		p.Deps = ours(p.Deps)
		p.TestImports = ours(p.TestImports)
		p.XTestImports = ours(p.XTestImports)
		graph[p.ImportPath] = &p
	}
	// A sanity check on the reading itself: an empty or misread graph would
	// pass every rule below.
	if graph["dataset"] == nil || !slices.Contains(graph["dataset"].Imports, "dataelem") {
		return nil, fmt.Errorf("go list did not report dataset importing dataelem; its output is not what this test reads:\n%s", out)
	}
	return graph, nil
}

// rel turns an import path of the module into its path relative to the
// module, "." for the module root, and leaves any other path as it is.
func rel(path string) string {
	if path == modulePath {
		return "."
	}
	return strings.TrimPrefix(path, modulePath+"/")
}

// ours keeps the module's own packages, relative to the module.
func ours(paths []string) []string {
	var out []string
	for _, p := range paths {
		if p == modulePath || strings.HasPrefix(p, modulePath+"/") {
			out = append(out, rel(p))
		}
	}
	return out
}

// layerOf gives a package's rank, false when it has none.
func layerOf(path string) (float64, bool) {
	if strings.HasPrefix(path, "examples/") || strings.HasPrefix(path, "scripts/") {
		return lTop, true
	}
	l, ok := layers[path]
	return l, ok
}

// sortedKeys gives the graph's packages in order, so failures read the same
// on every run.
func sortedKeys(graph map[string]*archPackage) []string {
	keys := make([]string, 0, len(graph))
	for k := range graph {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Every package of the module has a layer, and every layer in the table
// names a package that exists, so the table is the module as it is.
func TestArchEveryPackageHasALayer(t *testing.T) {
	graph := moduleGraph(t)
	for _, path := range sortedKeys(graph) {
		if _, ok := layerOf(path); !ok {
			t.Errorf("package %s has no layer: add it to layers in arch_test.go", path)
		}
	}
	for path := range layers {
		if graph[path] == nil {
			t.Errorf("layers names %s, which is not a package of the module", path)
		}
	}
}

// Rule 1: a package imports only its own layer or a lower one, apart from
// the imports in layerExceptions, which must still be there (an exception
// the code no longer needs is removed from the table).
func TestArchRule1ImportsGoDown(t *testing.T) {
	graph := moduleGraph(t)
	used := map[[2]string]bool{}
	for _, path := range sortedKeys(graph) {
		from, ok := layerOf(path)
		if !ok || from == lTop {
			continue
		}
		for _, imp := range graph[path].Imports {
			to, ok := layerOf(imp)
			if !ok || to <= from {
				continue
			}
			edge := [2]string{path, imp}
			if _, allowed := layerExceptions[edge]; allowed {
				used[edge] = true
				continue
			}
			t.Errorf("%s (layer %g) imports %s (layer %g): a package imports only its own layer or a lower one", path, from, imp, to)
		}
	}
	for edge := range layerExceptions {
		if !used[edge] {
			t.Errorf("layerExceptions allows %s -> %s, which the code no longer does: remove it from the table", edge[0], edge[1])
		}
	}
}

// Rule 2: the foundation imports only the foundation, and tag and uid,
// which everything imports, import no package of the module at all.
func TestArchRule2Foundation(t *testing.T) {
	graph := moduleGraph(t)
	for _, path := range sortedKeys(graph) {
		if l, _ := layerOf(path); l != l0 {
			continue
		}
		for _, imp := range graph[path].Imports {
			if l, _ := layerOf(imp); l != l0 {
				t.Errorf("foundation package %s imports %s, which is not in the foundation", path, imp)
			}
		}
	}
	for _, path := range []string{"tag", "uid"} {
		if imps := graph[path].Imports; len(imps) > 0 {
			t.Errorf("%s imports %v; it must import no package of the module", path, imps)
		}
	}
}

// Rule 3: a codec never reaches the data model or the I/O packages, even
// indirectly. The codecs are what a caller links to decode a frame; they
// work on bytes.
func TestArchRule3CodecsWorkOnBytes(t *testing.T) {
	graph := moduleGraph(t)
	for _, path := range sortedKeys(graph) {
		if l, _ := layerOf(path); l != l1 {
			continue
		}
		for _, dep := range graph[path].Deps {
			if l, _ := layerOf(dep); l >= l2Element && l <= l3 {
				t.Errorf("codec %s depends on %s", path, dep)
			}
		}
	}
}

// Rule 4: nothing below the services depends on a service or on the
// command, even indirectly.
func TestArchRule4NoServiceBelowServices(t *testing.T) {
	graph := moduleGraph(t)
	services := []string{"network", "dicomweb", "dcmstore", "cli", "internal/cli"}
	for _, path := range sortedKeys(graph) {
		if l, _ := layerOf(path); l >= l5Network {
			continue
		}
		for _, dep := range graph[path].Deps {
			if slices.Contains(services, dep) {
				t.Errorf("%s depends on %s", path, dep)
			}
		}
	}
}

// Rule 5: network depends on neither dicomweb nor dcmstore, and those two do
// not depend on each other: each service can be linked without the others.
func TestArchRule5ServicesStandAlone(t *testing.T) {
	graph := moduleGraph(t)
	forbidden := map[string][]string{
		"network":  {"dicomweb", "dcmstore"},
		"dicomweb": {"dcmstore"},
		"dcmstore": {"dicomweb"},
	}
	for path, deps := range forbidden {
		for _, dep := range graph[path].Deps {
			if slices.Contains(deps, dep) {
				t.Errorf("%s depends on %s", path, dep)
			}
		}
	}
}

// Rule 6: only the command imports internal/cli, test files included, and
// beside it only cli, whose aliases keep 1.12's names building; nothing in
// the module imports cli. internal/cli is the command's implementation, not
// a library.
func TestArchRule6OnlyTheCommandImportsCLI(t *testing.T) {
	graph := moduleGraph(t)
	importers := map[string][]string{"internal/cli": {".", "cli"}, "cli": nil}
	for _, path := range sortedKeys(graph) {
		p := graph[path]
		for imported, allowed := range importers {
			if path == imported || slices.Contains(allowed, path) {
				continue
			}
			for _, list := range [][]string{p.Imports, p.TestImports, p.XTestImports} {
				if slices.Contains(list, imported) {
					t.Errorf("%s imports %s", path, imported)
				}
			}
		}
	}
}

// Rule 6a: cli holds aliases and nothing else: a type declaration is an
// alias of internal/cli's, and a function only calls internal/cli's of the
// same name. Code added there would be a second copy of the command.
func TestArchRule6aCLIIsAliasesOnly(t *testing.T) {
	graph := moduleGraph(t)
	p := graph["cli"]
	fset := token.NewFileSet()
	for _, name := range p.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				if d.Tok == token.IMPORT {
					continue
				}
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || !ts.Assign.IsValid() {
						t.Errorf("cli/%s: %s declares something other than an alias", name, d.Tok)
						continue
					}
					if sel, ok := ts.Type.(*ast.SelectorExpr); !ok || sel.Sel.Name != ts.Name.Name {
						t.Errorf("cli/%s: type %s is not an alias of internal/cli's %s", name, ts.Name.Name, ts.Name.Name)
					}
				}
			case *ast.FuncDecl:
				if d.Recv != nil || len(d.Body.List) != 1 {
					t.Errorf("cli/%s: func %s is not a one-line wrapper", name, d.Name.Name)
					continue
				}
				var call *ast.CallExpr
				switch st := d.Body.List[0].(type) {
				case *ast.ReturnStmt:
					if len(st.Results) == 1 {
						call, _ = st.Results[0].(*ast.CallExpr)
					}
				case *ast.ExprStmt:
					call, _ = st.X.(*ast.CallExpr)
				}
				if call == nil {
					t.Errorf("cli/%s: func %s does not only call internal/cli", name, d.Name.Name)
					continue
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != d.Name.Name {
					t.Errorf("cli/%s: func %s does not call internal/cli's %s", name, d.Name.Name, d.Name.Name)
				}
			}
		}
	}
}

// Rule 7: the test helpers are imported only from test files.
func TestArchRule7TestHelpersOnlyInTests(t *testing.T) {
	graph := moduleGraph(t)
	for _, path := range sortedKeys(graph) {
		for _, imp := range graph[path].Imports {
			if slices.Contains(testOnly, imp) {
				t.Errorf("%s imports the test helper %s outside its tests", path, imp)
			}
		}
	}
}

// Rule 8: a legacy package gets no new importer, test files included; the
// package's own tests do not count.
func TestArchRule8LegacyGetsNoNewImporter(t *testing.T) {
	graph := moduleGraph(t)
	for _, path := range sortedKeys(graph) {
		p := graph[path]
		for legacy, allowed := range legacyImporters {
			if path == legacy || slices.Contains(allowed, path) {
				continue
			}
			for _, list := range [][]string{p.Imports, p.TestImports, p.XTestImports} {
				if slices.Contains(list, legacy) {
					t.Errorf("%s imports the legacy package %s", path, legacy)
					break
				}
			}
		}
	}
}

// Rule 9: the dependency closure of filereader/attributes holds none of the
// codec packages, so a change that brings one back fails here rather than in
// someone's binary.
func TestArchRule9AttributesLinkNoCodec(t *testing.T) {
	graph := moduleGraph(t)
	deps := graph["filereader/attributes"].Deps
	if !slices.Contains(deps, "internal/filereader") {
		t.Fatalf("go list did not list the parser among the dependencies of filereader/attributes, so its output is not what this test reads: %v", deps)
	}
	for _, p := range attributesNotLinked {
		if slices.Contains(deps, p) {
			t.Errorf("%s is in the dependency closure of filereader/attributes", p)
		}
	}
	t.Logf("module packages linked by filereader/attributes: %v", deps)
}

// Rule 10: dicomweb uses only the network identifiers in
// dicomwebUsesFromNetwork, and every one listed is still used.
func TestArchRule10DicomwebUsesAgreedNetworkNames(t *testing.T) {
	graph := moduleGraph(t)
	p := graph["dicomweb"]
	used := map[string]bool{}
	deprecated := 0
	fset := token.NewFileSet()
	for _, name := range p.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		local := ""
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); path == modulePath+"/network" {
				local = "network"
				if imp.Name != nil {
					local = imp.Name.Name
				}
			}
		}
		if local == "" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if fn, ok := n.(*ast.FuncDecl); ok && isDeprecated(fn.Doc) {
				deprecated++
				return false
			}
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == local {
					used[sel.Sel.Name] = true
				}
			}
			return true
		})
	}
	if len(used) == 0 {
		t.Fatal("found no use of network in dicomweb, so the parsing above is not reading what it should")
	}
	if deprecated == 0 {
		t.Fatal("found no Deprecated function in a dicomweb file that imports network, so the exemption above is not reading what it should")
	}
	for _, name := range slices.Sorted(maps.Keys(used)) {
		if !slices.Contains(dicomwebUsesFromNetwork, name) {
			t.Errorf("dicomweb uses network.%s, which is not in dicomwebUsesFromNetwork: decide whether it belongs in network before adding it", name)
		}
	}
	for _, name := range dicomwebUsesFromNetwork {
		if !used[name] {
			t.Errorf("dicomwebUsesFromNetwork lists network.%s, which dicomweb no longer uses: remove it", name)
		}
	}
}

// A model leaf imports only L0 and other leaves, so that dataelem,
// which imports the leaves, can never be reached back from one. waveforms is
// the one that matters: dataelem's exported waveform functions name its
// types, so dataelem imports it, and an import of dataelem, dataset or
// anything else above the leaves from waveforms would be a cycle or an upward edge
// waiting to happen. Moving the waveform code out of dataelem instead would
// remove those exported functions (F13 of the 1.13 review).
func TestArchModelLeavesStayLeaves(t *testing.T) {
	graph := moduleGraph(t)
	for _, path := range sortedKeys(graph) {
		if l, _ := layerOf(path); l != l2Leaf {
			continue
		}
		for _, imp := range graph[path].Imports {
			if l, _ := layerOf(imp); l > l2Leaf {
				t.Errorf("model leaf %s imports %s: a leaf imports only L0 and other leaves", path, imp)
			}
		}
	}
}

// Rule 11: dcmstore imports network only in the files that serve DIMSE (its
// Handler: handler.go, stream.go and instanceretrieve.go). The store, its
// index, queries and views are written against the service models, so they
// can be used, and tested, with no association in sight (F6 of the 1.13
// review).
func TestArchRule11DcmstoreUsesNetworkOnlyToServeDIMSE(t *testing.T) {
	graph := moduleGraph(t)
	p := graph["dcmstore"]
	dimse := []string{"handler.go", "stream.go", "instanceretrieve.go"}
	fset := token.NewFileSet()
	importers := 0
	for _, name := range p.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); path == modulePath+"/network" {
				importers++
				if !slices.Contains(dimse, name) {
					t.Errorf("dcmstore/%s imports network: only the DIMSE handler files (%v) may", name, dimse)
				}
			}
		}
	}
	if importers == 0 {
		t.Fatal("no dcmstore file imports network, so the parsing above is not reading what it should")
	}
}
