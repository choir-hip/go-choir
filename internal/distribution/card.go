package distribution

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"strings"
	"unicode"
)

const (
	// CardSize is the only card size: 1080x1080 square PNG.
	CardSize = 1080
)

// CardInput is the deterministic input of the square card/audiogram renderer.
// ImageData is the decoded Seam 2 square image bytes (PNG or JPEG); empty
// draws the text-only card. Waveform bars are 0..1; when HasAudio is true and
// Waveform is empty a deterministic envelope placeholder is drawn from
// AudioKey so every audiogram still reads as audio.
type CardInput struct {
	Title       string
	Excerpt     string
	Attribution string
	Wordmark    string
	ImageData   []byte
	Waveform    []float64
	HasAudio    bool
	AudioKey    string
}

// cardGlyphs is a 5x7 block font. Each uint8 row uses the low 5 bits.
var cardGlyphs = map[rune][7]uint8{
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11}, 'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E}, 'D': {0x1E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1E},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F}, 'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F}, 'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E}, 'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11}, 'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11}, 'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E}, 'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D}, 'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E}, 'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E}, 'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11}, 'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04}, 'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E}, '1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F}, '3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02}, '5': {0x1F, 0x10, 0x10, 0x1E, 0x01, 0x01, 0x1E},
	'6': {0x0E, 0x10, 0x10, 0x1E, 0x11, 0x11, 0x0E}, '7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E}, '9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x01, 0x0E},
	' ': {0, 0, 0, 0, 0, 0, 0}, '.': {0, 0, 0, 0, 0, 0x06, 0x06}, ',': {0, 0, 0, 0, 0x06, 0x04, 0x08},
	':': {0, 0x06, 0x06, 0, 0x06, 0x06, 0}, '-': {0, 0, 0, 0x1F, 0, 0, 0},
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0, 0x04}, '?': {0x0E, 0x11, 0x01, 0x02, 0x04, 0, 0x04},
	'\'': {0x04, 0x04, 0, 0, 0, 0, 0}, '"': {0x0A, 0x0A, 0, 0, 0, 0, 0},
	'(': {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02}, ')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'/': {0x01, 0x02, 0x02, 0x04, 0x08, 0x08, 0x10}, '&': {0x0C, 0x12, 0x14, 0x08, 0x15, 0x12, 0x0D},
	'+': {0, 0x04, 0x04, 0x1F, 0x04, 0x04, 0}, '%': {0x19, 0x19, 0x02, 0x04, 0x08, 0x13, 0x13},
	'#': {0x0A, 0x0A, 0x1F, 0x0A, 0x1F, 0x0A, 0x0A}, '=': {0, 0, 0x1F, 0, 0x1F, 0, 0},
	'_': {0, 0, 0, 0, 0, 0, 0x1F}, '>': {0x10, 0x08, 0x04, 0x02, 0x04, 0x08, 0x10},
	'<': {0x01, 0x02, 0x04, 0x08, 0x04, 0x02, 0x01}, '*': {0, 0x04, 0x15, 0x0E, 0x15, 0x04, 0},
	'@': {0x0E, 0x11, 0x17, 0x15, 0x17, 0x10, 0x0E}, '[': {0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E},
	']': {0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E}, ';': {0, 0x06, 0x06, 0, 0x06, 0x04, 0x08},
	'…': {0, 0, 0, 0, 0, 0, 0x15},
}

func cardText(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteRune(' ')
			continue
		}
		if _, ok := cardGlyphs[r]; ok {
			b.WriteRune(r)
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteRune(' ')
			continue
		}
		b.WriteRune('?')
	}
	return b.String()
}

func drawText(img *image.RGBA, x, y, scale int, text string, c color.RGBA) int {
	cursor := x
	lineHeight := 8 * scale
	for _, r := range text {
		if r == '\n' {
			x = cursor
			y += lineHeight
			cursor = x
			continue
		}
		glyph, ok := cardGlyphs[r]
		if !ok {
			glyph = cardGlyphs['?']
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for col := 0; col < 5; col++ {
				if bits&(1<<(4-col)) == 0 {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						px, py := cursor+col*scale+dx, y+row*scale+dy
						if px >= 0 && py >= 0 && px < img.Bounds().Dx() && py < img.Bounds().Dy() {
							img.SetRGBA(px, py, c)
						}
					}
				}
			}
		}
		cursor += 6 * scale
	}
	return y + lineHeight
}

