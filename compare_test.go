package main

import (
	"math"
	"testing"
)

func testSeries(camera, lens string, focal, pitch float64, fNumbers ...float64) *reportGroup {
	g := &reportGroup{camera: camera, lens: lens, focalMM: focal}
	for _, f := range fNumbers {
		g.images = append(g.images, &imageResult{
			meta: imageMeta{camera: camera, lens: lens, focalMM: focal, fNumber: f},
			src:  &imageSource{pixelPitch: pitch},
		})
	}
	return g
}

func TestGroupComparisons(t *testing.T) {
	groups := []*reportGroup{
		testSeries("Z 7", "50mm", 50, 4.34, 2),
		testSeries("CFV", "XCD 80", 80, 3.76, 2),
		testSeries("Z 7", "60mm", 60, 4.34, 2),
		testSeries("Z 6", "50mm", 50, 0, 2),
	}
	lens := groupComparisons(groups, "lens")
	if len(lens) != 3 || len(lens[0].series) != 2 || lens[0].series[1].lens != "60mm" {
		t.Errorf("by lens: got %d comparisons", len(lens))
	}
	if got := lens[0].fileName(".html"); got != "Z_7_lens_comparison.html" {
		t.Errorf("lens comparison file name %q", got)
	}
	cams := groupComparisons(groups, "camera")
	if len(cams) != 3 || len(cams[0].series) != 2 || cams[0].series[1].camera != "Z 6" {
		t.Errorf("by camera: got %d comparisons", len(cams))
	}
	if got := cams[1].fileName(".html"); got != "XCD_80_80mm_camera_comparison.html" {
		t.Errorf("camera comparison file name %q", got)
	}
	// The Z 6 has no pixel pitch: cameras cannot be compared.
	if p := comparisonProblems(cams); len(p) != 1 {
		t.Errorf("comparisonProblems: %q", p)
	}
	if p := comparisonProblems(lens); len(p) != 0 {
		t.Errorf("comparisonProblems for lenses: %q", p)
	}
}

func TestComparisonApertures(t *testing.T) {
	c := &comparison{by: "lens", series: []*reportGroup{
		testSeries("CFV", "A", 80, 3.76, 1.9, 2.8, 4),
		testSeries("CFV", "B", 75, 3.76, 3.4, 4),
	}}
	aps := c.apertures()
	var labels []string
	for _, a := range aps {
		labels = append(labels, a.label)
	}
	if got := len(aps); got != 4 || aps[3].label != "f/4" || aps[3].count() != 2 || aps[0].count() != 1 {
		t.Errorf("apertures: %v", labels)
	}
	w := c.wideOpen()
	if w.perSeries[0].meta.fNumber != 1.9 || w.perSeries[1].meta.fNumber != 3.4 {
		t.Errorf("wide open: f/%g, f/%g", w.perSeries[0].meta.fNumber, w.perSeries[1].meta.fNumber)
	}
}

func TestSelectApertures(t *testing.T) {
	g := testSeries("Z 7", "50mm", 50, 4.34, 1.8, 2, 2.8, 5.6, 6.3, 11)
	var got []float64
	for _, r := range selectApertures(g.images, []float64{2.8, 5.6, 11}) {
		got = append(got, r.meta.fNumber)
	}
	if len(got) != 3 || got[0] != 2.8 || got[1] != 5.6 || got[2] != 11 {
		t.Errorf("selectApertures: %v", got)
	}
}

func TestNiceStep(t *testing.T) {
	for _, tc := range []struct{ v, want float64 }{
		{0.07, 0.1}, {0.1, 0.1}, {13, 20}, {20, 20}, {21, 50}, {0.3, 0.5}, {600, 1000},
	} {
		if got := niceStep(tc.v); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("niceStep(%g) = %g, want %g", tc.v, got, tc.want)
		}
	}
}

func TestPeakSpread(t *testing.T) {
	// Parabolic MTF50 curves; the Y peak lies outside the color peaks and
	// must not count.
	peaks := []float64{9000, 5200, 4000, 4600}
	r := &imageResult{channels: []channel{{name: "Y"}, {name: "R"}, {name: "G"}, {name: "B"}}}
	for x := 0.0; x <= 10000; x += 100 {
		s := segment{midpoint: [2]float64{x, 0}}
		for _, p := range peaks {
			s.sfr = append(s.sfr, &sfrResult{mtf50: 0.4 - 1e-9*(x-p)*(x-p)})
		}
		r.segments = append(r.segments, s)
	}
	colors := []string{"R", "G", "B"}
	ps := peakScale{ax: xAxis{center: true, width: 10000, mmPerPx: 0.004}}
	if got, ok := peakSpread(r, colors, ps); !ok || math.Abs(got-4.8) > 1e-6 {
		t.Errorf("peakSpread = %g, %v, want 4.8", got, ok)
	}
	ca := newAxialCA(r, colors, ps)
	if ca == nil {
		t.Fatal("newAxialCA = nil")
	}
	got := ca.Total + " "
	for _, p := range ca.Peaks {
		got += p.Gap + p.Name
	}
	if want := "4.80 mm G--B--R"; got != want {
		t.Errorf("newAxialCA = %q, want %q", got, want)
	}
	// Without a B peak there is no value.
	for _, s := range r.segments {
		s.sfr[3] = nil
	}
	if got, ok := peakSpread(r, colors, ps); ok {
		t.Errorf("peakSpread without B = %g, want none", got)
	}
	if ca := newAxialCA(r, colors, ps); ca != nil {
		t.Errorf("newAxialCA without B = %+v, want nil", ca)
	}
}

func TestAxialCADashes(t *testing.T) {
	tests := []struct {
		r, g, b float64 // peak positions in px
		want    string
	}{
		{4000, 4500, 5000, "R--G--B"},
		{4000, 4250, 5000, "R-G---B"},
		{4000, 4050, 5000, "RG----B"},
		{5000, 4950, 4000, "B----GR"},
		{4500, 4500, 4500, "RGB"},
	}
	for _, tc := range tests {
		r := &imageResult{channels: []channel{{name: "R"}, {name: "G"}, {name: "B"}}}
		for x := 0.0; x <= 10000; x += 100 {
			s := segment{midpoint: [2]float64{x, 0}}
			for _, p := range []float64{tc.r, tc.g, tc.b} {
				s.sfr = append(s.sfr, &sfrResult{mtf50: 0.4 - 1e-9*(x-p)*(x-p)})
			}
			r.segments = append(r.segments, s)
		}
		got := ""
		if ca := newAxialCA(r, []string{"R", "G", "B"}, peakScale{ax: xAxis{width: 10000}}); ca != nil {
			for _, p := range ca.Peaks {
				got += p.Gap + p.Name
			}
		}
		if got != tc.want {
			t.Errorf("peaks %g, %g, %g: %q, want %q", tc.r, tc.g, tc.b, got, tc.want)
		}
	}
}
