// Command locastra is an 8x-oversampled ISO 12233 slanted-edge SFR falloff
// analyzer for raw camera files (derived from sfr_falloff.py). Each CFA
// color channel and the white-balanced combination of all pixels ("Y") are
// analyzed separately.
package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

type options struct {
	images     []string
	segLen     float64
	step       float64
	roiHalfH   int
	oversample int
	trim       float64
	maxAngle   float64
	csvPath    string
	cfa        string
	pitch      float64
	cameras    string
	reportDir  string
	jobs       int
}

const usage = `usage: locastra [-h] [--seg-len SEG_LEN] [--step STEP] [--roi-half-h ROI_HALF_H]
                [--oversample OVERSAMPLE] [--trim TRIM] [--max-angle MAX_ANGLE]
                [--csv CSV] [--cfa CFA] [--pitch PITCH] [--cameras CAMERAS]
                [--report DIR] [--jobs JOBS]
                images [images ...]
`

const help = `
8x-oversampled ISO 12233 slanted-edge SFR falloff analyzer for raw files.

positional arguments:
  images                Raw image files (landscape orientation, horizontal
                        edge)

options:
  -h, --help            show this help message and exit
  --seg-len SEG_LEN     Segment length in px (default: 200)
  --step STEP           Step size in px (default: 100)
  --roi-half-h ROI_HALF_H
                        ROI half-height perpendicular to edge (default: 32 px)
  --oversample OVERSAMPLE
                        ESF oversampling factor (default: 8)
  --trim TRIM           Fraction to trim from each end (default: 0.05)
  --max-angle MAX_ANGLE
                        Max angle in degrees (default: 25.0)
  --csv CSV             Optional CSV output path for plotting MTF falloff
  --cfa CFA             CFA pattern, e.g. RG/GB (default: from the camera
                        config or dcraw)
  --pitch PITCH         Pixel pitch in micrometers, adds lp/mm (default: from
                        the camera config)
  --cameras CAMERAS     Camera configuration file (default: cameras.json, if
                        present)
  --report DIR          Write HTML reports into DIR: one per camera, lens and
                        focal length, with one graph per f-number
  --jobs JOBS           Number of images analyzed in parallel (default: number
                        of CPUs, at most 8)

Raw files (.nef, .cr2, .arw, .raf, .dng, ...) are decoded with
"dcraw -c -4 -D -t 0" and analyzed per CFA color channel and for all
pixels of the white-balanced image ("Y"). Metadata is read with exiftool
(falling back to dcraw).
`

func argError(msg string) {
	fmt.Fprint(os.Stderr, usage)
	fmt.Fprintf(os.Stderr, "locastra: error: %s\n", msg)
	os.Exit(2)
}

