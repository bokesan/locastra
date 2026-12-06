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
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gonum.org/v1/plot"
	"gonum.org/v1/plot/font"
	"gonum.org/v1/plot/plotter"
	"gonum.org/v1/plot/vg"
	"gonum.org/v1/plot/vg/draw"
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

// mtfGraph renders the MTF50 of each channel over the X position as SVG.
func mtfGraph(r *imageResult, yMax float64) (template.HTML, error) {
	p := plot.New()
	p.Title.Text = fmt.Sprintf("f/%g", r.meta.fNumber)
	p.Title.TextStyle.Font.Size = vg.Points(14)
	p.X.Label.Text = "X position (px)"
	p.Y.Label.Text = "MTF50 (cycles/pixel)"
	p.X.Min, p.X.Max = 0, float64(r.src.data.w)
	p.Y.Min, p.Y.Max = 0, yMax
	p.Add(plotter.NewGrid())
	p.Legend.Top = false
	p.Legend.Left = false
	p.Legend.XOffs = -vg.Points(6)
	p.Legend.YOffs = vg.Points(6)
	p.Legend.Padding = vg.Points(3)
	p.Legend.ThumbnailWidth = vg.Points(22)

	for c, ch := range r.channels {
		var pts plotter.XYs
		for _, s := range r.segments {
			if res := s.sfr[c]; res != nil {
				pts = append(pts, plotter.XY{X: s.midpoint[0], Y: res.mtf50})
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
		line.Width = vg.Points(1.5)
		points.Color = col
		points.Shape = draw.CircleGlyph{}
		points.Radius = vg.Points(1.5)
		p.Add(line, points)
		p.Legend.Add(ch.name, line, points)
	}

	wt, err := p.WriterTo(18*vg.Centimeter, 10*vg.Centimeter, "svg")
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if _, err := wt.WriteTo(&buf); err != nil {
		return "", err
	}
	svg := svgPreamble.ReplaceAllString(buf.String(), "$1")
	svg = strings.ReplaceAll(svg, "font-family:Liberation Sans", "font-family:'Liberation Sans',Helvetica,Arial,sans-serif")
	return template.HTML(svg), nil
}

func init() {
	plot.DefaultFont = font.Font{Typeface: "Liberation", Variant: "Sans"}
	plotter.DefaultFont = plot.DefaultFont
}

// reportFileName derives a file name from the group's camera, lens and
// focal length.
func reportFileName(g *reportGroup) string {
	name := fmt.Sprintf("%s_%s_%gmm", g.camera, g.lens, g.focalMM)
	name = regexp.MustCompile(`[^A-Za-z0-9.\-]+`).ReplaceAllString(name, "_")
	return strings.Trim(name, "_.") + ".html"
}

type reportRow struct {
	FNumber, File, Exposure, ISO, Date string
	Segments                           int
	Means                              []string // mean MTF50 per channel (c/p)
	YLpmm                              string
}

type reportGraph struct {
	FNumber, File, Settings, WB string
	SVG                         template.HTML
}

type reportData struct {
	Title, Camera, Lens, Focal, Pitch, CFA, Params string
	Channels                                       []string
	HasLpmm                                        bool
	Rows                                           []reportRow
	Graphs                                         []reportGraph
}

var reportTemplate = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
  body { font-family: -apple-system, "Segoe UI", Helvetica, Arial, sans-serif; color: #222; margin: 2em auto; max-width: 60em; padding: 0 1em; }
  h1 { font-size: 1.5em; margin-bottom: .3em; }
  table { border-collapse: collapse; margin: 1em 0; font-size: .9em; }
  th, td { padding: .25em .7em; border-bottom: 1px solid #ddd; text-align: left; }
  td.num, th.num { text-align: right; font-variant-numeric: tabular-nums; }
  dl.info { display: grid; grid-template-columns: max-content auto; gap: .2em 1em; margin: 0; }
  dl.info dt { font-weight: 600; }
  dl.info dd { margin: 0; }
  figure { margin: 2em 0; page-break-inside: avoid; break-inside: avoid; }
  figure svg { width: 100%; height: auto; max-width: 18cm; }
  figcaption { font-size: .85em; color: #555; }
  @media print { body { margin: 0; max-width: none; } }
</style>
</head>
<body>
<h1>{{.Title}}</h1>
<dl class="info">
  <dt>Camera</dt><dd>{{.Camera}}</dd>
  <dt>Lens</dt><dd>{{.Lens}}</dd>
  <dt>Focal length</dt><dd>{{.Focal}}</dd>
  {{if .Pitch}}<dt>Pixel pitch</dt><dd>{{.Pitch}}</dd>{{end}}
  <dt>CFA pattern</dt><dd>{{.CFA}}</dd>
  <dt>Analysis</dt><dd>{{.Params}}</dd>
</dl>

<h2>Summary</h2>
<table>
<thead><tr>
  <th>Aperture</th><th>File</th><th>Exposure</th><th class="num">ISO</th><th class="num">Segments</th>
  {{range .Channels}}<th class="num">MTF50 {{.}}</th>{{end}}
  {{if .HasLpmm}}<th class="num">Y lp/mm</th>{{end}}
</tr></thead>
<tbody>
{{range .Rows}}<tr>
  <td>{{.FNumber}}</td><td>{{.File}}</td><td>{{.Exposure}}</td><td class="num">{{.ISO}}</td><td class="num">{{.Segments}}</td>
  {{range .Means}}<td class="num">{{.}}</td>{{end}}
  {{if $.HasLpmm}}<td class="num">{{.YLpmm}}</td>{{end}}
</tr>
{{end}}</tbody>
</table>
<p>MTF50 values are means over all edge segments, in cycles/pixel.</p>

<h2>MTF50 across the image</h2>
{{range .Graphs}}<figure>
{{.SVG}}
<figcaption>{{.FNumber}} — {{.File}} ({{.Settings}}){{if .WB}}. {{.WB}}{{end}}</figcaption>
</figure>
{{end}}
</body>
</html>
`))

func meanMTF50(r *imageResult, c int) (float64, int) {
	var sum float64
	n := 0
	for _, s := range r.segments {
		if res := s.sfr[c]; res != nil {
			sum += res.mtf50
			n++
		}
	}
	if n == 0 {
		return math.NaN(), 0
	}
	return sum / float64(n), n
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

// writeReport writes the HTML report of one group into dir and returns the
// file path.
func writeReport(dir string, g *reportGroup, p analyzeParams) (string, error) {
	if len(g.images) == 0 {
		return "", errors.New("empty report group")
	}
	first := g.images[0]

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
		Title:  g.title(),
		Camera: g.camera,
		Lens:   g.lens,
		Focal:  fmt.Sprintf("%g mm", g.focalMM),
		CFA:    first.src.cfa.String(),
		Params: fmt.Sprintf("%dx oversampling, %g px segments every %g px, ROI ±%d px",
			p.oversample, p.segmentLength, p.segmentStep, p.roiHalfHeight),
	}
	if d.Lens == "" {
		d.Lens = "unknown"
	}
	if first.src.pixelPitch > 0 {
		d.Pitch = fmt.Sprintf("%g µm", first.src.pixelPitch)
		d.HasLpmm = true
	}
	for _, ch := range first.channels {
		d.Channels = append(d.Channels, ch.name)
	}

	for _, r := range g.images {
		row := reportRow{
			FNumber:  fmt.Sprintf("f/%g", r.meta.fNumber),
			File:     filepath.Base(r.path),
			Exposure: r.meta.exposure,
			ISO:      r.meta.iso,
			Segments: len(r.segments),
		}
		for c := range r.channels {
			if mean, n := meanMTF50(r, c); n > 0 {
				row.Means = append(row.Means, fmt.Sprintf("%.4f", mean))
				if r.channels[c].name == "Y" && r.src.pixelPitch > 0 {
					row.YLpmm = fmt.Sprintf("%.1f", mean*1000/r.src.pixelPitch)
				}
			} else {
				row.Means = append(row.Means, "–")
			}
		}
		d.Rows = append(d.Rows, row)

		svg, err := mtfGraph(r, yMax)
		if err != nil {
			return "", fmt.Errorf("%s: %w", r.path, err)
		}
		d.Graphs = append(d.Graphs, reportGraph{
			FNumber:  row.FNumber,
			File:     row.File,
			Settings: r.meta.settingsLine(),
			WB:       wbDescription(r),
			SVG:      svg,
		})
	}

	var buf bytes.Buffer
	if err := reportTemplate.Execute(&buf, d); err != nil {
		return "", err
	}
	path := filepath.Join(dir, reportFileName(g))
	return path, os.WriteFile(path, buf.Bytes(), 0o644)
}
