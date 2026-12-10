package main

import "testing"

func TestParseArgsOutputDir(t *testing.T) {
	for _, args := range [][]string{
		{"-o", "out", "a.nef"},
		{"-oout", "a.nef"},
		{"--output-dir", "out", "a.nef"},
		{"--output-dir=out", "a.nef"},
		{"a.nef", "--out", "out"},
	} {
		o := parseArgs(args)
		if o.outputDir != "out" || len(o.images) != 1 || o.images[0] != "a.nef" {
			t.Errorf("parseArgs(%q): outputDir %q, images %q", args, o.outputDir, o.images)
		}
	}
}

func TestParseArgsSingle(t *testing.T) {
	o := parseArgs([]string{"--single", "--sfr-at", "-10,0,2.5", "--sfr-max", "2", "a.nef"})
	if !o.single || o.sfrMax != 2 || len(o.images) != 1 {
		t.Errorf("single %v, sfrMax %g, images %q", o.single, o.sfrMax, o.images)
	}
	if want := []float64{-10, 0, 2.5}; len(o.sfrAt) != 3 || o.sfrAt[0] != want[0] || o.sfrAt[1] != want[1] || o.sfrAt[2] != want[2] {
		t.Errorf("sfrAt %v, want %v", o.sfrAt, want)
	}
	if o := parseArgs([]string{"--single", "a.nef"}); o.sfrMax != 1 || o.sfrAt != nil {
		t.Errorf("defaults: sfrMax %g, sfrAt %v", o.sfrMax, o.sfrAt)
	}
	if o := parseArgs([]string{"--single", "--sfr-max=0.75", "a.nef"}); o.sfrMax != 0.75 {
		t.Errorf("--sfr-max=0.75: sfrMax %g", o.sfrMax)
	}
}

func TestLooksNumericList(t *testing.T) {
	for s, want := range map[string]bool{"-10": true, "-10,0,10": true, "-5, 5": true, "-o": false, "-1,x": false, "--single": false} {
		if got := looksNumericList(s); got != want {
			t.Errorf("looksNumericList(%q) = %v, want %v", s, got, want)
		}
	}
}
