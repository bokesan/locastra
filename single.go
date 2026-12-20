package main

// Single-image reports (--single): the MTF50 of each channel across the
// image, as in the group reports, followed by the SFR curves of the edge
// segments at the MTF50 peaks of the channels and at positions given with
// --sfr-at.

import (
	"bytes"
	"fmt"
	"html/template"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"gonum.org/v1/plot"
	"gonum.org/v1/plot/plotter"
	"gonum.org/v1/plot/vg"
	"gonum.org/v1/plot/vg/draw"
)

// singleReportName returns the file name of the single-image report of
// the image at path: its base name with the extension replaced.
func singleReportName(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base)) + ".html"
}

// checkSingleInputs verifies that no two images would get the same report
// file name. It returns one message per problem.
func checkSingleInputs(paths []string) []string {
	var problems []string
	seen := map[string]string{}
	for _, p := range paths {
		name := singleReportName(p)
		if prev, ok := seen[name]; ok {
			problems = append(problems, fmt.Sprintf("%s and %s would both be reported in %s", prev, p, name))
			continue
		}
		seen[name] = p
	}
	return problems
}

// sfrSpot is an edge segment whose SFR curves are shown, with what it was
// chosen for.
type sfrSpot struct {
	seg     int      // index into the image's segments
	reasons []string // e.g. "Y peak", "X = +5.00 mm"
}

// nearestSegment returns the index of the segment with at least one SFR
// whose midpoint is nearest to the X position px, and the distance in
// pixels; -1 if there is none.
func nearestSegment(r *imageResult, px float64) (int, float64) {
	best, dist := -1, math.Inf(1)
	for i, s := range r.segments {
		if !slices.ContainsFunc(s.sfr, func(r *sfrResult) bool { return r != nil }) {
			continue
		}
		if d := math.Abs(s.midpoint[0] - px); d < dist {
			best, dist = i, d
		}
	}
	return best, dist
}

// pixelPos converts a graph X position of ax back to sensor pixels.
func (a xAxis) pixelPos(v float64) float64 {
	if a.mmPerPx > 0 {
		v /= a.mmPerPx
	}
	if a.center {
		v += a.width / 2
	}
	return v
}

// sfrSpots selects the segments whose SFR is shown: those nearest to the
// MTF50 peak of each channel, then those nearest to the positions at
// (graph X positions of ax). A segment chosen several times is shown
// once, with all reasons. Positions farther than maxDist pixels from any
// segment are an error.
func sfrSpots(r *imageResult, ax xAxis, at []float64, maxDist float64) ([]sfrSpot, error) {
	var spots []sfrSpot
	add := func(seg int, reason string) {
		for i := range spots {
			if spots[i].seg == seg {
				spots[i].reasons = append(spots[i].reasons, reason)
				return
			}
		}
		spots = append(spots, sfrSpot{seg: seg, reasons: []string{reason}})
	}
	for c, ch := range r.channels {
		px, ok := peakPosition(r, c, xAxis{})
		if !ok {
			continue
		}
		if seg, _ := nearestSegment(r, px); seg >= 0 {
			add(seg, ch.name+" peak")
		}
	}
	for _, v := range at {
		seg, d := nearestSegment(r, ax.pixelPos(v))
		if seg < 0 || d > maxDist {
			return nil, fmt.Errorf("--sfr-at %g: no edge segment at X = %s %s (%s)", v, ax.format(v), ax.unit(), ax.origin())
		}
		add(seg, fmt.Sprintf("X = %s %s", ax.format(v), ax.unit()))
	}
	return spots, nil
}

// sfrAxisTicks returns the tick spacing for an SFR graph up to fMax.
func sfrAxisTicks(fMax float64) stepTicker {
	if fMax > 1 {
		return stepTicker{step: 0.2, minor: 2}
	}
	return stepTicker{step: 0.1, minor: 2}
}

// nyquist is the Nyquist frequency of the sensor in cycles/pixel.
const nyquist = 0.5

