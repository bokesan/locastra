package main

// grayImage is a row-major float32 image, the equivalent of the numpy array
// returned by load_grayscale_array in sfr_falloff.py.
type grayImage struct {
	w, h int
	pix  []float32
}

func (g *grayImage) at(x, y int) float32 { return g.pix[y*g.w+x] }
