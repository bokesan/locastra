package main

import (
	"math"
	"strings"
	"testing"
)

func TestPixelPos(t *testing.T) {
	for _, a := range []xAxis{
		{width: 8000},
		{width: 8000, center: true},
		{width: 8000, mmPerPx: 0.0045},
		{width: 8000, center: true, mmPerPx: 0.0045},
	} {
		for _, px := range []float64{0, 1234.5, 8000} {
			if got := a.pixelPos(a.pos(px)); math.Abs(got-px) > 1e-9 {
				t.Errorf("%+v: pixelPos(pos(%g)) = %g", a, px, got)
			}
		}
	}
}

func TestSingleReportName(t *testing.T) {
	if got := singleReportName("dir/_DSC2038.ARW"); got != "_DSC2038.html" {
		t.Errorf("got %q", got)
	}
	if p := checkSingleInputs([]string{"a/x.NEF", "b/x.NEF", "a/y.NEF"}); len(p) != 1 || !strings.Contains(p[0], "x.html") {
		t.Errorf("problems %q, want one about x.html", p)
	}
}

// spotImage returns an image with segments every 50 px from x = 1000 to
// 3000, whose MTF50 peaks at x = 2000 (Y, G) and 2500 (R); B has no data.
func spotImage() *imageResult {
	r := &imageResult{
		src:      &imageSource{width: 4000},
		channels: []channel{{name: "Y"}, {name: "R"}, {name: "G"}, {name: "B"}},
	}
	for x := 1000.0; x <= 3000; x += 50 {
		bump := func(peak float64) *sfrResult {
			d := (x - peak) / 1000
			return &sfrResult{mtf50: 0.3 - 0.1*d*d}
		}
		r.segments = append(r.segments, segment{
			midpoint: [2]float64{x, 100},
			sfr:      []*sfrResult{bump(2000), bump(2500), bump(2000), nil},
		})
	}
	return r
}

func TestSFRSpots(t *testing.T) {
	r := spotImage()
	ax := xAxis{width: 4000, center: true}
	spots, err := sfrSpots(r, ax, []float64{0, -900}, 50)
	if err != nil {
		t.Fatal(err)
	}
	// Y and G share a segment, which the position 0 (x = 2000) also hits.
	want := []struct {
		x       float64
		reasons string
	}{
		{2000, "Y peak, G peak, X = 0 px"},
		{2500, "R peak"},
		{1100, "X = -900 px"},
	}
	if len(spots) != len(want) {
		t.Fatalf("got %d spots, want %d: %+v", len(spots), len(want), spots)
	}
	for i, w := range want {
		got := r.segments[spots[i].seg].midpoint[0]
		if got != w.x || strings.Join(spots[i].reasons, ", ") != w.reasons {
			t.Errorf("spot %d: x %g, reasons %q; want x %g, %q", i, got, spots[i].reasons, w.x, w.reasons)
		}
	}
	if _, err := sfrSpots(r, ax, []float64{1500}, 50); err == nil {
		t.Error("position outside the data: no error")
	}
}
