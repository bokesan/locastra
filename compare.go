package main

// Comparison reports: several lenses on one camera (--compare lens) or one
// lens on several cameras (--compare camera). Each compared lens or camera
// is a series, i.e. one report group (camera, lens and focal length) with
// its images sorted by f-number.

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"html/template"
	"image/color"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gonum.org/v1/plot"
	"gonum.org/v1/plot/plotter"
	"gonum.org/v1/plot/vg"
	"gonum.org/v1/plot/vg/draw"
)

// comparison is the set of series that go into one comparison report.
type comparison struct {
	by           string // "lens" or "camera": what differs between the series
	camera, lens string // the common camera (by lens) or lens (by camera)
	focalMM      float64
	series       []*reportGroup
}

// groupComparisons groups the report groups into comparisons (in order of
// first appearance): by camera when comparing lenses, by lens and focal
// length when comparing cameras.
func groupComparisons(groups []*reportGroup, by string) []*comparison {
	var comps []*comparison
	byKey := map[string]*comparison{}
	for _, g := range groups {
		k := g.camera
		if by == "camera" {
			k = fmt.Sprintf("%s\x00%g", g.lens, g.focalMM)
		}
		c := byKey[k]
		if c == nil {
			c = &comparison{by: by, camera: g.camera, lens: g.lens, focalMM: g.focalMM}
			byKey[k] = c
			comps = append(comps, c)
		}
		c.series = append(c.series, g)
	}
	return comps
}

func lensName(lens string) string {
	if lens == "" {
		return "unknown lens"
	}
	return lens
}

// lensWithFocal names the lens and, unless the name contains it, the focal
// length.
func lensWithFocal(lens string, focalMM float64) string {
	if lensNamesFocalLength(lens, focalMM) {
		return lensName(lens)
	}
	return fmt.Sprintf("%s · %g mm", lensName(lens), focalMM)
}

func (c *comparison) title() string {
	if c.by == "camera" {
		return "Camera comparison · " + lensWithFocal(c.lens, c.focalMM)
	}
	return "Lens comparison · " + c.camera
}

// seriesName names a series by what differs between the series.
func (c *comparison) seriesName(g *reportGroup) string {
	if c.by == "camera" {
		return g.camera
	}
	return lensWithFocal(g.lens, g.focalMM)
}

// fileName derives the report file name (with extension ext).
func (c *comparison) fileName(ext string) string {
	var name string
	if c.by == "camera" {
		name = c.lens
		if !lensNamesFocalLength(c.lens, c.focalMM) {
			name += fmt.Sprintf("_%gmm", c.focalMM)
		}
		name += "_camera_comparison"
	} else {
		name = c.camera + "_lens_comparison"
	}
	name = fileNameUnsafe.ReplaceAllString(name, "_")
	return strings.Trim(name, "_.") + ext
}

// comparisonProblems returns the reasons a comparison cannot be made: lp/mm
// values, and so the pixel pitch, are needed to compare cameras.
func comparisonProblems(comps []*comparison) []string {
	var problems []string
	for _, c := range comps {
		if c.by != "camera" {
			continue
		}
		for _, g := range c.series {
			if !hasPitch(g) {
				problems = append(problems, fmt.Sprintf("%s: pixel pitch unknown; comparing cameras needs it (add the camera to the camera configuration)", g.camera))
			}
		}
	}
	return problems
}

func hasPitch(g *reportGroup) bool {
	for _, r := range g.images {
		if r.src.pixelPitch <= 0 {
			return false
		}
	}
	return true
}

// mtfUnit converts MTF50 values (cycles/pixel) to the unit of a report.
type mtfUnit struct {
	lpmm bool // line pairs per millimeter instead of cycles/pixel
}

func (u mtfUnit) value(r *imageResult, cyPx float64) float64 {
	if u.lpmm {
		return cyPx * 1000 / r.src.pixelPitch
	}
	return cyPx
}

func (u mtfUnit) name() string {
	if u.lpmm {
		return "lp/mm"
	}
	return "cycles/pixel"
}

func (u mtfUnit) format(v float64) string {
	if u.lpmm {
		return fmt.Sprintf("%.1f", v)
	}
	return fmt.Sprintf("%.4f", v)
}

