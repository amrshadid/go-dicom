package mpeg2

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// conformanceVar names a directory holding the ISO/IEC 13818-4 video
// conformance bitstreams of the Main Profile, each unpacked under the path
// below. They are too large to commit (60 MB in all), so they are pinned by
// the SHA-256 of the bitstream; ISO publishes them at
//
//	https://standards.iso.org/ittf/PubliclyAvailableStandards/ISO_IEC_13818-4_2004_Conformance_Testing/Video/bitstreams/<source>
//
// and scripts/tools/fetch-mpeg2-conformance.sh fetches and unpacks them.
const conformanceVar = "GODICOM_MPEG2_CONFORMANCE"

// conformanceStreams are the Main Profile video bitstreams of ISO/IEC
// 13818-4: the path of each under the directory, where ISO has it, and the
// SHA-256 of the bitstream.
var conformanceStreams = []struct {
	path, source, sha256 string
}{
	{"att/att.bits", "main-profile/att/att_mismatch/att.bits.gz", "1ee406cc3f26eb5e3c73d250b8652e34049301c561b5823a4af69e566898f6da"},
	{"mcp10ccett/mcp10ccett.bits", "main-profile/ccett/mcp10ccett/mcp10ccett.bits.gz", "538899d0997550d51c4b492db6c6813015800ab43aebc05a7546bb761382e00e"},
	{"mei_2stream.60f/mei_2stream.60f.new", "main-profile/mei/mei.2conftest.60f.new/mei_2stream.60f.new.gz", "7f22dfc1298b8d47b779b676d79304b95731d49b590172c09fc815f70032d22c"},
	{"MEI/MEI.stream16v2", "main-profile/mei/MEI.stream16v2/MEI.stream16v2.gz", "88b6a211c09e142637f01432300301a4d13e9735c1f740aac7a0fb2ba5edbf2a"},
	{"MEI.stream16/MEI.stream16.long", "main-profile/mei/MEI.stream16.long/MEI.stream16.long.gz", "72eaba82046d70da77b65a454f3a0e190a3fc7c198e6e3236b05cc1ef11d4bbd"},
	{"mei_2stream/mei_2stream.4f", "main-profile/mei/mei.2conftest.4f/mei_2stream.4f.gz", "5047c3017f2db8e126fbd39e06dd56d2457a0fb65fd4bb5b7f42e4db6d1d56b6"},
	{"sony-ct4/sony-ct4.bs", "main-profile/sony/sony-ct4/sony-ct4.bs.gz", "9587a76df4c56fb1fbb806168db9a1a309eb24b337e0a41aa3f5ece83101f23d"},
	{"sony-ct1/sony-ct1.bits", "main-profile/sony/sony-ct1/sony-ct1.bits.gz", "5c68bbb5b588c45518e75dcd9c14fad9cfd837cdb82b69eb6434783a48815a06"},
	{"sony-ct2/sony-ct2.bits", "main-profile/sony/sony-ct2/sony-ct2.bits.gz", "952a8eb50fc965c1cc39ccea60939737aee316a3ede87331e42cb33c98dbd175"},
	{"sony-ct3/sony-ct3.bs", "main-profile/sony/sony-ct3/sony-ct3.bs.gz", "fa622b9d9a0fe24dee7eea5ebe653bd3f98d5605a4257d16c11985022eaf2875"},
	{"teracom_vlc4/teracom_vlc4.bin", "main-profile/teracom/teracom_vlc4/teracom_vlc4.bin.gz", "3090967d7aac045893536f840f2a10e0e9de069b78a1bdc6726c4642df225be8"},
	{"bits_conf_lep_11/bits_conf_lep_11.bits", "main-profile/lep/bits_conf_lep_11/bits_conf_lep_11.bits.gz", "ff5cf675edffc6592ec9e8793fbecaddecee8dc69c41cb8eaef3ca873a21782e"},
	{"toshiba_DPall-0/toshiba_DPall-0.mpg", "main-profile/toshiba/toshiba_DPall-0/toshiba_DPall-0.mpg.gz", "d038d03175d0913e9684cccb94b521d056bf60116e61b33a4ded59da825f7e1f"},
	{"tcela-10/tcela-10.bits", "main-profile/tcela/tcela-10-killer/tcela-10.bits.gz", "f7e0fd44f0d5c8f99f20df5f2e6936f3b5d209a2fb7ad244490f78d0bd6831b8"},
	{"tcela-9/tcela-9.bits", "main-profile/tcela/tcela-9-fp-dp/tcela-9.bits.gz", "7172157457fd2ba18ee4147581ae9d68efe625a2f73189e6735cdce1b9362e58"},
	{"tcela-16/tcela-16.bits", "main-profile/tcela/tcela-16-matrices/tcela-16.bits.gz", "95284dccb515f9951a97c27eb401fd21e3812830438a965a13ae26ef6803ac56"},
	{"tcela-17/tcela-17.bits", "main-profile/tcela/tcela-17-dots/tcela-17.bits.gz", "059543b6e86f8c5794ad46da485db409063d9cf6ea784675a2e6cd38dc3a6992"},
	{"tcela-8/tcela-8.bits", "main-profile/tcela/tcela-8-fp-dp/tcela-8.bits.gz", "e6956b55e4ac64a1465efa12a67b8ec9e755ba71b3f5f898d9a3f5d717e55d4b"},
	{"tcela-18/tcela-18.bits", "main-profile/tcela/tcela-18-d-pict/tcela-18.bits.gz", "895f436a87f9334ffcc4d66db5089bf6cda6baf2a3fc78c803be0c09779ab977"},
	{"tcela-15/tcela-15.bits", "main-profile/tcela/tcela-15-stuffing/tcela-15.bits.gz", "0b93404e0eab617cee6bba4be73ab3e3a26455c2d2d3cf7b3511ff9e928a3295"},
	{"tcela-14/tcela-14.bits", "main-profile/tcela/tcela-14-bff-dp/tcela-14.bits.gz", "c177f70cf427d558fe42066a77c18a66b4c884079c590e50356a8f5ea909f6f1"},
	{"tcela-14.short/tcela-14.short.bits", "main-profile/tcela/tcela-14-bff-dp/tcela-14.short.bits.gz", "ba2331ff46083f35646e7bb45670a9555104eff43fd2bd94ae928f46b9e416ca"},
	{"tcela-19/tcela-19.bits", "main-profile/tcela/tcela-19-wide/tcela-19.bits.gz", "41529d47e06953ddf4fcab9b848a0e67c4d90db39302dad6a74e7d7a888a8ce4"},
	{"tcela-7/tcela-7.bits", "main-profile/tcela/tcela-7-slices/tcela-7.bits.gz", "27ad7493bf86bdf31848bc910ee2a23cd7438b3207e5e108e4a3e152de4398c3"},
	{"tcela-6/tcela-6.bits", "main-profile/tcela/tcela-6-slices/tcela-6.bits.gz", "3b267fd327ce97ace05119022e5eda0a222d9cd65c0e360c46c8a2cd0664049a"},
	{"hhi_burst_long/hhi_burst_long.bits", "main-profile/hhi/hhi_burst_long/hhi_burst_long.bits.gz", "599407a2788347ea51d92e523653891ccc31ffae595c2d05f18fe8ba92139a2e"},
	{"hhi_burst_short/hhi_burst_short.bits", "main-profile/hhi/hhi_burst_short/hhi_burst_short.bits.gz", "6110ce21a9917b381c3a4379ed8105a6852c1ad2ee8f18bdce3430d7b9a4fca3"},
	{"gi_stream/gi_stream", "main-profile/gi/gi_from_tape/gi_stream.gz", "a55edeefb7b376f2cd6ad82a29fb6d5aa7372de88ead6817eff2615962302f86"},
	{"gi_9_bit_stream/bit_stream", "main-profile/gi/gi_9/bit_stream.gz", "b65d14f810b58efb4295c29a3c41489fe1c020a8421ff2ce7b187243dd4861ad"},
	{"video/video.bits", "main-profile/gi/gi4/video.bits.gz", "22602568efcae70654b3b9f2c977c72cc57c8a596bfef6fad43709f55aa64167"},
	{"gi7_bit_stream/bit_stream", "main-profile/gi/gi7/bit_stream.gz", "b720e1bb81f5059e162ea7396c5e4272c632ec3b502f0688975701044419e2c8"},
	{"gi6_bit_stream/bit_stream", "main-profile/gi/gi6/bit_stream.gz", "826710b48a80a68cefed22256f2d64cb9179a18414e1a219ea6a319fb321cee9"},
	{"conf2/conf2.bits", "main-profile/tceh/tceh_conf2/conf2.bits.gz", "07b68859d1c6492d25b66cb2a0351ac30ee0f97f1bf6614e34cc986fafeaa3b7"},
	{"nokia6_dual_60/nokia6_dual_60.bit", "main-profile/nokia/nokia6/nokia6_dual_60.bit.gz", "22149791096c223e3bc43ae9b2cab11f028410e993ce990488b9b837fe6eb540"},
	{"nokia6_dual/nokia6_dual.bit", "main-profile/nokia/nokia6/nokia6_dual.bit.gz", "f4a2e064c9f5a0afe1930c4b6eb26aea90a795ee9093b949e92b010ef563f662"},
	{"nokia7_dual/nokia7_dual.bit", "main-profile/nokia/nokia_7/nokia7_dual.bit.gz", "fdabb6b39865330cd4d1578cb7dc1bc2d4fca0d11968532b1d480cdef9ca830d"},
	{"Tek-5.2_conf4/conf4.bit", "main-profile/tek/Tek-5.2/conf4.bit.gz", "a8fcf3ab1747d63482d42985dedf1b43b5d6dafc58e1870bf2af4db6b96d381a"},
	{"Tek-5-long_conf4/conf4.bit", "main-profile/tek/Tek-5-long/conf4.bit.gz", "b8e4899a2be78010bfc894172b8ae9942996557fa13f27a880315b4644d947be"},
	{"test/test.mpg", "main-profile/chromatic/chroma_dct_type-1/test.mpg.gz", "daac43e7a986415ae8c9feeb3a5fbcb27323c27c6e6d2d05df139165291e2d63"},
	{"TI_c1_2/TI_c1_2.bits", "main-profile/ti/TI_cl_2/TI_c1_2.bits.gz", "671c5a6d326f7b1ff85ce5a828b9c3c545d107ceacd23cccc9f91955a6cf4301"},
	{"ccm1/ccm1.mpg", "main-profile/compcore/ccm1/ccm1.mpg.gz", "422399f5c0fb92966ac4a144c82b480f828a4e34dbfd6057ab41653d478a9cf0"},
	{"ibm-bw/ibm-bw.BITS", "main-profile/ibm/ibm-bw-v3/ibm-bw.BITS.gz", "68bb6ff642aa20c72d3886509050bd4d7ce2b72ebd0f0cb82cf539c8b0b24bdb"},
	{"ntr_skipped_v3/ntr_skipped_v3.bits", "main-profile/ntr/ntr_skipped_v3/ntr_skipped_v3.bits.gz", "535d612875afa332e3e33e0a181230cd0e7d6d1de274e16554619177e87559dd"},
}

