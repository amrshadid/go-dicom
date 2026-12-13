package filewriter_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// nestedDataset is a data set whose sequences are nested depth deep.
func nestedDataset(depth int) *dataset.Dataset {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0100), dataelem.SH, []byte("DEEPEST ")))
	for range depth {
		seq := sequence.New()
		_ = seq.Append(ds)
		outer := dataset.NewDataset()
		_ = outer.AddSequence(tag.New(0x0040, 0xA730), seq)
		ds = outer
	}
	return ds
}

// TestTheWriterNestsNoDeeperThanTheReaderReads: the reader refuses
// sequences nested past filereader.MaxSequenceDepth, and the writer wrote
// them, a file go-dicom could not read back. It refuses them now; one level
// less is written and read.
func TestTheWriterNestsNoDeeperThanTheReaderReads(t *testing.T) {
	for _, syntax := range []string{explicitLittle, "1.2.840.10008.1.2"} {
		var out bytes.Buffer
		if err := filewriter.Write(context.Background(), &out, meta(syntax),
			nestedDataset(filereader.MaxSequenceDepth), filewriter.WriteOptions{}); err != nil {
			t.Fatalf("%s: %d levels refused: %v", syntax, filereader.MaxSequenceDepth, err)
		}
		if _, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes()))); err != nil {
			t.Errorf("%s: %d levels written are not read back: %v", syntax, filereader.MaxSequenceDepth, err)
		}
		err := filewriter.Write(context.Background(), &bytes.Buffer{}, meta(syntax),
			nestedDataset(filereader.MaxSequenceDepth+1), filewriter.WriteOptions{})
		if err == nil || !strings.Contains(err.Error(), "MaxSequenceDepth") {
			t.Errorf("%s: %d levels: %v; want refused", syntax, filereader.MaxSequenceDepth+1, err)
		}
	}
}