// sfrGraph renders the SFR curves of all channels of segment seg, from 0
// to fMax cycles/pixel, with the Nyquist frequency as a dotted line.
func sfrGraph(r *imageResult, seg int, title string, fMax float64) (template.HTML, error) {
	s := r.segments[seg]
	p := plot.New()
	p.Title.Text = title
	p.Title.TextStyle.Font.Size = vg.Points(14)
	p.X.Label.Text = "Spatial frequency (cycles/pixel)"
	p.Y.Label.Text = "SFR"
	p.X.Min, p.X.Max = 0, fMax
	p.X.Tick.Marker = sfrAxisTicks(fMax)
	p.Add(plotter.NewGrid())
	p.Legend.Top = true
	p.Legend.Left = false
	p.Legend.XOffs = -vg.Points(6)
	p.Legend.YOffs = -vg.Points(4)
	p.Legend.Padding = vg.Points(3)
	p.Legend.ThumbnailWidth = vg.Points(22)

	// Y range: at least 0 to 1; noise can lift the curve above 1.
	yMax := 1.0
	for _, res := range s.sfr {
		if res == nil {
			continue
		}
		for i, f := range res.freqs {
			if f <= fMax {
				yMax = math.Max(yMax, res.mtf[i])
			}
		}
	}
	yMax = math.Min(1.5, math.Ceil(yMax*10-1e-9)/10)
	p.Y.Min, p.Y.Max = 0, yMax
	p.Y.Tick.Marker = stepTicker{step: 0.1, minor: 2}

	// The Nyquist frequency, unless the graph ends there. Its label is at
	// the top left of the line, where the curves rarely are.
	if nyquist < fMax {
		nyq, err := plotter.NewLine(plotter.XYs{{X: nyquist, Y: 0}, {X: nyquist, Y: yMax}})
		if err != nil {
			return "", err
		}
		nyq.Color = markColor
		nyq.Width = vg.Points(1)
		nyq.Dashes = []vg.Length{vg.Points(1), vg.Points(2.5)}
		p.Add(nyq)
		nyqLabel, err := plotter.NewLabels(plotter.XYLabels{
			XYs:    []plotter.XY{{X: nyquist, Y: yMax}},
			Labels: []string{"Nyquist"},
		})
		if err != nil {
			return "", err
		}
		st := &nyqLabel.TextStyle[0]
		st.Color = markColor
		st.Font.Size = vg.Points(9)
		st.XAlign, st.YAlign = draw.XRight, draw.YTop
		nyqLabel.Offset = vg.Point{X: -vg.Points(3), Y: -vg.Points(3)}
		p.Add(nyqLabel)
	}

	var lines []plot.Plotter
	for c, ch := range r.channels {
		res := s.sfr[c]
		if res == nil {
			continue
		}
		var pts plotter.XYs
		for i, f := range res.freqs {
			if f <= fMax {
				pts = append(pts, plotter.XY{X: f, Y: res.mtf[i]})
			}
		}
		if len(pts) < 2 {
			continue
		}
		line, err := plotter.NewLine(pts)
		if err != nil {
			return "", err
		}
		line.Color = channelColor(ch.name, c)
		line.Width = curveWidth
		lines = append(lines, line)
		label := fmt.Sprintf("%s: MTF50 %.3f", ch.name, res.mtf50)
		if r.src.pixelPitch > 0 {
			label += fmt.Sprintf(" (%.0f lp/mm)", res.mtf50*1000/r.src.pixelPitch)
		}
		p.Legend.Add(label, line)
	}
	// Draw in reverse, so that Y (listed first) is on top.
	for i := len(lines) - 1; i >= 0; i-- {
		p.Add(lines[i])
	}
	return renderSVG(p, nil)
}

type singleSFRGraph struct {
	Number  int
	Reasons string
	Where   string
	SVG     template.HTML
}

type singleData struct {
	Title, File, Camera, Lens, Settings, Date      string
	Pitch, CFA, Decoder, Params, WB, GraphSettings string
	XDescription, NyquistLpmm                      string
	Target                                         string // "" if the geometry is unknown
	Segments                                       int
	HasAt                                          bool
	MTFGraph                                       template.HTML
	SFRGraphs                                      []singleSFRGraph
	SFRMax                                         float64
}

