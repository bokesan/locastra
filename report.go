package main

// HTML report generation. Images are grouped by camera, lens and focal
// length; each group becomes one self-contained HTML report containing one
// MTF50-vs-X-position graph per f-number (inline SVG made with gonum/plot).

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"image/color"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gonum.org/v1/plot"
	"gonum.org/v1/plot/font"
	"gonum.org/v1/plot/plotter"
	"gonum.org/v1/plot/vg"
	"gonum.org/v1/plot/vg/draw"
	"gonum.org/v1/plot/vg/vgsvg"
)

// imageResult is the analysis of one input image.
type imageResult struct {
	path     string
	meta     imageMeta
	src      *imageSource
	channels []channel
	wbRef    byte
	wb       []wbMap
	segments []segment
	err      error
}

// reportGroup is the set of images that go into one report.
type reportGroup struct {
	camera, lens string
	focalMM      float64
	images       []*imageResult // sorted by f-number
}

func (g *reportGroup) title() string {
	lens := g.lens
	if lens == "" {
		lens = "unknown lens"
	}
	return fmt.Sprintf("%s · %s · %g mm", g.camera, lens, g.focalMM)
}

func groupKey(m imageMeta) string {
	return fmt.Sprintf("%s\x00%s\x00%g", m.camera, m.lens, m.focalMM)
}

// checkReportInputs verifies that every image has the metadata needed for
// grouping and that no two images share camera, lens, focal length and
// f-number. It returns one message per problem.
func checkReportInputs(paths []string, metas []imageMeta) []string {
	var problems []string
	seen := map[string]string{}
	for i, m := range metas {
		var missing []string
		if m.camera == "" {
			missing = append(missing, "camera")
		}
		if m.focalMM <= 0 {
			missing = append(missing, "focal length")
		}
		if m.fNumber <= 0 {
			missing = append(missing, "f-number")
		}
		if len(missing) > 0 {
			problems = append(problems, fmt.Sprintf("%s: metadata lacks %s", paths[i], strings.Join(missing, ", ")))
			continue
		}
		key := fmt.Sprintf("%s\x00%g", groupKey(m), m.fNumber)
		if prev, ok := seen[key]; ok {
			lens := m.lens
			if lens == "" {
				lens = "unknown lens"
			}
			problems = append(problems, fmt.Sprintf("%s and %s have the same camera, lens, focal length and f-number (%s, %s, %g mm, f/%g)",
				prev, paths[i], m.camera, lens, m.focalMM, m.fNumber))
			continue
		}
		seen[key] = paths[i]
	}
	return problems
}

// groupResults groups the analyzed images by camera, lens and focal length
// (in order of first appearance); within a group images are sorted by
// f-number.
func groupResults(results []*imageResult) []*reportGroup {
	var groups []*reportGroup
	byKey := map[string]*reportGroup{}
	for _, r := range results {
		k := groupKey(r.meta)
		g := byKey[k]
		if g == nil {
			g = &reportGroup{camera: r.meta.camera, lens: r.meta.lens, focalMM: r.meta.focalMM}
			byKey[k] = g
			groups = append(groups, g)
		}
		g.images = append(g.images, r)
	}
	for _, g := range groups {
		sort.SliceStable(g.images, func(i, j int) bool { return g.images[i].meta.fNumber < g.images[j].meta.fNumber })
	}
	return groups
}

// isFullStop reports whether the f-number is a full aperture stop, i.e. a
// power of √2 (1, 1.4, 2, 2.8, 4, 5.6, 8, 11, 16, 22, ...). Nominal
// f-numbers are rounded (5.6 for 5.66, 11 for 11.3), so values within 1/8
// stop of a full stop count as one.
func isFullStop(fNumber float64) bool {
	if fNumber <= 0 {
		return false
	}
	stops := 2 * math.Log2(fNumber) // stops above f/1
	return math.Abs(stops-math.Round(stops)) <= 1.0/8
}

// selectApertures returns the images taken at one of the f-numbers.
func selectApertures(images []*imageResult, fNumbers []float64) []*imageResult {
	var sel []*imageResult
	for _, r := range images {
		for _, f := range fNumbers {
			if math.Abs(stops(r.meta.fNumber)-stops(f)) < 1e-6 {
				sel = append(sel, r)
				break
			}
		}
	}
	return sel
}

// selectFullStops returns the images of the group (sorted by f-number)
// taken at the smallest and largest f-number or at a full stop.
func selectFullStops(images []*imageResult) []*imageResult {
	var sel []*imageResult
	for i, r := range images {
		if i == 0 || i == len(images)-1 || isFullStop(r.meta.fNumber) {
			sel = append(sel, r)
		}
	}
	return sel
}

var channelColors = map[string]color.Color{
	"R": color.RGBA{R: 0xd6, G: 0x27, B: 0x28, A: 0xff},
	"G": color.RGBA{R: 0x2c, G: 0xa0, B: 0x2c, A: 0xff},
	"B": color.RGBA{R: 0x1f, G: 0x77, B: 0xb4, A: 0xff},
	"Y": color.Black,
}

func channelColor(name string, i int) color.Color {
	if c, ok := channelColors[name]; ok {
		return c
	}
	return plotutilColor(i)
}

// plotutilColor gives a fallback color for unusual CFA colors.
func plotutilColor(i int) color.Color {
	pal := []color.Color{
		color.RGBA{R: 0x94, G: 0x67, B: 0xbd, A: 0xff},
		color.RGBA{R: 0x8c, G: 0x56, B: 0x4b, A: 0xff},
		color.RGBA{R: 0xe3, G: 0x77, B: 0xc2, A: 0xff},
		color.RGBA{R: 0x17, G: 0xbe, B: 0xcf, A: 0xff},
	}
	return pal[i%len(pal)]
}

var svgPreamble = regexp.MustCompile(`(?s)^.*?(<svg)`)

