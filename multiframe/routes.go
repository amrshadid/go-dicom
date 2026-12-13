package multiframe

import (
	"fmt"
	"sync"

	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// flat is one attribute of a module or macro table with the macros it includes
// expanded in place, at the depth it is nested to.
type flat struct {
	depth int
	tag   tag.Tag
	mask  uint32
	typ   validate.AttributeType
}

// expand lists the attributes of the table with the label, with each included
// table's rows put at the depth of the row that includes it.
func expand(label string, depth int, out []flat, seen map[string]bool) ([]flat, error) {
	t, ok := validate.LookupTable(label)
	if !ok {
		return nil, fmt.Errorf("multiframe: no attribute table %q in package validate", label)
	}
	if seen[label] {
		return out, nil // a table that includes itself (a sequence of items of its own kind)
	}
	seen[label] = true
	defer delete(seen, label)
	for _, r := range t.Rows {
		if r.Include != "" {
			var err error
			if out, err = expand(r.Include, depth+r.Depth, out, seen); err != nil {
				return nil, err
			}
			continue
		}
		out = append(out, flat{depth: depth + r.Depth, tag: tag.Tag(r.Tag), mask: r.Mask, typ: r.Type})
	}
	return out, nil
}

// macro is a Functional Group Macro of an IOD with what the conversion needs of
// its attribute table.
type macro struct {
	validate.FunctionalGroup
	// wrapper is the sequence the macro's table starts with, whose single item
	// holds the macro's attributes, as Plane Position Sequence (0020,9113)
	// holds Image Position (Patient). passThrough is set for a macro whose
	// sequence is itself a Classic attribute: Referenced Image Sequence
	// (0008,1140) and Real World Value Mapping Sequence (0040,9096) are the
	// same attribute in the macro as in the Classic image, and sit directly in
	// the functional group item.
	wrapper     tag.Tag
	passThrough bool
	// attributes are the attributes of the wrapper's item, at depth 1 of the
	// macro's table; required are those of Type 1.
	attributes []tag.Tag
	required   []tag.Tag
}

// passThroughSequences are the macro sequences that are Classic attributes
// themselves. Both are defined as a Functional Group by including a table of
// the same sequence that a Classic image holds at the top level: PS3.3
// C.7.6.16.2.5 (Referenced Image Macro, Table C.7.6.16-6) has Referenced Image
// Sequence (0008,1140), the General Image Module attribute of the same tag
// (Table C.7-9), and C.7.6.16.2.11 (Real World Value Mapping Macro, Table
// C.7.6.16-12) has Real World Value Mapping Sequence (0040,9096), the attribute
// of the Real World Value Mapping Module.
var passThroughSequences = map[tag.Tag]bool{
	tag.New(0x0008, 0x1140): true,
	tag.New(0x0040, 0x9096): true,
}

// routing is what package validate says about where the attributes of an IOD
// go: the macros of its Functional Group Macros table, and the attributes of its
// modules.
type routing struct {
	iod    *validate.IOD
	macros []macro
	// byTag maps an attribute of a macro's item (or a pass-through sequence)
	// to the macro it belongs to. An attribute that two macros hold goes to
	// the first of them in the IOD's table.
	byTag map[tag.Tag]*macro
	// module is every attribute of an IOD module at the top level of the data
	// set, with the repeating-group ones (the overlays, (60xx,eeee)) matched
	// by their mask.
	module map[tag.Tag]bool
	// notCarried is the attributes of the IOD's modules that hold nothing of a
	// Classic image (moduleNotCarried).
	notCarried map[tag.Tag]bool
	masked     []flat
	byMacro    map[string]*macro
}

var (
	routingMu    sync.Mutex
	routingCache = map[string]*routing{}
)

// routingFor is the routing of the IOD of a SOP Class.
func routingFor(sopClass string) (*routing, error) {
	routingMu.Lock()
	defer routingMu.Unlock()
	if r, ok := routingCache[sopClass]; ok {
		return r, nil
	}
	iod, ok := validate.IODForSOPClass(sopClass)
	if !ok {
		return nil, fmt.Errorf("multiframe: package validate has no IOD for SOP Class %s", sopClass)
	}
	r := &routing{iod: iod, byTag: map[tag.Tag]*macro{}, module: map[tag.Tag]bool{}, notCarried: map[tag.Tag]bool{}, byMacro: map[string]*macro{}}
	for _, m := range iod.Modules {
		rows, err := expand(m.Table, 0, nil, map[string]bool{})
		if err != nil {
			return nil, err
		}
		for _, f := range rows {
			if f.depth != 0 {
				continue
			}
			if moduleNotCarried[m.Module] {
				r.notCarried[f.tag] = true
				continue
			}
			if f.mask != 0 {
				r.masked = append(r.masked, f)
				continue
			}
			r.module[f.tag] = true
		}
	}
	r.macros = make([]macro, len(iod.FunctionalGroups))
	for i, fg := range iod.FunctionalGroups {
		m := &r.macros[i]
		m.FunctionalGroup = fg
		rows, err := expand(fg.Table, 0, nil, map[string]bool{})
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 || rows[0].depth != 0 {
			return nil, fmt.Errorf("multiframe: macro %q (Table %s) does not start with its sequence", fg.Macro, fg.Table)
		}
		m.wrapper = rows[0].tag
		m.passThrough = passThroughSequences[m.wrapper]
		for _, f := range rows[1:] {
			if f.depth == 1 {
				m.attributes = append(m.attributes, f.tag)
				if f.typ == validate.Type1 {
					m.required = append(m.required, f.tag)
				}
			}
		}
		r.byMacro[fg.Macro] = m
		if m.passThrough {
			if _, taken := r.byTag[m.wrapper]; !taken {
				r.byTag[m.wrapper] = m
			}
			continue
		}
		for _, t := range m.attributes {
			if _, taken := r.byTag[t]; !taken {
				r.byTag[t] = m
			}
		}
	}
	routingCache[sopClass] = r
	return r, nil
}

// inModule reports whether the IOD holds the attribute at the top level of one
// of its modules.
func (r *routing) inModule(t tag.Tag) bool {
	if r.module[t] {
		return true
	}
	for _, f := range r.masked {
		if uint32(t)&f.mask == uint32(f.tag)&f.mask {
			return true
		}
	}
	return false
}

// macroByWrapper finds the macro whose sequence is wrapper.
func (r *routing) macroByWrapper(wrapper tag.Tag) *macro {
	for i := range r.macros {
		if r.macros[i].wrapper == wrapper {
			return &r.macros[i]
		}
	}
	return nil
}