// roundUp rounds the largest value up to a suitable axis maximum.
func (u mtfUnit) roundUp(v float64) float64 {
	if u.lpmm {
		return math.Max(10, math.Ceil(v/10)*10)
	}
	return math.Max(0.1, math.Ceil(v/0.05)*0.05)
}

// setupAxis configures the Y axis for values in this unit, from 0 to yMax.
func (u mtfUnit) setupAxis(p *plot.Plot, label string, yMax float64) {
	if !u.lpmm {
		setupMTFAxis(p, yMax)
	} else {
		p.Y.Min, p.Y.Max = 0, yMax
		p.Y.Tick.Marker = stepTicker{step: niceStep(yMax / 5), minor: 2}
	}
	p.Y.Label.Text = label + " (" + u.name() + ")"
}

// niceStep rounds a tick step up to 1, 2 or 5 times a power of ten.
func niceStep(v float64) float64 {
	if v <= 0 {
		return 1
	}
	e := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 5, 10} {
		if v <= m*e*(1+1e-9) {
			return m * e
		}
	}
	return 10 * e
}

// seriesColors are the line colors of the series (Tableau 10).
var seriesColors = []color.Color{
	color.RGBA{R: 0x1f, G: 0x77, B: 0xb4, A: 0xff},
	color.RGBA{R: 0xff, G: 0x7f, B: 0x0e, A: 0xff},
	color.RGBA{R: 0x2c, G: 0xa0, B: 0x2c, A: 0xff},
	color.RGBA{R: 0xd6, G: 0x27, B: 0x28, A: 0xff},
	color.RGBA{R: 0x94, G: 0x67, B: 0xbd, A: 0xff},
	color.RGBA{R: 0x8c, G: 0x56, B: 0x4b, A: 0xff},
	color.RGBA{R: 0xe3, G: 0x77, B: 0xc2, A: 0xff},
	color.RGBA{R: 0x7f, G: 0x7f, B: 0x7f, A: 0xff},
	color.RGBA{R: 0xbc, G: 0xbd, B: 0x22, A: 0xff},
	color.RGBA{R: 0x17, G: 0xbe, B: 0xcf, A: 0xff},
}

// styleSeries sets the color of series i; beyond ten series, lines are
// dashed, too.
func styleSeries(l *draw.LineStyle, i int) {
	l.Color = seriesColors[i%len(seriesColors)]
	l.Width = curveWidth
	if i >= len(seriesColors) {
		l.Dashes = []vg.Length{vg.Points(5), vg.Points(2.5)}
	}
}

// channelIndex returns the index of the named channel of r, or -1.
func channelIndex(r *imageResult, name string) int {
	for i, ch := range r.channels {
		if ch.name == name {
			return i
		}
	}
	return -1
}

// commonChannels returns the channel names that all images share, in the
// order of the first image.
func (c *comparison) commonChannels() []string {
	var names []string
	first := c.series[0].images[0]
	for _, ch := range first.channels {
		all := true
		for _, g := range c.series {
			for _, r := range g.images {
				if channelIndex(r, ch.name) < 0 {
					all = false
				}
			}
		}
		if all {
			names = append(names, ch.name)
		}
	}
	return names
}

// aperture is a column of the comparison: an f-number, or each series'
// widest aperture.
type aperture struct {
	label     string
	stops     float64
	wideOpen  bool
	perSeries []*imageResult // nil where a series has no image
}

// apertures returns the f-numbers that occur in any series, sorted, each
// with the image of every series taken at it.
func (c *comparison) apertures() []*aperture {
	byStops := map[float64]*aperture{}
	var aps []*aperture
	for i, g := range c.series {
		for _, r := range g.images {
			s := math.Round(stops(r.meta.fNumber)*1e6) / 1e6
			a := byStops[s]
			if a == nil {
				a = &aperture{label: fmt.Sprintf("f/%g", r.meta.fNumber), stops: s, perSeries: make([]*imageResult, len(c.series))}
				byStops[s] = a
				aps = append(aps, a)
			}
			// Nominally equal f-numbers (5.6 and 5.7) share a column; keep
			// the first image.
			if a.perSeries[i] == nil {
				a.perSeries[i] = r
			}
		}
	}
	sort.Slice(aps, func(i, j int) bool { return aps[i].stops < aps[j].stops })
	return aps
}