// reportOptions controls the presentation of the reports.
type reportOptions struct {
	xCenter bool // X axis origin at the image center instead of the left edge
	xMM     bool // X axis in millimeters (if the pixel pitch is known)
	xData   bool // X axis covers only the data points instead of the sensor
	align   bool // comparison overlays: curves shifted to put the Y peak at 0
	target  targetGeometry
}

// xAxis maps sensor X coordinates (pixels) to graph X positions.
type xAxis struct {
	center  bool
	mmPerPx float64 // 0: axis in pixels
	width   float64 // image width in pixels
	// Graph X range; if both are 0, the full sensor width.
	lo, hi float64
}

// newXAxis returns the X axis for images like r. Millimeters fall back to
// pixels if the pixel pitch is unknown.
func newXAxis(o reportOptions, r *imageResult) xAxis {
	a := xAxis{center: o.xCenter, width: float64(r.src.width)}
	if o.xMM && r.src.pixelPitch > 0 {
		a.mmPerPx = r.src.pixelPitch / 1000
	}
	return a
}

// fitToData restricts the X range of a to the data points of all images,
// symmetric around 0 if the origin is the image center.
func (a xAxis) fitToData(images []*imageResult) xAxis {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, r := range images {
		for _, s := range r.segments {
			for _, res := range s.sfr {
				if res != nil {
					x := a.pos(s.midpoint[0])
					lo, hi = math.Min(lo, x), math.Max(hi, x)
					break
				}
			}
		}
	}
	if lo >= hi {
		return a // fewer than two distinct positions: keep the sensor range
	}
	if a.center {
		lim := math.Max(-lo, hi)
		lo, hi = -lim, lim
	}
	a.lo, a.hi = lo, hi
	return a
}

func (a xAxis) pos(px float64) float64 {
	if a.center {
		px -= a.width / 2
	}
	if a.mmPerPx > 0 {
		return px * a.mmPerPx
	}
	return px
}

func (a xAxis) unit() string {
	if a.mmPerPx > 0 {
		return "mm"
	}
	return "px"
}

func (a xAxis) label() string {
	if a.center {
		return "X offset from image center (" + a.unit() + ")"
	}
	return "X position (" + a.unit() + ")"
}

// setup configures the plot's X axis: labeled ticks every 5 mm or 1000
// px, with minor ticks every 1 mm or 200 px.
func (a xAxis) setup(p *plot.Plot) {
	p.X.Label.Text = a.label()
	p.X.Min, p.X.Max = a.pos(0), a.pos(a.width)
	if a.lo != 0 || a.hi != 0 {
		p.X.Min, p.X.Max = a.lo, a.hi
	}
	if a.mmPerPx > 0 {
		p.X.Tick.Marker = stepTicker{step: 5, minor: 5}
	} else {
		p.X.Tick.Marker = stepTicker{step: 1000, minor: 5}
	}
}

// setupMTFAxis configures the Y axis for MTF50 values: labeled ticks every
// 0.1 cycles/pixel, minor ticks every 0.05.
func setupMTFAxis(p *plot.Plot, yMax float64) {
	p.Y.Label.Text = "MTF50 (cycles/pixel)"
	p.Y.Min, p.Y.Max = 0, yMax
	p.Y.Tick.Marker = stepTicker{step: 0.1, minor: 2}
}

// stepTicker places labeled ticks at multiples of step and minor-1
// unlabeled ticks between them.
type stepTicker struct {
	step  float64
	minor int // number of intervals between labeled ticks
}

func (t stepTicker) Ticks(lo, hi float64) []plot.Tick {
	decimals := max(0, int(math.Ceil(-math.Log10(t.step)-1e-9)))
	sub := t.step / float64(t.minor)
	var ticks []plot.Tick
	for k := math.Ceil(lo/sub - 1e-9); k*sub <= hi+1e-9*t.step; k++ {
		v := k * sub
		tk := plot.Tick{Value: v}
		if int(math.Round(k))%t.minor == 0 {
			label := strconv.FormatFloat(v, 'f', decimals, 64)
			if strings.Trim(label, "-0.") == "" {
				label = strings.TrimPrefix(label, "-") // no "-0"
			}
			tk.Label = label
		}
		ticks = append(ticks, tk)
	}
	return ticks
}

// format formats a graph X position for tables.
func (a xAxis) format(v float64) string {
	f := "%.0f"
	if a.mmPerPx > 0 {
		f = "%.2f"
	}
	if a.center {
		f = "%+" + f[1:]
	}
	return noNegativeZero(fmt.Sprintf(f, v))
}

// noNegativeZero turns a formatted zero such as "-0.00" or "+0" into an
// unsigned zero.
func noNegativeZero(s string) string {
	if strings.Trim(s, "+-0.") == "" {
		return strings.TrimLeft(s, "+-")
	}
	return s
}

// formatDelta formats a difference of graph X positions, with sign.
func (a xAxis) formatDelta(d float64) string {
	if a.mmPerPx > 0 {
		return noNegativeZero(fmt.Sprintf("%+.2f", d))
	}
	return noNegativeZero(fmt.Sprintf("%+.0f", d))
}

// origin describes the origin of the X values.
func (a xAxis) origin() string {
	if a.center {
		return "relative to the image center"
	}
	return "from the left image edge"
}

// settings describes the X axis of the graphs and the options selecting
// it, for the report header.
func (a xAxis) settings() string {
	origin := "--x-origin left"
	if a.center {
		origin = "--x-origin center"
	}
	s := fmt.Sprintf("X in %s (--x-unit %s, %s)", a.description(), a.unit(), origin)
	if a.lo != 0 || a.hi != 0 {
		return s + fmt.Sprintf("; X range %s to %s %s, covering the data points (--x-range data)",
			a.format(a.lo), a.format(a.hi), a.unit())
	}
	return s + "; X range covering the full sensor width (--x-range sensor)"
}

