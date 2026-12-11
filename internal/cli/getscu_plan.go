package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// How getscu chooses the storage classes it proposes. A C-GET sends the
// instances back on the requestor's own association, so an instance arrives
// only if its class has a presentation context there, and an association
// holds at most 128 (PS3.8 9.3.2.2: the IDs are the odd numbers 1 to 255).
// The registry has more than 230 storage classes, current and retired, so
// they cannot all be proposed at once. getscu:
//
//  1. asks first: a C-FIND at the IMAGE level under the same keys, for SOP
//     Class UID (0008,0016) and Available Transfer Syntax UID (0008,3002).
//     When it names the classes, those are proposed (with -class's), each
//     in the uncompressed syntaxes and the syntaxes reported for it, or the
//     common compressed ones when none was reported.
//  2. Otherwise, a peer that answers no C-FIND or leaves the class out:
//     DefaultGetContexts' classes first, with their compressed syntaxes,
//     and every other storage class of the UID registry, current and
//     retired, after them.
//
// What does not fit in one association goes in the next. Each association
// repeats the same C-GET, the archive sends what it has a context for, and
// getscu stops once the counts of the responses say every matching instance
// has arrived. A class is proposed on one association only, so no instance
// is received twice.

// getscuContextLimit is the presentation contexts one association holds. A
// variable so that a test can run the several-association path with a few
// classes.
var getscuContextLimit = 128

// getStorageClass is one storage class and the syntaxes it is proposed in besides
// the uncompressed ones.
type getStorageClass struct {
	uid    string
	extras []string
}

// getBatch is what one association proposes.
type getBatch struct {
	contexts []network.PresentationContextItem
	roles    []network.SCPSCURoleSelection
}

// uncompressedGetSyntaxes is the one context each class always has.
var uncompressedGetSyntaxes = []string{network.ExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID}

// planGetBatches packs classes, in order, into associations of at most limit
// contexts, each beginning with the retrieve classes. A class goes whole
// into one association: its uncompressed context and as many of its extras
// as fit there.
func planGetBatches(retrieve []string, classes []getStorageClass, limit int) []getBatch {
	var batches []getBatch
	var current *getBatch
	add := func(class string, syntaxes []string) {
		current.contexts = append(current.contexts, network.PresentationContextItem{
			ID: byte(2*len(current.contexts) + 1), AbstractSyntax: class, TransferSyntaxes: syntaxes})
	}
	open := func() {
		batches = append(batches, getBatch{})
		current = &batches[len(batches)-1]
		for _, r := range retrieve {
			add(r, uncompressedGetSyntaxes)
		}
	}
	open()
	placed := 0
	for _, class := range classes {
		if len(current.contexts)+1 > limit && placed > 0 {
			open()
			placed = 0
		}
		add(class.uid, uncompressedGetSyntaxes)
		current.roles = append(current.roles, network.SCPSCURoleSelection{SOPClassUID: class.uid, SCPRole: true})
		placed++
		for _, syntax := range class.extras {
			if len(current.contexts) >= limit {
				break
			}
			add(class.uid, []string{syntax})
		}
	}
	return batches
}

// fallbackGetClasses is step 2: the classes DefaultGetContexts proposes,
// images with the compressed syntaxes, then the rest of the registry's
// storage classes, after the classes named by -class.
func fallbackGetClasses(named []string) []getStorageClass {
	var classes []getStorageClass
	seen := map[string]bool{}
	push := func(class string, extras []string) {
		if !seen[class] {
			seen[class] = true
			classes = append(classes, getStorageClass{uid: class, extras: extras})
		}
	}
	for _, class := range named {
		push(class, network.GetCompressedSyntaxes())
	}
	for _, class := range network.GetDocumentClasses() {
		push(class, nil)
	}
	for _, class := range network.GetImageClasses() {
		push(class, network.GetCompressedSyntaxes())
	}
	for _, class := range append(network.AllStorageSOPClassUIDs(), network.RetiredStorageSOPClassUIDs()...) {
		push(class, nil)
	}
	return classes
}

