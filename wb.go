package main

import "math"

// White balancing of undemosaiced CFA data for the all-pixel ("Y") SFR.
//
// Raw values from dcraw -D still contain the black level, so a pure gain
// would give each color a different black offset. Instead every non-
// reference color gets an affine map v' = gain*v + offset that matches its
// low and high histogram percentiles (image-wide) to those of the reference
// color (G).

const (
	wbLowPercentile  = 5.0
	wbHighPercentile = 95.0
)

// wbMap is the affine white-balance correction applied to one CFA color.
type wbMap struct {
	color        byte
	gain, offset float64
}

// histogram counts raw values, clamped and rounded to [0, 65535].
type histogram struct {
	counts [65536]int
	n      int
}

func (h *histogram) add(v float32) {
	i := int(math.Round(float64(v)))
	h.counts[min(max(i, 0), 65535)]++
	h.n++
}

// percentile returns the q-th percentile (numpy "linear" method).
func (h *histogram) percentile(q float64) float64 {
	if h.n == 0 {
		return math.NaN()
	}
	at := func(k int) float64 { // k-th smallest value
		for v, c := range h.counts {
			if k < c {
				return float64(v)
			}
			k -= c
		}
		return 65535
	}
	vi := float64(h.n-1) * q / 100
	lo := math.Floor(vi)
	a := at(int(lo))
	b := a
	if int(lo)+1 < h.n {
		b = at(int(lo) + 1)
	}
	return a + (b-a)*(vi-lo)
}

// whiteBalance returns a copy of data in which every CFA color except the
// reference (G, or the first color if there is no G) is mapped so that its
// histogram percentiles match the reference color's, plus the reference
// color and the maps used.
func whiteBalance(data *grayImage, cfa *cfaPattern) (*grayImage, byte, []wbMap) {
	hists := map[byte]*histogram{}
	for y := 0; y < data.h; y++ {
		for x := 0; x < data.w; x++ {
			c := cfa.colorAt(x, y)
			h := hists[c]
			if h == nil {
				h = &histogram{}
				hists[c] = h
			}
			h.add(data.pix[y*data.w+x])
		}
	}
	chans := cfa.channels()
	ref := chans[0].name[0]
	for _, ch := range chans {
		if ch.name == "G" {
			ref = 'G'
		}
	}
	refLo, refHi := hists[ref].percentile(wbLowPercentile), hists[ref].percentile(wbHighPercentile)

	var maps []wbMap
	lut := map[byte]wbMap{}
	for _, ch := range chans {
		c := ch.name[0]
		if c == ref {
			continue
		}
		lo, hi := hists[c].percentile(wbLowPercentile), hists[c].percentile(wbHighPercentile)
		m := wbMap{color: c, gain: 1}
		if hi > lo {
			m.gain = (refHi - refLo) / (hi - lo)
			m.offset = refLo - m.gain*lo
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