// wideOpen returns the column of each series' widest aperture.
func (c *comparison) wideOpen() *aperture {
	a := &aperture{label: "Wide open", wideOpen: true}
	for _, g := range c.series {
		a.perSeries = append(a.perSeries, g.images[0])
	}
	return a
}

func (a *aperture) count() int {
	n := 0
	for _, r := range a.perSeries {
		if r != nil {
			n++
		}
	}
	return n
}

// peakValue returns the peak MTF50 of the named channel of r in unit u.
func peakValue(r *imageResult, name string, u mtfUnit) (float64, bool) {
	c := channelIndex(r, name)
	if c < 0 {
		return 0, false
	}
	peak, n := peakMTF50(r, c)
	if n == 0 {
		return 0, false
	}
	return u.value(r, peak), true
}

type matrixCell struct {
	Text string
	Best bool
}

type matrixRow struct {
	Series string
	Cells  []matrixCell
}

type summaryMatrix struct {
	Unit    string
	Columns []string
	Rows    []matrixRow
}

// matrix tabulates the peak Y MTF50 in unit u: one row per series, one
// column per aperture; the best value of each column is marked.
func (c *comparison) matrix(aps []*aperture, u mtfUnit) summaryMatrix {
	m := summaryMatrix{Unit: u.name()}
	for _, a := range aps {
		m.Columns = append(m.Columns, a.label)
	}
	for _, g := range c.series {
		m.Rows = append(m.Rows, matrixRow{Series: c.seriesName(g), Cells: make([]matrixCell, len(aps))})
	}
	for j, a := range aps {
		best, bestRow, n := 0.0, -1, 0
		for i, r := range a.perSeries {
			cell := &m.Rows[i].Cells[j]
			cell.Text = "–"
			if r == nil {
				continue
			}
			v, ok := peakValue(r, "Y", u)
			if !ok {
				continue
			}
			cell.Text = u.format(v)
			if a.wideOpen {
				cell.Text += fmt.Sprintf(" (f/%g)", r.meta.fNumber)
			}
			n++
			if bestRow < 0 || v > best {
				best, bestRow = v, i
			}
		}
		if n > 1 {
			m.Rows[bestRow].Cells[j].Best = true
		}
	}
	return m
}

// compareAxes returns the X axis of each series, all in the same unit:
// millimeters only if the pixel pitch of every series is known.
func (c *comparison) compareAxes(o reportOptions) []xAxis {
	oo := o
	for _, g := range c.series {
		if !hasPitch(g) {
			oo.xMM = false
		}
	}
	axes := make([]xAxis, len(c.series))
	for i, g := range c.series {
		axes[i] = newXAxis(oo, g.images[0])
	}
	return axes
}

// peakScales returns the scale of the peak positions of each series. Like
// the axes, they all have the same unit.
func (c *comparison) peakScales(o reportOptions, axes []xAxis) []peakScale {
	scales := make([]peakScale, len(c.series))
	for i, g := range c.series {
		scales[i] = newPeakScale(o, g.images[0])
		scales[i].ax = axes[i]
	}
	return scales
}

// yPeakOn returns the Y peak position of r on scale ps.
func yPeakOn(r *imageResult, ps peakScale) (float64, bool) {
	c := channelIndex(r, "Y")
	if c < 0 {
		return 0, false
	}
	return ps.peak(r, c)
}

// yPeak returns the Y peak position of r on axis ax.
func yPeak(r *imageResult, ax xAxis) (float64, bool) {
	c := channelIndex(r, "Y")
	if c < 0 {
		return 0, false
	}
	return peakPosition(r, c, ax)
}

// channelPeak is the peak position of a channel on a peakScale.
type channelPeak struct {
	name string
	x    float64
}

// orderedPeaks returns the peaks of the named channels of r on scale ps in
// ascending order; ok is false unless all of them have a peak, since the
// spread of only some would be too small.
func orderedPeaks(r *imageResult, names []string, ps peakScale) (peaks []channelPeak, ok bool) {
	for _, name := range names {
		c := channelIndex(r, name)
		if c < 0 {
			return nil, false
		}
		x, ok := ps.peak(r, c)
		if !ok {
			return nil, false
		}
		peaks = append(peaks, channelPeak{name, x})
	}
	slices.SortStableFunc(peaks, func(a, b channelPeak) int { return cmp.Compare(a.x, b.x) })
	return peaks, len(peaks) > 0
}

