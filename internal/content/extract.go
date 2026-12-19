package content

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/doctool"
)

const ExtractionAdapterVersion = 1

type Selector struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Label     string `json:"label,omitempty"`
	Text      string `json:"text,omitempty"`
	StartChar int    `json:"start_char,omitempty"`
	EndChar   int    `json:"end_char,omitempty"`
}

type Extraction struct {
	MediaType string
	AppHint   string
	Title     string
	Text      string
	Adapter   string
	Warnings  []string
	Selectors []Selector
	Metadata  map[string]any
}

func ExtractDocument(ctx context.Context, sourceName, mediaType string, raw []byte) Extraction {
	mediaType = NormalizeMediaType(mediaType)
	if mediaType == "" {
		mediaType = DetectMediaType("", sourceName, "")
	}
	extraction := Extraction{MediaType: mediaType,
		AppHint:  AppHintForMedia(mediaType, "", sourceName),
		Adapter:  "document_unhandled",
		Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	switch mediaType {
	case "application/pdf":
		extraction = extractPDFDocument(ctx, sourceName, raw)
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		extraction = extractDOCXDocument(ctx, sourceName, raw)
	case "application/epub+zip":
		extraction = extractEPUBDocument(ctx, sourceName, raw)
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		extraction = extractPPTXDocument(ctx, sourceName, raw)
	case "text/html", "application/xhtml+xml":
		title, text := extractReadableHTML(raw)
		extraction = Extraction{MediaType: mediaType,
			AppHint:  "browser",
			Title:    title,
			Text:     text,
			Adapter:  "html_readability_lite",
			Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	case "application/rtf", "text/rtf":
		extraction = extractRTFDocument(ctx, sourceName, raw)
	case "application/vnd.oasis.opendocument.text":
		extraction = extractODTDocument(ctx, sourceName, raw)
	default:
		if isTextMedia(mediaType) {
			text := strings.TrimSpace(string(raw))
			extraction = Extraction{MediaType: mediaType,
				AppHint:  AppHintForMedia(mediaType, "", sourceName),
				Text:     text,
				Adapter:  "plain_text_decode",
				Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
		}
	}
	extraction.MediaType = firstNonEmpty(extraction.MediaType, mediaType)
	extraction.AppHint = NormalizeAppHint(firstNonEmpty(extraction.AppHint, AppHintForMedia(extraction.MediaType, "", sourceName)))
	extraction.Text = strings.TrimSpace(extraction.Text)
	if len(extraction.Text) > maxStoredExtractedText {
		extraction.Text = extraction.Text[:maxStoredExtractedText]
		extraction.Warnings = appendIfMissing(extraction.Warnings, "extracted text truncated at 300KiB")
	}
	if len(extraction.Selectors) == 0 && extraction.Text != "" {
		extraction.Selectors = chunkContentSelectors(extraction.Text, "chunk", 12000)
	}
	if extraction.Metadata == nil {
		extraction.Metadata = map[string]any{}
	}
	extraction.Metadata["extraction_adapter"] = extraction.Adapter
	extraction.Metadata["extraction_adapter_version"] = ExtractionAdapterVersion
	extraction.Metadata["extraction_warnings"] = extraction.Warnings
	extraction.Metadata["selectors"] = extraction.Selectors
	extraction.Metadata["selector_count"] = len(extraction.Selectors)
	if extraction.Text != "" {
		extraction.Metadata["text_chars"] = len(extraction.Text)
	}
	return extraction
}

func extractPDFDocument(ctx context.Context, sourceName string, raw []byte) Extraction {
	extraction := Extraction{MediaType: "application/pdf",
		AppHint:  "pdf",
		Adapter:  "pdf_poppler_pdftotext",
		Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	text, warnings := runDocumentToolOnTempFile(ctx, "pdftotext", []string{"-layout"}, ".pdf", raw, []string{"-"})
	extraction.Warnings = append(extraction.Warnings, warnings...)
	if strings.TrimSpace(text) != "" {
		extraction.Text = strings.TrimSpace(text)
		extraction.Selectors = pdfPageSelectors(extraction.Text)
	}
	if info, infoWarnings := runDocumentToolOnTempFile(ctx, "pdfinfo", nil, ".pdf", raw, nil); strings.TrimSpace(info) != "" {
		extraction.Metadata["pdfinfo"] = parsePDFInfo(info)
	} else {
		extraction.Warnings = append(extraction.Warnings, infoWarnings...)
	}
	if strings.TrimSpace(extraction.Text) == "" {
		if fallback := strings.TrimSpace(ExtractPDFLiteralText(raw)); fallback != "" {
			extraction.Adapter = "pdf_literal_text_projection_fallback"
			extraction.Text = fallback
			extraction.Selectors = pdfPageSelectors(extraction.Text)
			extraction.Warnings = appendIfMissing(extraction.Warnings, "pdf_literal_fallback_used")
		} else {
			extraction.Adapter = "pdf_extraction_unavailable"
			extraction.Warnings = appendIfMissing(extraction.Warnings, "pdf_text_extraction_empty")
		}
	}
	return extraction
}

func extractDOCXDocument(ctx context.Context, sourceName string, raw []byte) Extraction {
	extraction := Extraction{MediaType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		AppHint:  deskmanifest.DocumentCustodianName(),
		Adapter:  "docx_pandoc_markdown",
		Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	text, warnings := runDocumentToolOnTempFile(ctx, "pandoc", []string{"-f", "docx", "-t", "markdown"}, ".docx", raw, nil)
	extraction.Warnings = append(extraction.Warnings, warnings...)
	if strings.TrimSpace(text) == "" {
		extraction.Adapter = "docx_ooxml_text_table_projection"
		extraction.Warnings = appendIfMissing(extraction.Warnings, "docx_pandoc_unavailable_or_empty")
		text = extractDOCXTextFromOOXML(raw)
	}
	extraction.Text = strings.TrimSpace(text)
	extraction.Selectors = markdownStructureSelectors(extraction.Text)
	if strings.TrimSpace(extraction.Text) == "" {
		extraction.Warnings = appendIfMissing(extraction.Warnings, "docx_text_extraction_empty")
	}
	return extraction
}

func extractEPUBDocument(ctx context.Context, sourceName string, raw []byte) Extraction {
	extraction := Extraction{MediaType: "application/epub+zip",
		AppHint:  "epub",
		Adapter:  "epub_pandoc_markdown",
		Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	text, warnings := runDocumentToolOnTempFile(ctx, "pandoc", []string{"-f", "epub", "-t", "markdown"}, ".epub", raw, nil)
	extraction.Warnings = append(extraction.Warnings, warnings...)
	if strings.TrimSpace(text) == "" {
		extraction.Adapter = "epub_xhtml_text_projection"
		extraction.Warnings = appendIfMissing(extraction.Warnings, "epub_pandoc_unavailable_or_empty")
		text = extractEPUBTextFromZip(raw)
	}
	extraction.Text = strings.TrimSpace(text)
	extraction.Selectors = markdownStructureSelectors(extraction.Text)
	if strings.TrimSpace(extraction.Text) == "" {
		extraction.Warnings = appendIfMissing(extraction.Warnings, "epub_text_extraction_empty")
	}
	return extraction
}

func extractPPTXDocument(ctx context.Context, sourceName string, raw []byte) Extraction {
	_ = ctx
	extraction := Extraction{MediaType: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		AppHint:  "slides",
		Adapter:  "pptx_ooxml_slide_text_projection",
		Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	slides, notes, warnings := extractPPTXSlidesFromOOXML(raw)
	extraction.Warnings = append(extraction.Warnings, warnings...)
	var parts []string
	for i, slide := range slides {
		label := fmt.Sprintf("Slide %d", i+1)
		body := strings.TrimSpace(slide)
		if body == "" {
			continue
		}
		parts = append(parts, label+"\n\n"+body)
		extraction.Selectors = append(extraction.Selectors, Selector{ID: fmt.Sprintf("slide-%d", i+1),
			Kind:  "slide",
			Label: label,
			Text:  body})
		if extraction.Title == "" {
			extraction.Title = firstLine(body)
		}
	}
	for i, note := range notes {
		if strings.TrimSpace(note) == "" {
			continue
		}
		extraction.Selectors = append(extraction.Selectors, Selector{ID: fmt.Sprintf("notes-%d", i+1),
			Kind:  "speaker_notes",
			Label: fmt.Sprintf("Speaker notes %d", i+1),
			Text:  strings.TrimSpace(note)})
	}
	extraction.Text = strings.TrimSpace(strings.Join(parts, "\n\n---\n\n"))
	extraction.Metadata["slide_count"] = len(slides)
	extraction.Metadata["notes_count"] = len(notes)
	if strings.TrimSpace(extraction.Text) == "" {
		extraction.Warnings = appendIfMissing(extraction.Warnings, "pptx_text_extraction_empty")
	}
	return extraction
}

func extractRTFDocument(ctx context.Context, sourceName string, raw []byte) Extraction {
	extraction := Extraction{MediaType: "application/rtf",
		AppHint:  deskmanifest.DocumentCustodianName(),
		Adapter:  "rtf_pandoc_markdown",
		Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	text, warnings := runDocumentToolOnTempFile(ctx, "pandoc", []string{"-f", "rtf", "-t", "markdown"}, ".rtf", raw, nil)
	extraction.Warnings = append(extraction.Warnings, warnings...)
	if strings.TrimSpace(text) == "" {
		extraction.Adapter = "rtf_plain_text_projection"
		extraction.Warnings = appendIfMissing(extraction.Warnings, "rtf_pandoc_unavailable_or_empty")
		text = extractRTFPlainText(raw)
	}
	extraction.Text = strings.TrimSpace(text)
	extraction.Selectors = markdownStructureSelectors(extraction.Text)
	if strings.TrimSpace(extraction.Text) == "" {
		extraction.Warnings = appendIfMissing(extraction.Warnings, "rtf_text_extraction_empty")
	}
	return extraction
}

func extractODTDocument(ctx context.Context, sourceName string, raw []byte) Extraction {
	extraction := Extraction{MediaType: "application/vnd.oasis.opendocument.text",
		AppHint:  deskmanifest.DocumentCustodianName(),
		Adapter:  "odt_pandoc_markdown",
		Metadata: map[string]any{"source_name": strings.TrimSpace(sourceName)}}
	text, warnings := runDocumentToolOnTempFile(ctx, "pandoc", []string{"-f", "odt", "-t", "markdown"}, ".odt", raw, nil)
	extraction.Warnings = append(extraction.Warnings, warnings...)
	if strings.TrimSpace(text) == "" {
		extraction.Adapter = "odt_content_xml_projection"
		extraction.Warnings = appendIfMissing(extraction.Warnings, "odt_pandoc_unavailable_or_empty")
		text = extractODTTextFromZip(raw)
	}
	extraction.Text = strings.TrimSpace(text)
	extraction.Selectors = markdownStructureSelectors(extraction.Text)
	if strings.TrimSpace(extraction.Text) == "" {
		extraction.Warnings = appendIfMissing(extraction.Warnings, "odt_text_extraction_empty")
	}
	return extraction
}

func isRTFLetter(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
func isRTFDigit(b byte) bool  { return b >= '0' && b <= '9' }

// extractRTFPlainText projects RTF to plain words when pandoc is absent: destination groups go, control words give way to their text or spacing, and escaped characters decode.
func extractRTFPlainText(raw []byte) string {
	s := stripRTFDestinations(string(raw))
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c == '{' || c == '}' {
			i++
			continue
		}
		if c == '\\' {
			if i+1 >= len(s) {
				i++
				continue
			}
			n := s[i+1]
			if n == '\'' && i+3 < len(s) {
				if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
					b.WriteRune(rune(v))
					i += 4
					continue
				}
				i += 2
				continue
			}
			switch n {
			case '\\', '{', '}':
				b.WriteByte(n)
				i += 2
				continue
			case '~':
				b.WriteByte(' ')
				i += 2
				continue
			case '-', '_', '\n', '\r':
				i += 2
				if n == '\r' && i < len(s) && s[i] == '\n' {
					i++
				}
				continue
			}
			if !isRTFLetter(n) {
				i += 2
				continue
			}
			j := i + 1
			for j < len(s) && isRTFLetter(s[j]) {
				j++
			}
			word := s[i+1 : j]
			num := 0
			hasNum := false
			if j < len(s) && (s[j] == '-' || isRTFDigit(s[j])) {
				start := j
				if s[j] == '-' {
					j++
				}
				for j < len(s) && isRTFDigit(s[j]) {
					j++
				}
				if v, err := strconv.Atoi(s[start:j]); err == nil {
					num, hasNum = v, true
				}
			}
			if j < len(s) && s[j] == ' ' {
				j++
			}
			switch word {
			case "u":
				if hasNum {
					u := num
					if u < 0 {
						u += 65536
					}
					b.WriteRune(rune(u))
				}
				if j < len(s) && s[j] != '\\' && s[j] != '{' && s[j] != '}' {
					j++ // the substitute character RTF writes after \uN
				}
			case "par", "sect", "page":
				b.WriteString("\n\n")
			case "line":
				b.WriteString("\n")
			case "tab":
				b.WriteByte('\t')
			case "emdash":
				b.WriteRune('—')
			case "endash":
				b.WriteRune('–')
			case "lquote":
				b.WriteRune('‘')
			case "rquote":
				b.WriteRune('’')
			case "ldblquote":
				b.WriteRune('“')
			case "rdblquote":
				b.WriteRune('”')
			case "bullet":
				b.WriteRune('•')
			}
			i = j
			continue
		}
		if c == '\r' || c == '\n' || c == '\t' {
			b.WriteByte(' ')
			i++
			continue
		}
		if c >= 0x80 {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size <= 1 {
				b.WriteRune(rune(c))
				i++
			} else {
				b.WriteRune(r)
				i += size
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	lines := strings.Split(b.String(), "\n")
	var out []string
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" || (len(out) > 0 && out[len(out)-1] != "") {
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func stripRTFDestinations(s string) string {
	prefixes := []string{`\fonttbl`, `\colortbl`, `\stylesheet`, `\info`, `\pict`, `\header`, `\footer`, `\headerl`, `\headerr`, `\footerl`, `\footerr`, `\footnote`, `\field`, `\*\`}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '{' {
			b.WriteByte(s[i])
			i++
			continue
		}
		j := i + 1
		skip := false
		for _, p := range prefixes {
			if strings.HasPrefix(s[j:], p) {
				skip = true
				break
			}
		}
		if !skip {
			b.WriteByte(s[i])
			i++
			continue
		}
		depth := 1
		for j < len(s) && depth > 0 {
			if s[j] == '\\' && j+1 < len(s) {
				j += 2
				continue
			}
			if s[j] == '{' {
				depth++
			} else if s[j] == '}' {
				depth--
			}
			j++
		}
		i = j
	}
	return b.String()
}

func extractODTTextFromZip(raw []byte) string {
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return ""
	}
	var content []byte
	for _, file := range reader.File {
		if file.Name != "content.xml" {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return ""
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxImportedContentBytes))
		_ = rc.Close()
		if err != nil {
			return ""
		}
		content = data
		break
	}
	if len(content) == 0 {
		return ""
	}
	text := string(content)
	paragraphRE := regexp.MustCompile(`(?is)<text:p(?:\s+[^>]*)?>(.*?)</text:p>`)
	tagRE := regexp.MustCompile(`(?s)<[^>]+>`)
	breaks := strings.NewReplacer("<text:tab/>", "\t", "<text:line-break/>", "\n")
	var parts []string
	for _, match := range paragraphRE.FindAllStringSubmatch(text, -1) {
		inner := tagRE.ReplaceAllString(breaks.Replace(match[1]), "")
		if inner = strings.TrimSpace(htmlEntityText(inner)); inner != "" {
			parts = append(parts, inner)
		}
	}
	if len(parts) == 0 {
		plain := tagRE.ReplaceAllString(text, " ")
		return strings.TrimSpace(strings.Join(strings.Fields(htmlEntityText(plain)), " "))
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// runDocumentToolOnTempFile runs a document tool on raw bytes, sandboxed
// as CHOIR_DOCUMENT_TOOL_SANDBOX says (SDC SEC-15, internal/doctool).
func runDocumentToolOnTempFile(ctx context.Context, tool string, prefixArgs []string, ext string, raw []byte, suffixArgs []string) (string, []string) {
	return doctool.RunOnTempFile(ctx, tool, prefixArgs, ext, raw, suffixArgs)
}

func extractDOCXTextFromOOXML(raw []byte) string {
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return ""
	}
	var documentXML []byte
	for _, file := range reader.File {
		if file.Name != "word/document.xml" {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return ""
		}
		documentXML, err = io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return ""
		}
		break
	}
	if len(documentXML) == 0 {
		return ""
	}
	return strings.TrimSpace(DOCXDocumentXMLToMarkdown(documentXML))
}

func extractEPUBTextFromZip(raw []byte) string {
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return ""
	}
	var names []string
	files := map[string]*zip.File{}
	for _, file := range reader.File {
		lower := strings.ToLower(file.Name)
		if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".xhtml") || strings.HasSuffix(lower, ".htm") {
			names = append(names, file.Name)
			files[file.Name] = file
		}
	}
	sort.Strings(names)
	var parts []string
	for _, name := range names {
		rc, err := files[name].Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxImportedContentBytes))
		_ = rc.Close()
		if err != nil {
			continue
		}
		_, text := extractReadableHTML(data)
		if strings.TrimSpace(text) != "" {
			parts = append(parts, strings.TrimSpace(text))
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

func extractPPTXSlidesFromOOXML(raw []byte) ([]string, []string, []string) {
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, []string{"pptx_zip_open_failed"}
	}
	type part struct {
		index int
		text  string
	}
	var slides []part
	var notes []part
	for _, file := range reader.File {
		name := strings.ToLower(file.Name)
		if !strings.HasSuffix(name, ".xml") {
			continue
		}
		isSlide := strings.HasPrefix(name, "ppt/slides/slide")
		isNotes := strings.HasPrefix(name, "ppt/notesSlides/notesslide")
		if !isSlide && !isNotes {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			continue
		}
		text := strings.TrimSpace(ooxmlTextRunsToText(data))
		idx := trailingNumber(name)
		if isNotes {
			notes = append(notes, part{index: idx, text: text})
		} else {
			slides = append(slides, part{index: idx, text: text})
		}
	}
	sort.Slice(slides, func(i, j int) bool { return slides[i].index < slides[j].index })
	sort.Slice(notes, func(i, j int) bool { return notes[i].index < notes[j].index })
	slideText := make([]string, len(slides))
	for i, slide := range slides {
		slideText[i] = slide.text
	}
	noteText := make([]string, len(notes))
	for i, note := range notes {
		noteText[i] = note.text
	}
	return slideText, noteText, nil
}

func ooxmlTextRunsToText(data []byte) string {
	text := string(data)
	textRE := regexp.MustCompile(`(?is)<a:t(?:\s+[^>]*)?>(.*?)</a:t>`)
	var parts []string
	for _, match := range textRE.FindAllStringSubmatch(text, -1) {
		if s := strings.TrimSpace(htmlEntityText(match[1])); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		wTextRE := regexp.MustCompile(`(?is)<w:t(?:\s+[^>]*)?>(.*?)</w:t>`)
		for _, match := range wTextRE.FindAllStringSubmatch(text, -1) {
			if s := strings.TrimSpace(htmlEntityText(match[1])); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func trailingNumber(value string) int {
	re := regexp.MustCompile(`(\d+)\D*$`)
	match := re.FindStringSubmatch(value)
	if len(match) != 2 {
		return 0
	}
	n, _ := strconv.Atoi(match[1])
	return n
}

func pdfPageSelectors(text string) []Selector {
	if strings.Contains(text, "\f") {
		pages := strings.Split(text, "\f")
		selectors := make([]Selector, 0, len(pages))
		offset := 0
		for i, page := range pages {
			page = strings.TrimSpace(page)
			if page == "" {
				offset += len(pages[i]) + 1
				continue
			}
			selectors = append(selectors, Selector{ID: fmt.Sprintf("page-%d", i+1),
				Kind:      "page",
				Label:     fmt.Sprintf("Page %d", i+1),
				Text:      page,
				StartChar: offset,
				EndChar:   offset + len(pages[i])})
			offset += len(pages[i]) + 1
		}
		return selectors
	}
	return chunkContentSelectors(text, "page", 12000)
}

func markdownStructureSelectors(text string) []Selector {
	var selectors []Selector
	headingRE := regexp.MustCompile(`(?m)^(#{1,6})\s+(.+)$`)
	matches := headingRE.FindAllStringSubmatchIndex(text, -1)
	for i, match := range matches {
		start := match[0]
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		label := strings.TrimSpace(text[match[4]:match[5]])
		selectors = append(selectors, Selector{ID: fmt.Sprintf("section-%d", i+1),
			Kind:      "section",
			Label:     label,
			Text:      strings.TrimSpace(text[start:end]),
			StartChar: start,
			EndChar:   end})
	}
	if len(selectors) == 0 {
		return chunkContentSelectors(text, "chunk", 12000)
	}
	return selectors
}

func chunkContentSelectors(text, kind string, chunkSize int) []Selector {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if chunkSize <= 0 {
		chunkSize = 12000
	}
	var selectors []Selector
	for start, idx := 0, 1; start < len(text); idx++ {
		end := start + chunkSize
		if end > len(text) {
			end = len(text)
		}
		selectors = append(selectors, Selector{ID: fmt.Sprintf("%s-%d", kind, idx),
			Kind:      kind,
			Label:     fmt.Sprintf("%s %d", strings.Title(kind), idx),
			Text:      strings.TrimSpace(text[start:end]),
			StartChar: start,
			EndChar:   end})
		start = end
	}
	return selectors
}

func parsePDFInfo(raw string) map[string]any {
	out := map[string]any{}
	for _, line := range strings.Split(raw, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(strings.ToLower(strings.ReplaceAll(key, " ", "_")))
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		if n, err := strconv.Atoi(value); err == nil {
			out[key] = n
		} else {
			out[key] = value
		}
	}
	return out
}

func SelectorsFromMetadata(metadata json.RawMessage) []Selector {
	var envelope map[string]any
	if len(metadata) == 0 || json.Unmarshal(metadata, &envelope) != nil {
		return nil
	}
	raw, ok := envelope["selectors"]
	if !ok {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var selectors []Selector
	if err := json.Unmarshal(data, &selectors); err != nil {
		return nil
	}
	return selectors
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			return s
		}
	}
	return ""
}
