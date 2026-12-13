package main

import (
	"encoding/binary"
	"image"
	"math"
	"math/rand/v2"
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
			r := computeISO12233SFR(img, [2]float64{50, m*50 + c}, [2]float64{250, m*250 + c}, 32, 8, nil, nil, 0)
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

// TestSFRNoisyBlurryEdge checks MTF50 of a blurry edge with noise, sampled
// on one CFA color (every other pixel in both directions). The bins of its
// LSF are noisy enough that the highest one is often far from the edge;
// centering the LSF on that bin used to cut it apart and produce outliers
// of several times the true MTF50 or a fraction of it.
func TestSFRNoisyBlurryEdge(t *testing.T) {
	const sigma, noise, maxErr = 5.0, 150.0, 5.0 // px, counts, percent
	want := edgeMTFFreq(sigma, 0.5)
	rng := rand.New(rand.NewPCG(1, 2))
	include := func(x, y int) bool { return x%2 == 0 && y%2 == 0 }
	worst := 0.0
	for i := 0; i < 15; i++ {
		m := math.Tan((5 + 0.25*float64(i)) * math.Pi / 180)
		c := 100 + 0.37*float64(i)
		img := renderEdge(300, 200, m, c, sigma, 4000, 7500)
		for j := 0; j+1 < len(img.Pix); j += 2 {
			v := float64(binary.BigEndian.Uint16(img.Pix[j:])) + rng.NormFloat64()*noise
			binary.BigEndian.PutUint16(img.Pix[j:], uint16(math.Round(v)))
		}
		r := computeISO12233SFR(img, [2]float64{50, m*50 + c}, [2]float64{250, m*250 + c}, 32, 8, include, nil, 0)
		if r == nil {
			t.Fatalf("edge %d: no SFR", i)
		}
		if e := (r.mtf50 - want) / want * 100; math.Abs(e) > math.Abs(worst) {
			worst = e
		}
	}
	if math.Abs(worst) > maxErr {
		t.Errorf("worst MTF50 error %+.1f%% (want MTF50 %.4f), exceeds %g%%", worst, want, maxErr)
	}
}

// TestSFRCurve checks that the SFR curve is kept up to curveMax only, and
// that keeping it does not change MTF50 and MTF20.
func TestSFRCurve(t *testing.T) {
	m := math.Tan(5 * math.Pi / 180)
	img := renderEdge(300, 200, m, 100, 0.8, 1000, 9000)
	p1, p2 := [2]float64{50, m*50 + 100}, [2]float64{250, m*250 + 100}
	plain := computeISO12233SFR(img, p1, p2, 32, 8, nil, nil, 0)
	if plain.freqs != nil || plain.mtf != nil {
		t.Error("curveMax 0: curve kept")
	}
	for _, fMax := range []float64{0.5, 1, 2} {
		r := computeISO12233SFR(img, p1, p2, 32, 8, nil, nil, fMax)
		n := len(r.freqs)
		if n < 10 || len(r.mtf) != n || r.freqs[0] != 0 || r.freqs[n-1] > fMax || r.freqs[n-1] < fMax-0.01 {
			t.Errorf("curveMax %g: %d points up to %g", fMax, n, r.freqs[n-1])
		}
		if r.mtf50 != plain.mtf50 || r.mtf20 != plain.mtf20 {
			t.Errorf("curveMax %g: MTF50 %g, MTF20 %g; want %g, %g", fMax, r.mtf50, r.mtf20, plain.mtf50, plain.mtf20)
		}
	}
}

// TestSFRCurveAccuracy checks the SFR curve of noise-free synthetic edges
// against the known MTF up to 1.5 cycles/pixel, beyond the Nyquist
// frequency. Splitting each sample between its two nearest bins keeps the
// error below about 0.003; assigning each sample to the one bin containing
// it made errors of up to about 0.017 there.
func TestSFRCurveAccuracy(t *testing.T) {
	const maxErr = 0.006
	for _, sigma := range []float64{0.3, 0.7} {
		for i, angle := range []float64{3.5, 5, 7.5, 9} {
			m := math.Tan(angle * math.Pi / 180)
			c := 100 + 0.29*float64(i)
			img := renderEdge(300, 200, m, c, sigma, 1000, 9000)
			r := computeISO12233SFR(img, [2]float64{50, m*50 + c}, [2]float64{250, m*250 + c}, 32, 8, nil, nil, 1.5)
			if r == nil {
				t.Fatalf("sigma %g, angle %g: no SFR", sigma, angle)
			}
			worst, at := 0.0, 0.0
			for k, f := range r.freqs {
				if e := r.mtf[k] - edgeMTF(sigma, f); math.Abs(e) > math.Abs(worst) {
					worst, at = e, f
				}
			}
			if math.Abs(worst) > maxErr {
				t.Errorf("sigma %g, angle %g: SFR error %+.4f at %.3f cy/px exceeds %g", sigma, angle, worst, at, maxErr)
			}
		}
	}
}

// TestDetectEdgeBesideClippedHighlight reproduces a test shot with a
// clipped window in the background: the test edge (white board above black
// paper) runs through the center with moderate contrast, while the sill of
// the window, a short edge below the center, has many times its contrast.
// The test edge must still be found: neither may the window, the brightest
// part of the image, raise the edge threshold above the gradient of the test
// edge, nor may the sill outvote it by its contrast.
func TestDetectEdgeBesideClippedHighlight(t *testing.T) {
	const w, h = 1800, 1200
	const board, paper, floor, window = 2600, 1100, 1000, 16383
	m := math.Tan(3.6 * math.Pi / 180)
	c := 600 - m*w/2 // the test edge passes through the center
	cdf := func(u float64) float64 { return 0.5 * math.Erfc(-u/math.Sqrt2) }
	rng := rand.New(rand.NewPCG(3, 4))
	img := image.NewGray16(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := float64(board)
			switch {
			case x >= 1650 && y >= 300 && y < 800:
				v = window
			case x >= 1650 && y >= 800:
				v = floor
			case x >= 300 && x < 1400 && y < 1000:
				// Above the test edge, blurred by sigma 1 px, the board;
				// below it the paper.
				d := (float64(y) - (m*float64(x) + c)) / math.Sqrt(1+m*m)
				v = board + (paper-board)*cdf(d)
			}
			if v < window {
				v += rng.NormFloat64() * 20
			}
			binary.BigEndian.PutUint16(img.Pix[img.PixOffset(x, y):], uint16(math.Round(v)))
		}
	}
	p := analyzeParams{maxAngleDeg: 25, trimFraction: 0.05, segmentLength: 200, segmentStep: 50, roiHalfHeight: 32, oversample: 8}
	segs := analyzeEdgeFalloff(img, p, []channel{{name: "Y"}})
	if len(segs) < 10 {
		t.Fatalf("%d segments, want at least 10", len(segs))
	}
	for _, s := range segs {
		x, y := s.midpoint[0], s.midpoint[1]
		if x < 300 || x > 1400 || math.Abs(y-(m*x+c)) > 2 || math.Abs(s.angleDeg-3.6) > 0.2 {
			t.Errorf("segment at (%.0f, %.0f), angle %.2f°: not on the test edge", x, y, s.angleDeg)
		}
	}
}