// parseArgs parses arguments like Python's argparse: options may appear
// anywhere, as "--opt value" or "--opt=value", and may be abbreviated.
func parseArgs(args []string) options {
	o := options{segLen: 200, step: 100, roiHalfH: 32, oversample: 8, trim: 0.05, maxAngle: 25}
	names := []string{"--seg-len", "--step", "--roi-half-h", "--oversample", "--trim", "--max-angle", "--csv",
		"--cfa", "--pitch", "--cameras", "--report", "--jobs", "--help"}
	parseFloat := func(name, v string) float64 {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			argError(fmt.Sprintf("argument %s: invalid float value: '%s'", name, v))
		}
		return f
	}
	parseInt := func(name, v string) int {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			argError(fmt.Sprintf("argument %s: invalid int value: '%s'", name, v))
		}
		return n
	}
	onlyPositional := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if onlyPositional || !strings.HasPrefix(a, "-") || a == "-" {
			o.images = append(o.images, a)
			continue
		}
		if a == "--" {
			onlyPositional = true
			continue
		}
		if a == "-h" {
			fmt.Print(usage + help)
			os.Exit(0)
		}
		key, val, hasVal := strings.Cut(a, "=")
		var matches []string
		for _, n := range names {
			if n == key {
				matches = []string{n}
				break
			}
			if strings.HasPrefix(n, key) && strings.HasPrefix(key, "--") {
				matches = append(matches, n)
			}
		}
		if len(matches) == 0 {
			// argparse treats negative numbers and unknown dash-arguments
			// containing a space as positionals.
			if looksNumeric(a) || strings.Contains(a, " ") {
				o.images = append(o.images, a)
				continue
			}
			argError("unrecognized arguments: " + a)
		}
		if len(matches) > 1 {
			argError(fmt.Sprintf("ambiguous option: %s could match %s", key, strings.Join(matches, ", ")))
		}
		name := matches[0]
		if name == "--help" {
			fmt.Print(usage + help)
			os.Exit(0)
		}
		if !hasVal {
			if i+1 >= len(args) || (strings.HasPrefix(args[i+1], "-") && args[i+1] != "-" && !looksNumeric(args[i+1])) {
				argError(fmt.Sprintf("argument %s: expected one argument", name))
			}
			i++
			val = args[i]
		}
		switch name {
		case "--seg-len":
			o.segLen = parseFloat(name, val)
		case "--step":
			o.step = parseFloat(name, val)
		case "--roi-half-h":
			o.roiHalfH = parseInt(name, val)
		case "--oversample":
			o.oversample = parseInt(name, val)
		case "--trim":
			o.trim = parseFloat(name, val)
		case "--max-angle":
			o.maxAngle = parseFloat(name, val)
		case "--csv":
			o.csvPath = val
		case "--cfa":
			o.cfa = val
		case "--pitch":
			o.pitch = parseFloat(name, val)
		case "--cameras":
			o.cameras = val
		case "--report":
			o.reportDir = val
		case "--jobs":
			o.jobs = parseInt(name, val)
			if o.jobs < 1 {
				argError("argument --jobs: must be at least 1")
			}
		}
	}
	if len(o.images) == 0 {
		argError("the following arguments are required: images")
	}
	return o
}

func looksNumeric(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// pyRepr formats a float64 like Python's repr(float).
func pyRepr(x float64) string {
	switch {
	case math.IsNaN(x):
		return "nan"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	}
	sign := ""
	if math.Signbit(x) {
		sign = "-"
		x = -x
	}
	if x == 0 {
		return sign + "0.0"
	}
	e := strconv.FormatFloat(x, 'e', -1, 64) // d.ddde±XX
	mant, expStr, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expStr)
	digits := strings.Replace(mant, ".", "", 1)
	if exp >= -4 && exp < 16 {
		var s string
		switch {
		case exp < 0:
			s = "0." + strings.Repeat("0", -exp-1) + digits
		case exp+1 >= len(digits):
			s = digits + strings.Repeat("0", exp+1-len(digits)) + ".0"
		default:
			s = digits[:exp+1] + "." + digits[exp+1:]
		}
		return sign + s
	}
	m := digits[:1]
	if len(digits) > 1 {
		m += "." + digits[1:]
	}
	es := "+"
	if exp < 0 {
		es = "-"
		exp = -exp
	}
	return fmt.Sprintf("%s%se%s%02d", sign, m, es, exp)
}

// pyRoundN mirrors Python's round(x, n) for floats.
func pyRoundN(x float64, n int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', n, 64), 64)
	return r
}