func wrapCardText(text string, maxChars int) []string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	cur := ""
	for _, w := range words {
		if len([]rune(w)) > maxChars {
			w = string([]rune(w)[:maxChars])
		}
		cand := w
		if cur != "" {
			cand = cur + " " + w
		}
		if len([]rune(cand)) > maxChars {
			lines = append(lines, cur)
			cur = w
			continue
		}
		cur = cand
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func drawLine(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if x >= 0 && y >= 0 && x < img.Bounds().Dx() && y < img.Bounds().Dy() {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func blendRect(img *image.RGBA, r image.Rectangle, c color.RGBA, alpha uint8) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
				continue
			}
			old := img.RGBAAt(x, y)
			// out = src*alpha + dst*(1-alpha)
			a := uint32(alpha)
			inv := 255 - a
			out := color.RGBA{
				R: uint8((uint32(c.R)*a + uint32(old.R)*inv) / 255),
				G: uint8((uint32(c.G)*a + uint32(old.G)*inv) / 255),
				B: uint8((uint32(c.B)*a + uint32(old.B)*inv) / 255),
				A: 255,
			}
			img.SetRGBA(x, y, out)
		}
	}
}

func coverImage(dst *image.RGBA, src image.Image) {
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return
	}
	side := min(b.Dx(), b.Dy())
	left := b.Min.X + (b.Dx()-side)/2
	top := b.Min.Y + (b.Dy()-side)/2
	// Scale the center square to fill the 1080x1080 card (nearest neighbor is
	// deterministic and avoids any dependency beyond the standard library).
	w := dst.Bounds().Dx()
	h := dst.Bounds().Dy()
	for y := 0; y < h; y++ {
		sy := top + y*side/h
		for x := 0; x < w; x++ {
			sx := left + x*side/w
			r, g, bl, a := src.At(sx, sy).RGBA()
			if a == 0 {
				continue
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8((r * 0xffff / a) >> 8), G: uint8((g * 0xffff / a) >> 8), B: uint8((bl * 0xffff / a) >> 8), A: 255,
			})
		}
	}
}

