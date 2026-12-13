package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The commands that write a DICOM file (modify, compress, decompress,
// create) read, describe and write it through what is here, so each
// treats the file meta and a half-written output the same way.

// sopInstanceUIDTag is (0008,0018), and sopClassUIDTag (0008,0016).
var (
	sopInstanceUIDTag = tag.New(0x0008, 0x0018)
	sopClassUIDTag    = tag.New(0x0008, 0x0016)
)

// readInstance reads a whole DICOM file: its meta and its data set, pixel data
// included.
func readInstance(path string) (*filereader.DICOMFile, error) {
	return filereader.ReadFile(fileContext(), path, filereader.ReadOptions{})
}

// readForRewrite reads the file a command is about to change, and refuses
// one that is not DICOM: the reader salvages what it can and reports no
// error for a file with nothing in it to salvage.
func readForRewrite(command, input string) (*filereader.DICOMFile, *dataset.Dataset, error) {
	if _, err := os.Stat(input); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", command, err)
	}
	df, err := readInstance(input)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %s: %w", command, input, err)
	}
	ds := df.GetDataset()
	if ds.Length() == 0 {
		return nil, nil, fmt.Errorf("%s: %s does not look like a DICOM file: no data elements could be read", command, input)
	}
	return df, ds, nil
}

// instanceMeta is the file meta for a data set read from df and changed,
// filewriter.MetaForDataset's: the file's own meta, its transfer syntax so
// pixel data is written back as it was read (a command that changes the
// syntax sets it after), AE titles, Private Information and preamble, with
// the SOP class and instance the data set names now.
func instanceMeta(df *filereader.DICOMFile, ds *dataset.Dataset) *filewriter.FileMetaInfo {
	return filewriter.MetaForDataset(df, ds)
}

// newInstanceUID gives the data set a new SOP Instance UID and returns it.
func newInstanceUID(ds *dataset.Dataset) (string, error) {
	u := uid.Generate()
	value := []byte(u)
	if len(value)%2 == 1 {
		value = append(value, 0) // a UID is padded with a NUL (PS3.5 9.1)
	}
	return u, ds.Add(dataelem.NewDataElement(sopInstanceUIDTag, dataelem.UI, value))
}

// writeDICOMInstance writes ds to path as a Part 10 file with the meta given,
// through filewriter.WriteFile: to a file beside path, renamed onto it once
// complete, so a failed or interrupted write leaves path as it was, the
// input of -in-place included. A partial file at the output path would pass
// for a complete one to whatever reads it next. opts says what is done with
// text the Specific Character Set cannot hold.
func writeDICOMInstance(path string, meta *filewriter.FileMetaInfo, ds *dataset.Dataset, opts filewriter.WriteOptions) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Ctrl-C ends the write, and nothing is left at path.
	return filewriter.WriteFile(fileContext(), path, meta, ds, opts)
}
