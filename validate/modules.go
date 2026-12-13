package validate

import "github.com/amrshadid/go-dicom/tag"

// ModuleAttribute is an attribute of the top level of a module or macro
// attribute table of PS3.3, with the Type the table gives it.
type ModuleAttribute struct {
	Tag  tag.Tag
	Name string
	Type AttributeType
}

// ModuleAttributes lists the attributes a module's table names at the top
// level of the data set, in the table's order, the macros it includes at the
// top level expanded: what a writer copies from one instance to another to
// carry a module over, and what it checks for a Type 2 attribute it must
// write empty. label is the table's, as [LookupTable] takes it ("C.7-1" is
// the Patient module, "C.7-3" General Study). The attributes inside sequences
// are not listed, and nor is an attribute of a repeating group (such as an
// overlay's (60xx,0010)), which has no single tag. The second result is false
// for a label this package has no table for.
func ModuleAttributes(label string) ([]ModuleAttribute, bool) {
	if _, ok := tables[label]; !ok {
		return nil, false
	}
	var out []ModuleAttribute
	seen := map[uint32]bool{}
	for _, n := range cachedTree(label) {
		if n.deeper || n.row.Mask != 0 || n.row.Include != "" || seen[n.row.Tag] {
			continue
		}
		seen[n.row.Tag] = true
		out = append(out, ModuleAttribute{Tag: tag.Tag(n.row.Tag), Name: n.row.Name, Type: n.row.Type})
	}
	return out, true
}
