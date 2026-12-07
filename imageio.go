package main

import (
	"encoding/binary"
	"image"
)

// Images are *image.Gray16 holding the raw 16-bit sensor values. Its Pix
// layout (big-endian, rows without padding) matches binary 16-bit PGM, so
// dcraw's output is read in a single pass. The helpers below read Pix
// directly; image.Gray16's At/Gray16At methods are much slower in loops.

// gray16 returns the value of the pixel at (x, y).
func gray16(img *image.Gray16, x, y int) uint16 {
	return binary.BigEndian.Uint16(img.Pix[img.PixOffset(x, y):])
}

// grayAt returns the pixel value as float32, which represents every 16-bit
// value exactly, so the analysis sees the same values as the float32 array
// of sfr_falloff.py.
func grayAt(img *image.Gray16, x, y int) float32 {
	return float32(gray16(img, x, y))
}