// peakSpread returns the distance on scale ps between the lowest and the
// highest peak of the named channels of r; ok is false unless all of them
// have a peak.
func peakSpread(r *imageResult, names []string, ps peakScale) (spread float64, ok bool) {
	peaks, ok := orderedPeaks(r, names, ps)
	if !ok {
		return 0, false
	}
	return peaks[len(peaks)-1].x - peaks[0].x, true
}

// overlayCurve returns the Y MTF50 curve of r in unit u, shifted so that
// its peak is at 0 if align is set.
func overlayCurve(r *imageResult, ax xAxis, u mtfUnit, align bool) (plotter.XYs, bool) {
	c := channelIndex(r, "Y")
	if c < 0 {
		return nil, false
	}
	shift := 0.0
	if align {
		x, ok := yPeak(r, ax)
		if !ok {
			return nil, false
		}
		shift = x
	}
	pts := mtfPoints(r, c, ax)
	for i := range pts {
		pts[i].X -= shift
		pts[i].Y = u.value(r, pts[i].Y)
	}
	return pts, len(pts) > 0
}

// overlayRange returns the common X range of the overlay graphs: the
// widest sensor, or (with --x-range data, and always when the curves are
// aligned) the range of the data points; symmetric around 0 if the origin
// is the image center or the curves are aligned.
func (c *comparison) overlayRange(axes []xAxis, aps []*aperture, u mtfUnit, o reportOptions) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	if !o.xData && !o.align {
		for _, ax := range axes {
			lo, hi = math.Min(lo, ax.pos(0)), math.Max(hi, ax.pos(ax.width))
		}
		return lo, hi
	}
	for _, a := range aps {
		for i, r := range a.perSeries {
			if r == nil {
				continue
			}
			pts, _ := overlayCurve(r, axes[i], u, o.align)
			for _, p := range pts {
				lo, hi = math.Min(lo, p.X), math.Max(hi, p.X)
			}
		}
	}
	if lo >= hi {
		return axes[0].pos(0), axes[0].pos(axes[0].width)
	}
	if o.xCenter || o.align {
		lim := math.Max(-lo, hi)
		lo, hi = -lim, lim
	}
	return lo, hi
}

// overlayGraph plots the Y MTF50 of every series at one aperture.
func (c *comparison) overlayGraph(a *aperture, axes []xAxis, scales []peakScale, lo, hi float64, u mtfUnit, yMax float64, align bool) (template.HTML, error) {
	p := plot.New()
	p.Title.Text = a.label
	p.Title.TextStyle.Font.Size = vg.Points(14)
	ax := axes[0]
	ax.lo, ax.hi = lo, hi
	ax.setup(p)
	if align {
		p.X.Label.Text = "X offset from the Y peak (" + ax.unit() + ")"
	}
	u.setupAxis(p, "MTF50 Y", yMax)
	p.Add(plotter.NewGrid())

	legend := plot.NewLegend()
	legend.Top = true
	legend.Left = true
	legend.ThumbnailWidth = vg.Points(18)
	legend.Padding = vg.Points(2.5)
	for i, r := range a.perSeries {
		if r == nil {
			continue
		}
		pts, ok := overlayCurve(r, axes[i], u, align)
		if !ok {
			continue
		}
		line, err := plotter.NewLine(pts)
		if err != nil {
			return "", err
		}
		styleSeries(&line.LineStyle, i)
		p.Add(line)
		label := c.seriesName(c.series[i])
		if a.wideOpen {
			label += fmt.Sprintf(" (f/%g)", r.meta.fNumber)
		}
		if x, ok := yPeakOn(r, scales[i]); ok && !align {
			label += fmt.Sprintf(": %s %s%s", scales[i].format(x), scales[i].unit(), scales[i].percent(x, true))
		}
		legend.Add(label, line)
	}
	return renderSVGLegendBelow(p, &legend)
}

