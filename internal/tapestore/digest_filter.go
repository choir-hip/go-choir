package tapestore

import (
	"encoding/binary"
	"math/bits"
)

const (
	filterBitsPerEntry = 10
	filterBlockWords   = 8 // 512 bits, one cache line
)

// digestFilter answers "this sealed index does not hold the digest" without
// reading the index. It is a blocked Bloom filter over the digests of the
// entries openSealed validated, so a no is as sure as the validated index, and
// about one digest in a hundred that is not there gets a maybe, which costs one
// index read. The digests are SHA-256, already uniform, so their own bytes are
// the hash. It is held in memory only: about 1.25 bytes an entry, 93 MB for the
// 75 million entries of the Paper's 3,021 indexes on 2026-12-24.
type digestFilter []uint64

func newDigestFilter(entries int) digestFilter {
	if entries <= 0 {
		return nil
	}
	blockBits := filterBlockWords * 64
	return make(digestFilter, (entries*filterBitsPerEntry+blockBits-1)/blockBits*filterBlockWords)
}

// place picks the digest's block and the source of its six bit positions.
func (f digestFilter) place(digest *[32]byte) (digestFilter, uint64) {
	n := uint64(len(f) / filterBlockWords)
	block, _ := bits.Mul64(binary.BigEndian.Uint64(digest[8:16]), n)
	return f[block*filterBlockWords:][:filterBlockWords], binary.BigEndian.Uint64(digest[16:24])
}

func (f digestFilter) add(digest *[32]byte) {
	block, h := f.place(digest)
	for i := 0; i < 6; i++ {
		block[h>>6&7] |= 1 << (h & 63)
		h >>= 9
	}
}

// mayHold is false only for a digest that was never added.
func (f digestFilter) mayHold(digest *[32]byte) bool {
	if len(f) == 0 {
		return false
	}
	block, h := f.place(digest)
	for i := 0; i < 6; i++ {
		if block[h>>6&7]&(1<<(h&63)) == 0 {
			return false
		}
		h >>= 9
	}
	return true
}
