package content

import (
	"archive/zip"
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
)

func TestDetectMediaTypeForSupportedDocumentAndTextFormats(t *testing.T) {
	cases := map[string]string{
		"note.md": "text/markdown", "note.markdown": "text/markdown", "note.txt": "text/plain", "note.text": "text/plain",
		"page.html": "text/html", "page.htm": "text/html", "page.xhtml": "application/xhtml+xml",
		"table.csv": "text/csv", "table.tsv": "text/tab-separated-values", "data.json": "application/json",
		"doc.rst": "text/x-rst", "doc.org": "text/org", "paper.tex": "text/x-tex",
		"memo.rtf": "application/rtf", "memo.odt": "application/vnd.oasis.opendocument.text",
		"brief.docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"deck.pptx":  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"book.epub":  "application/epub+zip", "report.pdf": "application/pdf",
	}
	for path, want := range cases {
		if got := DetectMediaType("", path, ""); got != want {
			t.Fatalf("DetectMediaType(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestExtractRTFDocumentProducesReadableText(t *testing.T) {
	raw := []byte(`{\rtf1\ansi\deff0 {\fonttbl{\f0 Helvetica;}} {\colortbl;\red0\green0\blue0;} Hello \b World\b0! \par Second paragraph here.}`)
	extracted := ExtractDocument(context.Background(), "memo.rtf", "application/rtf", raw)
	if extracted.MediaType != "application/rtf" {
		t.Fatalf("media type = %q", extracted.MediaType)
	}
	if extracted.Adapter != "rtf_pandoc_markdown" && extracted.Adapter != "rtf_plain_text_projection" {
		t.Fatalf("adapter = %q", extracted.Adapter)
	}
	for _, word := range []string{"Hello", "World", "Second paragraph here"} {
		if !strings.Contains(extracted.Text, word) {
			t.Fatalf("rtf extracted text %q missing %q", extracted.Text, word)
		}
	}
	if strings.Contains(extracted.Text, `\rtf`) || strings.Contains(extracted.Text, "Helvetica") {
		t.Fatalf("rtf extracted text leaked markup: %q", extracted.Text)
	}
	if len(extracted.Selectors) == 0 {
		t.Fatalf("rtf selectors missing")
	}
}

func TestExtractRTFPlainTextFallback(t *testing.T) {
	raw := []byte(`{\rtf1\ansi {\fonttbl{\f0 Helvetica;}} Caf\'e9 \b Bold\b0\par Next \u8212? dash}`)
	got := extractRTFPlainText(raw)
	for _, want := range []string{"Café", "Bold", "Next", "—"} {
		if !strings.Contains(got, want) {
			t.Fatalf("fallback text %q missing %q", got, want)
		}
	}
	for _, bad := range []string{"fonttbl", "Helvetica", `\b`} {
		if strings.Contains(got, bad) {
			t.Fatalf("fallback text %q kept %q", got, bad)
		}
	}
}

func TestExtractODTDocumentProducesReadableText(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string, method uint16) {
		t.Helper()
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatalf("create odt part %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write odt part %s: %v", name, err)
		}
	}
	add("mimetype", "application/vnd.oasis.opendocument.text", zip.Store)
	add("content.xml", `<?xml version="1.0" encoding="UTF-8"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:text><text:p>Proposal Title</text:p><text:p>Opening paragraph &amp; more.</text:p></office:text></office:body></office:document-content>`, zip.Deflate)
	if err := zw.Close(); err != nil {
		t.Fatalf("close odt zip: %v", err)
	}
	extracted := ExtractDocument(context.Background(), "memo.odt", "application/vnd.oasis.opendocument.text", buf.Bytes())
	if extracted.MediaType != "application/vnd.oasis.opendocument.text" {
		t.Fatalf("media type = %q", extracted.MediaType)
	}
	for _, want := range []string{"Proposal Title", "Opening paragraph & more."} {
		if !strings.Contains(extracted.Text, want) {
			t.Fatalf("odt extracted text %q missing %q", extracted.Text, want)
		}
	}
	if len(extracted.Selectors) == 0 {
		t.Fatalf("odt selectors missing")
	}
}

func TestExtractTextMediaFormatsStayReadable(t *testing.T) {
	for _, tc := range []struct {
		path, text string
	}{
		{"table.csv", "name,value\nalpha,1"},
		{"data.json", `{"a":1}`},
		{"doc.rst", "Title\n=====\n\nBody."},
	} {
		mediaType := DetectMediaType("", tc.path, "")
		extracted := ExtractDocument(context.Background(), tc.path, mediaType, []byte(tc.text))
		if strings.TrimSpace(extracted.Text) != tc.text {
			t.Fatalf("%s extracted text = %q, want %q", tc.path, extracted.Text, tc.text)
		}
	}
}

func TestExtractPPTXDocumentCreatesSlideSelectors(t *testing.T) {
	raw := buildMinimalPPTX(t, []string{
		"Choir source substrate\nDocuments become citeable source artifacts",
		"Compaction eval\nFrozen corpus beats search quota burn",
	})
	extracted := ExtractDocument(context.Background(), "deck.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", raw)
	if extracted.AppHint != "slides" {
		t.Fatalf("app hint = %q, want slides", extracted.AppHint)
	}
	if extracted.Adapter != "pptx_ooxml_slide_text_projection" {
		t.Fatalf("adapter = %q", extracted.Adapter)
	}
	if !strings.Contains(extracted.Text, "Choir source substrate") || !strings.Contains(extracted.Text, "Compaction eval") {
		t.Fatalf("extracted text = %q", extracted.Text)
	}
	if len(extracted.Selectors) != 2 || extracted.Selectors[0].ID != "slide-1" || extracted.Selectors[1].ID != "slide-2" {
		t.Fatalf("selectors = %#v", extracted.Selectors)
	}
	if got := extracted.Metadata["slide_count"]; got != 2 {
		t.Fatalf("slide_count = %#v, want 2", got)
	}
}

func TestExtractDOCXDocumentFallsBackToOOXMLSelectors(t *testing.T) {
	raw := buildMinimalExtractionDOCX(t, []string{"Proposal Title", "Opening paragraph"}, [][]string{
		{"Term", "Definition"},
		{"Source", "Durable artifact"},
	})
	extracted := ExtractDocument(context.Background(), "brief.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", raw)
	if !strings.Contains(extracted.Text, "Proposal Title") || !strings.Contains(extracted.Text, "| Term | Definition |") {
		t.Fatalf("docx extracted text = %q", extracted.Text)
	}
	if len(extracted.Selectors) == 0 {
		t.Fatalf("docx selectors missing")
	}
}

func buildMinimalPPTX(t *testing.T, slides []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		t.Helper()
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create pptx part %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write pptx part %s: %v", name, err)
		}
	}
	add("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`)
	for i, slide := range slides {
		var body strings.Builder
		body.WriteString(`<?xml version="1.0" encoding="UTF-8"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree>`)
		for _, line := range strings.Split(slide, "\n") {
			body.WriteString(`<p:sp><p:txBody><a:p><a:r><a:t>`)
			body.WriteString(escapeExtractionXMLText(line))
			body.WriteString(`</a:t></a:r></a:p></p:txBody></p:sp>`)
		}
		body.WriteString(`</p:spTree></p:cSld></p:sld>`)
		add("ppt/slides/slide"+strconv.Itoa(i+1)+".xml", body.String())
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close pptx zip: %v", err)
	}
	return buf.Bytes()
}

func buildMinimalExtractionDOCX(t *testing.T, paragraphs []string, table [][]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		t.Helper()
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create docx part %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write docx part %s: %v", name, err)
		}
	}
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, paragraph := range paragraphs {
		body.WriteString(`<w:p><w:r><w:t>`)
		body.WriteString(escapeExtractionXMLText(paragraph))
		body.WriteString(`</w:t></w:r></w:p>`)
	}
	body.WriteString(`<w:tbl>`)
	for _, row := range table {
		body.WriteString(`<w:tr>`)
		for _, cell := range row {
			body.WriteString(`<w:tc><w:p><w:r><w:t>`)
			body.WriteString(escapeExtractionXMLText(cell))
			body.WriteString(`</w:t></w:r></w:p></w:tc>`)
		}
		body.WriteString(`</w:tr>`)
	}
	body.WriteString(`</w:tbl></w:body></w:document>`)
	add("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`)
	add("word/document.xml", body.String())
	if err := zw.Close(); err != nil {
		t.Fatalf("close docx zip: %v", err)
	}
	return buf.Bytes()
}

func escapeExtractionXMLText(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&apos;").Replace(text)
}
