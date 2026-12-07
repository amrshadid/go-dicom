package cli

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// A data set holds one element per tag, and PS3.5 7.1 allows each tag once,
// but the reader keeps every element a file has, and diff compares them: the
// second Patient's Name is compared with the second one of the other file.
// dataset.Diff compares data sets, so a file that repeats a tag is compared
// in layers, each a tree of elements with one of each tag in every data set,
// which is a data set.
//
// A layer is named by a path and an occurrence m. Its path is the sequences
// that lead to a data set, each the occurrence of its tag (the second
// Referenced Series Sequence is (0008,1115) occurrence 1). The layer holds the
// occurrence m of each tag of that data set, and the items on the way to it
// with nothing else, so that the paths and the item numbers are the ones of the
// file. The layer with no path and m = 0 is everything first of its tag.

type occurrence struct {
	tag tag.Tag
	n   int
}

type layerKey struct {
	path []occurrence
	m    int
}

// contextTag reports the elements a data set is read with: its character set,
// which text is decoded by, the private creators, which paths and names of
// private elements come from, and what resolves a VR. A layer past the first
// has them added, and a difference in one of them is the layer 0's to report.
func contextTag(t tag.Tag) bool {
	return t == specificCharacterSet || decidingTags[t] || t.IsPrivateCreator()
}

// layerKeys are the layers the groups of elements of both files need: the
// first, and one for each occurrence past the first of a tag in any data set
// reached by a path.
func layerKeys(groups ...[]*filereader.DataElementValue) []layerKey {
	most := map[string]int{}
	paths := map[string][]occurrence{}
	var walk func(elems []*filereader.DataElementValue, path []occurrence)
	walk = func(elems []*filereader.DataElementValue, path []occurrence) {
		name := pathName(path)
		paths[name] = path
		seen := map[tag.Tag]int{}
		for _, e := range elems {
			seen[e.Tag]++
			most[name] = max(most[name], seen[e.Tag])
			for _, item := range e.Items {
				walk(item.Elements, append(slices.Clone(path), occurrence{e.Tag, seen[e.Tag] - 1}))
			}
		}
	}
	for _, g := range groups {
		walk(g, nil)
	}
	keys := []layerKey{{nil, 0}}
	names := make([]string, 0, len(paths))
	for n := range paths {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		for m := 1; m < most[n]; m++ {
			keys = append(keys, layerKey{paths[n], m})
		}
	}
	return keys
}

func pathName(path []occurrence) string {
	var b strings.Builder
	for _, o := range path {
		b.WriteString(o.tag.String() + "#" + strconv.Itoa(o.n) + "/")
	}
	return b.String()
}

// layerTree is the elements of a layer, with where it was cut from.
type layerTree struct {
	elems []*filereader.DataElementValue
	// carried are the tags added to the data set the layer is about, as
	// context, and not elements of it.
	carried map[tag.Tag]bool
	// size is how many elements each item had in the file, for a report that
	// says how big an item is.
	size map[*filereader.SequenceItemValue]int
}

// project cuts layer key out of the elements of a file.
func project(elems []*filereader.DataElementValue, key layerKey) layerTree {
	t := layerTree{carried: map[tag.Tag]bool{}, size: map[*filereader.SequenceItemValue]int{}}
	t.elems = t.cut(elems, key.path, key.m)
	return t
}

// cut is the elements of one data set that are in the layer. path is what
// is left of the layer's path from this data set.
func (t *layerTree) cut(elems []*filereader.DataElementValue, path []occurrence, m int) []*filereader.DataElementValue {
	var out []*filereader.DataElementValue
	have := map[tag.Tag]bool{}
	seen := map[tag.Tag]int{}
	for _, e := range elems {
		n := seen[e.Tag]
		seen[e.Tag]++
		want, onPath, next := n == m && len(path) == 0, len(path) > 0, path
		if onPath {
			want = e.Tag == path[0].tag && n == path[0].n
			next = path[1:]
		}
		if !want {
			continue
		}
		have[e.Tag] = true
		out = append(out, t.copyElement(e, onPath, next, m))
	}
	// What the data set is read with, where the layer has none of its own.
	if m > 0 || len(path) > 0 {
		done := map[tag.Tag]bool{}
		for _, e := range elems {
			if contextTag(e.Tag) && !have[e.Tag] && !done[e.Tag] {
				done[e.Tag] = true
				out = append(out, e)
				if len(path) == 0 {
					t.carried[e.Tag] = true
				}
			}
		}
	}
	return out
}

// copyElement is an element with its items cut as the layer says: on down the
// path, to the layer itself where the path ends at it, and to the first of
// each tag where the element is not on the path.
func (t *layerTree) copyElement(e *filereader.DataElementValue, onPath bool, path []occurrence, m int) *filereader.DataElementValue {
	c := *e
	if e.Items == nil {
		return &c
	}
	c.Items = make([]*filereader.SequenceItemValue, len(e.Items))
	for i, item := range e.Items {
		ci := *item
		if onPath {
			ci.Elements = t.cut(item.Elements, path, m)
		} else {
			ci.Elements = t.cut(item.Elements, nil, 0)
		}
		t.size[&ci] = len(item.Elements)
		c.Items[i] = &ci
	}
	return &c
}

// order is where a difference of a layer comes in the file: the tag, the
// occurrence of it and the item at each step, which is the order the elements
// are compared in. The occurrence is the layer's at the end of its path, and
// the first below.
func (k layerKey) order(steps []dataset.PathStep) [][3]int {
	out := make([][3]int, len(steps))
	for i, s := range steps {
		occ := 0
		switch {
		case i < len(k.path):
			occ = k.path[i].n
		case i == len(k.path):
			occ = k.m
		}
		out[i] = [3]int{int(s.Tag), occ, s.Item}
	}
	return out
}

func compareOrder(a, b [][3]int) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		for j := range 3 {
			if c := cmp.Compare(a[i][j], b[i][j]); c != 0 {
				return c
			}
		}
	}
	return cmp.Compare(len(a), len(b))
}
