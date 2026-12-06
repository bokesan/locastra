package main

// Helpers that reproduce the exact floating-point behaviour of the numpy
// routines used by sfr_falloff.py.
//
// NOTE: The Go compiler may fuse x*y+z into a single FMA instruction on some
// architectures (e.g. arm64). numpy evaluates such expressions as separate,
// individually rounded ufunc operations, so products whose rounding matters
// are wrapped in explicit float64()/float32() conversions, which forbids
// fusion per the Go spec.

import (
	"math"
	"sort"
)

// pi as a variable so that expressions such as 180/pi are evaluated at run
// time in float64 (like C's 180.0/NPY_PI) rather than as exact constants.
var pi = math.Pi

// fma32 computes float32(a*b + c) with a single rounding, matching the
// float32 FMA used by the BLAS sdot behind np.convolve on float32 data.
func fma32(a, b, c float32) float32 {
	p := float64(float64(a) * float64(b)) // exact: 24+24 bits fit in 53
	s := float64(c)
	r := p + s
	bb := r - p
	lo := (p - (r - bb)) + (s - bb)
	// Round to odd in float64, then round to float32: gives a correctly
	// rounded float32 result of the exact sum.
	if lo != 0 && math.Float64bits(r)&1 == 0 {
		if lo > 0 {
			r = math.Nextafter(r, math.Inf(1))
		} else {
			r = math.Nextafter(r, math.Inf(-1))
		}
	}
	return float32(r)
}

// convolveSame32 reproduces np.convolve(a, k, mode="same") for float32 inputs
// with an odd-length kernel.
func convolveSame32(a, k []float32) []float32 {
	if len(k) > len(a) {
		a, k = k, a
	}
	n, m := len(a), len(k)
	off := (m - 1) / 2
	out := make([]float32, n)
	for o := 0; o < n; o++ {
		i := o + off // index into the "full" convolution
		lo := i - m + 1
		if lo < 0 {
			lo = 0
		}
		hi := i
		if hi > n-1 {
			hi = n - 1
		}
		var s float32
		for j := lo; j <= hi; j++ {
			s = fma32(a[j], k[i-j], s)
		}
		out[o] = s
	}
	return out
}

// pairwiseSum64 reproduces numpy's pairwise summation (np.sum on float64).
func pairwiseSum64(a []float64) float64 {
	n := len(a)
	if n < 8 {
		res := 0.0
		for _, v := range a {
			res += v
		}
		return res
	}
	if n <= 128 {
		var r [8]float64
		copy(r[:], a[:8])
		i := 8
		for ; i < n-(n%8); i += 8 {
			for j := 0; j < 8; j++ {
				r[j] += a[i+j]
			}
		}
		res := ((r[0] + r[1]) + (r[2] + r[3])) + ((r[4] + r[5]) + (r[6] + r[7]))
		for ; i < n; i++ {
			res += a[i]
		}
		return res
	}
	n2 := n / 2
	n2 -= n2 % 8
	return pairwiseSum64(a[:n2]) + pairwiseSum64(a[n2:])
}

// pairwiseSum32 reproduces numpy's pairwise summation for float32 arrays.
func pairwiseSum32(a []float32) float32 {
	n := len(a)
	if n < 8 {
		var res float32
		for _, v := range a {
			res += v
		}
		return res
	}
	if n <= 128 {
		var r [8]float32
		copy(r[:], a[:8])
		i := 8
		for ; i < n-(n%8); i += 8 {
			for j := 0; j < 8; j++ {
				r[j] += a[i+j]
			}
		}
		res := ((r[0] + r[1]) + (r[2] + r[3])) + ((r[4] + r[5]) + (r[6] + r[7]))
		for ; i < n; i++ {
			res += a[i]
		}
		return res
	}
	n2 := n / 2
	n2 -= n2 % 8
	return pairwiseSum32(a[:n2]) + pairwiseSum32(a[n2:])
}

// mean64 reproduces np.mean for float64 arrays (NaN for empty input).
func mean64(a []float64) float64 {
	return pairwiseSum64(a) / float64(len(a))
}

// mean32 reproduces np.mean for float32 arrays (float32 accumulator).
func mean32(a []float32) float32 {
	if len(a) == 0 {
		return float32(math.NaN())
	}
	return pairwiseSum32(a) / float32(len(a))
}

