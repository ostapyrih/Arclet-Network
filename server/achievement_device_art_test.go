package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestDeviceAwardArtDimensionsAndPacking(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if x < 32 {
				img.SetNRGBA(x, y, color.NRGBA{255, 0, 77, 255})
			}
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	mono, colour, err := makeAwardDeviceArt(raw.Bytes())
	if err != nil || len(mono) != 32 || len(colour) != 512 {
		t.Fatal(len(mono), len(colour), err)
	}
	// Opaque left half (base palette index 8), transparent right half.
	for i, b := range mono {
		if i%2 == 0 && b != 255 || i%2 == 1 && b != 0 {
			t.Fatal(i, b)
		}
	}
	for i, b := range colour {
		if i%16 < 8 && b != 0x88 || i%16 >= 8 && b != 0 {
			t.Fatal(i, b)
		}
	}
	if _, _, err = makeAwardDeviceArt([]byte("not an image")); err == nil {
		t.Fatal("invalid image accepted")
	}
}
