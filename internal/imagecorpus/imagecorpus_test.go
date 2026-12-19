package imagecorpus

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/imageblob"
)

func TestRightsFailClosed(t *testing.T) {
	for _, p := range []Rights{
		{}, {Kind: "unknown", Attribution: "credit"}, {Kind: "cc0", Attribution: " "},
		{Kind: "cc-by", Attribution: "credit"}, {Kind: "source-licensed", Attribution: "credit"},
		{Kind: "generated", Attribution: "credit", AI: true, Disclosure: Disclosure, Provider: "test", Model: "test"},
	} {
		if p.Validate() == nil {
			t.Errorf("admitted incomplete rights: %+v", p)
		}
	}
	if err := (Rights{Kind: "cc0", Attribution: "Public domain"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestVariantsCenterCropAndDedup(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			c := color.RGBA{R: 255, A: 255}
			if x >= 25 && x < 75 {
				c = color.RGBA{G: 255, A: 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, src); err != nil {
		t.Fatal(err)
	}
	cas := imageblob.New(t.TempDir())
	a, err := Store(cas, data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Store(cas, data.Bytes())
	if err != nil || a.Digest != b.Digest {
		t.Fatalf("dedup: %v %+v", err, b)
	}
	for name, size := range map[string]image.Point{"thumb": {X: 256, Y: 256}, "web": {X: 100, Y: 50}, "square": {X: 1024, Y: 1024}} {
		v := a.Variants[name]
		body, _, err := cas.Get("artifact:sha256:" + v.Digest)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := image.Decode(bytes.NewReader(body))
		if err != nil || got.Bounds().Size() != size {
			t.Fatalf("%s dimensions: %v %v", name, v, err)
		}
		r, g, _, _ := got.At(0, size.Y/2).RGBA()
		if (name == "web" && r < g) || (name != "web" && g < r) {
			t.Fatalf("%s did not preserve the expected edge color", name)
		}
	}
}