// percentile32 reproduces np.percentile(a, q) (linear method) for float32
// data with a Python-float q. The interpolation is done in float32.
func percentile32(a []float32, q float64) float32 {
	s := append([]float32(nil), a...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	n := len(s)
	qq := q / 100
	vi := float64(float64(n-1) * qq)
	prev := math.Floor(vi)
	gamma := vi - prev
	ia, ib := int(prev), int(prev)+1
	if vi >= float64(n-1) {
		ia, ib = n-1, n-1
	}
	if vi < 0 {
		ia, ib = 0, 0
	}
	a0, b0 := s[ia], s[ib]
	diff := b0 - a0
	if gamma >= 0.5 {
		return b0 - float32(diff*float32(1-gamma))
	}
	return a0 + float32(diff*float32(gamma))
}

// percentile64 reproduces np.percentile(a, q) (linear method) for float64.
func percentile64(a []float64, q float64) float64 {
	s := append([]float64(nil), a...)
	sort.Float64s(s)
	n := len(s)
	qq := q / 100
	vi := float64(float64(n-1) * qq)
	prev := math.Floor(vi)
	gamma := vi - prev
	ia, ib := int(prev), int(prev)+1
	if vi >= float64(n-1) {
		ia, ib = n-1, n-1
	}
	if vi < 0 {
		ia, ib = 0, 0
	}
	a0, b0 := s[ia], s[ib]
	diff := b0 - a0
	if gamma >= 0.5 {
		return b0 - float64(diff*(1-gamma))
	}
	return a0 + float64(diff*gamma)
}

// linspace reproduces np.linspace(start, stop, num) (endpoint=True).
func linspace(start, stop float64, num int) []float64 {
	out := make([]float64, num)
	div := float64(num - 1)
	step := (stop - start) / div
	for i := range out {
		out[i] = float64(float64(i)*step) + start
	}
	if num > 1 {
		out[num-1] = stop
	}
	return out
}

// interp reproduces np.interp(x, xp, fp) for increasing xp. numpy's C
// implementation is compiled with FMA contraction, hence math.FMA.
func interp(x, xp, fp []float64) []float64 {
	n := len(xp)
	out := make([]float64, len(x))
	for i, xv := range x {
		switch {
		case xv < xp[0]:
			out[i] = fp[0]
		case xv > xp[n-1]:
			out[i] = fp[n-1]
		case xv == xp[n-1]:
			out[i] = fp[n-1]
		default:
			j := sort.Search(n, func(k int) bool { return xp[k] > xv }) - 1
			if xp[j] == xv {
				out[i] = fp[j]
				continue
			}
			slope := (fp[j+1] - fp[j]) / (xp[j+1] - xp[j])
			r := math.FMA(slope, xv-xp[j], fp[j])
			if math.IsNaN(r) {
				r = math.FMA(slope, xv-xp[j+1], fp[j+1])
				if math.IsNaN(r) && fp[j] == fp[j+1] {
					r = fp[j]
				}
			}
			out[i] = r
		}
	}
	return out
}

// polyfit reproduces np.polyfit(x, y, deg): least squares on a column-scaled
// Vandermonde matrix. Coefficients are returned highest power first.
func polyfit(x, y []float64, deg int) []float64 {
	n, m := len(x), deg+1
	// Column-major scaled Vandermonde matrix.
	A := make([][]float64, m)
	scale := make([]float64, m)
	for c := 0; c < m; c++ {
		col := make([]float64, n)
		p := deg - c
		for i, xv := range x {
			v := 1.0
			for k := 0; k < p; k++ {
				v = float64(v * xv)
			}
			col[i] = v
		}
		sq := make([]float64, n)
		for i, v := range col {
			sq[i] = float64(v * v)
		}
		scale[c] = math.Sqrt(pairwiseSum64(sq))
		for i := range col {
			col[i] /= scale[c]
		}
		A[c] = col
	}
	b := append([]float64(nil), y...)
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
		v := make([]float64, n-k)
		copy(v, col[k:])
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

// polyval reproduces np.polyval (Horner's scheme without fusion).
func polyval(p []float64, x float64) float64 {
	y := 0.0
	for _, c := range p {
		y = float64(y*x) + c
	}
	return y
}

// hamming reproduces np.hamming(M).
func hamming(M int) []float64 {
	out := make([]float64, M)
	if M == 1 {
		out[0] = 1
		return out
	}
	for i := range out {
		n := float64(1 - M + 2*i)
		out[i] = 0.54 + float64(0.46*math.Cos(float64(pi*n)/float64(M-1)))
	}
	return out
}

// rfftMag returns |rfft(x, n)| for the first nOut bins (n a power of two).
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

func argmax32(a []float32) int {
	best := 0
	for i, v := range a {
		if v > a[best] {
			best = i
		}
	}
	return best
}

func argmax64(a []float64) int {
	best := 0
	for i, v := range a {
		if v > a[best] {
			best = i
		}
	}
	return best
}