var singleTemplate = template.Must(template.New("single").Parse(`<!DOCTYPE html>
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
  <dt>File</dt><dd>{{.File}}</dd>
  {{if .Camera}}<dt>Camera</dt><dd>{{.Camera}}</dd>{{end}}
  {{if .Lens}}<dt>Lens</dt><dd>{{.Lens}}</dd>{{end}}
  {{if .Settings}}<dt>Settings</dt><dd>{{.Settings}}</dd>{{end}}
  {{if .Date}}<dt>Date</dt><dd>{{.Date}}</dd>{{end}}
  {{if .Pitch}}<dt>Pixel pitch</dt><dd>{{.Pitch}}</dd>{{end}}
  <dt>CFA pattern</dt><dd>{{.CFA}}</dd>
  <dt>Raw decoder</dt><dd>{{.Decoder}}</dd>
  {{if .Target}}<dt>Target</dt><dd>{{.Target}}</dd>{{end}}
  <dt>Analysis</dt><dd>{{.Params}}; {{.Segments}} segments</dd>
  <dt>Graphs</dt><dd>{{.GraphSettings}}</dd>
  {{if .WB}}<dt>White balance</dt><dd>{{.WB}}</dd>{{end}}
</dl>
<p class="note">Sagittal MTF only: the edge runs horizontally through the
image center, i.e. along the image radius, so all values are sagittal
(radial detail). The tangential MTF is not measured.</p>
<p class="note">Channels: Y is the photographically most relevant
channel. It is not a sensor channel: it uses all photosites, with the R and
B values scaled to match the G values (white balance, see above). It shows
the sharpness of the combined image, so it is typically somewhat lower than
the best color channel because of chromatic aberration. R, G and B use only
the photosites of that color in the sensor's color filter array; the raw
data is not demosaiced.</p>
{{template "fieldCurvature" false}}{{if .Target}}{{template "targetGeometry"}}{{end}}
<h2>MTF50 across the image</h2>
<p>The legend gives the offset (Δ) of the R, G and B peaks from the Y
peak{{if .Target}} along the optical axis (positive: farther from the camera), in
percent of the target distance in parentheses{{end}}. Since the target is tilted, a peak's position corresponds to a focus
distance, so these offsets show axial (longitudinal) chromatic aberration,
although field curvature affects them, too (see the note above). A peak's
position is the vertex of a parabola fitted to the segments within ±500 px
of the highest value of a ±250 px moving average. The numbered dotted lines
mark the edge segments whose SFR is shown below.</p>
<figure>
{{.MTFGraph}}
</figure>

<h2>SFR</h2>
<p>The spatial frequency response (SFR, the MTF of the edge) of each
channel at the edge segments nearest to the MTF50 peaks of the channels{{if
.HasAt}} and to the requested positions{{end}}, from 0 to {{.SFRMax}}
cycles/pixel. {{if gt .SFRMax 0.5}}The dotted line marks the Nyquist frequency of the sensor,
0.5 cycles/pixel{{else}}The graphs end at the Nyquist frequency of the
sensor, 0.5 cycles/pixel{{end}}{{if .NyquistLpmm}} ({{.NyquistLpmm}}){{end}}. R and B
photosites are two pixels apart, so their own sampling limit is lower,
but the oversampling of the slanted edge measures the SFR beyond it. Detail
above the Nyquist frequency is not resolved in the image but aliased; the
SFR there shows how much of it reaches the sensor. {{if gt .SFRMax 1.0}}Above 1 cycle/pixel, however, little
signal is left: the MTF of photosites that cover the whole pixel area is 0
at 1 cycle/pixel, so the curves there show mainly noise and measurement
artifacts. {{end}}X positions are in {{.XDescription}}.</p>
{{range .SFRGraphs}}<figure>
{{.SVG}}
<figcaption>{{.Number}}: {{.Reasons}} — segment at {{.Where}}</figcaption>
</figure>
{{end}}
<footer>Created with LoCAstra version ` + version + `</footer>
</body>
</html>
` + fieldCurvatureNote))

