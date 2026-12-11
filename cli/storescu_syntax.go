package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// storescu -syntax: send images in a transfer syntax of the caller's
// choosing, any the library writes. The compressed ones are named as
// compress -syntax names them, from the same table, and coded by the same
// coders with the same parameters; the uncompressed ones are named here,
// since compress writes none of them.

// nativeNames maps what -syntax accepts for an uncompressed syntax to its
// UID.
var nativeNames = map[string]string{
	"explicit":    network.ExplicitVRLittleEndianUID,
	"explicit-le": network.ExplicitVRLittleEndianUID,
	"implicit":    network.ImplicitVRLittleEndianUID,
	"implicit-le": network.ImplicitVRLittleEndianUID,
	"deflated":    network.DeflatedExplicitVRLittleEndianUID,
	"big-endian":  network.ExplicitVRBigEndianUID,
	"explicit-be": network.ExplicitVRBigEndianUID,
}

// nativeTargetNames lists them by their main names.
const nativeTargetNames = "explicit, implicit, deflated and big-endian (uncompressed)"

// nativeTitles are the uncompressed syntaxes' names, for what is printed.
var nativeTitles = map[string]string{
	network.ExplicitVRLittleEndianUID:         "Explicit VR Little Endian",
	network.ImplicitVRLittleEndianUID:         "Implicit VR Little Endian",
	network.DeflatedExplicitVRLittleEndianUID: "Deflated Explicit VR Little Endian",
	network.ExplicitVRBigEndianUID:            "Explicit VR Big Endian",
}

// storeTarget is -syntax read: the syntax, and for a compressed one its
// coder and the parameters it is given.
type storeTarget struct {
	uid, name string
	// coder is nil for an uncompressed syntax.
	coder  *compressTarget
	params compressParams
}

// readTarget reads -syntax and the parameters of a lossy one, refusing
// any given that the syntax does not take, and nil without -syntax.
func (c *StoreSCUCommand) readTarget(fs *flag.FlagSet) (*storeTarget, error) {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	lossyFlags := []string{"quality", "near", "ratio", "psnr", "distance", "chroma"}
	if c.syntax == "" {
		for _, name := range lossyFlags {
			if given[name] {
				return nil, fmt.Errorf("-%s is a parameter of -syntax, and no -syntax is given", name)
			}
		}
		return nil, nil
	}
	if c.jpegQuality > 0 {
		return nil, fmt.Errorf("-jpeg-quality and -syntax each choose the syntax to send in; "+
			"-jpeg-quality %d is -syntax jpeg -quality %d", c.jpegQuality, c.jpegQuality)
	}

	key := strings.ToLower(strings.TrimSpace(c.syntax))
	uid := key
	if named, ok := nativeNames[key]; ok {
		uid = named
	}
	if title, ok := nativeTitles[uid]; ok {
		for _, name := range lossyFlags {
			if given[name] {
				return nil, fmt.Errorf("-%s is not for %s, which is uncompressed", name, title)
			}
		}
		return &storeTarget{uid: uid, name: title}, nil
	}

	coder, err := findTarget(c.syntax)
	if err != nil {
		return nil, fmt.Errorf("-syntax: %w", err)
	}
	params := compressParams{quality: c.quality, near: c.near, ratio: c.ratio, psnr: c.psnr, distance: c.dist}
	if err := checkParams(coder, params, given["near"], given["distance"]); err != nil {
		return nil, err
	}
	if params.chroma422, err = checkChroma(coder, c.chroma); err != nil {
		return nil, err
	}
	return &storeTarget{uid: coder.uid, name: coder.name, coder: &coder, params: params}, nil
}

// convertForPeer returns ds in the target syntax when the peer accepted
// that syntax for its class, and ds as it is otherwise, saying which. Store
// then sends it on the context of its syntax.
//
// The data set given is not changed when the conversion fails: the coding
// is done on a copy.
func (t *storeTarget) convertForPeer(scu *network.SCU, ds *dataset.Dataset, sf storeFile) *dataset.Dataset {
	_, hasPixels := ds.Get(tag.New(0x7FE0, 0x0010))
	if t.coder != nil && !hasPixels {
		// No pixel data to code: it goes in its own syntax.
		return ds
	}
	accepted := false
	if assoc := scu.Association(); assoc != nil {
		for _, pc := range assoc.AcceptedContexts() {
			if pc.AbstractSyntax == sf.sopClass && pc.TransferSyntax == t.uid {
				accepted = true
			}
		}
	}
	if !accepted {
		fmt.Printf("  The peer does not accept %s for it; sending it as it is\n", t.name)
		return ds
	}

	out := ds.Clone()
	if t.coder == nil {
		// Uncompressed: the pixel data is decoded if it is not, and the
		// codec writes the data set in the byte order and form asked.
		if compress.IsEncapsulated(out.TransferSyntaxUID()) {
			if err := out.DecompressInPlace(); err != nil {
				fmt.Printf("  Not sent as %s, as it is instead: %s\n", t.name, withoutPrefix(err))
				return ds
			}
		}
		out.SetTransferSyntaxUID(t.uid)
		fmt.Printf("  As %s\n", t.name)
		return out
	}
	if err := t.coder.compress(out, t.params); err != nil {
		fmt.Printf("  Not sent as %s, as it is instead: %s\n", t.name, withoutPrefix(err))
		return ds
	}
	if t.coder.lossy(t.params) {
		fmt.Printf("  As %s, lossy; the SOP Instance UID is kept\n", t.name)
	} else {
		fmt.Printf("  As %s\n", t.name)
	}
	return out
}
