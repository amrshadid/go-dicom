package repocheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The names ending in WithContext the module exports today. In this library
// XWithContext is X with settings read from its context (the logger of
// config.WithLogger, config.StrictReading and the like) and the context is not
// watched for cancellation; a function that stops when its context is done is
// named XContext (compress.DeflateFrameContext, DecompressFrameContext).
// CONTRIBUTING states the rule.
//
// The list may shrink and may not grow: a new function that takes settings
// from a context is named after what it does, or XContext if it also honors
// cancellation, so that the suffix never again promises what one of these
// does not keep.
var withContextNames = []string{
	"charset.ConvertEncodingsWithContext",
	"charset.DecodeBytesWithContext",
	"charset.DecodePersonNameWithContext",
	"charset.EncodePersonNameWithContext",
	"charset.EncodeStringWithContext",
	"charset.NewCharacterSetWithContext",
	"dataelem.DataElement.GetPersonNameValueWithContext",
	"dataelem.DataElement.GetTextValueWithContext",
	"dataelem.DataElement.SetPersonNameValueWithContext",
	"dataelem.DataElement.SetTextValueWithContext",
	"dataset.Dataset.AddSequenceWithContext",
	"dataset.Dataset.AddWithContext",
	"dataset.Dataset.FromDICOMJSONStringWithContext",
	"dataset.Dataset.FromDICOMJSONWithContext",
	"dataset.Dataset.GetAllPersonNamesWithContext",
	"dataset.Dataset.GetAllTextValuesWithContext",
	"dataset.Dataset.GetCharacterSetWithContext",
	"dataset.Dataset.GetPersonNameWithContext",
	"dataset.Dataset.GetTextValueWithContext",
	"dataset.Dataset.SetCharacterSetWithContext",
	"dataset.Dataset.SetPersonNameWithContext",
	"dataset.Dataset.SetTextValueWithContext",
	"filereader.DICOMFile.DecodeAllPersonNamesWithContext",
	"filereader.DICOMFile.DecodeAllTextValuesWithContext",
	"filereader.DICOMFile.DecodePersonNameWithContext",
	"filereader.DICOMFile.DecodeTextValueWithContext",
	"filereader.DICOMFile.GetCharacterSetWithContext",
	"filereader.DICOMFile.GetPersonNameByTagWithContext",
	"filereader.DICOMFile.GetTextValueByTagWithContext",
	"filereader/attributes.DICOMJSONWithContext",
	"filereader/attributes.DecodeTextWithContext",
	"filereader/attributes.TextEncodingsWithContext",
	"filewriter.DICOMFileWriterWithCharset.AddPersonNameElementWithContext",
	"filewriter.DICOMFileWriterWithCharset.AddTextElementWithContext",
	"filewriter.DICOMFileWriterWithCharset.AddTextElementsWithContext",
	"filewriter.DICOMFileWriterWithCharset.EncodePersonNameValueWithContext",
	"filewriter.DICOMFileWriterWithCharset.EncodeTextValueWithContext",
}

// No exported function or method is added with a name ending in
// WithContext, and every one listed still exists.
func TestNoNewWithContextNames(t *testing.T) {
	packages := modulePackages(t)
	found := map[string]bool{}
	fset := token.NewFileSet()
	for _, path := range sortedPaths(packages) {
		p := packages[path]
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !fn.Name.IsExported() || !strings.HasSuffix(fn.Name.Name, "WithContext") {
					continue
				}
				key := path + "." + fn.Name.Name
				if fn.Recv != nil && len(fn.Recv.List) == 1 {
					recv := fn.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					if id, ok := recv.(*ast.Ident); ok {
						key = path + "." + id.Name + "." + fn.Name.Name
					}
				}
				found[key] = true
			}
		}
	}
	if len(found) == 0 {
		t.Fatal("found no WithContext name, so the parsing above is not reading what it should")
	}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		if !slices.Contains(withContextNames, name) {
			t.Errorf("%s is a new name ending in WithContext. In this library that suffix means settings carried "+
				"in the context and no cancellation (CONTRIBUTING, \"Context in names\"): name the function after what "+
				"it does, or XContext if it stops when its context is done", name)
		}
	}
	for _, name := range withContextNames {
		if !found[name] {
			t.Errorf("withContextNames lists %s, which no longer exists: remove it", name)
		}
	}
}