// description explains the X values for the report text.
func (a xAxis) description() string {
	unit := "pixels"
	if a.mmPerPx > 0 {
		unit = "millimeters on the sensor"
	}
	return unit + ", " + a.origin()
}

// mtfGraph renders the MTF50 of each channel over the X position as SVG.
// The legend gives the peak offsets on scale ps.
// Each of marks (X positions mapped by ax) is drawn as a dotted vertical
// line, numbered from 1 at the bottom.
func mtfGraph(r *imageResult, ax xAxis, ps peakScale, yMax float64, marks []float64) (template.HTML, error) {
	p := plot.New()
	p.Title.Text = fmt.Sprintf("f/%g", r.meta.fNumber)
	p.Title.TextStyle.Font.Size = vg.Points(14)
	ax.setup(p)
	setupMTFAxis(p, yMax)
	p.Add(plotter.NewGrid())
	// Top right: MTF curves are usually lowest toward the image edges.
	p.Legend.Top = true
	p.Legend.Left = false
	p.Legend.XOffs = -vg.Points(6)
	p.Legend.YOffs = -vg.Points(4)
	p.Legend.Padding = vg.Points(3)
	p.Legend.ThumbnailWidth = vg.Points(22)

	// Peak positions of the color channels relative to the Y peak.
	yPeak, yOK := 0.0, false
	for c, ch := range r.channels {
		if ch.name == "Y" {
			yPeak, yOK = ps.peak(r, c)
		}
	}
	var lines []plot.Plotter
	for c, ch := range r.channels {
		pts := mtfPoints(r, c, ax)
		if len(pts) == 0 {
			continue
		}
		line, err := plotter.NewLine(pts)
		if err != nil {
			return "", err
		}
		line.Color = channelColor(ch.name, c)
		line.Width = curveWidth
		lines = append(lines, line)
		label := ch.name
		if ch.name != "Y" && yOK {
			if x, ok := ps.peak(r, c); ok {
				label += fmt.Sprintf(": Δ %s %s%s", ps.formatDelta(x-yPeak), ps.unit(), ps.percent(x-yPeak, true))
			}
		}
		p.Legend.Add(label, line)
	}
	if err := addMarks(p, marks, yMax); err != nil {
		return "", err
	}
	// Draw in reverse, so that Y (listed first) is on top.
	for i := len(lines) - 1; i >= 0; i-- {
		p.Add(lines[i])
	}

	return renderSVG(p, nil)
}

// curveWidth is the line width of data curves in graphs.
const curveWidth = vg.Length(0.9) // points

// markColor is the color of the position marks in graphs.
var markColor = color.Gray{Y: 0x70}

// addMarks draws dotted vertical lines at the X positions xs from 0 to
// yMax, numbered from 1 just above the X axis. The X range of p must be
// set. Numbers of marks too close to fit side by side are stacked.
func addMarks(p *plot.Plot, xs []float64, yMax float64) error {
	if len(xs) == 0 {
		return nil
	}
	// Stack level of each number: the lowest level whose previous number
	// (in X order) is at least minGap away.
	minGap := (p.X.Max - p.X.Min) / 40
	order := make([]int, len(xs))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return xs[order[a]] < xs[order[b]] })
	level := make([]int, len(xs))
	var lastX []float64 // per level
	for _, i := range order {
		k := 0
		for k < len(lastX) && xs[i]-lastX[k] < minGap {
			k++
		}
		if k == len(lastX) {
			lastX = append(lastX, 0)
		}
		lastX[k], level[i] = xs[i], k
	}

	var labels plotter.XYLabels
	for i, x := range xs {
		line, err := plotter.NewLine(plotter.XYs{{X: x, Y: 0}, {X: x, Y: yMax}})
		if err != nil {
			return err
		}
		line.Color = markColor
		line.Width = vg.Points(0.8)
		line.Dashes = []vg.Length{vg.Points(1), vg.Points(2)}
		p.Add(line)
		labels.XYs = append(labels.XYs, plotter.XY{X: x, Y: yMax * float64(level[i]) / 12})
		labels.Labels = append(labels.Labels, strconv.Itoa(i+1))
	}
	l, err := plotter.NewLabels(labels)
	if err != nil {
		return err
	}
	for i := range l.TextStyle {
		l.TextStyle[i].Color = markColor
		l.TextStyle[i].XAlign = draw.XLeft
		l.TextStyle[i].YAlign = draw.YBottom
		l.TextStyle[i].Font.Size = vg.Points(9)
	}
	l.Offset = vg.Point{X: vg.Points(4), Y: vg.Points(2)}
	p.Add(l)
	return nil
}

// renderSVG renders the plot as inline SVG. If legend is given, it is
// drawn in a strip to the right of the plot instead of inside it.
func renderSVG(p *plot.Plot, legend *plot.Legend) (template.HTML, error) {
	const w, h = 18 * vg.Centimeter, 10 * vg.Centimeter
	c := vgsvg.New(w, h)
	dc := draw.New(c)
	if legend == nil {
		p.Draw(dc)
	} else {
		lw := legend.Rectangle(dc).Size().X + vg.Points(12)
		p.Draw(draw.Crop(dc, 0, -lw, 0, 0))
		legend.Draw(draw.Crop(dc, w-lw, 0, 0, 0))
	}
	return encodeSVG(c)
}

// renderSVGLegendBelow renders the plot as inline SVG, with the legend in
// a strip below the plot (for long labels).
func renderSVGLegendBelow(p *plot.Plot, legend *plot.Legend) (template.HTML, error) {
	const w, h = 18 * vg.Centimeter, 10 * vg.Centimeter
	lh := legend.Rectangle(draw.New(vgsvg.New(w, h))).Size().Y + vg.Points(14)
	c := vgsvg.New(w, h+lh)
	dc := draw.New(c)
	p.Draw(draw.Crop(dc, 0, 0, lh, 0))
	legend.Top, legend.Left = true, true
	legend.Draw(draw.Crop(dc, vg.Points(40), 0, vg.Points(4), -h-vg.Points(6)))
	return encodeSVG(c)
}

