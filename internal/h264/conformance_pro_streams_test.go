package h264

// This file holds only the pinned list of the professional profiles'
// streams, 1.1 GB of the zips and plain bitstreams of
// Professional_profiles, so that CI caches them apart from the rest, each
// keyed by the hash of its own list: a change to one list fetches and
// saves only its part again.

// conformanceProStreams are the professional profiles' bitstreams this
// package decodes: High 10 Intra, High 4:2:2 Intra, High 4:4:4 and CAVLC
// 4:4:4 Intra, separate color planes among them. None carries the
// reference decoder's output, so each is pinned by an MD5 of the whole
// output, as each comment says.
var conformanceProStreams = []conformanceStream{
	// High 10 Intra (Professional_profiles). These zips carry no reference
	// output: md5: pins the MD5 of the whole output, 10 frames, as
	// `ffmpeg -i stream -f md5 -` gives it.
	{"Professional_profiles/PPH10I1_Panasonic_A.zip", "PPH10I1_Panasonic_A.264", "md5:074c5b47578cb72bef0db3930f00303f", "5bc720fd8e152fa9c1e10645b3bfddb0e32c74dad68bb6145922353a60f1beb0"},
	{"Professional_profiles/PPH10I2_Panasonic_A.zip", "PPH10I2_Panasonic_A.264", "md5:8e82308fe0f3b9a8fdacf8af038ca135", "d1d18c66fdcadad1024abdaa8a5d3d64ab24b4208bb69d5abd7b990dfbf24281"},
	{"Professional_profiles/PPH10I3_Panasonic_A.zip", "PPH10I3_Panasonic_A.264", "md5:9fc6af89080ffbf9a5cd181696dbbdd2", "b36213833d6ac6d79490c5952c3e19af006e10ab34485819425997b75382dd06"},
	{"Professional_profiles/PPH10I4_Panasonic_A.zip", "PPH10I4_Panasonic_A.264", "md5:764b5f9cea0ab2e59a609aa03c216151", "fd4dcdc6b61d5781c4271302c43976c81980a5311e10bd5e3344bcdc226717ee"},
	{"Professional_profiles/PPH10I5_Panasonic_A.zip", "PPH10I5_Panasonic_A.264", "md5:77a1bddad3a0c09b610e561911526343", "4115e3c9838c02d71f5ad86bea7b55ef7b24dc615babbcc1e6652566364f566e"},
	{"Professional_profiles/PPH10I6_Panasonic_A.zip", "PPH10I6_Panasonic_A.264", "md5:babf354387538aa0faa16990f9dffad9", "cfc57cfd5791fb122520bcb179a315c7a3b7e34f241bcb2f7d5cc9c5d83fe8a4"},
	{"Professional_profiles/PPH10I7_Panasonic_A.zip", "PPH10I7_Panasonic_A.264", "md5:08cf73bd866963965f5a1dd79ef6d058", "81e441e22bc74d5ce7f0ab5ed256c7cf92eebd1a7cf37e2aa66107a4861b0525"},
	// High 4:2:2 Intra (Professional_profiles), pinned the same way.
	{"Professional_profiles/PPH422I1_Panasonic_A.zip", "PPH422I1_Panasonic_A.264", "md5:1ac8535dd650c138d590951f7914b27d", "ec62a70d172a7920ef67a61dde2a8b1234fca4b2e85391ad0ec01b7d97677e20"},
	{"Professional_profiles/PPH422I2_Panasonic_A.zip", "PPH422I2_Panasonic_A.264", "md5:fd1d90779487e37e117e6b1470de0883", "f36e345e8b644d95bcde2d40731772422a5a3db8ce92ff994f521f1e9d27f6c1"},
	{"Professional_profiles/PPH422I3_Panasonic_A.zip", "PPH422I3_Panasonic_A.264", "md5:19006fed447cd2017e028beb91ebf0e2", "d4fdd9ede3fa6a3208d6e59e786304ecbff841733e3fdfc79c36f1f8b86f03a9"},
	{"Professional_profiles/PPH422I4_Panasonic_A.zip", "PPH422I4_Panasonic_A.264", "md5:0f92db24eb5b64495712532257da55c1", "9b4df875b2226ab6f1a656d12c08a038c0bc697e918bd0d6fcd2d5fcd60864c3"},
	{"Professional_profiles/PPH422I5_Panasonic_A.zip", "PPH422I5_Panasonic_A.264", "md5:70d580af451d845300a5c476ca8c871d", "6efb59390f39975ec0dd2bfb3e960877b0b47e99710ffb39e784c16a28fbbb1b"},
	{"Professional_profiles/PPH422I6_Panasonic_A.zip", "PPH422I6_Panasonic_A.264", "md5:b0e2f06678bb37c7c0c048b9d2f62c1f", "19125722b206fa5aff5fb811afbc9a014f022d5042a664c3f326dc8c092607c1"},
	{"Professional_profiles/PPH422I7_Panasonic_A.zip", "PPH422I7_Panasonic_A.264", "md5:9aafc5493e7e0d32bf118bc4a6174c2e", "3be45870141c084d802260ba7d98a59ebb5468624d2e3212b74de2c0d9ed972a"},
	// High 4:4:4 and CAVLC 4:4:4 Intra with separate color planes,
	// pinned by the MD5 of ffmpeg's decoding of each plane rewritten as a
	// monochrome stream (the color plane id dropped, the plane's scaling
	// lists made luma's): each plane is decoded as a monochrome picture
	// is (7.4.2.1.1, 7.4.3), and ffmpeg does not decode separate planes.
	{"Professional_profiles/PPCV444I4_Mitsubishi_A.zip", "PPCV444I4_Mitsubishi_A.264", "md5:6ddc08441ca450ae94c661e4978b777d", "efb23464b231f0b875a9b04f06ac6622a1a162d7d4bd08690fb3b05073d49f26"},
	{"Professional_profiles/PPCV444I5_Mitsubishi_A.zip", "PPCV444I5_Mitsubishi_A.264", "md5:679ca1edd2902c500fc137d7fdca3954", "5c47f46f6d69c306a1a11909f10e4e9a4bf0398aee4bc217337196fb37e45e57"},
	{"Professional_profiles/PPCV444I6_Mitsubishi_A.zip", "PPCV444I6_Mitsubishi_A.264", "md5:6ddc08441ca450ae94c661e4978b777d", "891b5835a73c6f5befe4f7c2a78ee757658c478d39237cee0da65dace505409a"},
	{"Professional_profiles/PPH444I4_Mitsubishi_A.zip", "PPH444I4_Mitsubishi_A.264", "md5:65f523ebe1fd966b1f86d2b3e415d7d5", "2d80e731478e99b53d7d4cf45894c66017cbddc99a7f8b0126768f474b9019a2"},
	{"Professional_profiles/PPH444I5_Mitsubishi_A.zip", "PPH444I5_Mitsubishi_A.264", "md5:7362fc0ab046c7f0434f1cc4f26dbeed", "c55c784af7014b45c6b6ad96c7542dd3b143c27c375dc1ff342e0d505d20b436"},
	{"Professional_profiles/PPH444I6_Mitsubishi_A.zip", "PPH444I6_Mitsubishi_A.264", "md5:65f523ebe1fd966b1f86d2b3e415d7d5", "fb3454b6a33ba918383765ac12d0cfe91325bb2780ed4fa7c7d0e7cb6bfd6661"},
	{"Professional_profiles/PPH444P6_Mitsubishi_A.zip", "PPH444P6_Mitsubishi_A.264", "md5:80a3e16e08a662e5b784aa1380c048e1", "9bf0e858a95025db7f6ee3062b732ad405855860ff50d5ee7accaebda0245d14"},
	{"Professional_profiles/PPH444P7_Mitsubishi_A.zip", "PPH444P7_Mitsubishi_A.264", "md5:2de6c4b551178c74aca5375f95bb15f8", "a1b66b70ebbfdd5937486836439fb91d94b952364c9b373d3a072f8442db18fa"},
	{"Professional_profiles/PPH444P8_Mitsubishi_A.zip", "PPH444P8_Mitsubishi_A.264", "md5:42c6e811b6386158811a8a10fbf72e46", "6ff783ccd0edbbf22ea88820c77b31d66fd36b7c60c42ddf9728d6bda418e86b"},
	{"Professional_profiles/PPH444P9_Mitsubishi_A.zip", "PPH444P9_Mitsubishi_A.264", "md5:3a77d0018ccb8784e298269a0c2e9aa7", "54044fa3d999f12cc1535fd0edc671f7edb251942785ad09638781b40430a1b1"},
	// Separate color planes with slice groups (FMO), RGB at 14 bits: no
	// ffmpeg decoding, of the stream or of its planes rewritten as
	// monochrome streams. Pinned by the MD5 of JM 19.1's decoder
	// (https://vcgit.hhi.fraunhofer.de/jvet/JM, commit 8b34eee), its
	// planes put back in coding order: for an RGB stream (VUI
	// matrix_coefficients 0) it writes plane 2 first, then 0 and 1
	// (write_out_picture in ldecod's output.c). JM gives the Mitsubishi
	// streams above their pinned MD5s too.
	{"Professional_profiles/PPCV444I7_SejongUniv_A.zip", "PPCV444I-7.264", "md5:112e8ad2c3dedb972c5ae66c0a1455c4", "f80dfb9191f13c903d1b4b12d0ada1a3b0dd840d730bd7dfd8e9977446587586"},
	{"Professional_profiles/PPH444I7_SejongUniv_A.zip", "PPH444I-7.264", "md5:112e8ad2c3dedb972c5ae66c0a1455c4", "681c4c144f7018e60e9649841747a7bee4e1510180e5aedd5cc9e03adcb9bf43"},
	{"Professional_profiles/PPH444P10_SejongUniv_A.zip", "PPH444P-10.264", "md5:112e8ad2c3dedb972c5ae66c0a1455c4", "ad7b0f3c1130267ea28fc4dfdd70c7f4e38b33476ce1d0672f1a301ced9c1d4f"},
	// High 4:4:4 and CAVLC 4:4:4 Intra (Professional_profiles), plain
	// bitstreams rather than zips, pinned the same way.
	{"Professional_profiles/PPCV444I1_2008.bits", "", "md5:b2584b2acc8bc55cd2b654cc729adb56", "e4ac11cf201734e403435fd03af1f499a6c1a5769a151f38f9e8b8518d390f68"},
	{"Professional_profiles/PPCV444I2_2008.bits", "", "md5:670188dc235df69d020a08683ab75b88", "95a6bc8c82c958c4e0af79cfd7775a9194aab26270cfaddbd3dbb11a8645288f"},
	{"Professional_profiles/PPCV444I3_2008.bits", "", "md5:9e306752a714e9f28e992d365d4730b6", "e45845ce2886ba5bd4961d3809cb22a1a308481f5688d949ed158a76e54ae705"},
	{"Professional_profiles/PPH444I1_2008.bits", "", "md5:bad104ffdb68d1ffd21006baa6450e35", "25c73da54f8f66900b08607b5f437476ff06b21472f80f417f6381ff25a3df72"},
	{"Professional_profiles/PPH444I2_2008.bits", "", "md5:6fe9604d058c1e95a68d4a2acd230d63", "1be5a6dc3629df641ac3ecdd2c4eb29612d5cf9155ae56c664f128e22f84980a"},
	{"Professional_profiles/PPH444I3_2008.bits", "", "md5:2ee0208c827d20b403c6db2e759f246e", "08d597d744e57a4b7fbfad5f27b2a9b4e61b92815b77e27013cad6a08eb7d282"},
	{"Professional_profiles/PPH444P1_2008.bits", "", "md5:9cc44adaff12b6f4c1f84a9f787a07f0", "3738831430d47468db55b852b9074372173ec62b1f4550b571d91d00b4dd09f7"},
	{"Professional_profiles/PPH444P2_2008.bits", "", "md5:7df49b1cb96dfa4558e1361d20b42f1a", "52e88fe0c3b6017c8ffa3dd2357110fd6c835486deabadfbc4b4301e4131a35f"},
	{"Professional_profiles/PPH444P3_2008.bits", "", "md5:24e65251e990f41053ef84b1ed75a2ee", "37cd73a73de777441a281774485adf229297732eb9ee3bb755a21e3d14f2902b"},
	{"Professional_profiles/PPH444P4_2008.bits", "", "md5:11952728676a805d48d089985949808e", "3f356ccc3ce0e087026c2dae3dda8cc2a83e7595a2493922638539019b560259"},
	{"Professional_profiles/PPH444P5_2008.bits", "", "md5:35f34016023908ec856a361bfb658295", "8dac60e7b49cfaa42a79a9e78e9959cf13006f0b91b03de1202c396b134f39c9"},
}
