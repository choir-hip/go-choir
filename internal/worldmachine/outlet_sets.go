package worldmachine

import (
	"math/bits"
	"slices"
)

// outletSetPool interns outlet-ID sets for one emergent-beat detection, so the
// many items that carry the same transitive outlets share one copy. A set is
// kept as whichever is smaller: its sorted IDs, or bitset words up to its
// largest ID. Offsets are ints, so no arena length is narrowed.
type outletSetPool struct {
	ids     []uint32 // members of the sparse sets
	words   []uint64 // words of the dense sets
	sets    []outletSetRef
	heads   map[uint64]int32 // hash -> the last set with it
	scratch []uint64         // the dense form of the set being interned
}

type outletSetRef struct {
	off, n int
	chain  int32 // the previous set with this set's hash, or -1
	dense  bool
}

// intern returns the ID of the set of members, which are sorted and unique,
// adding it when no equal set is held. members is not retained.
func (p *outletSetPool) intern(members []uint32) int32 {
	const offset, prime = 14695981039346656037, 1099511628211
	h := uint64(offset)
	for _, m := range members {
		h = (h ^ uint64(m)) * prime
		h ^= h >> 32
	}
	return p.internHashed(members, h)
}

// internHashed is intern under a given hash. Equality is decided by the
// contents, so a hash collision never merges two sets.
func (p *outletSetPool) internHashed(members []uint32, h uint64) int32 {
	// The representation follows from the members alone, so equal sets are
	// always held the same way.
	var words []uint64
	if len(members) > 0 {
		if n := int(members[len(members)-1]/64) + 1; 8*n < 4*len(members) {
			p.scratch = append(p.scratch[:0], make([]uint64, n)...)
			for _, m := range members {
				p.scratch[m/64] |= 1 << (m % 64)
			}
			words = p.scratch
		}
	}
	head, ok := p.heads[h]
	if !ok {
		head = -1
	}
	for id := head; id >= 0; id = p.sets[id].chain {
		r := p.sets[id]
		if r.dense != (words != nil) {
			continue
		}
		if r.dense && slices.Equal(p.words[r.off:r.off+r.n], words) ||
			!r.dense && slices.Equal(p.ids[r.off:r.off+r.n], members) {
			return id
		}
	}
	if p.heads == nil {
		p.heads = make(map[uint64]int32)
	}
	r := outletSetRef{off: len(p.ids), n: len(members), chain: head}
	if words != nil {
		r.off, r.n, r.dense = len(p.words), len(words), true
		p.words = append(p.words, words...)
	} else {
		p.ids = append(p.ids, members...)
	}
	id := int32(len(p.sets))
	p.sets = append(p.sets, r)
	p.heads[h] = id
	return id
}

// unionInto adds the members of set id to the bitset dst, which is long enough
// to hold every one of them.
func (p *outletSetPool) unionInto(dst []uint64, id int32) {
	r := p.sets[id]
	if r.dense {
		for i, w := range p.words[r.off : r.off+r.n] {
			dst[i] |= w
		}
		return
	}
	for _, m := range p.ids[r.off : r.off+r.n] {
		dst[m/64] |= 1 << (m % 64)
	}
}

// appendMembers appends the members of set id to dst, in ascending order.
func (p *outletSetPool) appendMembers(dst []uint32, id int32) []uint32 {
	r := p.sets[id]
	if !r.dense {
		return append(dst, p.ids[r.off:r.off+r.n]...)
	}
	for i, w := range p.words[r.off : r.off+r.n] {
		for ; w != 0; w &= w - 1 {
			dst = append(dst, uint32(i*64+bits.TrailingZeros64(w)))
		}
	}
	return dst
}

func countBits(set []uint64) int {
	n := 0
	for _, w := range set {
		n += bits.OnesCount64(w)
	}
	return n
}
