package main

import (
	"encoding/binary"
	"image"
	"math"
)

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

// histogram counts 16-bit raw values.
type histogram struct {
	counts [65536]int
	n      int
}

func (h *histogram) add(v uint16) {
	h.counts[v]++
	h.n++
}

// percentile returns the q-th percentile (0 <= q <= 100), interpolating
// linearly between the two nearest ranks.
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

// whiteBalance determines, for every CFA color except the reference (G,
// or the first color if there is no G), the affine map that matches its
// histogram percentiles to the reference color's. It returns the reference
// color, the maps, and a pixelValue that applies them; the image itself is
// not modified.
func whiteBalance(data *image.Gray16, cfa *cfaPattern) (byte, []wbMap, pixelValue) {
	chans := cfa.channels()
	colorIdx := map[byte]int{}
	for i, ch := range chans {
		colorIdx[ch.name[0]] = i
	}
	rows, cols := len(cfa.rows), len(cfa.rows[0])

	// Histogram per color. Each column of the pattern has a fixed color
	// within a row, so the inner loop needs no color lookup.
	hists := make([]*histogram, len(chans))
	for i := range hists {
		hists[i] = &histogram{}
	}
	w, ht := data.Rect.Dx(), data.Rect.Dy()
	for y := 0; y < ht; y++ {
		line := data.Pix[data.PixOffset(0, y) : data.PixOffset(0, y)+2*w]
		prow := cfa.rows[y%rows]
		for x0 := 0; x0 < cols && x0 < w; x0++ {
			h := hists[colorIdx[prow[x0]]]
			for i := 2 * x0; i < len(line); i += 2 * cols {
				h.add(binary.BigEndian.Uint16(line[i:]))
			}
		}
	}

	ref := chans[0].name[0]
	if _, ok := colorIdx['G']; ok {
		ref = 'G'
	}
	refH := hists[colorIdx[ref]]
	refLo, refHi := refH.percentile(wbLowPercentile), refH.percentile(wbHighPercentile)

	maps := make([]wbMap, 0, len(chans)) // no reallocation: byColor points into it
	byColor := map[byte]*wbMap{}
	for i, ch := range chans {
		c := ch.name[0]
		if c == ref {
			continue
		}
		lo, hi := hists[i].percentile(wbLowPercentile), hists[i].percentile(wbHighPercentile)
		m := wbMap{color: c, gain: 1}
		if hi > lo {
			m.gain = (refHi - refLo) / (hi - lo)
			m.offset = refLo - m.gain*lo
		}
		maps = append(maps, m)
		byColor[c] = &maps[len(maps)-1]
	}

	// Map per pattern position (nil: reference color, unchanged).
	cells := make([][]*wbMap, rows)
	for y, r := range cfa.rows {
		cells[y] = make([]*wbMap, cols)
		for x := 0; x < cols; x++ {
			cells[y][x] = byColor[r[x]]
		}
	}
	value := func(x, y int, v uint16) float32 {
		if m := cells[y%rows][x%cols]; m != nil {
			return float32(m.gain*float64(v) + m.offset)
		}
		return float32(v)
	}
	return ref, maps, value
}
