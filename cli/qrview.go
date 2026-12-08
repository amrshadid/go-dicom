package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// viewFlag is the -view flag of findscu, movescu and getscu: the
// Query/Retrieve View (0008,0053) to query or retrieve in (PS3.4
// C.4.1.2.2.2, C.4.2.2.2.2, C.4.3.2.2.2). It proposes Enhanced Multi-Frame
// Image Conversion by SOP Class Extended Negotiation for the Query/Retrieve
// models, byte 5 of a C-FIND class's field (Table C.5-1) and byte 2 of a
// C-MOVE or C-GET class's (Table C.5-3), and names the view in the
// identifier only when the peer agreed, as C.4.1.1.3.1 requires ("It shall
// not be included otherwise").
type viewFlag struct {
	value string
	view  multiframe.View
}

func (v *viewFlag) add(fs *flag.FlagSet) {
	fs.StringVar(&v.value, "view", "", "Query/Retrieve View, classic or enhanced: the archive's enhanced CT, MR "+
		"and PET images as Classic images, or its Classic ones as enhanced (PS3.4 C.4.1.2.2.2). Proposes "+
		"Enhanced Multi-Frame Image Conversion; the command fails if the peer does not agree")
}

// parse reads the flag, and refuses it on a model that has no view.
func (v *viewFlag) parse(hierarchy bool) error {
	if v.value == "" {
		return nil
	}
	view, err := multiframe.ParseView(strings.ToUpper(strings.TrimSpace(v.value)))
	if err != nil || view == multiframe.DefaultView {
		return fmt.Errorf("-view is classic or enhanced, not %q", v.value)
	}
	if !hierarchy {
		return fmt.Errorf("-view applies to the Patient Root, Study Root and Patient/Study Only models")
	}
	v.view = view
	return nil
}

// propose adds to ext the proposal of Enhanced Multi-Frame Image Conversion
// for each class, and returns ext, made if it was nil.
func (v *viewFlag) propose(ext *network.ExtendedNegotiation, find bool, classes ...string) *network.ExtendedNegotiation {
	if v.view == multiframe.DefaultView {
		return ext
	}
	if ext == nil {
		ext = &network.ExtendedNegotiation{}
	}
	info := network.RetrieveExtendedNegotiation{EnhancedConversion: true}.Encode()
	if find {
		info = network.QueryExtendedNegotiation{EnhancedConversion: true}.Encode()
	}
	for _, class := range classes {
		ext.SOPClassExtended = append(ext.SOPClassExtended,
			network.SOPClassExtendedNegotiation{SOPClassUID: class, ServiceData: info})
	}
	return ext
}

// name checks that the peer agreed for the model the request goes on, and
// adds the view to the identifier.
func (v *viewFlag) name(assoc *network.Association, model string, find bool, identifier *dataset.Dataset) error {
	if v.view == multiframe.DefaultView {
		return nil
	}
	agreed := false
	if assoc != nil {
		if info, ok := assoc.AgreedSOPClassExtended(model); ok {
			if find {
				agreed = network.DecodeQueryExtendedNegotiation(info).EnhancedConversion
			} else {
				agreed = network.DecodeRetrieveExtendedNegotiation(info).EnhancedConversion
			}
		}
	}
	if !agreed {
		return fmt.Errorf("the peer did not agree to Enhanced Multi-Frame Image Conversion for %s, so -view "+
			"cannot be named (PS3.4 C.4.1.1.3.1)", model)
	}
	identifier.Remove(tag.New(0x0008, 0x0053))
	return identifier.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0053), dataelem.CS, v.view.String()))
}

// firstAccepted is the first of the classes the peer accepted a context for.
func firstAccepted(assoc *network.Association, classes ...string) (string, bool) {
	if assoc == nil {
		return "", false
	}
	for _, class := range classes {
		if _, ok := network.FindPresentationContextID(assoc.AcceptedContexts(), class); ok {
			return class, true
		}
	}
	return "", false
}

// legacyConvertedContexts adds storage contexts for the Legacy Converted
// Enhanced CT, MR and PET classes, which an ENHANCED view sends and the
// default C-GET contexts do not propose, with the SCP role for each.
func legacyConvertedContexts(contexts []network.PresentationContextItem,
	roles []network.SCPSCURoleSelection) ([]network.PresentationContextItem, []network.SCPSCURoleSelection) {
	have := map[string]bool{}
	for _, c := range contexts {
		have[c.AbstractSyntax] = true
	}
	for _, kind := range []multiframe.Kind{multiframe.CT, multiframe.MR, multiframe.PET} {
		class := kind.LegacyConvertedSOPClass()
		if have[class] {
			continue
		}
		contexts = append(contexts, network.PresentationContextItem{
			ID:               byte(2*len(contexts) + 1),
			AbstractSyntax:   class,
			TransferSyntaxes: []string{network.ExplicitVRLittleEndianUID, network.ImplicitVRLittleEndianUID},
		})
		roles = append(roles, network.SCPSCURoleSelection{SOPClassUID: class, SCPRole: true})
	}
	return contexts, roles
}
