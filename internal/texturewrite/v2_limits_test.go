package texturewrite

// ConvertV1 and ApplyV2 must not return a document ParseV2 refuses: over the
// byte bound or nested past the depth bound, both refuse with a
// *texturedoc.LimitError.

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func wantLimit(t *testing.T, err error) {
	t.Helper()
	var limit *texturedoc.LimitError
	if !errors.As(err, &limit) {
		t.Fatalf("error %v, want a *texturedoc.LimitError", err)
	}
}

func TestConvertRefusesWhatParseWouldRefuse(t *testing.T) {
	_, err := ConvertV1(baseDoc(paragraph("p1", strings.Repeat("a", texturedoc.MaxDocBytes))), nil)
	wantLimit(t, err)

	node := paragraph("p-deep", "Deep.")
	for i := range 40 {
		node = texturedoc.Node{Type: "blockquote", Attrs: map[string]any{"id": "q" + strconv.Itoa(i)}, Content: []texturedoc.Node{node}}
	}
	_, err = ConvertV1(baseDoc(node), nil)
	wantLimit(t, err)
}

func TestApplyRefusesAResultParseWouldRefuse(t *testing.T) {
	doc := mustConvert(t, baseDoc(paragraph("p1", "Opening line.")), nil)
	_, err := v2Apply(doc, nil, "@insert end\n"+strings.Repeat("a", texturedoc.MaxDocBytes))
	wantLimit(t, err)
	var errs Errors
	if !errors.As(err, &errs) || errs[0].Line != 1 {
		t.Errorf("want a line-located refusal, got %T", err)
	}
}

// The parser's other refusals hold too: two spellings of one key.
func TestConvertRefusesAKeyWrittenTwice(t *testing.T) {
	doc, entities := citedBase(t)
	ref := doc.Doc.Content[1].Content[1].Attrs[refAttr].(map[string]any)
	ref["Quote"] = ref["quote"]
	if _, err := ConvertV1(doc, entities); err == nil || !strings.Contains(err.Error(), "appears twice") {
		t.Fatalf("got %v", err)
	}
}