// csvField quotes a field the way Python's csv module (QUOTE_MINIMAL) does.
func csvField(s string) string {
	if strings.ContainsAny(s, ",\"\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// fmtOpt formats v with format f, or right-aligns "-" if r is nil.
func fmtOpt(r *sfrResult, get func(*sfrResult) float64, f string, width int) string {
	if r == nil {
		return fmt.Sprintf("%*s", width, "-")
	}
	return fmt.Sprintf(f, get(r))
}

// analyzeImage decodes and analyzes one raw image.
func analyzeImage(path string, meta imageMeta, o options, cameras []cameraConfig, params analyzeParams) *imageResult {
	r := &imageResult{path: path, meta: meta}
	src, err := loadImageSource(path, o, cameras)
	if err != nil {
		r.err = err
		return r
	}
	r.src = src
	// One channel per CFA color, plus "Y": all pixels of the white-balanced
	// image.
	var balanced *grayImage
	balanced, r.wbRef, r.wb = whiteBalance(src.data, src.cfa)
	r.channels = append(src.cfa.channels(), channel{name: "Y", data: balanced})
	r.segments = analyzeEdgeFalloff(src.data, params, r.channels)
	// Keep only the image size; release the pixel data.
	r.src.data = &grayImage{w: src.data.w, h: src.data.h}
	for i := range r.channels {
		r.channels[i].data = nil
	}
	return r
}

// printResult writes the text report of one image.
func printResult(out *bufio.Writer, r *imageResult, o options) {
	if r.err != nil {
		out.Flush()
		fmt.Fprintf(os.Stderr, "Error loading %s: %v\n", r.path, r.err)
	}
	if r.err != nil || len(r.segments) == 0 {
		fmt.Fprintf(out, "%s: No valid SFR segments detected.\n", r.path)
		printMeta(out, r.meta)
		return
	}
	src := r.src
	pitchInfo := ""
	if src.pixelPitch > 0 {
		pitchInfo = fmt.Sprintf(", pixel pitch %g µm", src.pixelPitch)
	}
	fmt.Fprintf(out, "%s: %d SFR segments analyzed (%dx oversampling, CFA %s from %s%s)\n",
		r.path, len(r.segments), o.oversample, src.cfa, src.cfaOrigin, pitchInfo)
	printMeta(out, r.meta)
	if wb := wbDescription(r); wb != "" {
		fmt.Fprintf(out, "  %s\n", wb)
	}
	var hdr strings.Builder
	fmt.Fprintf(&hdr, "  %3s | %9s | %7s", "Seg", "SignedPos", "Angle")
	for _, ch := range r.channels {
		fmt.Fprintf(&hdr, " | %7s", "MTF50 "+ch.name)
	}
	fmt.Fprintln(out, hdr.String())
	fmt.Fprintf(out, "  %s\n", strings.Repeat("-", hdr.Len()-2))
	for i, s := range r.segments {
		fmt.Fprintf(out, "  %03d | %+9.3f | %+6.2f°", i, s.signedPos, s.angleDeg)
		for c := range r.channels {
			fmt.Fprintf(out, " | %s", fmtOpt(s.sfr[c], func(r *sfrResult) float64 { return r.mtf50 }, "%7.4f", 7))
		}
		fmt.Fprintln(out)
	}
	// Per-channel summary over all segments.
	fmt.Fprintln(out, "  Mean MTF50 per channel (c/p"+map[bool]string{true: ", lp/mm", false: ""}[src.pixelPitch > 0]+"):")
	for c, ch := range r.channels {
		mean, n := meanMTF50(r, c)
		switch {
		case n == 0:
			fmt.Fprintf(out, "    %s: -\n", ch.name)
		case src.pixelPitch > 0:
			fmt.Fprintf(out, "    %s: %.4f c/p, %.1f lp/mm (%d segments)\n", ch.name, mean, mean*1000/src.pixelPitch, n)
		default:
			fmt.Fprintf(out, "    %s: %.4f c/p (%d segments)\n", ch.name, mean, n)
		}
	}
}

// csvRows returns the CSV rows (one per segment and channel) of one image.
func csvRows(r *imageResult) [][]string {
	var rows [][]string
	base := filepath.Base(r.path)
	lpmm := func(cyPx float64) string {
		if r.src.pixelPitch <= 0 {
			return ""
		}
		return pyRepr(pyRoundN(cyPx*1000/r.src.pixelPitch, 2))
	}
	for i, s := range r.segments {
		for c, res := range s.sfr {
			if res == nil {
				continue
			}
			rows = append(rows, []string{
				base, strconv.Itoa(i), r.channels[c].name,
				pyRepr(pyRoundN(s.midpoint[0], 2)),
				pyRepr(pyRoundN(s.midpoint[1], 2)),
				pyRepr(pyRoundN(s.signedPos, 4)),
				pyRepr(pyRoundN(s.normRadius, 4)),
				pyRepr(pyRoundN(s.angleDeg, 4)),
				pyRepr(pyRoundN(res.mtf50, 5)),
				pyRepr(pyRoundN(res.mtf20, 5)),
				pyRepr(pyRoundN(res.contrast, 4)),
				lpmm(res.mtf50), lpmm(res.mtf20),
			})
		}
	}
	return rows
}

func fatal(problems []string) {
	for _, p := range problems {
		fmt.Fprintf(os.Stderr, "locastra: error: %s\n", p)
	}
	os.Exit(1)
}

func main() {
	o := parseArgs(os.Args[1:])
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	var cameras []cameraConfig
	cfgPath := o.cameras
	if cfgPath == "" {
		if _, err := os.Stat("cameras.json"); err == nil {
			cfgPath = "cameras.json"
		}
	}
	if cfgPath != "" {
		var err error
		if cameras, err = loadCameraConfigs(cfgPath); err != nil {
			fatal([]string{fmt.Sprintf("loading camera config: %v", err)})
		}
	}

	// Validate all inputs before the (slow) analysis.
	var problems []string
	for _, p := range o.images {
		if _, err := os.Stat(p); err != nil {
			problems = append(problems, err.Error())
		} else if !isRawFile(p) {
			problems = append(problems, fmt.Sprintf("%s: not a raw camera file", p))
		}
	}
	if len(problems) > 0 {
		fatal(problems)
	}
	metas := readMetadata(o.images)
	for i, m := range metas {
		if m.portrait() {
			problems = append(problems, fmt.Sprintf("%s: portrait orientation; only landscape images are supported", o.images[i]))
		}
	}
	if o.reportDir != "" {
		problems = append(problems, checkReportInputs(o.images, metas)...)
	}
	if len(problems) > 0 {
		if o.reportDir != "" {
			problems = append(problems, "no report generated")
		}
		fatal(problems)
	}

	params := analyzeParams{
		maxAngleDeg:   o.maxAngle,
		trimFraction:  o.trim,
		segmentLength: o.segLen,
		segmentStep:   o.step,
		roiHalfHeight: o.roiHalfH,
		oversample:    o.oversample,
	}

	// Analyze in parallel; print the results in input order.
	jobs := o.jobs
	if jobs == 0 {
		jobs = min(runtime.NumCPU(), 8)
	}
	results := make([]*imageResult, len(o.images))
	done := make([]chan struct{}, len(o.images))
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for i, p := range o.images {
		done[i] = make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			results[i] = analyzeImage(p, metas[i], o, cameras, params)
			<-sem
			close(done[i])
		}()
	}
	var rows [][]string
	for i := range o.images {
		<-done[i]
		printResult(out, results[i], o)
		out.Flush()
		if results[i].err == nil {
			rows = append(rows, csvRows(results[i])...)
		}
	}
	wg.Wait()

	if o.csvPath != "" && len(rows) > 0 {
		header := []string{"image", "segment_idx", "channel", "mid_x", "mid_y", "signed_pos", "norm_radius",
			"angle_deg", "mtf50_cy_px", "mtf20_cy_px", "contrast", "mtf50_lp_mm", "mtf20_lp_mm"}
		var sb strings.Builder
		for _, row := range append([][]string{header}, rows...) {
			for j, f := range row {
				if j > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString(csvField(f))
			}
			sb.WriteString("\r\n")
		}
		if err := os.WriteFile(o.csvPath, []byte(sb.String()), 0o644); err != nil {
			out.Flush()
			fatal([]string{fmt.Sprintf("writing %s: %v", o.csvPath, err)})
		}
		fmt.Fprintf(out, "Saved falloff data to %s\n", o.csvPath)
	}

	if o.reportDir != "" {
		var failed []string
		var ok []*imageResult
		for _, r := range results {
			if r.err != nil || len(r.segments) == 0 {
				failed = append(failed, r.path)
			} else {
				ok = append(ok, r)
			}
		}
		if len(failed) > 0 {
			out.Flush()
			fatal([]string{fmt.Sprintf("no valid SFR segments in %s; no report generated", strings.Join(failed, ", "))})
		}
		if err := os.MkdirAll(o.reportDir, 0o755); err != nil {
			out.Flush()
			fatal([]string{err.Error()})
		}
		for _, g := range groupResults(ok) {
			path, err := writeReport(o.reportDir, g, params)
			if err != nil {
				out.Flush()
				fatal([]string{fmt.Sprintf("writing report: %v", err)})
			}
			fmt.Fprintf(out, "Wrote report %s (%d images)\n", path, len(g.images))
		}
	}
}