// byApertureGraph plots one value per image over the aperture, one line
// per series. value returns false where there is no value.
func (c *comparison) byApertureGraph(title string, value func(r *imageResult, series int) (float64, bool), setupY func(p *plot.Plot)) (template.HTML, error) {
	p := plot.New()
	p.Title.Text = title
	p.Title.TextStyle.Font.Size = vg.Points(14)
	setupY(p)
	p.X.Label.Text = "Aperture"
	var fNums []float64
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, g := range c.series {
		for _, r := range g.images {
			fNums = append(fNums, r.meta.fNumber)
			lo, hi = math.Min(lo, stops(r.meta.fNumber)), math.Max(hi, stops(r.meta.fNumber))
		}
	}
	p.X.Min, p.X.Max = lo-1.0/3, hi+1.0/3
	p.X.Tick.Marker = fStopTicker{extra: fNums}
	p.Add(plotter.NewGrid())

	legend := plot.NewLegend()
	legend.Top = true
	legend.Left = true
	legend.ThumbnailWidth = vg.Points(18)
	legend.Padding = vg.Points(2.5)
	for i, g := range c.series {
		var pts plotter.XYs
		for _, r := range g.images {
			if v, ok := value(r, i); ok {
				pts = append(pts, plotter.XY{X: stops(r.meta.fNumber), Y: v})
			}
		}
		if len(pts) == 0 {
			continue
		}
		line, points, err := plotter.NewLinePoints(pts)
		if err != nil {
			return "", err
		}
		styleSeries(&line.LineStyle, i)
		points.Color = line.Color
		points.Shape = draw.CircleGlyph{}
		points.Radius = vg.Points(2.5)
		p.Add(line, points)
		legend.Add(c.seriesName(g), line, points)
	}
	return renderSVGLegendBelow(p, &legend)
}

type seriesInfo struct {
	Name, Apertures, Pitch, CFA, Decoder string
	Images                               int
}

type focusShiftRow struct {
	Series, Widest, WidestPeak, Smallest, SmallestPeak, Shift, Range string
}

type comparisonData struct {
	Title, Common, CommonLabel, Compared, Params, GraphSettings string
	ByCamera, MixedFocal, Aligned                               bool
	Series                                                      []seriesInfo
	Matrices                                                    []summaryMatrix
	ApertureGraphs, Overlays                                    []template.HTML
	CAGraph                                                     template.HTML
	Unit, XUnit, XDescription                                   string
	Target                                                      string // "" if the geometry is unknown
	FocusShift                                                  []focusShiftRow
}

