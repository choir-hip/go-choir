package texturewrite

import "testing"

// Failure list: two namings of one page differ; two pages share a key because
// a slash was dropped from the query, or an escaped one from the path.
func TestSourceKeyDropsOnlyThePathsClosingSlash(t *testing.T) {
	same := [][2]string{
		{"HTTPS://Example.org/read/", "https://example.org/read#top"},
		{"https://example.org/", "https://example.org"},
		{"https://example.org/read/?p=1", "https://example.org/read?p=1"},
	}
	for _, c := range same {
		if sourceKey(c[0]) != sourceKey(c[1]) {
			t.Errorf("%s and %s are one source: %q, %q", c[0], c[1], sourceKey(c[0]), sourceKey(c[1]))
		}
	}
	other := [][2]string{
		{"https://example.org/read?path=a", "https://example.org/read?path=a/"},
		{"https://example.org/read%2F", "https://example.org/read"},
		{"https://example.org/a%2Fb", "https://example.org/a/b"},
		{"cap-1/", "cap-1"},
	}
	for _, c := range other {
		if sourceKey(c[0]) == sourceKey(c[1]) {
			t.Errorf("%s and %s share the key %q", c[0], c[1], sourceKey(c[0]))
		}
	}
}
