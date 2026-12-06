package main

// grayImage is a row-major 16-bit image (raw sensor values). Pixels are
// read as float32, which represents every 16-bit value exactly, so the
// analysis sees the same values as the float32 array of sfr_falloff.py.
type grayImage struct {
	w, h int
	pix  []uint16
}

func (g *grayImage) at(x, y int) float32 { return float32(g.pix[y*g.w+x]) }