// encodeSVG returns the SVG drawn on c, for inclusion in HTML.
func encodeSVG(c *vgsvg.Canvas) (template.HTML, error) {
	var buf bytes.Buffer
	if _, err := c.WriteTo(&buf); err != nil {
		return "", err
	}
	svg := svgPreamble.ReplaceAllString(buf.String(), "$1")
	svg = strings.ReplaceAll(svg, "font-family:Liberation Sans", "font-family:'Liberation Sans',Helvetica,Arial,sans-serif")
	return template.HTML(svg), nil
}

// mtfPoints returns the (X position, MTF50) points of channel c, with X
// mapped by ax.
func mtfPoints(r *imageResult, c int, ax xAxis) plotter.XYs {
	var pts plotter.XYs
	for _, s := range r.segments {
		if res := s.sfr[c]; res != nil {
			pts = append(pts, plotter.XY{X: ax.pos(s.midpoint[0]), Y: res.mtf50})
		}
	}
	return pts
}

// Peak finding parameters, in pixels, so that the result does not depend
// on the segment step.
const (
	peakSmoothHalfWidth = 250.0 // moving average used to locate the maximum
	peakFitHalfWidth    = 500.0 // parabola fit around that maximum
)

// peakPosition returns the X position (mapped by ax) of the MTF50 maximum
// of channel c; ok is false without data.
func peakPosition(r *imageResult, c int, ax xAxis) (x float64, ok bool) {
	px, ok := findPeak(mtfPoints(r, c, xAxis{}))
	return ax.pos(px), ok
}

// findPeak locates the maximum of the (X-sorted) points: the highest value
// of a moving average over ±peakSmoothHalfWidth, refined by the vertex of
// a parabola fitted to the points within ±peakFitHalfWidth of it. If the
// parabola does not open downward or its vertex lies outside the fitted
// range (e.g. for flat curves), the moving-average maximum is used.
func findPeak(pts plotter.XYs) (float64, bool) {
	if len(pts) == 0 {
		return 0, false
	}
	// Moving average in pixels.
	best, peak := math.Inf(-1), pts[0].X
	lo, hi := 0, 0 // window [lo, hi)
	sum := 0.0
	for _, p := range pts {
		for hi < len(pts) && pts[hi].X <= p.X+peakSmoothHalfWidth {
			sum += pts[hi].Y
			hi++
		}
		for pts[lo].X < p.X-peakSmoothHalfWidth {
			sum -= pts[lo].Y
			lo++
		}
		if avg := sum / float64(hi-lo); avg > best {
			best, peak = avg, p.X
		}
	}

	// Parabola fit (in coordinates relative to the peak, for conditioning).
	var xs, ys []float64
	fitLo, fitHi := math.Inf(1), math.Inf(-1)
	for _, p := range pts {
		if math.Abs(p.X-peak) <= peakFitHalfWidth {
			xs = append(xs, p.X-peak)
			ys = append(ys, p.Y)
			fitLo, fitHi = math.Min(fitLo, p.X), math.Max(fitHi, p.X)
		}
	}
	if len(xs) < 5 {
		return peak, true
	}
	coef := polyfit(xs, ys, 2) // a*x² + b*x + c
	if a, b := coef[0], coef[1]; a < 0 {
		if v := peak - b/(2*a); v >= fitLo && v <= fitHi {
			return v, true
		}
	}
	return peak, true
}

// apertureColor returns the color of an aperture's line: t=0 (widest
// aperture) is dark blue, t=1 (smallest aperture) dark red, passing through
// cyan, green, yellow and orange. It uses the Turbo colormap (polynomial
// approximation by Anton Mikhailov), without its darkest and lightest
// ends, and darkens colors that would be hard to see on white.
func apertureColor(t float64) color.Color {
	t = 0.08 + 0.87*math.Min(math.Max(t, 0), 1)
	poly := func(c [6]float64) float64 {
		v := c[5]
		for i := 4; i >= 0; i-- {
			v = v*t + c[i]
		}
		return math.Min(math.Max(v, 0), 1)
	}
	r := poly([6]float64{0.13572138, 4.61539260, -42.66032258, 132.13108234, -152.94239396, 59.28637943})
	g := poly([6]float64{0.09140261, 2.19418839, 4.84296658, -14.18503333, 4.27729857, 2.82956604})
	b := poly([6]float64{0.10667330, 12.64194608, -60.58204836, 110.36276771, -89.90310912, 27.34824973})
	// Limit the luminance so that yellow and light green stay visible.
	const maxLum = 0.55
	if lum := 0.2126*r + 0.7152*g + 0.0722*b; lum > maxLum {
		r, g, b = r*maxLum/lum, g*maxLum/lum, b*maxLum/lum
	}
	to8 := func(v float64) uint8 { return uint8(math.Round(v * 255)) }
	return color.RGBA{R: to8(r), G: to8(g), B: to8(b), A: 0xff}
}