// singleProblems checks that the --sfr-at positions can be shown for every
// image. It returns one message per problem.
func singleProblems(results []*imageResult, p analyzeParams, o reportOptions, at []float64) []string {
	var problems []string
	for _, r := range results {
		ax := newXAxis(o, r)
		if len(at) > 0 && o.xMM && ax.mmPerPx == 0 {
			problems = append(problems, fmt.Sprintf("%s: --sfr-at positions are in mm, but the pixel pitch is unknown; use --x-unit px or --pitch", r.path))
			continue
		}
		if _, err := sfrSpots(r, ax, at, p.segmentStep); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", r.path, err))
		}
	}
	return problems
}

// writeSingleReport writes the single-image report of r into dir. It
// returns the file path, the path of the backup of a previous report (""
// if none) and whether an existing report was left unchanged.
func writeSingleReport(dir string, r *imageResult, p analyzeParams, o reportOptions, at []float64) (path, backup string, unchanged bool, err error) {
	ax := newXAxis(o, r)
	if o.xData {
		ax = ax.fitToData([]*imageResult{r})
	}
	spots, err := sfrSpots(r, ax, at, p.segmentStep)
	if err != nil {
		return "", "", false, err
	}

	yMax := 0.0
	for _, s := range r.segments {
		for _, res := range s.sfr {
			if res != nil {
				yMax = math.Max(yMax, res.mtf50)
			}
		}
	}
	yMax = math.Max(0.1, math.Ceil(yMax/0.05)*0.05)

	m := r.meta
	d := singleData{
		Title:         filepath.Base(r.path),
		File:          filepath.Base(r.path),
		Camera:        m.camera,
		Lens:          m.lens,
		Settings:      m.settingsLine(),
		Date:          m.date,
		CFA:           r.src.cfa.String(),
		Decoder:       r.src.decoder,
		Segments:      len(r.segments),
		WB:            wbDescription(r),
		GraphSettings: ax.settings(),
		XDescription:  ax.description(),
		SFRMax:        p.curveMax,
		HasAt:         len(at) > 0,
		Params: fmt.Sprintf("%dx oversampling, %g px segments every %g px, ROI ±%d px",
			p.oversample, p.segmentLength, p.segmentStep, p.roiHalfHeight),
	}
	if m.camera != "" && m.fNumber > 0 {
		g := reportGroup{camera: m.camera, lens: m.lens, focalMM: m.focalMM}
		d.Title = fmt.Sprintf("%s · f/%g", g.title(), m.fNumber)
	}
	if r.src.pixelPitch > 0 {
		d.Pitch = fmt.Sprintf("%g µm (%s)", r.src.pixelPitch, r.src.pitchOrigin)
		d.NyquistLpmm = fmt.Sprintf("%.0f lp/mm", nyquist*1000/r.src.pixelPitch)
	}

	ps := newPeakScale(o, r)
	if ps.depth() {
		d.Target = ps.target.describe()
	}
	var marks []float64
	for i, sp := range spots {
		s := r.segments[sp.seg]
		x := ax.pos(s.midpoint[0])
		marks = append(marks, x)
		where := fmt.Sprintf("X = %s %s, %.1f° edge angle", ax.format(x), ax.unit(), s.angleDeg)
		reasons := strings.Join(sp.reasons, ", ")
		svg, err := sfrGraph(r, sp.seg, fmt.Sprintf("%d: %s", i+1, reasons), p.curveMax)
		if err != nil {
			return "", "", false, err
		}
		d.SFRGraphs = append(d.SFRGraphs, singleSFRGraph{Number: i + 1, Reasons: reasons, Where: where, SVG: svg})
	}
	if d.MTFGraph, err = mtfGraph(r, ax, ps, yMax, marks); err != nil {
		return "", "", false, err
	}

	var buf bytes.Buffer
	if err := singleTemplate.Execute(&buf, d); err != nil {
		return "", "", false, err
	}
	path = filepath.Join(dir, singleReportName(r.path))
	backup, unchanged, err = writeFileWithBackup(path, buf.Bytes())
	return path, backup, unchanged, err
}