// writeComparison writes the comparison report of c into dir. It returns
// the file path, the path of the backup of a previous report ("" if none)
// and whether an existing report was left unchanged.
func writeComparison(dir string, c *comparison, p analyzeParams, o reportOptions) (path, backup string, unchanged bool, err error) {
	if len(c.series) == 0 {
		return "", "", false, errors.New("empty comparison")
	}
	pitchKnown := true
	for _, g := range c.series {
		pitchKnown = pitchKnown && hasPitch(g)
	}
	// Cameras are compared in lp/mm; lenses on one camera in cycles/pixel.
	u := mtfUnit{lpmm: c.by == "camera"}
	if c.by == "camera" && !pitchKnown {
		return "", "", false, errors.New("comparing cameras needs the pixel pitch of every camera")
	}
	axes := c.compareAxes(o)
	scales := c.peakScales(o, axes)
	aps := c.apertures()
	wide := c.wideOpen()
	chans := c.commonChannels()

	d := comparisonData{
		Title:    c.title(),
		ByCamera: c.by == "camera",
		Aligned:  o.align,
		Unit:     u.name(),
		XUnit:    scales[0].unit(),
		Params: fmt.Sprintf("%dx oversampling, %g px segments every %g px, ROI ±%d px",
			p.oversample, p.segmentLength, p.segmentStep, p.roiHalfHeight),
		XDescription: scales[0].description(),
	}
	if scales[0].depth() {
		d.Target = scales[0].target.describe()
	}
	if c.by == "camera" {
		d.CommonLabel, d.Common, d.Compared = "Lens", lensWithFocal(c.lens, c.focalMM), "cameras"
	} else {
		d.CommonLabel, d.Common, d.Compared = "Camera", c.camera, "lenses"
		for _, g := range c.series {
			d.MixedFocal = d.MixedFocal || g.focalMM != c.series[0].focalMM
		}
	}

	for _, g := range c.series {
		first, last := g.images[0], g.images[len(g.images)-1]
		info := seriesInfo{
			Name:    c.seriesName(g),
			Images:  len(g.images),
			CFA:     first.src.cfa.String(),
			Decoder: first.src.decoder,
			Pitch:   "unknown",
		}
		info.Apertures = fmt.Sprintf("f/%g", first.meta.fNumber)
		if len(g.images) > 1 {
			info.Apertures += fmt.Sprintf("–f/%g", last.meta.fNumber)
		}
		if first.src.pixelPitch > 0 {
			info.Pitch = fmt.Sprintf("%g µm", first.src.pixelPitch)
		}
		d.Series = append(d.Series, info)
	}

	// Summary matrices: the report's unit first, then the other one if
	// available. Columns: wide open, and the apertures that at least two
	// series share (with a single series, all of them).
	cols := []*aperture{wide}
	for _, a := range aps {
		if a.count() >= min(2, len(c.series)) {
			cols = append(cols, a)
		}
	}
	d.Matrices = append(d.Matrices, c.matrix(cols, u))
	if !u.lpmm && pitchKnown {
		d.Matrices = append(d.Matrices, c.matrix(cols, mtfUnit{lpmm: true}))
	} else if u.lpmm {
		d.Matrices = append(d.Matrices, c.matrix(cols, mtfUnit{}))
	}

	// Common Y range of all MTF graphs.
	yMax := 0.0
	for _, g := range c.series {
		for _, r := range g.images {
			for _, s := range r.segments {
				for _, res := range s.sfr {
					if res != nil {
						yMax = math.Max(yMax, u.value(r, res.mtf50))
					}
				}
			}
		}
	}
	yMax = u.roundUp(yMax)

	// Peak MTF50 by aperture: Y first, then the color channels.
	order := []string{"Y"}
	for _, ch := range chans {
		if ch != "Y" {
			order = append(order, ch)
		}
	}
	for _, ch := range order {
		if !slices.Contains(chans, ch) {
			continue
		}
		svg, err := c.byApertureGraph("Peak MTF50 by aperture — "+ch,
			func(r *imageResult, _ int) (float64, bool) { return peakValue(r, ch, u) },
			func(pl *plot.Plot) { u.setupAxis(pl, "Peak MTF50", yMax) })
		if err != nil {
			return "", "", false, err
		}
		d.ApertureGraphs = append(d.ApertureGraphs, svg)
	}

	// Axial CA by aperture: the spread of the color channels' peaks.
	if colors := order[1:]; len(colors) > 1 {
		value := func(r *imageResult, series int) (float64, bool) {
			return peakSpread(r, colors, scales[series])
		}
		// From 0 to the largest value, at least 0.2 mm or 40 px on the
		// sensor, or 0.1% of the target distance.
		caMax := 0.2
		if scales[0].depth() {
			caMax = scales[0].target.distance / 1000
		} else if axes[0].mmPerPx == 0 {
			caMax = 40
		}
		for i, g := range c.series {
			for _, r := range g.images {
				if v, ok := value(r, i); ok {
					caMax = math.Max(caMax, v)
				}
			}
		}
		step := niceStep(caMax / 5)
		caMax = math.Ceil(caMax/step+0.25) * step
		d.CAGraph, err = c.byApertureGraph("Axial CA by aperture", value,
			func(pl *plot.Plot) {
				pl.Y.Min, pl.Y.Max = 0, caMax
				pl.Y.Label.Text = "Color peak spread (" + scales[0].unit() + ")"
				pl.Y.Tick.Marker = stepTicker{step: step, minor: 2}
			})
		if err != nil {
			return "", "", false, err
		}
	}

	// Overlays: wide open (unless all series share the widest aperture),
	// then every aperture that at least two series have (with a single
	// series, all of them).
	var overlays []*aperture
	sameWide := true
	for _, r := range wide.perSeries {
		sameWide = sameWide && stops(r.meta.fNumber) == stops(wide.perSeries[0].meta.fNumber)
	}
	if !sameWide {
		overlays = append(overlays, wide)
	}
	for _, a := range aps {
		if a.count() >= min(2, len(c.series)) {
			overlays = append(overlays, a)
		}
	}
	lo, hi := c.overlayRange(axes, overlays, u, o)
	for _, a := range overlays {
		svg, err := c.overlayGraph(a, axes, scales, lo, hi, u, yMax, o.align)
		if err != nil {
			return "", "", false, err
		}
		d.Overlays = append(d.Overlays, svg)
	}
	d.GraphSettings = comparisonGraphSettings(axes[0], o, lo, hi)

	// Focus shift: Y peak positions at the widest and smallest aperture.
	for i, g := range c.series {
		ps := scales[i]
		first, last := g.images[0], g.images[len(g.images)-1]
		row := focusShiftRow{
			Series:   c.seriesName(g),
			Widest:   fmt.Sprintf("f/%g", first.meta.fNumber),
			Smallest: fmt.Sprintf("f/%g", last.meta.fNumber),
		}
		row.WidestPeak, row.SmallestPeak, row.Shift, row.Range = "–", "–", "–", "–"
		x0, ok0 := yPeakOn(first, ps)
		x1, ok1 := yPeakOn(last, ps)
		if ok0 {
			row.WidestPeak = ps.format(x0)
		}
		if ok1 {
			row.SmallestPeak = ps.format(x1)
		}
		if ok0 && ok1 && len(g.images) > 1 {
			row.Shift = ps.formatDelta(x1-x0) + ps.percent(x1-x0, true)
		}
		pLo, pHi, n := math.Inf(1), math.Inf(-1), 0
		for _, r := range g.images {
			if x, ok := yPeakOn(r, ps); ok {
				pLo, pHi, n = math.Min(pLo, x), math.Max(pHi, x), n+1
			}
		}
		if n > 1 {
			row.Range = ps.formatSpread(pHi-pLo) + ps.percent(pHi-pLo, false)
		}
		d.FocusShift = append(d.FocusShift, row)
	}

	var buf bytes.Buffer
	if err := comparisonTemplate.Execute(&buf, d); err != nil {
		return "", "", false, err
	}
	path = filepath.Join(dir, c.fileName(".html"))
	backup, unchanged, err = writeFileWithBackup(path, buf.Bytes())
	return path, backup, unchanged, err
}

