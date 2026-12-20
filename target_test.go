package main

import (
	"math"
	"strings"
	"testing"
)

func TestParseDistance(t *testing.T) {
	for s, want := range map[string]float64{"136": 1360, "136cm": 1360, "136 cm": 1360, "1360mm": 1360, "1.5m": 1500} {
		if got, ok := parseDistance(s); !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("parseDistance(%q) = %g, %v, want %g", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "cm", "0", "-5", "5in", "NaN", "Inf"} {
		if got, ok := parseDistance(s); ok {
			t.Errorf("parseDistance(%q) = %g, want an error", s, got)
		}
	}
}

func TestParseArgsTarget(t *testing.T) {
	o := parseArgs([]string{"--distance", "136", "--tilt", "-10", "a.nef"})
	if o.target.distance != 1360 || o.target.tiltDeg != -10 || len(o.images) != 1 {
		t.Errorf("target %+v, images %q", o.target, o.images)
	}
	if o := parseArgs([]string{"a.nef"}); o.target.known() {
		t.Errorf("default target %+v, want unknown", o.target)
	}
}

// depthTestImage returns an image of 8000 px with 5 µm pixels.
func depthTestImage(focal float64) *imageResult {
	return &imageResult{
		meta: imageMeta{focalMM: focal},
		src:  &imageSource{width: 8000, pixelPitch: 5},
	}
}

func TestPeakScaleDepth(t *testing.T) {
	// 100 mm at 4f = 400 mm: magnification 1, u = v = 200 mm.
	o := reportOptions{xCenter: true, xMM: true, target: targetGeometry{distance: 400, tiltDeg: 45}}
	s := newPeakScale(o, depthTestImage(100))
	if s.u != 200 || s.v != 200 {
		t.Fatalf("u, v = %g, %g, want 200, 200", s.u, s.v)
	}

	// Project target points at known depths and convert them back.
	for _, tilt := range []float64{10, 22.5, -10, 45} {
		o.target = targetGeometry{distance: 1360, tiltDeg: tilt}
		s := newPeakScale(o, depthTestImage(135))
		if math.Abs(1/s.u+1/s.v-1.0/135) > 1e-12 || math.Abs(s.u+s.v-1360) > 1e-9 {
			t.Errorf("u, v = %g, %g do not satisfy the lens equation", s.u, s.v)
		}
		for _, z := range []float64{-20, -1, 0, 5, 20} {
			lateral := z / math.Tan(tilt*math.Pi/180)
			px := 4000 + s.v*lateral/(s.u+z)/0.005
			if got := s.pos(px); math.Abs(got-z) > 1e-9 {
				t.Errorf("tilt %g: pos = %g, want %g", tilt, got, z)
			}
		}
	}
}

func TestPeakScaleFormat(t *testing.T) {
	o := reportOptions{xMM: true, target: targetGeometry{distance: 1000, tiltDeg: 10}}
	s := newPeakScale(o, depthTestImage(100))
	if got := s.formatSpread(10) + " " + s.unit() + s.percent(10, false); got != "10.0 mm (1.00%)" {
		t.Errorf("spread %q", got)
	}
	if got := s.formatDelta(-2.5) + s.percent(-2.5, true); got != "-2.5 (-0.25%)" {
		t.Errorf("delta %q", got)
	}
	// Without the geometry, values are positions on the X axis.
	o.target = targetGeometry{}
	s = newPeakScale(o, depthTestImage(100))
	if got := s.format(s.pos(1000)) + " " + s.unit() + s.percent(5, true); got != "5.00 mm" {
		t.Errorf("sensor position %q", got)
	}
}

// With the right end closer, the order of the channels is reversed.
func TestAxialCADepthOrder(t *testing.T) {
	r := depthTestImage(100)
	r.channels = []channel{{name: "R"}, {name: "G"}, {name: "B"}}
	for x := 0.0; x <= 8000; x += 100 {
		s := segment{midpoint: [2]float64{x, 0}}
		for _, p := range []float64{3000, 4000, 5000} {
			s.sfr = append(s.sfr, &sfrResult{mtf50: 0.4 - 1e-9*(x-p)*(x-p)})
		}
		r.segments = append(r.segments, s)
	}
	for tilt, want := range map[float64]string{10: "RGB", -10: "BGR"} {
		ps := newPeakScale(reportOptions{target: targetGeometry{distance: 1000, tiltDeg: tilt}}, r)
		ca := newAxialCA(r, []string{"R", "G", "B"}, ps)
		if ca == nil {
			t.Fatal("newAxialCA = nil")
		}
		got := ""
		for _, p := range ca.Peaks {
			got += p.Name
		}
		if got != want {
			t.Errorf("tilt %g: order %s, want %s", tilt, got, want)
		}
		if !strings.HasSuffix(ca.Total, "%)") || strings.HasPrefix(ca.Total, "-") {
			t.Errorf("tilt %g: total %q", tilt, ca.Total)
		}
	}
}

func TestTargetProblems(t *testing.T) {
	paths, metas := []string{"a", "b", "c"}, []imageMeta{{focalMM: 50}, {focalMM: 135}, {}}
	if p := targetProblems(paths, metas, targetGeometry{distance: 500, tiltDeg: 10}); len(p) != 2 {
		t.Errorf("targetProblems: %q", p)
	}
	if p := targetProblems(paths, metas, targetGeometry{}); p != nil {
		t.Errorf("targetProblems without geometry: %q", p)
	}

	r := depthTestImage(50)
	r.segments = []segment{{midpoint: [2]float64{7000, 0}}}
	if p := depthProblems([]*imageResult{r}, targetGeometry{distance: 1000, tiltDeg: 10}); len(p) != 0 {
		t.Errorf("depthProblems: %q", p)
	}
	if p := depthProblems([]*imageResult{r}, targetGeometry{distance: 1000, tiltDeg: 80}); len(p) != 1 {
		t.Errorf("depthProblems with impossible tilt: %q", p)
	}
	r.src.pixelPitch = 0
	if p := depthProblems([]*imageResult{r}, targetGeometry{distance: 1000, tiltDeg: 10}); len(p) != 1 {
		t.Errorf("depthProblems without pitch: %q", p)
	}
}
