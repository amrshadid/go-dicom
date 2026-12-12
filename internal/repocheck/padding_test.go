package repocheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"testing"
)

// compress.PadToEven pads with a NUL, which is right for a binary value and
// wrong for text: PS3.5 6.2 pads every character string but a UID with a
// space, and a reader keeps a NUL as part of the value. Before 1.13 was
// released the lossy compression method and the values the STOW-RS server
// writes were padded with it, and an outside tool showed "ISO_10918_1" with a
// NUL after it. dataelem.PadToEven(vr, value) pads for the VR.
//
// binaryPadders are the functions allowed to call compress.PadToEven, each
// padding a value that is binary whatever the input: Pixel Data, an
// encapsulated document, or bulk data whose VR was checked to be binary.
var binaryPadders = []string{
	"capture.FromSamples",         // Pixel Data, OB or OW
	"dicomweb.transformPictures",  // Pixel Data
	"encapdoc.New",                // Encapsulated Document, OB
	"internal/cli.createFromXML",  // BulkData, refused unless vrfacts.IsBinary
	"internal/cli.inlineBulkData", // BulkDataURI, refused unless vrfacts.IsBinary
}

// TestOnlyBinaryValuesArePaddedWithNUL finds every call of compress.PadToEven
// outside tests and the compress package, and fails on one in a function not
// listed in binaryPadders.
func TestOnlyBinaryValuesArePaddedWithNUL(t *testing.T) {
	packages := modulePackages(t)
	fset := token.NewFileSet()
	found := map[string]bool{}
	for _, path := range sortedPaths(packages) {
		if path == "compress" {
			continue
		}
		p := packages[path]
		for _, name := range p.GoFiles {
			file := filepath.Join(p.Dir, name)
			f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "PadToEven" {
						return true
					}
					if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "compress" {
						return true
					}
					key := path + "." + fn.Name.Name
					found[key] = true
					if !slices.Contains(binaryPadders, key) {
						t.Errorf("%s: %s pads with compress.PadToEven, which writes a NUL. "+
							"Pad a value with dataelem.PadToEven(vr, value), which pads text with a space (PS3.5 6.2); "+
							"if this value is binary whatever the input, add %s to binaryPadders with the reason",
							fset.Position(call.Pos()), key, key)
					}
					return true
				})
			}
		}
	}
	if len(found) == 0 {
		t.Fatal("found no call of compress.PadToEven, so the parsing above is not reading what it should")
	}
	for _, key := range binaryPadders {
		if !found[key] {
			t.Errorf("binaryPadders lists %s, which no longer calls compress.PadToEven: remove it", key)
		}
	}
}