// comparisonGraphSettings describes the X axis of the overlay graphs and
// the options selecting it.
func comparisonGraphSettings(ax xAxis, o reportOptions, lo, hi float64) string {
	origin := "--x-origin left"
	if ax.center {
		origin = "--x-origin center"
	}
	var s string
	if o.align {
		s = fmt.Sprintf("X in %s on the sensor, relative to each curve's Y peak (--x-unit %s, --align peak)",
			map[string]string{"mm": "millimeters", "px": "pixels"}[ax.unit()], ax.unit())
	} else {
		s = fmt.Sprintf("X in %s (--x-unit %s, %s, --align none)", ax.description(), ax.unit(), origin)
	}
	if o.xData || o.align {
		s += fmt.Sprintf("; X range %s to %s %s, covering the data points", ax.format(lo), ax.format(hi), ax.unit())
		if !o.align {
			s += " (--x-range data)"
		}
		return s
	}
	return s + "; X range covering the widest sensor (--x-range sensor)"
}

var comparisonTemplate = template.Must(template.New("comparison").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="LoCAstra">
<title>{{.Title}}</title>
` + reportStyle + `<style>
  td.best { font-weight: 700; }
</style>
</head>
<body>
<h1>{{.Title}}</h1>
<dl class="info">
  <dt>{{.CommonLabel}}</dt><dd>{{.Common}}</dd>
  {{if .Target}}<dt>Target</dt><dd>{{.Target}}</dd>{{end}}
  <dt>Analysis</dt><dd>{{.Params}}</dd>
  <dt>Graphs</dt><dd>{{.GraphSettings}}</dd>
</dl>
<table>
<thead><tr>
  <th>{{if .ByCamera}}Camera{{else}}Lens{{end}}</th><th>Apertures</th><th class="num">Images</th><th class="num">Pixel pitch</th><th>CFA</th><th>Raw decoder</th>
</tr></thead>
<tbody>
{{range .Series}}<tr>
  <td>{{.Name}}</td><td>{{.Apertures}}</td><td class="num">{{.Images}}</td><td class="num">{{.Pitch}}</td><td>{{.CFA}}</td><td>{{.Decoder}}</td>
</tr>
{{end}}</tbody>
</table>
<p class="note">Sagittal MTF only: the edge runs horizontally through the
image center, i.e. along the image radius, so all values are sagittal
(radial detail). The tangential MTF is not measured. Y is the
white-balanced combination of all photosites; R, G and B use only the
photosites of that color.</p>
{{template "fieldCurvature" .Aligned}}{{if .Target}}{{template "targetGeometry"}}{{end}}{{if .ByCamera}}<p class="note">The cameras are compared in line pairs per
millimeter on the sensor, which compare the image detail independently of
the pixel pitch. The values in cycles/pixel (second table) show how much
of each sensor's resolution (at most 0.5 cycles/pixel, the Nyquist
frequency) the lens uses.</p>
{{else if .MixedFocal}}<p class="note">The lenses have different focal
lengths: at the same distance, they show the target at different
magnifications.</p>
{{end}}
<h2>Summary</h2>
{{range .Matrices}}<table>
<caption>Peak MTF50 Y ({{.Unit}})</caption>
<thead><tr><th>{{if $.ByCamera}}Camera{{else}}Lens{{end}}</th>{{range .Columns}}<th class="num">{{.}}</th>{{end}}</tr></thead>
<tbody>
{{range .Rows}}<tr><td>{{.Series}}</td>{{range .Cells}}<td class="num{{if .Best}} best{{end}}">{{.Text}}</td>{{end}}</tr>
{{end}}</tbody>
</table>
{{end}}<p>Peak MTF50: the highest MTF50 along the edge, taken from the running
median of 3 neighboring segments. The best value of each column is shown
in bold.</p>

