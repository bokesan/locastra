package main

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"os"

	"golang.org/x/image/tiff"
)

// grayImage is a row-major float32 image, the equivalent of the numpy array
// returned by load_grayscale_array.
type grayImage struct {
	w, h int
	pix  []float32
}

func (g *grayImage) at(x, y int) float32 { return g.pix[y*g.w+x] }

// loadGrayscale loads a TIFF or netpbm image as float32 grayscale. Color images are
// converted with Pillow's "L" conversion (ITU-R 601-2 luma, fixed point).
func loadGrayscale(path string) (*grayImage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 1<<20)
	// Like Image.open, pick the decoder from the file contents.
	prefix, _ := br.Peek(4)
	if isPNM(prefix) {
		return loadPNM(br)
	}
	if !bytes.HasPrefix(prefix, []byte("II*\x00")) && !bytes.HasPrefix(prefix, []byte("MM\x00*")) {
		return nil, fmt.Errorf("cannot identify image file '%s'", path)
	}
	img, err := tiff.Decode(br)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	g := &grayImage{w: b.Dx(), h: b.Dy(), pix: make([]float32, b.Dx()*b.Dy())}
	luma := func(r, gg, bb uint32) float32 {
		return float32((r*19595 + gg*38470 + bb*7471 + 0x8000) >> 16)
	}
	switch im := img.(type) {
	case *image.Gray:
		for y := 0; y < g.h; y++ {
			row := im.Pix[y*im.Stride : y*im.Stride+g.w]
			for x, v := range row {
				g.pix[y*g.w+x] = float32(v)
			}
		}
	case *image.Gray16:
		for y := 0; y < g.h; y++ {
			for x := 0; x < g.w; x++ {
				g.pix[y*g.w+x] = float32(im.Gray16At(b.Min.X+x, b.Min.Y+y).Y)
			}
		}
	case *image.Paletted:
		// Pillow keeps mode "P"; numpy then sees the palette indices.
		for y := 0; y < g.h; y++ {
			for x := 0; x < g.w; x++ {
				g.pix[y*g.w+x] = float32(im.ColorIndexAt(b.Min.X+x, b.Min.Y+y))
			}
		}
	case *image.RGBA, *image.NRGBA:
		var pix []uint8
		var stride int
		if p, ok := im.(*image.RGBA); ok {
			pix, stride = p.Pix, p.Stride
		} else {
			p := im.(*image.NRGBA)
			pix, stride = p.Pix, p.Stride
		}
		for y := 0; y < g.h; y++ {
			for x := 0; x < g.w; x++ {
				o := y*stride + 4*x
				g.pix[y*g.w+x] = luma(uint32(pix[o]), uint32(pix[o+1]), uint32(pix[o+2]))
			}
		}
	default:
		// Fallback for other layouts (e.g. 16-bit RGB): reduce to 8 bits and
		// apply the same luma conversion.
		for y := 0; y < g.h; y++ {
			for x := 0; x < g.w; x++ {
				r, gg, bb, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				g.pix[y*g.w+x] = luma(r>>8, gg>>8, bb>>8)
			}
		}
	}
	if g.w == 0 || g.h == 0 {
		return nil, fmt.Errorf("empty image")
	}
	return g, nil
}