// ffmpegDiffers are the streams where ffmpeg's MPEG-2 decoder does not do
// what ISO/IEC 13818-2 says, and why; they are checked against the
// reference decoder alone.
var ffmpegDiffers = map[string]string{
	// With saturation left out of this package too, every frame matches
	// ffmpeg's.
	"teracom_vlc4": "ffmpeg leaves out the saturation of the coefficients to -2048..2047 (13818-2 7.4.3)",
	"tcela-18":     "ffmpeg outputs no frame of a stream of ISO/IEC 11172-2 D-pictures",
}

// TestConformanceStreams: every frame of every 13818-4 Main Profile
// bitstream decodes, with this package's IDCT, to what ffmpeg decodes with
// the same IDCT, and with the IEEE 1180 reference IDCT to what the MSSG
// reference decoder decodes with it, sample for sample.
func TestConformanceStreams(t *testing.T) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the ISO/IEC 13818-4 bitstreams to run this", conformanceVar)
	}
	var ffFrames, ffStreams, msFrames, msStreams int
	for _, c := range conformanceStreams {
		name := filepath.Dir(c.path)
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, c.path)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Skipf("not there (%v); fetch %s", err, c.source)
			}
			if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != c.sha256 {
				t.Fatalf("not the pinned stream")
			}
			t.Run("ffmpeg", func(t *testing.T) {
				if why := ffmpegDiffers[name]; why != "" {
					t.Skip(why)
				}
				got, _ := decodeMD5s(t, data)
				if len(got) == 0 {
					t.Fatal("no frame decoded")
				}
				compareMD5s(t, got, ffmpegMD5s(t, path))
				if !t.Failed() {
					ffFrames += len(got)
					ffStreams++
				}
			})
			t.Run("mpeg2decode", func(t *testing.T) {
				want := mssgRaw(t, path)
				got := decodeRaw(t, data, true)
				if len(got) == 0 || len(got) != len(want) {
					t.Fatalf("%d frames, mpeg2decode %d", len(got), len(want))
				}
				for i := range got {
					if n, most := sampleDiff(got[i], want[i]); n > 0 || len(got[i]) != len(want[i]) {
						t.Errorf("frame %d: %d samples differ, by up to %d", i, n, most)
					}
				}
				if !t.Failed() {
					msFrames += len(got)
					msStreams++
				}
			})
		})
	}
	t.Logf("sample for sample: %d streams and %d frames as ffmpeg decodes them, %d streams and %d frames as mpeg2decode does",
		ffStreams, ffFrames, msStreams, msFrames)
}
