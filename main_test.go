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
