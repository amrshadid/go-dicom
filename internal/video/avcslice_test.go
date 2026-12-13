package video

import (
	"bytes"
	"testing"
)

// TestParseAVCSlice reads the slice headers of avc.264 through the
// exported parsers and checks the slice types against the scan.
func TestParseAVCSlice(t *testing.T) {
	data := readTestdata(t, "avc.264")
	var spss [AVCMaxSPS]*AVCSPS
	var ppss [AVCMaxPPS]*AVCPPS
	var types []int
	var prev *AVCSlice
	pictures := 0
	for _, nal := range nalsOf(data) {
		rbsp := Unescape(nal[1:])
		switch typ := int(nal[0] & 31); typ {
		case AVCNALSPS:
			s, err := ParseAVCSPS(rbsp)
			if err != nil {
				t.Fatal(err)
			}
			spss[s.ID] = s
		case AVCNALPPS:
			p, err := ParseAVCPPS(rbsp, &spss)
			if err != nil {
				t.Fatal(err)
			}
			ppss[p.ID] = p
		case AVCNALSlice, AVCNALIDR:
			s, err := ParseAVCSlice(rbsp, typ, int(nal[0]>>5&3), &spss, &ppss)
			if err != nil {
				t.Fatal(err)
			}
			if s.DataBit <= 0 || s.DataBit > 8*len(rbsp) {
				t.Fatalf("slice data at bit %d of %d", s.DataBit, 8*len(rbsp))
			}
			if typ == AVCNALIDR && !s.Intra() {
				t.Fatal("an IDR slice that is not intra")
			}
			if s.NewPicture(prev) {
				pictures++
				types = append(types, s.SliceType)
			}
			prev = s
		}
	}
	if pictures != 6 || types[0] != 2 {
		t.Fatalf("%d pictures, slice types %v; want 6, the first I", pictures, types)
	}
	if _, err := ParseAVCSlice(bytes.Repeat([]byte{0xff}, 4), AVCNALIDR, 3, &spss, &ppss); err == nil {
		t.Fatal("a header naming a missing parameter set was read")
	}
}