<h2>Peak MTF50 by aperture</h2>
{{range .ApertureGraphs}}<figure>
{{.}}
</figure>
{{end}}
{{if .CAGraph}}<h2>Axial CA by aperture</h2>
<p>The distance {{if .Target}}along the optical axis between the nearest and the farthest
color channel focus{{else}}between the leftmost and the rightmost color channel peak
along the tilted edge{{end}}, in {{.XUnit}}: a measure of the axial
(longitudinal) chromatic aberration; the smaller, the better. Field
curvature affects it, too (see the note above).</p>
<figure>
{{.CAGraph}}
</figure>
{{end}}
<h2>MTF50 across the image</h2>
<p>MTF50 Y of each {{if .ByCamera}}camera{{else}}lens{{end}} at the same
aperture{{if not .ByCamera}}, and at each lens's widest aperture{{end}}.
{{if .Aligned}}The curves are shifted so that their peaks are at 0: they
compare the height and width of the sharp zone, independently of where
each lens was focused.{{else}}The legends give the position of each
curve's peak, in {{.XDescription}}{{if .Target}}, and
in percent of the target distance{{end}}. Where the curves peak depends on where
the lens was focused on the tilted target, so peak positions of different
series can only be compared if they were taken with the same setup and
focus.{{end}} Field curvature changes the position and shape of the peaks
(see the note above).</p>
{{range .Overlays}}<figure>
{{.}}
</figure>
{{end}}
<h2>Focus shift</h2>
<p>Position of the Y peak at the widest and the smallest aperture, in
{{.XDescription}}; Shift is the difference between the two, Range the
spread of the peak positions of all apertures{{if .Target}}, both also in percent of
the target distance{{end}}. With a tilted target, a
focus shift when stopping down moves the peak along the edge. So does a
change of the field curvature when stopping down (see the note above).</p>
<table>
<thead><tr>
  <th>{{if .ByCamera}}Camera{{else}}Lens{{end}}</th><th>Widest</th><th class="num">Peak</th><th>Smallest</th><th class="num">Peak</th><th class="num">Shift</th><th class="num">Range</th>
</tr></thead>
<tbody>
{{range .FocusShift}}<tr>
  <td>{{.Series}}</td><td>{{.Widest}}</td><td class="num">{{.WidestPeak}}</td><td>{{.Smallest}}</td><td class="num">{{.SmallestPeak}}</td><td class="num">{{.Shift}}</td><td class="num">{{.Range}}</td>
</tr>
{{end}}</tbody>
</table>
<footer>Created with LoCAstra version ` + version + `</footer>
</body>
</html>
` + fieldCurvatureNote))
