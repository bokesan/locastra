package main

// Numeric helpers: summation, statistics, interpolation, least-squares
// polynomial fits, window functions and the FFT used by the SFR analysis.

import (
	"math"
	"slices"
	"sort"
)

// convolveSame32 convolves a with the odd-length kernel k and returns the
// central part of the full convolution, of the same length as a. Samples
// outside a count as zero. Products are accumulated in float64 and rounded
// to float32 once.
func convolveSame32(a, k []float32) []float32 {
	n, m := len(a), len(k)
	off := (m - 1) / 2
	out := make([]float32, n)
	for o := range out {
		i := o + off // index into the full convolution
		lo := max(0, i-m+1)
		hi := min(n-1, i)
		var s float64
		for j := lo; j <= hi; j++ {
			s += float64(a[j]) * float64(k[i-j])
		}
		out[o] = float32(s)
	}
	return out
}

// sum64 returns the sum of a using Neumaier's variant of Kahan summation,
// whose error does not grow with the length of a.
func sum64(a []float64) float64 {
	var s, comp float64
	for _, v := range a {
		t := s + v
		if math.Abs(s) >= math.Abs(v) {
			comp += (s - t) + v
		} else {
			comp += (v - t) + s
		}
		s = t
	}
	return s + comp
}

// mean64 returns the arithmetic mean of a (NaN if a is empty).
func mean64(a []float64) float64 {
	if len(a) == 0 {
		return math.NaN()
	}
	return sum64(a) / float64(len(a))
}

// mean32 returns the arithmetic mean of a (NaN if a is empty). The sum is
// accumulated in float64.
func mean32(a []float32) float32 {
	if len(a) == 0 {
		return float32(math.NaN())
	}
	var s float64
	for _, v := range a {
		s += float64(v)
	}
	return float32(s / float64(len(a)))
}

// percentile returns the q-th percentile (0 <= q <= 100) of a, interpolating
// linearly between the two nearest ranks. a is not modified.
func percentile[T float32 | float64](a []T, q float64) T {
	s := slices.Clone(a)
	slices.Sort(s)
	n := len(s)
	pos := float64(n-1) * q / 100
	pos = math.Min(math.Max(pos, 0), float64(n-1))
	i := int(pos)
	if i == n-1 {
		return s[i]
	}
	frac := pos - float64(i)
	return T(float64(s[i]) + (float64(s[i+1])-float64(s[i]))*frac)
}

// linspace returns num evenly spaced values from start to stop, both
// included.
func linspace(start, stop float64, num int) []float64 {
	out := make([]float64, num)
	if num == 1 {
		out[0] = start
		return out
	}
	step := (stop - start) / float64(num-1)
	for i := range out {
		out[i] = start + float64(i)*step
	}
	out[num-1] = stop
	return out
}

// interp evaluates at each x the piecewise linear function through the
// points (xp[i], fp[i]); xp must be strictly increasing. Values of x outside
// [xp[0], xp[len(xp)-1]] get the nearest end value.
func interp(x, xp, fp []float64) []float64 {
	n := len(xp)
	out := make([]float64, len(x))
	for i, xv := range x {
		switch {
		case xv <= xp[0]:
			out[i] = fp[0]
		case xv >= xp[n-1]:
			out[i] = fp[n-1]
		default:
			// xp[j] <= xv < xp[j+1]
			j := sort.Search(n, func(k int) bool { return xp[k] > xv }) - 1
			t := (xv - xp[j]) / (xp[j+1] - xp[j])
			out[i] = fp[j] + t*(fp[j+1]-fp[j])
		}
	}
	return out
}