// foundGetClasses is step 1: the classes the C-FIND reported, in the order
// it reported them, with -class's after them.
func foundGetClasses(found []string, syntaxes map[string][]string, named []string) []getStorageClass {
	var classes []getStorageClass
	seen := map[string]bool{}
	for _, class := range append(slices.Clone(found), named...) {
		if seen[class] {
			continue
		}
		seen[class] = true
		var extras []string
		for _, syntax := range syntaxes[class] {
			if !slices.Contains(uncompressedGetSyntaxes, syntax) && !slices.Contains(extras, syntax) {
				extras = append(extras, syntax)
			}
		}
		if len(syntaxes[class]) == 0 {
			extras = network.GetCompressedSyntaxes()
		}
		classes = append(classes, getStorageClass{uid: class, extras: extras})
	}
	return classes
}

var (
	findLevel           = tag.New(0x0008, 0x0052)
	findSOPClass        = tag.New(0x0008, 0x0016)
	findSOPInstance     = tag.New(0x0008, 0x0018)
	findStudy           = tag.New(0x0020, 0x000D)
	findSeries          = tag.New(0x0020, 0x000E)
	findAvailableSyntax = tag.New(0x0008, 0x3002)
)

// findIdentifier is the C-FIND of step 1 for the C-GET identifier get: the
// same keys at the IMAGE level, asking for the SOP class and the syntaxes
// the instance is available in.
func findIdentifier(get *dataset.Dataset) *dataset.Dataset {
	ds := get.Clone()
	_ = ds.Add(dataelem.NewDataElement(findLevel, dataelem.CS, []byte("IMAGE ")))
	for _, t := range []tag.Tag{findStudy, findSeries, findSOPInstance, findSOPClass, findAvailableSyntax} {
		if !ds.Contains(t) {
			_ = ds.Add(dataelem.NewDataElement(t, dataelem.UI, nil))
		}
	}
	return ds
}

// queriedClasses runs step 1's C-FIND on scu, associated for findClass. It
// returns the classes in the order reported and the syntaxes reported for
// each; no classes when a match carried none, which sends getscu to step 2.
func queriedClasses(ctx context.Context, scu *network.SCU, findClass string, get *dataset.Dataset) (
	[]string, map[string][]string, error) {
	results, err := scu.FindWithSOPClass(ctx, findClass, findIdentifier(get))
	if err != nil {
		return nil, nil, err
	}
	var classes []string
	syntaxes := map[string][]string{}
	complete := true
	for r := range results {
		if r.Err != nil {
			err = r.Err
			continue
		}
		if r.DataSet == nil {
			continue
		}
		class := strings.TrimRight(r.DataSet.TextOrEmpty(findSOPClass), "\x00 ")
		if class == "" {
			complete = false
			continue
		}
		if _, ok := syntaxes[class]; !ok {
			classes = append(classes, class)
			syntaxes[class] = nil
		}
		for _, syntax := range strings.Split(r.DataSet.TextOrEmpty(findAvailableSyntax), `\`) {
			syntax = strings.TrimRight(syntax, "\x00 ")
			if syntax != "" && !slices.Contains(syntaxes[class], syntax) {
				syntaxes[class] = append(syntaxes[class], syntax)
			}
		}
	}
	if err != nil {
		return nil, nil, err
	}
	if !complete {
		return nil, nil, errors.New("a match did not say its SOP class")
	}
	return classes, syntaxes, nil
}

// getClassFlag is -class: storage classes to propose besides those getscu
// chooses, by UID or by the UID registry's keyword or name. A UID the
// registry does not hold is taken as given: a private class, or one of a
// later edition.
type getClassFlag []string

func (f *getClassFlag) String() string { return strings.Join(*f, ",") }

func (f *getClassFlag) Set(value string) error {
	for _, v := range strings.Split(value, ",") {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		class, err := storageClassNamed(v)
		if err != nil {
			return err
		}
		*f = append(*f, class)
	}
	return nil
}

// storageClassNamed is the SOP class UID a -class value names.
func storageClassNamed(v string) (string, error) {
	if strings.Trim(v, "0123456789.") == "" {
		if info := uid.GetUIDInfo(v); info != nil && info.Type != "SOPClass" {
			return "", fmt.Errorf("-class %s: the registry has it as a %s, not a SOP class", v, info.Type)
		}
		return v, nil
	}
	for _, info := range uid.AllUIDInfos() {
		if info.Type == "SOPClass" && (strings.EqualFold(info.Keyword, v) || strings.EqualFold(info.Name, v)) {
			return info.UID, nil
		}
	}
	return "", fmt.Errorf("-class %s: no SOP class of that keyword or name in the UID registry", v)
}
