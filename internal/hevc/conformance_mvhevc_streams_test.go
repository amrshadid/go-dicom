package hevc

// This file holds only the pinned list, as conformance_streams_test.go does
// for version 1, so that its hash keys the CI cache of the zips.

// conformanceMVHEVCStreams are the bitstreams of the multiview extension (H.265 Annex G, MV-HEVC) that JCT-VC publishes, at
//
//	https://www.itu.int/wftp3/av-arch/jctvc-site/bitstream_exchange/draft_conformance/MV-HEVC/<zip>
//
// kept in the directory conformanceVar names beside those of version 1:
// the zip, the bitstream in it, the MD5 of the reference decoder's output
// of the base layer (layer 0) as the zip gives it, and the SHA-256 of the
// zip. "opl:" and a file of the zip in place of the MD5 compares the
// frames one by one with the MD5s of the pictures of layer 0 that the
// output picture log of output layer set 0 gives: the zip has no MD5 of
// the base layer's output, or one of a file this test does not write.
var conformanceMVHEVCStreams = []struct {
	zip, stream, md5, sha256 string
}{
	{"MVHEVCS_A_Qualcomm_3.zip", "MVHEVCS_A_Qualcomm_3/MVHEVCS_A.bit", "2a453ecf60a17a684dca4c51b11ae16e", "0f15f37b293112ae39017f99771ceeaa3f11a7812986bb9ca811bab3da7684e4"},
	{"MVHEVCS_B_Sharp_3.zip", "MVHEVCS_B_Sharp_3/MVHEVCS_B.bit", "8396fde1ccc50548f3eb1795990ed0c0", "3a433642c470c432c6de2d82fa2f3a2fde02b7db69ca1c3b8e0070e9b12b7a6e"},
	{"MVHEVCS_C_Sony_3.zip", "MVHEVCS_C/MVHEVCS_C.bit", "6b5d705225c00d0cc196fe0a2fadd925", "6562fd25e41470daa63c9c4cfab344d011fa7cdd0a032145e0a4dfa5a2b4a050"},
	{"MVHEVCS_D_NTT_3.zip", "MVHEVCS_D_NTT_3/MVHEVCS_D.bit", "f16251dba49bcdd1b335a5d3606f6934", "98d4d97c1bd5bd9a4519a762f34bb3804df3bf23072bd2cdacfe0c287d3ff7f8"},
	{"MVHEVCS_E_Qualcomm_3.zip", "MVHEVCS_E_Qualcomm_3/MVHEVCS_E.bit", "96c07ed86f99e2e4bd3a9ce990c7c488", "a53b5d65d9e61f1c4b5f81514526d83c7b1e68497da5c3f4889a74812d1b7bde"},
	{"MVHEVCS_F_Qualcomm_3.zip", "MVHEVCS_F_Qualcomm_3/MVHEVCS_F.bit", "96c07ed86f99e2e4bd3a9ce990c7c488", "94e3c3b6cedcfbe5f1c7649b7dda52a979cd26fd1ef1108ddfe51aaf3df7db62"},
	{"MVHEVCS_G_NTT_3.zip", "MVHEVCS_G_NTT_3/MVHEVCS_G.bit", "3bab3455424334d069ce5cce318872b2", "a620a4092dd663d4906658acc6d7cb029d619e26ce5818b65f5daa057fbe8efd"},
	{"MVHEVCS_H_LGE_3.zip", "MVHEVCS_H.bit", "927abd6fb088c9e834fb76724f2aaf6d", "7a7c2dd044b337d999c601d190dd6ab6513ca359e7718daed65ba52cf8bb6e75"},
	{"MVHEVCS_I_Nokia_3.zip", "MVHEVCS_I.bit", "ae8c055003352954d9e599cdc9008a9b", "170312273e9de6cfa62b20255c05fd1f820395afd3fe27f0f490eb7d86c0be9e"},
}
