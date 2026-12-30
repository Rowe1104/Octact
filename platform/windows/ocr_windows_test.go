package main

import (
	"image"
	"testing"
)

func TestOCRBoxRotation(t *testing.T) {
	frame := image.Rect(0, 0, 100, 60)
	if b := ocrBox([4]float32{20.5, 10.25, 10, 8}, frame, 0); b != image.Rect(20, 10, 31, 19) {
		t.Fatal(b)
	}
	if b := ocrBox([4]float32{60, 20, 10, 10}, frame, 90); b != image.Rect(50, 40, 60, 50) {
		t.Fatal(b)
	}
	if b := ocrBox([4]float32{-1, 10, 8, 12}, frame, 0); b != image.Rect(0, 10, 7, 22) {
		t.Fatal(b)
	}
}
