package main

import (
	"math"
	"sort"
)

// White balancing of undemosaiced CFA data for the all-pixel ("Y") SFR.
//
// Raw values from dcraw -D still contain the black level, so a pure gain
// would give each color a different black offset. Instead every non-
// reference color gets an affine map v' = gain*v + offset that matches its
// low and high histogram percentiles to those of the reference color (G).

const (
	wbLowPercentile  = 5.0
	wbHighPercentile = 95.0
)

// wbMap is the affine white-balance correction applied to one CFA color.
type wbMap struct {
	color        byte
	gain, offset float64
}

// valuePercentiles returns the given percentiles (numpy "linear" method)
// of vals. Integer data in [0, 65535] is handled with a histogram.
func valuePercentiles(vals []float32, qs ...float64) []float64 {
	res := make([]float64, len(qs))
	n := len(vals)
	if n == 0 {
		for i := range res {
			res[i] = math.NaN()
		}
		return res
	}
	integral := true
	for _, v := range vals {
		if v < 0 || v > 65535 || v != float32(math.Trunc(float64(v))) {
			integral = false
			break
		}
	}
	var at func(k int) float64 // k-th smallest value
	if integral {
		var hist [65536]int
		for _, v := range vals {
			hist[int(v)]++
		}
		at = func(k int) float64 {
			for v, c := range hist {
				if k < c {
					return float64(v)
				}
				k -= c
			}
			return 65535
		}
	} else {
		s := append([]float32(nil), vals...)
		sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
		at = func(k int) float64 { return float64(s[k]) }
	}
	for i, q := range qs {
		vi := float64(n-1) * q / 100
		lo := math.Floor(vi)
		a := at(int(lo))
		b := a
		if int(lo)+1 < n {
			b = at(int(lo) + 1)
		}
		res[i] = a + (b-a)*(vi-lo)
	}
	return res
}

// whiteBalance returns a copy of data in which every CFA color except the
// reference (G, or the first color if there is no G) is mapped so that its
// histogram percentiles match the reference color's, plus the reference
// color and the maps used.
func whiteBalance(data *grayImage, cfa *cfaPattern) (*grayImage, byte, []wbMap) {
	byColor := map[byte][]float32{}
	for y := 0; y < data.h; y++ {
		for x := 0; x < data.w; x++ {
			c := cfa.colorAt(x, y)
			byColor[c] = append(byColor[c], data.pix[y*data.w+x])
		}
	}
	chans := cfa.channels()
	ref := chans[0].name[0]
	for _, ch := range chans {
		if ch.name == "G" {
			ref = 'G'
		}
	}
	refP := valuePercentiles(byColor[ref], wbLowPercentile, wbHighPercentile)

	var maps []wbMap
	lut := map[byte]wbMap{}
	for _, ch := range chans {
		c := ch.name[0]
		if c == ref {
			continue
		}
		p := valuePercentiles(byColor[c], wbLowPercentile, wbHighPercentile)
		m := wbMap{color: c, gain: 1}
		if p[1] > p[0] {
			m.gain = (refP[1] - refP[0]) / (p[1] - p[0])
			m.offset = refP[0] - m.gain*p[0]
		}
		maps = append(maps, m)
		lut[c] = m
	}

	out := &grayImage{w: data.w, h: data.h, pix: make([]float32, len(data.pix))}
	for y := 0; y < data.h; y++ {
		for x := 0; x < data.w; x++ {
			i := y*data.w + x
			v := data.pix[i]
			if m, ok := lut[cfa.colorAt(x, y)]; ok {
				v = float32(m.gain*float64(v) + m.offset)
			}
			out.pix[i] = v
		}
	}
	return out, ref, maps
}
