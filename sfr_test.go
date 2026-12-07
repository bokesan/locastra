package main

import (
	"encoding/binary"
	"image"
	"math"
	"testing"
)

// edgeMTF is the MTF of the synthetic edges: a Gaussian PSF with standard
// deviation sigma (px) times the 1-px box aperture of the pixels.
func edgeMTF(sigma, f float64) float64 {
	return math.Exp(-2*math.Pi*math.Pi*sigma*sigma*f*f) * math.Abs(sinc(math.Pi*f))
}

// edgeMTFFreq returns the frequency (cy/px) at which edgeMTF falls to
// target, by bisection (edgeMTF decreases monotonically below 1 cy/px).
func edgeMTFFreq(sigma, target float64) float64 {
	lo, hi := 0.0, 1.0
	for i := 0; i < 60; i++ {
		m := (lo + hi) / 2
		if edgeMTF(sigma, m) > target {
			lo = m
		} else {
			hi = m
		}
	}
	return lo
}

// renderEdge renders the edge y = m*x + c, dark above and bright below,
// blurred by a Gaussian PSF with standard deviation sigma and integrated
// over the area of each pixel. The integral is exact across the edge (in
// y) and uses 32 samples along it (in x).
func renderEdge(w, h int, m, c, sigma, dark, bright float64) *image.Gray16 {
	g := image.NewGray16(image.Rect(0, 0, w, h))
	cdf := func(u float64) float64 { return 0.5 * math.Erfc(-u/math.Sqrt2) }
	// Antiderivative of the normal CDF.
	cdfInt := func(u float64) float64 { return u*cdf(u) + math.Exp(-u*u/2)/math.Sqrt(2*math.Pi) }
	cosTheta := 1 / math.Sqrt(1+m*m)
	const samples = 32
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			acc := 0.0
			for s := 0; s < samples; s++ {
				px := float64(x) - 0.5 + (float64(s)+0.5)/samples
				u0 := (float64(y) - 0.5 - (m*px + c)) * cosTheta / sigma
				u1 := (float64(y) + 0.5 - (m*px + c)) * cosTheta / sigma
				acc += (cdfInt(u1) - cdfInt(u0)) / (u1 - u0)
			}
			v := dark + (bright-dark)*acc/samples
			binary.BigEndian.PutUint16(g.Pix[g.PixOffset(x, y):], uint16(math.Round(v)))
		}
	}
	return g
}

// TestSFRAccuracy checks MTF50 and MTF20 measured on noise-free synthetic
// edges against the known MTF, from sharp (MTF50 0.44 cy/px) to very
// blurry (MTF50 0.037 cy/px) edges. Depending on the edge angle, the
// distribution of edge distances over the oversampling bins makes the
// results scatter by up to about +-0.5%; a systematic bias such as that of
// a Hamming window (+6% MTF50 at sigma 5) exceeds the tolerance.
func TestSFRAccuracy(t *testing.T) {
	const maxErr = 1.0 // percent
	for _, sigma := range []float64{0.3, 0.8, 1.8, 5} {
		want50, want20 := edgeMTFFreq(sigma, 0.5), edgeMTFFreq(sigma, 0.2)
		for i, angle := range []float64{4, 6.5} {
			m := math.Tan(angle * math.Pi / 180)
			c := 100 + 0.37*float64(i)
			img := renderEdge(300, 200, m, c, sigma, 1000, 9000)
			r := computeISO12233SFR(img, [2]float64{50, m*50 + c}, [2]float64{250, m*250 + c}, 32, 8, nil, nil)
			if r == nil {
				t.Errorf("sigma %g, angle %g: no SFR", sigma, angle)
				continue
			}
			for _, chk := range []struct {
				name      string
				got, want float64
			}{{"MTF50", r.mtf50, want50}, {"MTF20", r.mtf20, want20}} {
				if e := (chk.got - chk.want) / chk.want * 100; math.Abs(e) > maxErr {
					t.Errorf("sigma %g, angle %g: %s = %.5f, want %.5f (error %+.2f%%)",
						sigma, angle, chk.name, chk.got, chk.want, e)
				}
			}
		}
	}
}
