package dicomweb

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/video"
)

// Which transfer syntax an instance is retrieved in, and whether it has to be
// transcoded for it (PS3.18 8.7.3.5).
//
// The server sent an instance as stored, decoded it for Explicit VR Little
// Endian, and served any other syntax only to the instances already in it.
// A viewer asking for JPEG 2000 Lossless of a study held uncompressed was
// refused, though nothing would be lost. Now a lossless syntax is made with
// dataset.Dataset.Transcode, the library's one transcoder, and only a lossy
// one is refused: a lossy copy is a new instance, which needs a SOP Instance
// UID of its own (PS3.3 C.7.6.1.1.5), and a retrieve has no business minting
// one.

// InstanceForm is the form a request for instances is answered in.
type InstanceForm struct {
	// Syntax is the transfer syntax the instance is sent in: the
	// transfer-syntax parameter of its part.
	Syntax string
	// Transcode is set when Syntax is not the syntax the instance is held
	// in, so it has to be transcoded (dataset.Dataset.Transcode, lossless)
	// before it is sent. Without it the stored file is sent as it is.
	Transcode bool
	// Bare is set when the request asked for application/dicom alone, the
	// file with no multipart body around it, which only a request for one
	// instance can be given.
	Bare bool
}

// ChooseInstances picks the form a request for instances is answered in, from
// its Accept header or accept parameter, as this server reads them (PS3.18
// 8.7.3.5), for an instance held in storedSyntax: the form of the first
// entry, by q and then specificity (RFC 9110 12.5.1), that the instance can
// be given in, where
//
//   - transfer-syntax=*, or a request that accepts anything or says nothing,
//     is given the instance as stored;
//   - multipart/related; type="application/dicom" with no transfer-syntax asks
//     for Explicit VR Little Endian, the standard's default, except for a
//     video (MPEG-2, MPEG-4 AVC/H.264, HEVC/H.265), which is given as
//     stored: PS3.18 8.7.3.1 lets a server return lossy pixel data in its
//     own syntax when no syntax asked for applies, and decoding a whole
//     video to native samples (11 GB for a minute of 1080p) is not an
//     answer; a request that names Explicit VR Little Endian is still
//     refused for a video;
//   - a syntax named that is storedSyntax is given the instance as stored;
//   - a native syntax named, or a compressed lossless one this library codes,
//     is given the instance transcoded into it;
//   - a lossy syntax named that is not storedSyntax is refused, since the copy
//     would be a new instance needing a new SOP Instance UID.
//
// lossy says the pixels have been through a lossy coding, which Lossy Image
// Compression (0028,2110) records. As with ChooseFrames, they are then not
// coded again into another compressed syntax, lossless or not, whose name
// would say the image had lost nothing; they may still be decoded to a native
// syntax. An instance held in a syntax this library does not decode can be
// sent only as stored.
//
// The refusal, when no form will do, is a *RequestError of status 406.
func ChooseInstances(r *http.Request, storedSyntax string, lossy bool) (InstanceForm, error) {
	wants, refused := wantsOf(r)
	if refused != nil {
		return InstanceForm{}, refused
	}
	var err error
	for _, want := range wants {
		var form InstanceForm
		if form, err = chooseInstance(want, storedSyntax, lossy); err == nil {
			return form, nil
		}
	}
	return InstanceForm{}, err
}

// chooseInstance is ChooseInstances over what a request accepts, read.
func chooseInstance(want wanted, stored string, lossy bool) (InstanceForm, error) {
	target := want.transferSyntax
	if target == anyTransferSyntax || target == stored || (want.defaulted && video.IsSyntax(stored)) {
		return InstanceForm{Syntax: stored, Bare: want.bare}, nil
	}
	notAcceptable := func(format string, args ...any) error {
		return refuse(http.StatusNotAcceptable, "the instance is held in transfer syntax %s and cannot be sent in %s: %s",
			stored, target, fmt.Sprintf(format, args...))
	}
	if compress.IsEncapsulated(stored) {
		if _, err := compress.TransferSyntaxToCompressionType(stored); err != nil {
			return InstanceForm{}, notAcceptable("this server does not decode %s", stored)
		}
	}
	if compress.IsEncapsulated(target) {
		encoder, ok := dataset.PixelEncoderFor(target)
		switch {
		case lossySyntaxes[target]:
			return InstanceForm{}, notAcceptable("it is lossy, and a lossy copy is a new instance, " +
				"which needs a new SOP Instance UID that a retrieve does not assign")
		case !ok:
			return InstanceForm{}, notAcceptable("this server does not encode it")
		case lossy || lossySyntaxes[stored]:
			return InstanceForm{}, notAcceptable("the pixels are held lossy, and are not coded again as %s", encoder.Name)
		}
	}
	return InstanceForm{Syntax: target, Transcode: true, Bare: want.bare}, nil
}

// errNotThisInstance marks the refusal of transcodeInstance for an instance
// that cannot be given in the syntax asked, as opposed to a file that cannot
// be read: a retrieve of several leaves the first out and fails on the
// second.
type errNotThisInstance struct{ *requestError }

func (e errNotThisInstance) Unwrap() error { return e.requestError }

// transcodeInstance reads a stored Part 10 file whole and writes it again in
// syntax, losslessly. It returns an errNotThisInstance when the instance
// cannot be given in syntax: its pixels are lossy, which only the file says,
// or held in a syntax not decoded, or the coder cannot write the image (one
// written for 8 and 16 bits given 32). Any other error is a file that cannot
// be read or decoded.
func transcodeInstance(file io.Reader, syntax string) ([]byte, error) {
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		return nil, err
	}
	ds := parsed.GetDataset()
	notThis := func(err error) error {
		var refused *requestError
		if errors.As(err, &refused) {
			return errNotThisInstance{refused}
		}
		return errNotThisInstance{refuse(http.StatusNotAcceptable, "%v", err)}
	}
	if compress.IsEncapsulated(syntax) {
		// Lossy pixels are not coded again, and the request was read before
		// the file was: (0028,2110) is known only now.
		lossy := strings.TrimSpace(text(ds, tagLossyImageCompression)) == "01"
		if _, err := chooseInstance(wanted{transferSyntax: syntax}, ds.TransferSyntaxUID(), lossy); err != nil {
			return nil, notThis(err)
		}
		if compress.IsEncapsulated(ds.TransferSyntaxUID()) {
			// Decoded first, so that a stored file that will not decode is
			// told from a coder that will not write the image.
			if ds, err = ds.Transcode(explicitVRLittleEndian, dataset.TranscodeOptions{}); err != nil {
				if errors.Is(err, dataset.ErrUndecodedSyntax) {
					return nil, notThis(err)
				}
				return nil, err
			}
		}
	}
	out, err := ds.Transcode(syntax, dataset.TranscodeOptions{})
	if err != nil {
		if errors.Is(err, dataset.ErrUndecodedSyntax) || compress.IsEncapsulated(syntax) {
			return nil, notThis(err)
		}
		return nil, err
	}
	// The stored file's meta goes with it: what it said about where the
	// instance came from is not the transcoding's to drop.
	return encodeFileIn(parsed, out, syntax)
}
