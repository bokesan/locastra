package main

// Text version of the report: per camera, lens and focal length, tables of
// the peak MTF50, the axial chromatic aberration (peak offsets of the color
// channels from the Y peak) and the focus shift (peak positions).

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// textTable collects rows and prints them with aligned columns: the first
// column left-aligned, the others right-aligned.
type textTable struct {
	rows [][]string
}

func (t *textTable) add(cells ...string) { t.rows = append(t.rows, cells) }

func (t *textTable) print(w io.Writer, indent string) {
	var widths []int
	for _, r := range t.rows {
		for i, c := range r {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], len([]rune(c)))
		}
	}
	for _, r := range t.rows {
		var sb strings.Builder
		sb.WriteString(indent)
		for i, c := range r {
			pad := strings.Repeat(" ", widths[i]-len([]rune(c)))
			if i == 0 {
				sb.WriteString(c + pad)
			} else {
				sb.WriteString("  " + pad + c)
			}
		}
		fmt.Fprintln(w, strings.TrimRight(sb.String(), " "))
	}
}

// printTextReport writes the text report of all groups.
func printTextReport(w io.Writer, groups []*reportGroup, o reportOptions) {
	for gi, g := range groups {
		if gi > 0 {
			fmt.Fprintln(w)
		}
		printGroupText(w, g, o)
	}
}

func printGroupText(w io.Writer, g *reportGroup, o reportOptions) {
	title := g.title()
	fmt.Fprintln(w, title)
	fmt.Fprintln(w, strings.Repeat("=", len([]rune(title))))

	// Images without results are listed, but cannot contribute.
	var ok []*imageResult
	for _, r := range g.images {
		if r.err == nil && len(r.segments) > 0 {
			ok = append(ok, r)
		}
	}
	if len(ok) == 0 {
		fmt.Fprintln(w, "No valid SFR segments detected.")
		return
	}
	first := ok[0]
	info := fmt.Sprintf("Decoded with %s, CFA %s", first.src.decoder, first.src.cfa)
	if first.src.pixelPitch > 0 {
		info += fmt.Sprintf(", pixel pitch %g µm (%s)", first.src.pixelPitch, first.src.pitchOrigin)
	}
	fmt.Fprintln(w, info)

	var chans []string
	yIdx := -1
	for c, ch := range first.channels {
		chans = append(chans, ch.name)
		if ch.name == "Y" {
			yIdx = c
		}
	}
	ax := newXAxis(o, first)
	fNum := func(r *imageResult) string {
		if r.meta.fNumber > 0 {
			return fmt.Sprintf("f/%g", r.meta.fNumber)
		}
		return "f/?"
	}
	failed := func(t *textTable, r *imageResult, cols int) {
		cells := []string{fNum(r), filepath.Base(r.path)}
		for i := 0; i < cols; i++ {
			cells = append(cells, "–")
		}
		t.add(cells...)
	}

	// Peak MTF50.
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Peak MTF50 (cycles/pixel)")
	var t textTable
	hdr := append([]string{"Aperture", "File"}, chans...)
	hasLpmm := first.src.pixelPitch > 0 && yIdx >= 0
	if hasLpmm {
		hdr = append(hdr, "Y lp/mm")
	}
	t.add(hdr...)
	for _, r := range g.images {
		if r.err != nil || len(r.segments) == 0 {
			failed(&t, r, len(hdr)-2)
			continue
		}
		cells := []string{fNum(r), filepath.Base(r.path)}
		for c := range r.channels {
			if peak, n := peakMTF50(r, c); n > 0 {
				cells = append(cells, fmt.Sprintf("%.4f", peak))
			} else {
				cells = append(cells, "–")
			}
		}
		if hasLpmm {
			if peak, n := peakMTF50(r, yIdx); n > 0 {
				cells = append(cells, fmt.Sprintf("%.1f", peak*1000/r.src.pixelPitch))
			} else {
				cells = append(cells, "–")
			}
		}
		t.add(cells...)
	}
	t.print(w, "  ")

	// Axial CA: peak offsets of the color channels from the Y peak.
	if yIdx >= 0 && len(chans) > 1 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "Axial CA: peak offset from the Y peak (%s)\n", ax.unit())
		var t textTable
		hdr := []string{"Aperture", "File"}
		for _, ch := range chans {
			if ch != "Y" {
				hdr = append(hdr, ch)
			}
		}
		t.add(hdr...)
		for _, r := range g.images {
			if r.err != nil || len(r.segments) == 0 {
				failed(&t, r, len(hdr)-2)
				continue
			}
			cells := []string{fNum(r), filepath.Base(r.path)}
			yPeak, yOK := peakPosition(r, yIdx, ax)
			for c, ch := range r.channels {
				if ch.name == "Y" {
					continue
				}
				if x, ok := peakPosition(r, c, ax); ok && yOK {
					cells = append(cells, ax.formatDelta(x-yPeak))
				} else {
					cells = append(cells, "–")
				}
			}
			t.add(cells...)
		}
		t.print(w, "  ")
	}

	// Focus shift: absolute peak positions.
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Focus shift: peak position (%s, %s)\n", ax.unit(), ax.origin())
	t = textTable{}
	t.add(append([]string{"Aperture", "File"}, chans...)...)
	for _, r := range g.images {
		if r.err != nil || len(r.segments) == 0 {
			failed(&t, r, len(chans))
			continue
		}
		cells := []string{fNum(r), filepath.Base(r.path)}
		for c := range r.channels {
			if x, ok := peakPosition(r, c, ax); ok {
				cells = append(cells, ax.format(x))
			} else {
				cells = append(cells, "–")
			}
		}
		t.add(cells...)
	}
	t.print(w, "  ")
}
