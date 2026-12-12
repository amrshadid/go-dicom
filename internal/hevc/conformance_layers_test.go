package hevc

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// conformanceLayers are the layers of the MV-HEVC and SHVC conformance
// streams, each as Layers lists it: the zip, the layer's nuh_layer_id,
// and the MD5 of the reference decoder's output of the layer as the zip
// gives it. "opl:" and a file of the zip compares the pictures one by one
// with the MD5s of the layer's pictures in that output picture log: the
// zip has no MD5 of the layer's output (8LAYERS_QUALCOMM_1), or one of a
// file this test does not write (SREXT_A, SREXT_C and SREXT_D). "refused"
// is a layer DecodeLayers refuses with ErrUnsupported: that of
// HYBRID_A_QUALCOMM_1, predicted from a base layer outside the stream.
// The zips are those conformanceMVHEVCStreams and conformanceSHVCStreams
// pin.
var conformanceLayers = []struct {
	zip   string
	layer int
	want  string
}{
	{"MVHEVCS_A_Qualcomm_3.zip", 0, "2a453ecf60a17a684dca4c51b11ae16e"},
	{"MVHEVCS_A_Qualcomm_3.zip", 1, "1a4e8e78b1526fe17b35f73144d25649"},
	{"MVHEVCS_B_Sharp_3.zip", 0, "8396fde1ccc50548f3eb1795990ed0c0"},
	{"MVHEVCS_B_Sharp_3.zip", 1, "34b1dd3fe1d42d1a0918ab7e1963be56"},
	{"MVHEVCS_C_Sony_3.zip", 0, "6b5d705225c00d0cc196fe0a2fadd925"},
	{"MVHEVCS_C_Sony_3.zip", 1, "e1cfc2a8ba3d72dd6c294f6511e8a362"},
	{"MVHEVCS_D_NTT_3.zip", 0, "f16251dba49bcdd1b335a5d3606f6934"},
	{"MVHEVCS_D_NTT_3.zip", 1, "057324b23febaaa790b948cca009178b"},
	{"MVHEVCS_E_Qualcomm_3.zip", 0, "96c07ed86f99e2e4bd3a9ce990c7c488"},
	{"MVHEVCS_E_Qualcomm_3.zip", 1, "f8706d6ea10b9b68edfe9d9c699c70e2"},
	{"MVHEVCS_F_Qualcomm_3.zip", 0, "96c07ed86f99e2e4bd3a9ce990c7c488"},
	{"MVHEVCS_F_Qualcomm_3.zip", 1, "377275e59c2fbdaa28ca098f119943cc"},
	{"MVHEVCS_G_NTT_3.zip", 0, "3bab3455424334d069ce5cce318872b2"},
	{"MVHEVCS_G_NTT_3.zip", 1, "ca16ff9a763c3af7bb9a5027a61319bc"},
	{"MVHEVCS_G_NTT_3.zip", 2, "624652d2fa7cf8b1b93d32ac7af97758"},
	{"MVHEVCS_H_LGE_3.zip", 0, "927abd6fb088c9e834fb76724f2aaf6d"},
	{"MVHEVCS_H_LGE_3.zip", 1, "872587282d60082e88da458903b1f951"},
	{"MVHEVCS_H_LGE_3.zip", 2, "e3a1467c098b4a7141edf9782d31957f"},
	{"MVHEVCS_I_Nokia_3.zip", 0, "ae8c055003352954d9e599cdc9008a9b"},
	{"MVHEVCS_I_Nokia_3.zip", 1, "f20e9e1cf6638bd66c09e4e3715b1040"},
	{"MVHEVCS_I_Nokia_3.zip", 2, "bf983ee75dd8d0cfc5cd6e55258388d5"},
	{"MVHEVCS_I_Nokia_3.zip", 3, "349a6c09fdcb7269e36f059e41b90729"},
	{"MVHEVCS_I_Nokia_3.zip", 4, "6fd79629683c4e1c5f5474481bb15f56"},
	{"MVHEVCS_I_Nokia_3.zip", 5, "ef6f199c9790b568705ec46be5ab0c62"},
	{"8LAYERS_QUALCOMM_1.zip", 0, "opl:8LAYERS_QUALCOMM_1-OLS0.opl"},
	{"8LAYERS_QUALCOMM_1.zip", 1, "opl:8LAYERS_QUALCOMM_1-OLS1.opl"},
	{"8LAYERS_QUALCOMM_1.zip", 2, "opl:8LAYERS_QUALCOMM_1-OLS2.opl"},
	{"8LAYERS_QUALCOMM_1.zip", 3, "opl:8LAYERS_QUALCOMM_1-OLS3.opl"},
	{"8LAYERS_QUALCOMM_1.zip", 4, "opl:8LAYERS_QUALCOMM_1-OLS4.opl"},
	{"8LAYERS_QUALCOMM_1.zip", 5, "opl:8LAYERS_QUALCOMM_1-OLS5.opl"},
	{"8LAYERS_QUALCOMM_1.zip", 6, "opl:8LAYERS_QUALCOMM_1-OLS6.opl"},
	{"8LAYERS_QUALCOMM_1.zip", 7, "opl:8LAYERS_QUALCOMM_1-OLS7.opl"},
	{"ADAPTRES_A_ERICSSON_1.zip", 0, "ca303968f9ef2662bf385690b4700612"},
	{"ADAPTRES_A_ERICSSON_1.zip", 1, "b6f774b297aaa0c1fa93d84bd95d5c4d"},
	{"ADAPTRES_A_ERICSSON_1.zip", 2, "9974ea4d29238ca4eb3b90f8d9ec62df"},
	{"ALPHA_A_BBC_1.zip", 0, "ed8a3fb1f70b379374204b9bdd861ccf"},
	{"ALPHA_A_BBC_1.zip", 1, "4d208fb0e4674469f9a85bf08ef7f973"},
	{"CGS_A_TECHNICOLOR_1.zip", 0, "44688706970fabe7a8ac3aaf2542f0ee"},
	{"CGS_A_TECHNICOLOR_1.zip", 1, "163f43f8d9342a87793aaceecd2324be"},
	{"CGS_B_TECHNICOLOR_1.zip", 0, "44688706970fabe7a8ac3aaf2542f0ee"},
	{"CGS_B_TECHNICOLOR_1.zip", 1, "8419bb3ef2d705097ba131628288f496"},
	{"CGS_C_TECHNICOLOR_1.zip", 0, "c1d77fa576f36740a95d3282a69cddff"},
	{"CGS_C_TECHNICOLOR_1.zip", 1, "ecab0bab4900a131be52fef53857da6a"},
	{"CGS_D_TECHNICOLOR_1.zip", 0, "c1d77fa576f36740a95d3282a69cddff"},
	{"CGS_D_TECHNICOLOR_1.zip", 1, "632e7d687711ad6f8ff870a13d3891e8"},
	{"CGS_E_TECHNICOLOR_1.zip", 0, "8af9f2c61ad26821aca92f865caadce4"},
	{"CGS_E_TECHNICOLOR_1.zip", 1, "9b49de3857e47449614a0a02aaf09b9d"},
	{"CGS_F_TECHNICOLOR_1.zip", 0, "8af9f2c61ad26821aca92f865caadce4"},
	{"CGS_F_TECHNICOLOR_1.zip", 1, "7ee7b5fe3a40bb36a74c9c4d0a0de922"},
	{"CGS_G_TECHNICOLOR_1.zip", 0, "918be72a7c3fe3666a5995fefc6d2ad2"},
	{"CGS_G_TECHNICOLOR_1.zip", 1, "a172291e8824d8c34ec7ed20ceef40b4"},
	{"CGS_H_TECHNICOLOR_1.zip", 0, "db4dc420bdc64867d310110e9b54c4e8"},
	{"CGS_H_TECHNICOLOR_1.zip", 1, "bcc91e686eafe9ac0457f34bb82f1825"},
	{"CGS_I_TECHNICOLOR_1.zip", 0, "8d2bb8b468548d411e4577ccae817c0d"},
	{"CGS_I_TECHNICOLOR_1.zip", 1, "c8db0bc6d794b621cb8cff1456591f36"},
	{"CONFCROP_A_VIDYO_2.zip", 0, "c47f8e978f4a911f0e2bf742f880e92a"},
	{"CONFCROP_A_VIDYO_2.zip", 1, "ea987e159307cdb3c8f49a766e984b2d"},
	{"CONFCROP_B_VIDYO_2.zip", 0, "6b0047fb79c9556a288c59b4a069c160"},
	{"CONFCROP_B_VIDYO_2.zip", 1, "4b5b270c0bb6f10abd142c8f3aeaf0dc"},
	{"CONFCROP_C_VIDYO_3.zip", 0, "5fe7ee1d588190d1e9314db2f03dc58f"},
	{"CONFCROP_C_VIDYO_3.zip", 1, "3df2ef90a5654dbaab37becead156f72"},
	{"CONFCROP_C_VIDYO_3.zip", 2, "0e24d11620e17bc997e0e77de0145d13"},
	{"DEPTH_A_NOKIA_1.zip", 0, "e8aa6da36ddb284a47f828146c2ed42b"},
	{"DEPTH_A_NOKIA_1.zip", 1, "0a14282fbedad34ffe4459f7c6d5145c"},
	{"DEPTH_A_NOKIA_1.zip", 2, "0879117bd18ce4450ec2939883f99aac"},
	{"DEPTH_A_NOKIA_1.zip", 3, "34678a4d08cec10d0c1673cc9ea76184"},
	{"DISFLAG_A_QUALCOMM_1.zip", 0, "29cae9b7206426ad5353cda281be630c"},
	{"DISFLAG_A_QUALCOMM_1.zip", 1, "8e5034fc190886f97cdd0ba9fb6f9c6b"},
	{"DPB_A_VIDYO_2.zip", 0, "2bc5b6ef9bfd785d702585181be68be4"},
	{"DPB_A_VIDYO_2.zip", 1, "13fe83bcc73642026ce92077bd64b18a"},
	{"DPB_B_VIDYO_2.zip", 0, "8114281b8b1d51407aa271ddca1fdbc2"},
	{"DPB_B_VIDYO_2.zip", 1, "6d0d52c8b5414cfb5c2c102438713c55"},
	{"HYBRID_A_QUALCOMM_1.zip", 1, "refused"},
	{"INACTIVE_A_QCOM_1.zip", 0, "ec7315877dcd000e45f6df555e5ac9df"},
	{"INACTIVE_A_QCOM_1.zip", 1, "3301e05cdf450e2ec4cc4a2c1430f0da"},
	{"INACTIVE_A_QCOM_1.zip", 2, "0c474d14f3299c03e785fddb9ce88cdc"},
	{"INBLD_A_NOKIA_2.zip", 2, "885982379820707b4f9f8ad5458d043c"},
	{"INBLD_A_NOKIA_2.zip", 3, "ebb97378b75e0b9d0e0f47f8b8171eab"},
	{"LAYERID63_A_HHI_1.zip", 0, "c147aa7ddf6c131ce134945b98b52d6d"},
	{"LAYERID63_A_HHI_1.zip", 1, "968d465c614e4a267f439492a658912e"},
	{"LAYERID_A_NOKIA_2.zip", 0, "79987245d4f6496beca13159ba677538"},
	{"LAYERID_A_NOKIA_2.zip", 2, "7d20630d51e48c40d77a8c4e1d969d62"},
	{"MAXTID_A_ETRI_2.zip", 0, "bed31cdbfa68e7fea99df9e36e317c7f"},
	{"MAXTID_A_ETRI_2.zip", 1, "6a34b876e9b153372c51bd0185d91f33"},
	{"MAXTID_A_ETRI_2.zip", 2, "ab43d0631713b78ec1715f7539ececf4"},
	{"MAXTID_B_ETRI_2.zip", 0, "bed31cdbfa68e7fea99df9e36e317c7f"},
	{"MAXTID_B_ETRI_2.zip", 1, "905db28e10170c241bdecc36e0f06526"},
	{"MAXTID_B_ETRI_2.zip", 2, "f691a90c03a7fc2344f02f8770f01fd3"},
	{"MAXTID_C_ETRI_2.zip", 0, "bed31cdbfa68e7fea99df9e36e317c7f"},
	{"MAXTID_C_ETRI_2.zip", 1, "6587f21565b74e7568f60d2ad2e2476d"},
	{"MAXTID_C_ETRI_2.zip", 2, "ebf6e53ad1b4c03e9067d3a6e918dc54"},
	{"MVD_A_IDCC_1.zip", 0, "1793be8d763ce28a146654096bf16f5f"},
	{"MVD_A_IDCC_1.zip", 1, "dfd830cd26d958b0291b427b7fa72fe1"},
	{"MVD_A_NOKIA_1.zip", 0, "118481b2f319bd2ca2e0e26616974a0b"},
	{"MVD_A_NOKIA_1.zip", 1, "26d2601a39ad50622550bbc4906df3bf"},
	{"MVD_A_NOKIA_1.zip", 2, "5aa3436915b816ad5843a2042757c173"},
	{"NONVUI_A_QUALCOMM_1.zip", 0, "5d1af063645291f44e628d987523785c"},
	{"NONVUI_A_QUALCOMM_1.zip", 1, "2425896a2e9b035e58fd7c221bcd7538"},
	{"NONVUI_B_QUALCOMM_1.zip", 0, "5d1af063645291f44e628d987523785c"},
	{"NONVUI_B_QUALCOMM_1.zip", 1, "2425896a2e9b035e58fd7c221bcd7538"},
	{"NONVUI_C_QUALCOMM_1.zip", 0, "5d1af063645291f44e628d987523785c"},
	{"NONVUI_C_QUALCOMM_1.zip", 1, "2425896a2e9b035e58fd7c221bcd7538"},
	{"OLS_A_NOKIA_1.zip", 0, "118481b2f319bd2ca2e0e26616974a0b"},
	{"OLS_A_NOKIA_1.zip", 1, "26d2601a39ad50622550bbc4906df3bf"},
	{"OLS_A_NOKIA_1.zip", 2, "30e78c5e1b06411c7b70c0a6b8a32e82"},
	{"OLS_B_NOKIA_1.zip", 0, "118481b2f319bd2ca2e0e26616974a0b"},
	{"OLS_B_NOKIA_1.zip", 1, "26d2601a39ad50622550bbc4906df3bf"},
	{"OLS_B_NOKIA_1.zip", 2, "30e78c5e1b06411c7b70c0a6b8a32e82"},
	{"OLS_C_NOKIA_1.zip", 0, "55da48e3c3d2e41fa387f8e581605ff9"},
	{"OLS_C_NOKIA_1.zip", 1, "b2932f3c10ad6b91e74658a473b45e03"},
	{"OLS_C_NOKIA_1.zip", 2, "7ebb299176f2b5cd03bac21664b70a26"},
	{"OLS_C_NOKIA_1.zip", 3, "5458f7d3e052e2eb9a3b5f966e82704b"},
	{"POC_A_Ericsson_1.zip", 0, "4a7dd8e55b0995cbc79f8da1840b4c33"},
	{"POC_A_Ericsson_1.zip", 1, "fecbbfbe0c1902280b9f0c61041c1a4b"},
	{"POC_B_Ericsson_1.zip", 0, "022771ffc7bcc0dfe1db5db909e07632"},
	{"POC_B_Ericsson_1.zip", 1, "4550789dd5785d606135c8839f4a07b4"},
	{"PPSSLIST_A_Sony_2.zip", 0, "d11442c52dbdfaa666e6e62f75315bd0"},
	{"PPSSLIST_A_Sony_2.zip", 1, "4f161eee2d6a21a5894c57f467d5a0e6"},
	{"PSEXT_A_VIDYO_2.zip", 0, "7421a216d092d13b65495a9a0a5c8fbd"},
	{"PSEXT_A_VIDYO_2.zip", 1, "23d44e034204609c89d3d5841c8dad27"},
	{"REFLAYER_A_VIDYO_2.zip", 0, "9cefd7ed16d241833a2f18687d37db38"},
	{"REFLAYER_A_VIDYO_2.zip", 1, "79658d1133d4ab8aa734fd7723404cd4"},
	{"REFLAYER_A_VIDYO_2.zip", 2, "80dbdac3b36a2f659c6e72eb6e4136c5"},
	{"REFLAYER_B_VIDYO_2.zip", 0, "9cefd7ed16d241833a2f18687d37db38"},
	{"REFLAYER_B_VIDYO_2.zip", 1, "79658d1133d4ab8aa734fd7723404cd4"},
	{"REFLAYER_B_VIDYO_2.zip", 2, "e534ad35e675762f539694c65c473e83"},
	{"REFLAYER_C_VIDYO_2.zip", 0, "9cefd7ed16d241833a2f18687d37db38"},
	{"REFLAYER_C_VIDYO_2.zip", 1, "558cf7eeeee30e6897bef563a9f044c6"},
	{"REFLAYER_C_VIDYO_2.zip", 2, "94653b4234e9d5fd27ac5171d3a26a4a"},
	{"REFLAYER_D_VIDYO_2.zip", 0, "2bc5b6ef9bfd785d702585181be68be4"},
	{"REFLAYER_D_VIDYO_2.zip", 1, "57367a6859f277a70f363f2a7e1e2ddd"},
	{"REFLAYER_D_VIDYO_2.zip", 2, "3e33cd2d46b118ca15463ed9bdd6df9a"},
	{"REFREGOFF_A_SHARP_1.zip", 0, "c19d80a8a1996d456ad5f15d2654ccb8"},
	{"REFREGOFF_A_SHARP_1.zip", 1, "eaa4c802511bc14ad6db29aaf2a824e1"},
	{"REPFMT_A_VIDYO_2.zip", 0, "7123e5ee1d1e0ca928592d610d978ed9"},
	{"REPFMT_A_VIDYO_2.zip", 1, "9447b26a0f5c267d65d4ed345d3cceb7"},
	{"REPFMT_B_VIDYO_2.zip", 0, "9c6b284b4bf6251d2dd4d6c642530eda"},
	{"REPFMT_B_VIDYO_2.zip", 1, "bd5656fee8aeb949f7d05b524045855b"},
	{"REPFMT_B_VIDYO_2.zip", 2, "5c181fbe7d6590f7768ffeee0b04e370"},
	{"REPFMT_C_VIDYO_2.zip", 0, "e4e1ede07e4d6c3dafdfd421c603a58c"},
	{"REPFMT_C_VIDYO_2.zip", 1, "f44a5e5602f097d705897d84c05b8b2a"},
	{"REPFMT_C_VIDYO_2.zip", 2, "088cd456ce6db851156e1873c9bb2876"},
	{"RESCHANGE_A_VIDYO_1.zip", 0, "ce56515b533cda428234fcb7b8904a2a"},
	{"RESCHANGE_A_VIDYO_1.zip", 1, "3003463ad411dc4aa25569908441f6aa"},
	{"RESPHASE_A_SAMSUNG_2.zip", 0, "4607dbff4faa54057c6ef6427320a6c3"},
	{"RESPHASE_A_SAMSUNG_2.zip", 1, "59cf1b555c5978bb1975806b47274ca3"},
	{"SCREFOFF_A_QCOM_1.zip", 0, "5ef38b66ba2717fe336772dd02baa12b"},
	{"SCREFOFF_A_QCOM_1.zip", 1, "acc53fd099278d44337b56d45f4fe394"},
	{"SIM_A_IDCC_1.zip", 0, "1793be8d763ce28a146654096bf16f5f"},
	{"SIM_A_IDCC_1.zip", 1, "b6de10b9a8bd0ac7675655960d80b970"},
	{"SIM_B_IDCC_1.zip", 0, "1793be8d763ce28a146654096bf16f5f"},
	{"SIM_B_IDCC_1.zip", 1, "b6de10b9a8bd0ac7675655960d80b970"},
	{"SLLEV_A_VIDYO_1.zip", 0, "48cd1c016b59b9558cbaaaed3d40bc2f"},
	{"SLLEV_A_VIDYO_1.zip", 1, "1e193930229c905a7498c153d42d720e"},
	{"SNR_A_IDCC_1.zip", 0, "0c1c76d8e353b7d1bbf9da621e70be08"},
	{"SNR_A_IDCC_1.zip", 1, "48c0b3afbb9e32d8394502a96d202fed"},
	{"SNR_B_IDCC_1.zip", 0, "0c1c76d8e353b7d1bbf9da621e70be08"},
	{"SNR_B_IDCC_1.zip", 1, "48c0b3afbb9e32d8394502a96d202fed"},
	{"SNR_B_IDCC_1.zip", 2, "86a625205209a2d5cc1f06df6c91dbd3"},
	{"SNR_C_IDCC_1.zip", 0, "0c1c76d8e353b7d1bbf9da621e70be08"},
	{"SNR_C_IDCC_1.zip", 1, "48c0b3afbb9e32d8394502a96d202fed"},
	{"SNR_C_IDCC_1.zip", 2, "62b183141e8566e8b2dd0cc1bcff2802"},
	{"SPLITFLAG_A_HHI_1.zip", 0, "fcc0d29b5c5994ddbc0995d9d327d06a"},
	{"SPLITFLAG_A_HHI_1.zip", 1, "bc33628223307aea90b8915b62cba552"},
	{"SPSREPFMT_A_Sony_2.zip", 0, "f6e0bfcfb67b5c157b5d1e4358abc5be"},
	{"SPSREPFMT_A_Sony_2.zip", 1, "2a0a50e6a17c5fb83c4ed8b1334c9ed4"},
	{"SPSSLIST_A_Sony_2.zip", 0, "bc4839166229f63ae02f0fd860418b70"},
	{"SPSSLIST_A_Sony_2.zip", 1, "598447cdd7de458724206022140f7189"},
	{"SRATIOS_A_SAMSUNG_3.zip", 0, "97a4267e1875ad6eadfc147d0a842517"},
	{"SRATIOS_A_SAMSUNG_3.zip", 1, "817b21e050fccf92c4c8001db6f3bd07"},
	{"SRATIOS_B_SAMSUNG_2.zip", 0, "f838c77b6ed2982baa8a4627d96bb8e0"},
	{"SRATIOS_B_SAMSUNG_2.zip", 1, "1c264ea975f5a76cbbccc13b92827650"},
	{"SREXT_A_FUJITSU_1.zip", 0, "opl:SREXT_A_FUJITSU_1-OLS0.opl"},
	{"SREXT_A_FUJITSU_1.zip", 1, "opl:SREXT_A_FUJITSU_1-OLS1.opl"},
	{"SREXT_B_FUJITSU_1.zip", 0, "216e62eb28be8ee69d0022fd222c4098"},
	{"SREXT_B_FUJITSU_1.zip", 1, "340a94451d66c0de440a57eeee8047c8"},
	{"SREXT_C_FUJITSU_1.zip", 0, "opl:SREXT_C_FUJITSU_1-OLS0.opl"},
	{"SREXT_C_FUJITSU_1.zip", 1, "opl:SREXT_C_FUJITSU_1-OLS1.opl"},
	{"SREXT_D_FUJITSU_1.zip", 0, "opl:SREXT_D_FUJITSU_1-OLS0.opl"},
	{"SREXT_D_FUJITSU_1.zip", 1, "7f1169446ab6da2c3ddd3064ed107ed8"},
	{"SREXT_E_FUJITSU_1.zip", 0, "9a3440da59ae97020c77a4045e43bf5a"},
	{"SREXT_E_FUJITSU_1.zip", 1, "b76f189346c23047809c41d408eefc4a"},
	{"SREXT_F_FUJITSU_1.zip", 0, "71a3e27c3aa16d9337370d7dd382f57d"},
	{"SREXT_F_FUJITSU_1.zip", 1, "c2c1cbdac0c4bc65662c6d3d8286f0dd"},
	{"VUI_A_QUALCOMM_1.zip", 0, "5d1af063645291f44e628d987523785c"},
	{"VUI_A_QUALCOMM_1.zip", 1, "2425896a2e9b035e58fd7c221bcd7538"},
	{"VUI_B_QUALCOMM_1.zip", 0, "847db9257209f9f25b881ddd41450cbf"},
	{"VUI_B_QUALCOMM_1.zip", 1, "f4caa299e5ba793b1f06d2ebc7f8abfb"},
	{"VUI_C_QUALCOMM_1.zip", 0, "d2853c607aac1f00431edfb6fe2230dc"},
	{"VUI_C_QUALCOMM_1.zip", 1, "aa6112bb264197d59e07d69576201a26"},
}

