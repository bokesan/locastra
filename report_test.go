package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gonum.org/v1/plot"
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
		if got := reportFileName(g); got != tc.want {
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
