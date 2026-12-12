// Package fileutil holds small file helpers: safe file names for received
// instances, and byte-order, padding, buffer and cache helpers.
//
// # File names from UIDs
//
// [InstanceFilePath] returns dir/<uid>.dcm for a SOP Instance UID, after
// [ValidateUIDForPath] has checked it: digits and dots only, two components
// or more, at most [MaxUIDLength] (64, PS3.5 9.1) characters. The UID comes
// from a network peer, and joined into a path unchecked it would let the peer
// choose where the file goes ("../../etc/x"); the result is also checked to
// stay within dir. dcmstore and the command line's storescp and getscu name
// their files with it.
//
// # Bytes
//
// [DetectFromTransferSyntax] is the byte order a transfer syntax implies and
// [DetectFromPreamble] whether a reader holds the 128-byte preamble and
// "DICM". [PadValue], [PadValueSpace], [PadValueNull] and [UnpadValue] pad a
// value to even length and strip the padding; [AlignToEvenBoundary] rounds a
// position up to even; [CalculateGroupLength] sums the lengths of a group's
// elements. [Uint16ToBytes], [Uint32ToBytes], [BytesToUint16],
// [BytesToUint32], [ReadBytesWithByteOrder] and [WriteBytesWithByteOrder]
// convert in a byte order. [NewReaderWithBoundary] is a filebase.Reader that
// stops at a position.
//
// # Buffers, caches and codecs
//
// [ByteBufferPool] keeps buffers for reuse. [FileMetaCache] and
// [PixelDataCache] are maps behind a mutex that count hits and misses; when
// full they drop arbitrary entries (one, or half), not the least recently
// used. [TagIndex] maps tags to the positions an index was given.
// [CodecIntegration] decompresses with the compress package's decompressors
// by compression type, and reports what they support; a
// [DeferredPixelDataReader] reads and decompresses pixel data from a file on
// first use, bounded by [MaxDeferredPixelDataLength]. The readers and the
// data set do not use these: they decode pixel data themselves.
package fileutil