// RenderCard produces a deterministic 1080x1080 PNG card/audiogram frame from
// the Seam 2 image, title, excerpt, optional waveform bars and Choir
// wordmark. It uses only the Go standard library (no cgo).
func RenderCard(in CardInput) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, CardSize, CardSize))
	// Base background: deep navy.
	bg := color.RGBA{0x0B, 0x14, 0x22, 0xFF}
	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)

	hasImage := false
	if len(in.ImageData) > 0 {
		decoded, _, err := image.Decode(bytes.NewReader(in.ImageData))
		if err != nil {
			return nil, errors.New("card image cannot be decoded")
		}
		coverImage(img, decoded)
		hasImage = true
	}
	if !hasImage {
		// Deterministic geometric motif: teal band, crimson arc blocks.
		teal := color.RGBA{0x1F, 0x6F, 0x7A, 0xFF}
		crimson := color.RGBA{0xC8, 0x44, 0x4F, 0xFF}
		draw.Draw(img, image.Rect(0, 0, CardSize, 380), &image.Uniform{teal}, image.Point{}, draw.Src)
		for i := 0; i < 6; i++ {
			x := 120 + i*150
			draw.Draw(img, image.Rect(x, 180-i*18, x+70, 180-i*18+35), &image.Uniform{crimson}, image.Point{}, draw.Src)
		}
	}
	// Dark scrim over the lower half for legible text.
	blendRect(img, image.Rect(0, 500, CardSize, CardSize), color.RGBA{0x07, 0x0E, 0x18, 0xFF}, 232)
	// Accent rule.
	draw.Draw(img, image.Rect(0, 0, CardSize, 12), &image.Uniform{color.RGBA{0xC8, 0x44, 0x4F, 0xFF}}, image.Point{}, draw.Src)

	// Wordmark top-left.
	wordmark := in.Wordmark
	if strings.TrimSpace(wordmark) == "" {
		wordmark = "CHOIR"
	}
	draw.Draw(img, image.Rect(64, 64, 88, 88), &image.Uniform{color.RGBA{0xC8, 0x44, 0x4F, 0xFF}}, image.Point{}, draw.Src)
	drawText(img, 104, 62, 3, cardText(wordmark), color.RGBA{0xF4, 0xF1, 0xEA, 0xFF})

	// Title.
	titleLines := wrapCardText(cardText(in.Title), 34)
	if len(titleLines) > 3 {
		titleLines = titleLines[:3]
	}
	y := 584
	titleColor := color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}
	for _, line := range titleLines {
		drawText(img, 64, y, 4, line, titleColor)
		y += 44
	}

	// Excerpt.
	excerptLines := wrapCardText(cardText(in.Excerpt), 76)
	maxExcerpt := 4
	if len(titleLines) <= 1 {
		maxExcerpt = 5
	}
	if len(excerptLines) > maxExcerpt {
		excerptLines = excerptLines[:maxExcerpt]
	}
	y += 16
	excerptColor := color.RGBA{0xD9, 0xE2, 0xEA, 0xFF}
	for _, line := range excerptLines {
		drawText(img, 64, y, 2, line, excerptColor)
		y += 24
	}

	// Waveform bars near the bottom when audio exists.
	waveTop := 944
	waveHeight := 44
	if in.HasAudio || len(in.Waveform) > 0 {
		bars := in.Waveform
		if len(bars) == 0 {
			sum := sha256.Sum256([]byte("choir-card-audio:" + in.AudioKey))
			hexDigest := hex.EncodeToString(sum[:])
			bars = make([]float64, 48)
			for i := range bars {
				b := hexDigest[i%len(hexDigest)]
				bars[i] = 0.15 + float64(int(b)%75)/100.0
			}
		}
		if len(bars) > 64 {
			bars = bars[:64]
		}
		barW := 12
		gap := 6
		total := len(bars)*barW + (len(bars)-1)*gap
		x0 := (CardSize - total) / 2
		waveColor := color.RGBA{0x7F, 0xD8, 0xD0, 0xFF}
		for i, v := range bars {
			if v < 0 {
				v = 0
			}
			if v > 1 {
				v = 1
			}
			h := int(v*float64(waveHeight)) + 4
			x := x0 + i*(barW+gap)
			draw.Draw(img, image.Rect(x, waveTop+waveHeight-h, x+barW, waveTop+waveHeight), &image.Uniform{waveColor}, image.Point{}, draw.Src)
		}
	}

	// Attribution and wordmark footer.
	attribution := strings.TrimSpace(in.Attribution)
	if attribution != "" {
		lines := wrapCardText(cardText(attribution), 86)
		line := ""
		if len(lines) > 0 {
			line = lines[len(lines)-1]
		}
		drawText(img, 64, 1010, 2, line, color.RGBA{0xB8, 0xC4, 0xCF, 0xFF})
	}
	wordmarkBottom := cardText(wordmark) + " . CHOIR.NEWS"
	drawText(img, 64, 1040, 2, wordmarkBottom, color.RGBA{0xE8, 0xB4, 0x5A, 0xFF})

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// CardInputForDraft derives the deterministic renderer input for one card
// cut.
func CardInputForDraft(d DistributionDraft, cut DistributionCut, imageData []byte) CardInput {
	in := CardInput{
		Title:     cut.Headline,
		Excerpt:   cut.BodyText,
		ImageData: imageData,
	}
	if in.Title == "" {
		in.Title = d.Source.Title
	}
	if in.Excerpt == "" {
		in.Excerpt = d.Source.Excerpt
	}
	img := cut.Image
	if img == nil {
		img = d.Source.Image
	}
	if img != nil && img.ImageProvenance != nil {
		in.Attribution = img.ImageProvenance.Attribution
		if img.ImageProvenance.AI && img.ImageProvenance.Disclosure != "" {
			in.Attribution = strings.TrimSpace(in.Attribution + " - " + img.ImageProvenance.Disclosure)
		}
	}
	if cut.AudioClip != nil {
		in.HasAudio = true
		in.Waveform = cut.AudioClip.Waveform
		in.AudioKey = d.DraftID + "/" + cut.CutID + "/" + cut.AudioClip.URL
	} else if d.Source.Audio != nil {
		in.HasAudio = true
		in.AudioKey = d.DraftID + "/" + d.Source.Audio.URL
	}
	return in
}