// TestConformanceLayers decodes the layers of each multilayer stream that
// conformanceLayers lists as decoded with one call of DecodeLayers, and
// compares each with the reference decoder's output of it, sample for
// sample; it checks that DecodeLayers refuses each of the others, alone.
func TestConformanceLayers(t *testing.T) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the H.265.1 conformance zips to run this", conformanceVar)
	}
	zips := map[string]struct{ stream, sha256 string }{}
	for _, c := range append(conformanceMVHEVCStreams[:len(conformanceMVHEVCStreams):len(conformanceMVHEVCStreams)],
		conformanceSHVCStreams...) {
		zips[c.zip] = struct{ stream, sha256 string }{c.stream, c.sha256}
	}
	type layer struct {
		id   int
		want string
	}
	var order []string
	byZip := map[string][]layer{}
	for _, c := range conformanceLayers {
		if _, ok := byZip[c.zip]; !ok {
			order = append(order, c.zip)
		}
		byZip[c.zip] = append(byZip[c.zip], layer{c.layer, c.want})
	}
	streams, layers, pictures, refused := 0, 0, 0, 0
	for _, zip := range order {
		z, ok := zips[zip]
		if !ok {
			t.Fatalf("%s is not pinned", zip)
		}
		t.Run(strings.TrimSuffix(zip, ".zip"), func(t *testing.T) {
			path := filepath.Join(dir, zip)
			stream := conformanceStream(t, path, z.stream, z.sha256)
			ctx := context.Background()
			listed, err := Layers(ctx, bytes.NewReader(stream), int64(len(stream)))
			if err != nil {
				t.Fatal(err)
			}
			if len(listed) != len(byZip[zip]) {
				t.Fatalf("Layers lists %d layers, the pinned list %d", len(listed), len(byZip[zip]))
			}
			var ids []int
			sums := map[int]hash.Hash{}
			logs := map[int]map[string]int{}
			for i, l := range byZip[zip] {
				if listed[i].ID != l.id {
					t.Fatalf("Layers lists layer %d where the pinned list has %d", listed[i].ID, l.id)
				}
				if l.want == "refused" {
					err := DecodeLayers(ctx, bytes.NewReader(stream), int64(len(stream)), []int{l.id},
						func(*LayerFrame) error { return nil })
					if !errors.Is(err, ErrUnsupported) {
						t.Fatalf("layer %d: %v, not a refusal", l.id, err)
					}
					refused++
					continue
				}
				ids = append(ids, l.id)
				sums[l.id] = md5.New()
				if log, ok := strings.CutPrefix(l.want, "opl:"); ok {
					logs[l.id] = outputPictureLog(t, conformanceStream(t, path, log, z.sha256), l.id)
				}
			}
			if len(ids) == 0 {
				return
			}
			n := 0
			err = DecodeLayers(ctx, bytes.NewReader(stream), int64(len(stream)), ids, func(f *LayerFrame) error {
				n++
				if f.Inter != nil {
					return fmt.Errorf("a picture of layer %d is not decoded: %w", f.Layer, f.Inter)
				}
				if pics := logs[f.Layer]; pics != nil {
					sum := pictureMD5(&f.Frame)
					if pics[sum] == 0 {
						return fmt.Errorf("a picture of layer %d, MD5 %s, is not in the output picture log", f.Layer, sum)
					}
					pics[sum]--
				}
				h := sums[f.Layer]
				if h == nil {
					return fmt.Errorf("a picture of layer %d, not asked for", f.Layer)
				}
				h.Write(rawFrame(&f.Frame))
				return nil
			})
			if err != nil {
				t.Fatalf("after %d pictures: %v", n, err)
			}
			for _, l := range byZip[zip] {
				switch {
				case l.want == "refused":
				case logs[l.id] != nil:
					for sum, left := range logs[l.id] {
						if left > 0 {
							t.Errorf("layer %d: %d pictures of the output picture log, MD5 %s, are not decoded",
								l.id, left, sum)
						}
					}
				default:
					if got := hex.EncodeToString(sums[l.id].Sum(nil)); got != l.want {
						t.Errorf("layer %d: the MD5 of its pictures is %s, the reference decoder's %s", l.id, got, l.want)
					}
				}
			}
			streams++
			layers += len(ids)
			pictures += n
		})
	}
	t.Logf("%d multilayer streams: %d layers, %d pictures match the reference decoder's; %d layers refused",
		streams, layers, pictures, refused)
}
