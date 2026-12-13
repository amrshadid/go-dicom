package cli

import (
	"encoding/binary"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// qrModel is an information model findscu, movescu and getscu name with
// -model: its FIND, MOVE and GET classes, empty for an operation it does
// not have.
type qrModel struct {
	name, find, move, get string
	// hierarchy is set for the models rooted at a patient or study, which
	// take a Query/Retrieve Level and the patient keys.
	hierarchy bool
}

// qrModels are the models -model names, in the order -help lists them.
var qrModels = []qrModel{
	{"patient", network.PatientRootQueryRetrieveFind, network.PatientRootQueryRetrieveMove,
		network.PatientRootQueryRetrieveGet, true},
	{"study", network.StudyRootQueryRetrieveFind, network.StudyRootQueryRetrieveMove,
		network.StudyRootQueryRetrieveGet, true},
	{"patient-study-only", network.PatientStudyOnlyQueryRetrieveFind, network.PatientStudyOnlyQueryRetrieveMove,
		network.PatientStudyOnlyQueryRetrieveGet, true},
	{"worklist", network.ModalityWorklistInformationModelFindUID, "", "", false},
	{"ups-pull", network.UnifiedProcedureStepPullUID, "", "", false},
	{"ups-watch", network.UnifiedProcedureStepWatchUID, "", "", false},
	{"ups-query", network.UnifiedProcedureStepQueryUID, "", "", false},
	{"hanging-protocol", network.HangingProtocolInformationModelFindUID, network.HangingProtocolInformationModelMoveUID,
		network.HangingProtocolInformationModelGetUID, false},
	{"color-palette", network.ColorPaletteInformationModelFindUID, network.ColorPaletteInformationModelMoveUID,
		network.ColorPaletteInformationModelGetUID, false},
	{"generic-implant-template", network.GenericImplantTemplateInformationModelFindUID,
		network.GenericImplantTemplateInformationModelMoveUID, network.GenericImplantTemplateInformationModelGetUID, false},
	{"implant-assembly-template", network.ImplantAssemblyTemplateInformationModelFindUID,
		network.ImplantAssemblyTemplateInformationModelMoveUID, network.ImplantAssemblyTemplateInformationModelGetUID, false},
	{"implant-template-group", network.ImplantTemplateGroupInformationModelFindUID,
		network.ImplantTemplateGroupInformationModelMoveUID, network.ImplantTemplateGroupInformationModelGetUID, false},
	{"defined-procedure-protocol", network.DefinedProcedureProtocolInformationModelFindUID,
		network.DefinedProcedureProtocolInformationModelMoveUID, network.DefinedProcedureProtocolInformationModelGetUID, false},
	{"protocol-approval", network.ProtocolApprovalInformationModelFindUID, network.ProtocolApprovalInformationModelMoveUID,
		network.ProtocolApprovalInformationModelGetUID, false},
	{"composite-instance-root", "", network.CompositeInstanceRootRetrieveMoveUID,
		network.CompositeInstanceRootRetrieveGetUID, false},
	{"without-bulk-data", "", "", network.CompositeInstanceRetrieveWithoutBulkDataUID, false},
}

// modelNames lists the names of the models that have the operation has
// picks (findClass, moveClass or getClass), for a flag's help.
func modelNames(has func(qrModel) string) string {
	var names []string
	for _, m := range qrModels {
		if has(m) != "" {
			names = append(names, m.name)
		}
	}
	return strings.Join(names, ", ")
}

// lookupModel finds the model -model names, which must have the operation
// has picks; operation names it, and others names the commands that do.
func lookupModel(name string, has func(qrModel) string, operation string) (qrModel, error) {
	for _, m := range qrModels {
		if m.name != strings.ToLower(strings.TrimSpace(name)) {
			continue
		}
		if has(m) == "" {
			return m, fmt.Errorf("-model %s has no %s; %s", m.name, operation, otherCommands(m))
		}
		return m, nil
	}
	return qrModel{}, fmt.Errorf("unknown -model %q; one of %s", name, modelNames(has))
}

// otherCommands says which commands reach a model.
func otherCommands(m qrModel) string {
	var commands []string
	if m.find != "" {
		commands = append(commands, "findscu")
	}
	if m.move != "" {
		commands = append(commands, "movescu")
	}
	if m.get != "" {
		commands = append(commands, "getscu")
	}
	return "use " + strings.Join(commands, " or ")
}

func findClass(m qrModel) string { return m.find }
func moveClass(m qrModel) string { return m.move }
func getClass(m qrModel) string  { return m.get }

// retrieveModelFlags are the flags movescu and getscu share for a
// retrieval on a model named by -model: the instances, and the frames of a
// FRAME level Composite Instance Root retrieval.
type retrieveModelFlags struct {
	model    string
	instance string
	frames   string
}

func (f *retrieveModelFlags) add(fs *flag.FlagSet, has func(qrModel) string) {
	fs.StringVar(&f.model, "model", "", "Information model to retrieve on, instead of the first of Patient Root, "+
		"Study Root and Patient/Study Only the peer accepts: "+modelNames(has))
	fs.StringVar(&f.instance, "instance", "", "SOP Instance UID to retrieve, or several separated by commas: "+
		"the key of the non-patient models, Composite Instance Root and Without Bulk Data, and of IMAGE level")
	fs.StringVar(&f.frames, "frames", "", "With -model composite-instance-root: the frames to retrieve, as "+
		"numbers from 1 separated by commas (Simple Frame List); the archive sends a new instance of them")
}

// identifier builds the identifier of a retrieval on m: level, study and
// series for a patient or study model, as before, and the instances and
// frames of the others.
func (f *retrieveModelFlags) identifier(m qrModel, level, study, series string) (*dataset.Dataset, error) {
	ds := dataset.NewDataset()
	add := func(t tag.Tag, vr dataelem.VR, value string) {
		_ = ds.Add(dataelem.NewDataElement(t, vr, []byte(value)))
	}
	uids := strings.ReplaceAll(f.instance, ",", `\`)
	if f.frames != "" && m.name != "composite-instance-root" {
		return nil, fmt.Errorf("-frames needs -model composite-instance-root")
	}
	switch {
	case f.model == "" || m.hierarchy:
		// A C-GET or C-MOVE names the unique key of its level (PS3.4
		// C.4.2.2.1); a peer refuses one that does not, with A900.
		given := map[string]string{"STUDY": study, "SERIES": series, "IMAGE": uids}
		flags := map[string]string{"STUDY": "-study", "SERIES": "-series", "IMAGE": "-instance"}
		if flag, known := flags[strings.ToUpper(level)]; known && given[strings.ToUpper(level)] == "" {
			return nil, fmt.Errorf("-level %s retrieves what %s names; pass it (PS3.4 C.4.2.2.1)", level, flag)
		}
		add(tag.New(0x0008, 0x0052), dataelem.CS, level)
		if study != "" {
			add(tag.New(0x0020, 0x000D), dataelem.UI, study)
		}
		if series != "" {
			add(tag.New(0x0020, 0x000E), dataelem.UI, series)
		}
		if uids != "" {
			add(tag.New(0x0008, 0x0018), dataelem.UI, uids)
		}
		return ds, nil
	case uids == "":
		return nil, fmt.Errorf("-model %s names instances by SOP Instance UID; pass -instance", m.name)
	}
	switch m.name {
	case "composite-instance-root":
		if f.frames == "" {
			add(tag.New(0x0008, 0x0052), dataelem.CS, "IMAGE")
			break
		}
		frames, err := frameList(f.frames)
		if err != nil {
			return nil, err
		}
		add(tag.New(0x0008, 0x0052), dataelem.CS, "FRAME")
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1161), dataelem.UL, frames))
	case "without-bulk-data":
		add(tag.New(0x0008, 0x0052), dataelem.CS, "IMAGE")
	}
	// The non-patient models have no Query/Retrieve Level (PS3.4 U.4.2).
	add(tag.New(0x0008, 0x0018), dataelem.UI, uids)
	return ds, nil
}

// frameList encodes -frames as a Simple Frame List, UL values in little
// endian.
func frameList(spec string) ([]byte, error) {
	var out []byte
	for _, part := range strings.Split(spec, ",") {
		n, err := strconv.ParseUint(strings.TrimSpace(part), 10, 32)
		if err != nil || n == 0 {
			return nil, fmt.Errorf("-frames %q: want frame numbers from 1, separated by commas", spec)
		}
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
	}
	return out, nil
}