// polyfit returns the coefficients of the polynomial of degree deg that fits
// the points (x[i], y[i]) best in the least-squares sense, highest power
// first. It solves the Vandermonde system by Householder QR after scaling
// each column to unit norm, which keeps the system well conditioned for
// large x.
func polyfit(x, y []float64, deg int) []float64 {
	n, m := len(x), deg+1
	// Column-major scaled Vandermonde matrix; column c holds x^(deg-c).
	A := make([][]float64, m)
	scale := make([]float64, m)
	for c := 0; c < m; c++ {
		col := make([]float64, n)
		p := deg - c
		norm := 0.0
		for i, xv := range x {
			col[i] = math.Pow(xv, float64(p))
			norm = math.Hypot(norm, col[i])
		}
		if norm == 0 {
			norm = 1
		}
		for i := range col {
			col[i] /= norm
		}
		A[c], scale[c] = col, norm
	}
	b := slices.Clone(y)
	// Householder QR.
	for k := 0; k < m; k++ {
		col := A[k]
		norm := 0.0
		for i := k; i < n; i++ {
			norm = math.Hypot(norm, col[i])
		}
		if norm == 0 {
			continue
		}
		alpha := -norm
		if col[k] < 0 {
			alpha = norm
		}
		v := slices.Clone(col[k:])
		v[0] -= alpha
		vnorm2 := 0.0
		for _, t := range v {
			vnorm2 += t * t
		}
		if vnorm2 == 0 {
			continue
		}
		apply := func(z []float64) {
			d := 0.0
			for i, t := range v {
				d += t * z[k+i]
			}
			f := 2 * d / vnorm2
			for i, t := range v {
				z[k+i] -= f * t
			}
		}
		for c := k; c < m; c++ {
			apply(A[c])
		}
		apply(b)
	}
	// Back substitution on R.
	coef := make([]float64, m)
	for r := m - 1; r >= 0; r-- {
		s := b[r]
		for c := r + 1; c < m; c++ {
			s -= A[c][r] * coef[c]
		}
		coef[r] = s / A[r][r]
	}
	for c := range coef {
		coef[c] /= scale[c]
	}
	return coef
}

// polyval evaluates the polynomial with coefficients p (highest power
// first) at x using Horner's scheme.
func polyval(p []float64, x float64) float64 {
	y := 0.0
	for _, c := range p {
		y = math.FMA(y, x, c)
	}
	return y
}

// sinc returns sin(x)/x.
func sinc(x float64) float64 {
	if math.Abs(x) < 1e-6 {
		return 1
	}
	return math.Sin(x) / x
}

// tukey returns the symmetric Tukey (tapered cosine) window of length M:
// flat in the middle, with raised-cosine tapers that together make up the
// fraction alpha (0..1) of the window. alpha = 0 gives a rectangular window,
// alpha = 1 a Hann window.
func tukey(M int, alpha float64) []float64 {
	out := make([]float64, M)
	taper := alpha * float64(M-1) / 2 // length of each taper
	for i := range out {
		x := math.Min(float64(i), float64(M-1-i)) // distance from the nearer end
		if x < taper {
			out[i] = 0.5 * (1 - math.Cos(math.Pi*x/taper))
		} else {
			out[i] = 1
		}
	}
	return out
}

// rfftMag returns the magnitudes of the first nOut bins of the discrete
// Fourier transform of x zero-padded to length n (n a power of two).
func rfftMag(x []float64, n, nOut int) []float64 {
	re := make([]float64, n)
	im := make([]float64, n)
	copy(re, x)
	// Bit reversal permutation.
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
		}
	}
	// Twiddle factors exp(-2*pi*i*k/n).
	half := n / 2
	wr := make([]float64, half)
	wi := make([]float64, half)
	for k := 0; k < half; k++ {
		s, c := math.Sincos(-2 * math.Pi * float64(k) / float64(n))
		wr[k], wi[k] = c, s
	}
	for size := 2; size <= n; size <<= 1 {
		hs := size / 2
		step := n / size
		for start := 0; start < n; start += size {
			for k := 0; k < hs; k++ {
				tr, ti := wr[k*step], wi[k*step]
				a, b := start+k, start+k+hs
				xr := re[b]*tr - im[b]*ti
				xi := re[b]*ti + im[b]*tr
				re[b], im[b] = re[a]-xr, im[a]-xi
				re[a], im[a] = re[a]+xr, im[a]+xi
			}
		}
	}
	out := make([]float64, nOut)
	for k := range out {
		out[k] = math.Hypot(re[k], im[k])
	}
	return out
}

// argmax32 returns the index of the first maximum of a.
func argmax32(a []float32) int {
	best := 0
	for i, v := range a {
		if v > a[best] {
			best = i
		}
	}
	return best
}

// argmax64 returns the index of the first maximum of a.
func argmax64(a []float64) int {
	best := 0
	for i, v := range a {
		if v > a[best] {
			best = i
		}
	}
	return best
}
