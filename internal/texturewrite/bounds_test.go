package texturewrite

// Ways a large document can fail, written before the code:
//  1. lcs allocates a table of old blocks times new blocks.
//  2. A bounded lcs pairs different blocks than the table did, so a rewrite
//     moves ids and citations.
//  3. ConvertV1 checks every source entity once for every block.

import (
	"math/rand"
	"reflect"
	"runtime"
	"strconv"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// lcsTable is lcs as it was before it was bounded: the reference.
func lcsTable(a, b []string) [][2]int {
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

func TestLCSPairsAsTheTableDid(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	words := func(n, alphabet int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = strconv.Itoa(r.Intn(alphabet))
		}
		return out
	}
	for range 200000 {
		alphabet := 1 + r.Intn(5)
		a, b := words(r.Intn(14), alphabet), words(r.Intn(14), alphabet)
		if got, want := lcs(a, b), lcsTable(a, b); !reflect.DeepEqual(got, want) {
			t.Fatalf("lcs(%q, %q) = %v, want %v", a, b, got, want)
		}
	}
	for range 200 {
		alphabet := 1 + r.Intn(40)
		a, b := words(r.Intn(300), alphabet), words(r.Intn(300), alphabet)
		if got, want := lcs(a, b), lcsTable(a, b); !reflect.DeepEqual(got, want) {
			t.Fatalf("lcs of %d and %d differs", len(a), len(b))
		}
	}
}

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestLCSMemoryIsBounded(t *testing.T) {
	a, b := make([]string, 8000), make([]string, 8000)
	for i := range a {
		a[i], b[i] = "old "+strconv.Itoa(i), "new "+strconv.Itoa(i)
	}
	b[4000] = a[100]
	var pairs [][2]int
	if n := allocated(func() { pairs = lcs(a, b) }); n > 16<<20 {
		t.Errorf("lcs of 8000 and 8000 allocated %d MiB", n>>20)
	}
	if !reflect.DeepEqual(pairs, [][2]int{{100, 4000}}) {
		t.Errorf("pairs %v", pairs)
	}
}

func TestConvertV1IsLinearInEntities(t *testing.T) {
	cost := func(n int) uint64 {
		var blocks []texturedoc.Node
		for i := range n {
			id := strconv.Itoa(i)
			blocks = append(blocks, texturedoc.Node{Type: "paragraph", Attrs: map[string]any{"id": "p" + id}, Content: []texturedoc.Node{
				{Type: "source_ref", Attrs: map[string]any{"id": "r" + id, "source_entity_id": "s" + id, "display_mode": "numbered_ref"}}}})
		}
		doc := baseDoc(blocks...)
		entities := stubEntities(doc)
		return allocated(func() { mustConvert(t, doc, entities) })
	}
	if small, big := cost(200), cost(800); big > 8*small {
		t.Errorf("four times the blocks and sources cost %d times as much (%d, %d bytes)", big/small, small, big)
	}
}
