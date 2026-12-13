package hevc

// This file holds only the pinned list, as conformance_streams_test.go does
// for version 1, so that its hash keys the CI cache of the zips.

// conformanceSCCStreams are all 15 bitstreams of the screen content coding
// extensions (H.265.1, SCC) that JCT-VC publishes, at
//
//	https://www.itu.int/wftp3/av-arch/jctvc-site/bitstream_exchange/draft_conformance/SCC/<zip>
//
// kept in the directory conformanceVar names beside the others: the zip,
// the bitstream in it, the MD5 of the reference decoder's whole output as
// the zip gives it, and the SHA-256 of the zip. An MD5 that starts with
// "rgb:" is of the planes in the order R, G, B, as the reference decoder
// writes a stream coded in G, B, R (Slice_ACT_QP_Offsets_A's): Cr, Y, Cb.
var conformanceSCCStreams = []struct {
	zip, stream, md5, sha256 string
}{
	{"Bipred_8by8_A_Qualcomm_2.zip", "Bipred_8by8_A_Qualcomm_2.bit", "77ca7bf37442cdc5a468797f8597aa07", "ddcede6a4f68c6758afe01627805f5e96231ad9379cfea6cfc2b8ab2a57c6360"},
	{"DPB_Loop_Filters_A_MediaTek_2.zip", "DPB_Loop_Filters_A_MediaTek_2.bit", "8dba33e8843e05bca8eb8c0fb4131a6b", "4aab798e6e4458139f6407f0957b40e35403686f341802b370da0651459f36f3"},
	{"Delta_QP_Chroma_QP_Offsets_A_Qualcomm_2.zip", "Delta_QP_Chroma_QP_Offsets_A_Qualcomm_2.bit", "b5535b153c9ea0a01b22236d9a753e0c", "d83387f525e3c22410e21d6e95b0a623d3e27b36f3fa2974c5a919215cee109f"},
	{"HT_A_SCC_Apple_2.zip", "HT_A_SCC_Apple_2.bit", "ec93dfc5ca3fc54bdc948b6e33f7863d", "5190f537362160bc1bcc20766d981c4652d55fdafb23a387b10afbfa6af85c36"},
	{"HT_B_SCC_Apple_3.zip", "HT_B_SCC_Apple_3.bit", "eb55b86d87b76690a41f9f7b28fe3bb7", "064d8cec3c49812b576984ba9ff7dbed8c29abc6ba252401c7e36c87558ca244"},
	{"HT_C_SCC_Apple_3.zip", "HT_C_SCC_Apple_3.bit", "270a7fe953a82fd3ac71d364a85279d0", "4f50c637ec8afe24078fb1ac1082cb43c75605756ba26cf114b8c6f59455c471"},
	{"IBF_Disabled_A_MediaTek_2.zip", "IBF_Disabled_A_MediaTek_2.bit", "cf2d0bf228b256b8f70fe4b4d2e7f90d", "0493e8fdce70b2b53d3e8518b0dd79a144cb5895358db1dfcf7509ccad24759b"},
	{"IBF_Disabled_B_MediaTek_2.zip", "IBF_Disabled_B_MediaTek_2.bit", "44bcdae6a7357c23f10dea63769e7598", "1ad506252895fa9664868b9d77f0b75083b88fbe198e7d0d9cf6d410b1df4c8e"},
	{"MVRESIDC_A_MS_2.zip", "MVRESIDC_A_MS_2.bit", "ea1cd8869c86bf56e89e20516c1abb26", "5abab0a04c1efaca94f66695a031291e2b1a5068a84421f32f88dca28c4a5419"},
	{"MVRESIDC_B_MS_2.zip", "MVRESIDC_B_MS_2.bit", "478cb2d63bc753db71abeca08975094e", "1ec54e45db7512e5cb9f5ca0f06b00218fd1a9b90e5472e7ef781cf611331211"},
	{"MVRESIDC_C_MS_3.zip", "MVRESIDC_C_MS_3.bit", "2098828aaab226883c4226b6efac85e7", "e78affc826fc7386f81791974d024154c9de205838b29acd205feb0b62df49ad"},
	{"PPI_A_InterDigital_2.zip", "PPI_A_InterDigital_2.bit", "220400063b5369438ba85b90e7ca0ae3", "8592f1b9073874c9b386b6d5472dfdb1b8b1c492b02bf3ac05fcdd7701699f05"},
	{"PPI_B_InterDigital_2.zip", "PPI_B_InterDigital_2.bit", "1b11363ec651d23985dae30033ffb20f", "4126a3101d627aaeaf70a47fbebd942a805c27001b10f4b0553484e759baaac1"},
	{"Slice_ACT_QP_Offsets_A_Qualcomm_2.zip", "Slice_ACT_QP_Offsets_A_Qualcomm_2.bit", "rgb:2d4ffc0354dee7216567c89dc1f20391", "f10a758f73b930a49e12cc94e9ce23b376a73713ad4300972ef6152f092d20fd"},
	{"Zero_and_One_Palette_Size_A_Canon_2.zip", "Zero_and_One_Palette_Size_A_Canon_2.bit", "a7794b555c9ba89f7f01bb0ce5b66676", "a707590d1dd9770a6c5544a421de44c384bfa22d68e5513911a2f8b7c13aca80"},
}