// focusShiftGraph plots the MTF50 of one channel for every aperture of the
// group. With a tilted target, a focus shift moves the peak along X. The
// legend gives the peak positions on scale ps.
func focusShiftGraph(g *reportGroup, c int, ax xAxis, ps peakScale, yMax float64) (template.HTML, error) {
	name := g.images[0].channels[c].name
	p := plot.New()
	p.Title.Text = "Focus shift — channel " + name
	p.Title.TextStyle.Font.Size = vg.Points(14)
	ax.setup(p)
	setupMTFAxis(p, yMax)
	p.Add(plotter.NewGrid())

	legend := plot.NewLegend()
	legend.Top = true
	legend.Left = true
	legend.ThumbnailWidth = vg.Points(18)
	legend.Padding = vg.Points(2.5)
	n := len(g.images)
	for i, r := range g.images {
		pts := mtfPoints(r, c, ax)
		if len(pts) == 0 {
			continue
		}
		line, err := plotter.NewLine(pts)
		if err != nil {
			return "", err
		}
		t := 0.0
		if n > 1 {
			t = float64(i) / float64(n-1)
		}
		line.Color = apertureColor(t)
		line.Width = curveWidth
		if !isFullStop(r.meta.fNumber) {
			// Intermediate stops dashed: neighbors differ in style, too.
			line.Dashes = []vg.Length{vg.Points(5), vg.Points(2.5)}
		}
		p.Add(line)
		label := fmt.Sprintf("f/%g", r.meta.fNumber)
		if x, ok := ps.peak(r, c); ok {
			label += fmt.Sprintf(": %s %s%s", ps.format(x), ps.unit(), ps.percent(x, true))
		}
		legend.Add(label, line)
	}
	return renderSVG(p, &legend)
}

// stops returns the f-number in stops above f/1. Nominal f-numbers are
// rounded (11 for 11.3, 13 for 12.7), so values within 0.1 stop of a
// sixth stop (which covers third and half stops) are moved onto it.
func stops(fNumber float64) float64 {
	s := 2 * math.Log2(fNumber)
	if snapped := math.Round(s*6) / 6; math.Abs(s-snapped) <= 0.1 {
		return snapped
	}
	return s
}

// nominalFNumbers are the conventional names of the full stops from f/1.
var nominalFNumbers = []string{"1", "1.4", "2", "2.8", "4", "5.6", "8", "11", "16", "22", "32", "45", "64", "90", "128"}

// fStopTicker places ticks on an axis in stops (see stops): labeled ones
// at the full stops, unlabeled ones at the third stops in between. If the
// axis covers fewer than two full stops, the f-numbers in extra are
// labeled, too.
type fStopTicker struct {
	extra []float64
}

func (t fStopTicker) Ticks(lo, hi float64) []plot.Tick {
	label := func(k int) string {
		if k >= 0 && k < len(nominalFNumbers) {
			return nominalFNumbers[k]
		}
		return strconv.FormatFloat(math.Pow(2, float64(k)/2), 'g', 2, 64)
	}
	var ticks []plot.Tick
	full := 0
	for k := math.Ceil(lo*3 - 1e-9); k <= hi*3+1e-9; k++ {
		tk := plot.Tick{Value: k / 3}
		if int(k)%3 == 0 {
			tk.Label = "f/" + label(int(k)/3)
			full++
		}
		ticks = append(ticks, tk)
	}
	if full < 2 {
		for _, f := range t.extra {
			if s := stops(f); s >= lo && s <= hi && !isFullStop(f) {
				ticks = append(ticks, plot.Tick{Value: s, Label: fmt.Sprintf("f/%g", f)})
			}
		}
	}
	return ticks
}

// apertureGraph plots the peak MTF50 of each channel over the f-number.
func apertureGraph(g *reportGroup, yMax float64) (template.HTML, error) {
	p := plot.New()
	p.Title.Text = "Peak MTF50 by aperture"
	p.Title.TextStyle.Font.Size = vg.Points(14)
	setupMTFAxis(p, yMax)
	p.Y.Label.Text = "Peak MTF50 (cycles/pixel)"
	p.X.Label.Text = "Aperture"
	var fNums []float64
	for _, r := range g.images {
		fNums = append(fNums, r.meta.fNumber)
	}
	// Pad by 1/3 stop, so that the outermost points are not on the frame.
	p.X.Min, p.X.Max = stops(fNums[0])-1.0/3, stops(fNums[len(fNums)-1])+1.0/3
	p.X.Tick.Marker = fStopTicker{extra: fNums}
	p.Add(plotter.NewGrid())

	legend := plot.NewLegend()
	legend.Top = true
	legend.Left = true
	legend.ThumbnailWidth = vg.Points(18)
	legend.Padding = vg.Points(2.5)
	var layers [][]plot.Plotter
	for c, ch := range g.images[0].channels {
		var pts plotter.XYs
		for _, r := range g.images {
			if peak, n := peakMTF50(r, c); n > 0 {
				pts = append(pts, plotter.XY{X: stops(r.meta.fNumber), Y: peak})
			}
		}
		if len(pts) == 0 {
			continue
		}
		line, points, err := plotter.NewLinePoints(pts)
		if err != nil {
			return "", err
		}
		col := channelColor(ch.name, c)
		line.Color = col
		line.Width = curveWidth
		points.Color = col
		points.Shape = draw.CircleGlyph{}
		points.Radius = vg.Points(2.5)
		layers = append(layers, []plot.Plotter{line, points})
		legend.Add(ch.name, line, points)
	}
	// Draw in reverse, so that Y (listed first) is on top.
	for i := len(layers) - 1; i >= 0; i-- {
		p.Add(layers[i]...)
	}
	return renderSVG(p, &legend)
}

func init() {
	plot.DefaultFont = font.Font{Typeface: "Liberation", Variant: "Sans"}
	plotter.DefaultFont = plot.DefaultFont
}

var fileNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9.\-]+`)

// lensNamesFocalLength reports whether the lens name states the focal
// length as a single value ("60mm", "50 mm"), as prime lens names do. Zoom
// ranges such as "24-70mm" do not count.
func lensNamesFocalLength(lens string, focalMM float64) bool {
	f := regexp.QuoteMeta(fmt.Sprintf("%g", focalMM))
	if focalMM == math.Trunc(focalMM) {
		f += `(?:\.0+)?`
	}
	return regexp.MustCompile(`(?i)(?:^|[^0-9.\-])` + f + `\s?mm\b`).MatchString(lens)
}

// reportFileName derives a file name with extension ext from the group's
// camera, lens and focal length. The focal length is left out if the lens
// name already contains it.
func reportFileName(g *reportGroup, ext string) string {
	name := g.camera + "_" + g.lens
	if !lensNamesFocalLength(g.lens, g.focalMM) {
		name += fmt.Sprintf("_%gmm", g.focalMM)
	}
	name = fileNameUnsafe.ReplaceAllString(name, "_")
	return strings.Trim(name, "_.") + ext
}

type reportRow struct {
	FNumber, File, Exposure, ISO, Date string
	Peaks                              []string // peak MTF50 per channel (c/p)
	YLpmm                              string
	CA                                 *axialCA // nil: not available
}

// axialCA describes the positions of the color channels' peaks: their
// total spread and the channels from left to right (or, if the target
// geometry is known, from near to far).
type axialCA struct {
	Total string // with unit, and percentage if the target geometry is known
	Peaks []axialCAPeak
}

type axialCAPeak struct {
	Gap   string // dashes for the distance from the previous channel
	Name  string
	Color string // CSS color
}

// axialCADashes is the number of dashes that stand for the total spread.
const axialCADashes = 4

// newAxialCA returns the axial CA of r for the given color channels on scale
// ps, or nil unless all of them have a peak. The dashes between the
// channels show their relative distances, e.g. "R--G--B", "R-G---B" or,
// with R and G almost at the same position, "RG----B".
func newAxialCA(r *imageResult, colors []string, ps peakScale) *axialCA {
	peaks, ok := orderedPeaks(r, colors, ps)
	if !ok {
		return nil
	}
	first := peaks[0].x
	spread := peaks[len(peaks)-1].x - first
	ca := &axialCA{Total: ps.formatSpread(spread) + " " + ps.unit() + ps.percent(spread, false)}
	prev := 0
	for _, p := range peaks {
		// Positions are rounded, not gaps, so that the dashes add up.
		pos := 0
		if spread > 0 {
			pos = int(math.Round((p.x - first) / spread * axialCADashes))
		}
		ca.Peaks = append(ca.Peaks, axialCAPeak{
			Gap:   strings.Repeat("-", pos-prev),
			Name:  p.name,
			Color: cssColor(channelColor(p.name, channelIndex(r, p.name))),
		})
		prev = pos
	}
	return ca
}

// cssColor returns c as a CSS color, ignoring transparency.
func cssColor(c color.Color) string {
	rgb := color.NRGBAModel.Convert(c).(color.NRGBA)
	return fmt.Sprintf("#%02x%02x%02x", rgb.R, rgb.G, rgb.B)
}

type reportGraph struct {
	FNumber, File, Settings, WB string
	SVG                         template.HTML
}

type reportData struct {
	Title, Camera, Lens, Focal, Pitch, CFA, Decoder, Params string
	Channels                                                []string
	HasLpmm, HasCA                                          bool
	Rows                                                    []reportRow
	Graphs                                                  []reportGraph
	FocusGraphs                                             []template.HTML
	ApertureGraph                                           template.HTML
	XDescription, GraphSettings                             string
	Target                                                  string // "" if the geometry is unknown
}

// fieldCurvatureNote defines the template "fieldCurvature", included in all
// HTML reports: a warning that peak positions assume a flat field. Its
// argument tells whether the report has aligned curves. It also defines
// "targetGeometry", a note for reports with a known target geometry.
const fieldCurvatureNote = `{{define "fieldCurvature"}}<p class="note"><strong>Field curvature:</strong> all results based on the
position of the peaks (axial CA, focus shift, the peak positions in the
graph legends{{if .}}, the aligned curves{{end}}) assume that the lens
has a flat field, so that the position along the tilted edge depends only
on the focus distance. No real lens has a flat field, and older designs in
particular often show considerable field curvature, sometimes
mustache-shaped, which can even produce several peaks. Field curvature
moves the peaks, too, so take these results with a big grain of salt.</p>
{{end}}{{define "targetGeometry"}}<p class="note"><strong>Target geometry:</strong> peak positions are converted
from the sensor to distances along the optical axis at the target, using
the target's distance and tilt and the nominal focal length (as a thin
lens). Errors of the tilt angle affect the results almost
proportionally. The X axes of the graphs still show positions on the
sensor.</p>
{{end}}`

// reportStyle is the style sheet of all HTML reports.
const reportStyle = `<style>
  body { font-family: -apple-system, "Segoe UI", Helvetica, Arial, sans-serif; color: #222; margin: 2em auto; max-width: 60em; padding: 0 1em; }
  h1 { font-size: 1.5em; margin-bottom: .3em; }
  table { border-collapse: collapse; margin: 1em 0; font-size: .9em; }
  th, td { padding: .25em .7em; border-bottom: 1px solid #ddd; text-align: left; }
  td.num, th.num { text-align: right; font-variant-numeric: tabular-nums; }
  td.ca { white-space: nowrap; }
  td.chain { padding-left: 0; color: #888; font-family: ui-monospace, Menlo, Consolas, "Liberation Mono", monospace; font-size: 1.1em; }
  dl.info { display: grid; grid-template-columns: max-content auto; gap: .2em 1em; margin: 0; }
  dl.info dt { font-weight: 600; }
  dl.info dd { margin: 0; }
  figure { margin: 2em 0; page-break-inside: avoid; break-inside: avoid; }
  figure svg { width: 100%; height: auto; max-width: 18cm; }
  figcaption { font-size: .85em; color: #555; }
  footer { margin-top: 3em; font-size: .8em; color: #777; }
  p.note { margin: 1em 0; padding: .5em .8em; background: #f3f3f3; border-left: 3px solid #999; }
  @media print { body { margin: 0; max-width: none; } }
</style>
`

var reportTemplate = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="LoCAstra">
<title>{{.Title}}</title>
` + reportStyle + `</head>
<body>
<h1>{{.Title}}</h1>
<dl class="info">
  <dt>Camera</dt><dd>{{.Camera}}</dd>
  <dt>Lens</dt><dd>{{.Lens}}</dd>
  <dt>Focal length</dt><dd>{{.Focal}}</dd>
  {{if .Pitch}}<dt>Pixel pitch</dt><dd>{{.Pitch}}</dd>{{end}}
  <dt>CFA pattern</dt><dd>{{.CFA}}</dd>
  <dt>Raw decoder</dt><dd>{{.Decoder}}</dd>
  {{if .Target}}<dt>Target</dt><dd>{{.Target}}</dd>{{end}}
  <dt>Analysis</dt><dd>{{.Params}}</dd>
  <dt>Graphs</dt><dd>{{.GraphSettings}}</dd>
</dl>
<p class="note">Sagittal MTF only: the edge runs horizontally through the
image center, i.e. along the image radius, so all values are sagittal
(radial detail). The tangential MTF is not measured.</p>
<p class="note">Channels: Y is the photographically most relevant
channel. It is not a sensor channel: it uses all photosites, with the R and
B values scaled to match the G values (white balance, given in the graph
captions). It shows the sharpness of the combined image, so it is typically
somewhat lower than the best color channel because of chromatic
aberration. R, G and B use only the photosites of that color in the
sensor's color filter array; the raw data is not demosaiced.</p>
{{template "fieldCurvature" false}}{{if .Target}}{{template "targetGeometry"}}{{end}}
<h2>Summary</h2>
<table>
<thead><tr>
  <th>Aperture</th><th>File</th><th>Exposure</th><th class="num">ISO</th>
  {{range .Channels}}<th class="num">Peak MTF50 {{.}}</th>{{end}}
  {{if .HasLpmm}}<th class="num">Peak Y lp/mm</th>{{end}}
  {{if .HasCA}}<th colspan="2">Axial CA</th>{{end}}
</tr></thead>
<tbody>
{{range .Rows}}<tr>
  <td>{{.FNumber}}</td><td>{{.File}}</td><td>{{.Exposure}}</td><td class="num">{{.ISO}}</td>
  {{range .Peaks}}<td class="num">{{.}}</td>{{end}}
  {{if $.HasLpmm}}<td class="num">{{.YLpmm}}</td>{{end}}
  {{if $.HasCA}}{{with .CA}}<td class="num ca">{{.Total}}</td><td class="ca chain">{{range .Peaks}}{{.Gap}}<b style="color: {{.Color}}">{{.Name}}</b>{{end}}</td>{{else}}<td class="num ca">–</td><td class="ca chain"></td>{{end}}{{end}}
</tr>
{{end}}</tbody>
</table>
{{if .ApertureGraph}}<figure>
{{.ApertureGraph}}
</figure>
{{end}}<p>Peak MTF50: the highest MTF50 along the edge, in cycles/pixel. To
suppress single outliers, it is taken from the running median of 3
neighboring segments.{{if .ApertureGraph}} The graph shows it for each
channel over the aperture, on a scale of stops.{{end}}</p>
<p>The peak height (here) and the peak positions (in the graph legends)
are estimated separately, each with a method suited to it: the running
median keeps the full height of narrow peaks, while the parabola fit used
for the position averages over more segments and is therefore more precise
along the edge. Both may refer to points a few segments apart.</p>
{{if .HasCA}}<p>Axial CA: {{if .Target}}the distance along the optical axis between the nearest and
the farthest color channel focus, in percent of the target distance in
parentheses; the smaller, the better. The letters show the order of the
channels from near to far, and{{else}}the distance between the leftmost and the rightmost color
channel peak along the tilted edge; the smaller, the better. The letters
show the order of the peaks from left to right, and{{end}} the dashes between them
their distances relative to this total: R--G--B is evenly spread, in
RG----B the R and G peaks almost coincide. The offsets from the Y peak are
in the graph legends below. Field curvature affects it, too (see the note above).</p>
{{end}}
<h2>MTF50 across the image</h2>
<p>The legends give the offset (Δ) of the R, G and B peaks from the Y
peak{{if .Target}} along the optical axis (positive: farther from the camera), in
percent of the target distance in parentheses{{end}}. Since the target is tilted, a peak's position corresponds to a focus
distance, so these offsets show axial (longitudinal) chromatic aberration,
although field curvature affects them, too (see the note above).
{{if .FocusGraphs}}See the focus-shift graphs for how peak positions are determined.{{else}}A
peak's position is the vertex of a parabola fitted to the segments within
±500 px of the highest value of a ±250 px moving average.{{end}}</p>
{{range .Graphs}}<figure>
{{.SVG}}
<figcaption>{{.FNumber}} — {{.File}} ({{.Settings}}){{if .WB}}. {{.WB}}{{end}}</figcaption>
</figure>
{{end}}

<h2>Focus shift</h2>
{{if .FocusGraphs}}<p>MTF50 of each channel for all apertures, from the widest (blue) to the
smallest (red); full stops are drawn as solid lines, intermediate stops
dashed. The test target is tilted (usually the left end of the edge is
closest to the camera), so a focus shift when stopping down moves the peak
along the X axis. So does a change of the field curvature when stopping
down (see the note above).</p>
<p>The legends give the position of each curve's peak, in
{{.XDescription}}{{if .Target}}, and in percent of the target distance.
The focus shift between two apertures is the difference of their values{{end}}. It is the vertex of a parabola fitted to the segments
within ±500 px of the highest value of a ±250 px moving average.</p>
{{range .FocusGraphs}}<figure>
{{.}}
</figure>
{{end}}{{else}}<p class="note">Focus shift information is not available
for just one aperture.</p>
{{end}}
<footer>Created with LoCAstra version ` + version + `</footer>
</body>
</html>
` + fieldCurvatureNote))

// peakMTF50 returns a robust maximum of the MTF50 of channel c along the
// edge, and the number of segments with a value for the channel.
func peakMTF50(r *imageResult, c int) (float64, int) {
	pts := mtfPoints(r, c, xAxis{})
	ys := make([]float64, len(pts))
	for i, p := range pts {
		ys[i] = p.Y
	}
	return robustMax(ys), len(ys)
}

// robustMax returns the highest value of the 3-point running median of the
// (position-ordered) values, or NaN if there are none. Neighboring
// segments overlap, so a genuine peak spans several consecutive values,
// while a single outlier is removed by the median.
func robustMax(v []float64) float64 {
	switch len(v) {
	case 0:
		return math.NaN()
	case 1, 2:
		return slices.Max(v)
	}
	n := len(v)
	// At the ends only two values are available; the lower one is used,
	// so that a single high end value does not count.
	best := math.Max(math.Min(v[0], v[1]), math.Min(v[n-1], v[n-2]))
	for i := 1; i < n-1; i++ {
		a, b, c := v[i-1], v[i], v[i+1]
		median := math.Max(math.Min(a, b), math.Min(math.Max(a, b), c))
		best = math.Max(best, median)
	}
	return best
}

func wbDescription(r *imageResult) string {
	if len(r.wb) == 0 {
		return ""
	}
	parts := make([]string, len(r.wb))
	for i, m := range r.wb {
		parts[i] = fmt.Sprintf("%c = %.4f·%c %+.1f", m.color, m.gain, m.color, m.offset)
	}
	return fmt.Sprintf("White balance for Y (%g/%g percentiles matched to %c): %s",
		wbLowPercentile, wbHighPercentile, r.wbRef, strings.Join(parts, ", "))
}

// writeReport writes the HTML report of one group into dir. It returns the
// file path, the path of the backup of a previous report ("" if none) and
// whether an existing report was left unchanged.
func writeReport(dir string, g *reportGroup, p analyzeParams, o reportOptions) (path, backup string, unchanged bool, err error) {
	if len(g.images) == 0 {
		return "", "", false, errors.New("empty report group")
	}
	first := g.images[0]
	ax := newXAxis(o, first)
	if o.xData {
		ax = ax.fitToData(g.images)
	}

	ps := newPeakScale(o, first)

	// Common Y range for all graphs of the report.
	yMax := 0.0
	for _, r := range g.images {
		for _, s := range r.segments {
			for _, res := range s.sfr {
				if res != nil {
					yMax = math.Max(yMax, res.mtf50)
				}
			}
		}
	}
	yMax = math.Max(0.1, math.Ceil(yMax/0.05)*0.05)

	d := reportData{
		Title:   g.title(),
		Camera:  g.camera,
		Lens:    g.lens,
		Focal:   fmt.Sprintf("%g mm", g.focalMM),
		CFA:     first.src.cfa.String(),
		Decoder: first.src.decoder,
		Params: fmt.Sprintf("%dx oversampling, %g px segments every %g px, ROI ±%d px",
			p.oversample, p.segmentLength, p.segmentStep, p.roiHalfHeight),
	}
	if d.Lens == "" {
		d.Lens = "unknown"
	}
	if first.src.pixelPitch > 0 {
		d.Pitch = fmt.Sprintf("%g µm (%s)", first.src.pixelPitch, first.src.pitchOrigin)
		d.HasLpmm = true
	}
	var colors []string
	for _, ch := range first.channels {
		d.Channels = append(d.Channels, ch.name)
		if ch.name != "Y" {
			colors = append(colors, ch.name)
		}
	}
	d.HasCA = len(colors) > 1

	for _, r := range g.images {
		row := reportRow{
			FNumber:  fmt.Sprintf("f/%g", r.meta.fNumber),
			File:     filepath.Base(r.path),
			Exposure: r.meta.exposure,
			ISO:      r.meta.iso,
		}
		if d.HasCA {
			row.CA = newAxialCA(r, colors, ps)
		}
		for c := range r.channels {
			if peak, n := peakMTF50(r, c); n > 0 {
				row.Peaks = append(row.Peaks, fmt.Sprintf("%.4f", peak))
				if r.channels[c].name == "Y" && r.src.pixelPitch > 0 {
					row.YLpmm = fmt.Sprintf("%.1f", peak*1000/r.src.pixelPitch)
				}
			} else {
				row.Peaks = append(row.Peaks, "–")
			}
		}
		d.Rows = append(d.Rows, row)

		svg, err := mtfGraph(r, ax, ps, yMax, nil)
		if err != nil {
			return "", "", false, fmt.Errorf("%s: %w", r.path, err)
		}
		d.Graphs = append(d.Graphs, reportGraph{
			FNumber:  row.FNumber,
			File:     row.File,
			Settings: r.meta.settingsLine(),
			WB:       wbDescription(r),
			SVG:      svg,
		})
	}

	// The aperture graph and the focus shift need at least two apertures (each f-number occurs only
	// once per group).
	if len(g.images) > 1 {
		svg, err := apertureGraph(g, yMax)
		if err != nil {
			return "", "", false, err
		}
		d.ApertureGraph = svg
	}
	for c := range first.channels {
		if len(g.images) < 2 {
			break
		}
		svg, err := focusShiftGraph(g, c, ax, ps, yMax)
		if err != nil {
			return "", "", false, err
		}
		d.FocusGraphs = append(d.FocusGraphs, svg)
	}
	d.XDescription = ps.description()
	if ps.depth() {
		d.Target = ps.target.describe()
	}
	d.GraphSettings = ax.settings()

	var buf bytes.Buffer
	if err := reportTemplate.Execute(&buf, d); err != nil {
		return "", "", false, err
	}
	path = filepath.Join(dir, reportFileName(g, ".html"))
	backup, unchanged, err = writeFileWithBackup(path, buf.Bytes())
	return path, backup, unchanged, err
}
