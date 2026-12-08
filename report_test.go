package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gonum.org/v1/plot"
	"gonum.org/v1/plot/plotter"
)

func TestReportFileName(t *testing.T) {
	tests := []struct {
		camera, lens string
		focal        float64
		want         string
	}{
		{"NIKON Z 7", "NIKKOR Z 50mm f/1.8 S", 50, "NIKON_Z_7_NIKKOR_Z_50mm_f_1.8_S.html"},
		{"NIKON Z 7", "AF-S Micro Nikkor 60mm f/2.8G ED", 60, "NIKON_Z_7_AF-S_Micro_Nikkor_60mm_f_2.8G_ED.html"},
		{"Hasselblad X2D 100C", "XCD 3,5/45P", 45, "Hasselblad_X2D_100C_XCD_3_5_45P_45mm.html"},
		{"Canon EOS R5", "RF85mm F1.2 L USM", 85, "Canon_EOS_R5_RF85mm_F1.2_L_USM.html"},
		{"Sony ILCE-7RM4", "FE 35 mm F1.4 GM", 35, "Sony_ILCE-7RM4_FE_35_mm_F1.4_GM.html"},
		{"FUJIFILM X-T3", "XF18-55mmF2.8-4 R LM OIS", 18, "FUJIFILM_X-T3_XF18-55mmF2.8-4_R_LM_OIS_18mm.html"},
		{"FUJIFILM X-T3", "XF18-55mmF2.8-4 R LM OIS", 55, "FUJIFILM_X-T3_XF18-55mmF2.8-4_R_LM_OIS_55mm.html"},
		{"NIKON Z 7", "NIKKOR Z 24-70mm f/4 S", 35, "NIKON_Z_7_NIKKOR_Z_24-70mm_f_4_S_35mm.html"},
		{"NIKON Z 7", "NIKKOR Z 150mm f/2.8", 50, "NIKON_Z_7_NIKKOR_Z_150mm_f_2.8_50mm.html"},
		{"NIKON Z 7", "", 50, "NIKON_Z_7_50mm.html"},
		{"Ricoh GR III", "18.3mm f/2.8", 18.3, "Ricoh_GR_III_18.3mm_f_2.8.html"},
	}
	for _, tc := range tests {
		g := &reportGroup{camera: tc.camera, lens: tc.lens, focalMM: tc.focal}
		if got := reportFileName(g, ".html"); got != tc.want {
			t.Errorf("reportFileName(%q, %q, %g) = %q, want %q", tc.camera, tc.lens, tc.focal, got, tc.want)
		}
	}
}

func TestFocalPlanePitch(t *testing.T) {
	tests := []struct {
		res, unit string
		want      float64
	}{
		{"5852.71", "2", 25400 / 5852.71}, // pixels per inch
		{"2304", "3", 10000.0 / 2304},     // pixels per cm
		{"230.4", "4", 1000 / 230.4},      // pixels per mm
		{"0.25", "5", 4},                  // pixels per µm
		{"", "2", 0},
		{"5852.71", "1", 0}, // no unit
		{"0", "2", 0},
	}
	for _, tc := range tests {
		if got := focalPlanePitch(tc.res, tc.unit); got != tc.want {
			t.Errorf("focalPlanePitch(%q, %q) = %g, want %g", tc.res, tc.unit, got, tc.want)
		}
	}
}

func TestStepTicker(t *testing.T) {
	labels := func(ticks []plot.Tick) (major []string, minor int) {
		for _, tk := range ticks {
			if tk.Label != "" {
				major = append(major, tk.Label)
			} else {
				minor++
			}
		}
		return major, minor
	}
	major, minor := labels(stepTicker{step: 5, minor: 5}.Ticks(-17.98, 17.98))
	if got, want := strings.Join(major, " "), "-15 -10 -5 0 5 10 15"; got != want || minor != 28 {
		t.Errorf("mm ticks: %q (%d minor), want %q (28 minor)", got, minor, want)
	}
	major, _ = labels(stepTicker{step: 0.1, minor: 2}.Ticks(0, 0.45))
	if got, want := strings.Join(major, " "), "0.0 0.1 0.2 0.3 0.4"; got != want {
		t.Errorf("MTF ticks: %q, want %q", got, want)
	}
	major, _ = labels(stepTicker{step: 1000, minor: 5}.Ticks(-4144, 4144))
	if got, want := strings.Join(major, " "), "-4000 -3000 -2000 -1000 0 1000 2000 3000 4000"; got != want {
		t.Errorf("px ticks: %q, want %q", got, want)
	}
}

func TestFindCameraConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix config locations")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Chdir(t.TempDir()) // no cameras.json in the current directory

	if got := findCameraConfig(); got != "" {
		t.Fatalf("findCameraConfig() = %q, want none", got)
	}
	write := func(dir string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "cameras.json")
		if err := os.WriteFile(p, []byte("[]"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Platform config dir (~/Library/Application Support on macOS).
	if d, err := os.UserConfigDir(); err == nil {
		want := write(filepath.Join(d, "locastra"))
		if got := findCameraConfig(); got != want {
			t.Errorf("platform dir: got %q, want %q", got, want)
		}
	}
	// ~/.config takes precedence.
	want := write(filepath.Join(home, ".config", "locastra"))
	if got := findCameraConfig(); got != want {
		t.Errorf("~/.config: got %q, want %q", got, want)
	}
	// $XDG_CONFIG_HOME replaces ~/.config.
	xdg := filepath.Join(home, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	want = write(filepath.Join(xdg, "locastra"))
	if got := findCameraConfig(); got != want {
		t.Errorf("XDG_CONFIG_HOME: got %q, want %q", got, want)
	}
	// The current directory comes first.
	write(".")
	if got := findCameraConfig(); got != "cameras.json" {
		t.Errorf("current directory: got %q, want %q", got, "cameras.json")
	}
}

// synthCurve samples an MTF-like curve peaking at peakX, with deterministic
// pseudo-noise, every step pixels.
func synthCurve(peakX, step, noise float64) plotter.XYs {
	var pts plotter.XYs
	for x := 1700.0; x <= 6400; x += step {
		d := (x - peakX) / 1500
		y := 0.30 - 0.12*d*d + noise*math.Sin(x*0.37)*math.Cos(x*0.011)
		pts = append(pts, plotter.XY{X: x, Y: y})
	}
	return pts
}

func TestFindPeak(t *testing.T) {
	for _, step := range []float64{100, 50, 20} {
		got, ok := findPeak(synthCurve(4321, step, 0.008))
		if !ok || math.Abs(got-4321) > 60 {
			t.Errorf("step %g: peak %v (ok=%v), want about 4321", step, got, ok)
		}
	}
	// Exact parabola: the vertex is found exactly.
	if got, _ := findPeak(synthCurve(3777, 50, 0)); math.Abs(got-3777) > 1e-6 {
		t.Errorf("noise-free peak %v, want 3777", got)
	}
	// Monotonic curve: the maximum is at the right end of the data.
	var rising plotter.XYs
	for x := 0.0; x <= 2000; x += 50 {
		rising = append(rising, plotter.XY{X: x, Y: x / 10000})
	}
	if got, _ := findPeak(rising); got < 1700 {
		t.Errorf("rising curve: peak %v, want near the right end", got)
	}
	if _, ok := findPeak(nil); ok {
		t.Error("empty input: ok = true")
	}
}

func TestWriteFileWithBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.html")
	read := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	check := func(data, wantBackup string, wantUnchanged bool) {
		t.Helper()
		backup, unchanged, err := writeFileWithBackup(path, []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		if backup != wantBackup || unchanged != wantUnchanged {
			t.Errorf("backup, unchanged = %q, %v, want %q, %v", backup, unchanged, wantBackup, wantUnchanged)
		}
		if got := read(path); got != data {
			t.Errorf("content = %q, want %q", got, data)
		}
	}

	check("one", "", false) // new file: no backup
	check("two", path+"~", false)
	if got := read(path + "~"); got != "one" {
		t.Errorf("backup content = %q, want %q", got, "one")
	}
	check("two", "", true) // unchanged: nothing written, backup kept
	if got := read(path + "~"); got != "one" {
		t.Errorf("backup after unchanged write = %q, want %q", got, "one")
	}
	check("three", path+"~", false) // older backup replaced
	if got := read(path + "~"); got != "two" {
		t.Errorf("backup content = %q, want %q", got, "two")
	}
	// No temporary files are left behind.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("directory has %d entries, want 2", len(entries))
	}
}

func TestFullStops(t *testing.T) {
	full := []float64{1, 1.4, 2, 2.8, 4, 5.6, 8, 11, 16, 22, 32, 45, 64}
	for _, f := range full {
		if !isFullStop(f) {
			t.Errorf("isFullStop(%g) = false, want true", f)
		}
	}
	notFull := []float64{1.2, 1.7, 1.8, 1.9, 2.2, 2.4, 2.5, 3.2, 3.4, 3.5, 4.5, 4.8, 5, 6.3, 6.7, 7.1, 9, 9.5, 10, 13, 14, 18, 20, 0}
	for _, f := range notFull {
		if isFullStop(f) {
			t.Errorf("isFullStop(%g) = true, want false", f)
		}
	}

	var images []*imageResult
	for _, f := range []float64{1.9, 2, 2.2, 2.5, 2.8, 3.2, 3.5, 4, 4.5, 5, 5.6, 6.3, 7.1, 8, 9, 10, 11} {
		images = append(images, &imageResult{meta: imageMeta{fNumber: f}})
	}
	var got []string
	for _, r := range selectFullStops(images) {
		got = append(got, fmt.Sprintf("%g", r.meta.fNumber))
	}
	if g, want := strings.Join(got, " "), "1.9 2 2.8 4 5.6 8 11"; g != want {
		t.Errorf("selectFullStops = %s, want %s", g, want)
	}
	// Smallest and largest f-number are kept even if not full stops.
	images = images[2:15] // f/2.2 ... f/9
	got = nil
	for _, r := range selectFullStops(images) {
		got = append(got, fmt.Sprintf("%g", r.meta.fNumber))
	}
	if g, want := strings.Join(got, " "), "2.2 2.8 4 5.6 8 9"; g != want {
		t.Errorf("selectFullStops = %s, want %s", g, want)
	}
}

func TestRobustMax(t *testing.T) {
	tests := []struct {
		v    []float64
		want float64
	}{
		{[]float64{0.417, 0.394, 0.417, 0.448, 0.417, 0.415}, 0.417}, // isolated spike removed
		{[]float64{0.195, 0.228, 0.251, 0.258, 0.257, 0.250}, 0.257}, // narrow genuine peak kept
		{[]float64{0.1, 0.2, 0.3, 0.4}, 0.3},                         // rising: end value alone not trusted
		{[]float64{0.5, 0.4, 0.1}, 0.4},
		{[]float64{0.2, 0.3}, 0.3},
		{[]float64{0.25}, 0.25},
	}
	for _, tc := range tests {
		if got := robustMax(tc.v); got != tc.want {
			t.Errorf("robustMax(%v) = %g, want %g", tc.v, got, tc.want)
		}
	}
	if got := robustMax(nil); !math.IsNaN(got) {
		t.Errorf("robustMax(nil) = %g, want NaN", got)
	}
}

func TestNoNegativeZero(t *testing.T) {
	for in, want := range map[string]string{"-0.00": "0.00", "+0.00": "0.00", "-0": "0", "+0": "0", "-0.01": "-0.01", "+12": "+12", "0.50": "0.50"} {
		if got := noNegativeZero(in); got != want {
			t.Errorf("noNegativeZero(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFitToData(t *testing.T) {
	// Image width 100 px, 1 px = 1 unit; xs are positions from the left edge.
	img := func(xs ...float64) *imageResult {
		r := &imageResult{}
		for _, x := range xs {
			r.segments = append(r.segments, segment{midpoint: [2]float64{x, 0}, sfr: []*sfrResult{{}}})
		}
		// A segment without any result does not count.
		r.segments = append(r.segments, segment{midpoint: [2]float64{0, 0}, sfr: []*sfrResult{nil}})
		return r
	}
	images := []*imageResult{img(35, 50, 62), img(36, 64)}
	tests := []struct {
		center bool
		lo, hi float64
	}{
		{true, -15, 15},
		{false, 35, 64},
	}
	for _, tc := range tests {
		a := xAxis{center: tc.center, width: 100}.fitToData(images)
		if a.lo != tc.lo || a.hi != tc.hi {
			t.Errorf("center=%v: range %g..%g, want %g..%g", tc.center, a.lo, a.hi, tc.lo, tc.hi)
		}
	}
	if a := (xAxis{width: 100}).fitToData([]*imageResult{img(40)}); a.lo != 0 || a.hi != 0 {
		t.Errorf("single position: range %g..%g, want the sensor range", a.lo, a.hi)
	}
}

func TestFStopTicker(t *testing.T) {
	labels := func(ticks []plot.Tick) []string {
		var l []string
		for _, tk := range ticks {
			if tk.Label != "" {
				l = append(l, tk.Label)
			}
		}
		return l
	}
	tests := []struct {
		lo, hi float64 // f-numbers
		extra  []float64
		want   string
	}{
		{1.8, 11, nil, "f/2 f/2.8 f/4 f/5.6 f/8 f/11"},
		{1.4, 1.4, nil, "f/1.4"},
		{6.3, 13, nil, "f/8 f/11"},
		// Fewer than two full stops: the measured f-numbers are labeled, too.
		{2.4, 3.5, []float64{2.5, 2.8, 3.2}, "f/2.8 f/2.5 f/3.2"},
	}
	for _, tc := range tests {
		ticks := fStopTicker{extra: tc.extra}.Ticks(stops(tc.lo), stops(tc.hi))
		if got := strings.Join(labels(ticks), " "); got != tc.want {
			t.Errorf("f/%g–f/%g: labels %q, want %q", tc.lo, tc.hi, got, tc.want)
		}
	}
}
