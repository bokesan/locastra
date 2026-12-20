// Command locastra (LoCAstra) is an 8x-oversampled ISO 12233 slanted-edge SFR falloff
// analyzer for raw camera files. Each CFA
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
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"time"
)

// version is the program version: the minor number is incremented for
// enhancements, the patch number for small fixes.
const version = "0.7.0"

type options struct {
	images     []string
	segLen     float64
	step       float64
	roiHalfH   int
	oversample int
	trim       float64
	maxAngle   float64
	csv        bool
	cfa        string
	pitch      float64
	cameras    string
	decoder    string
	outputDir  string
	jobs       int
	verbose    bool
	fullStops  bool
	xOrigin    string
	xUnit      string
	xRange     string
	compare    string
	apertures  []float64
	align      string
	cpuProfile string
	single     bool
	sfrMax     float64
	sfrAt      []float64
	target     targetGeometry
}

const usage = `usage: locastra [-h] [-V] [-v] [-o DIR] [--jobs JOBS] [--cpuprofile FILE]
                [--csv] [--compare {lens,camera}] [--align {none,peak}]
                [--single] [--sfr-max F] [--sfr-at LIST]
                [--apertures LIST] [--full-stops]
                [--x-origin {center,left}] [--x-unit {mm,px}]
                [--x-range {sensor,data}]
                [--distance DIST --tilt DEG]
                [--cameras CAMERAS] [--pitch PITCH] [--cfa CFA]
                [--decoder {auto,libraw,dcraw}]
                [--seg-len SEG_LEN] [--step STEP] [--roi-half-h ROI_HALF_H]
                [--oversample OVERSAMPLE] [--trim TRIM] [--max-angle MAX_ANGLE]
                images [images ...]
`

const help = `
LoCAstra: 8x-oversampled ISO 12233 slanted-edge SFR falloff analyzer for raw
files.

positional arguments:
  images                Raw image files (landscape orientation, horizontal
                        edge)

general options:
  -h, --help            show this help message and exit
  -V, --version         show the program's version number and exit
  -v, --verbose         Also print the MTF50 of every edge segment
  -o DIR, --output-dir DIR
                        Directory for the output files (default: the current
                        directory)
  --jobs JOBS           Number of images analyzed in parallel (default: number
                        of CPUs, at most 8)
  --cpuprofile FILE     Write a CPU profile (for "go tool pprof") to FILE

report format:
  --csv                 Write CSV files with the MTF data of all segments and
                        channels instead of HTML reports
  --compare {lens,camera}
                        Write comparison reports instead: of all lenses per
                        camera, or of all cameras per lens and focal length
  --align {none,peak}   Comparison reports: shift the MTF50 curves of the
                        lenses or cameras so that their Y peaks are at 0
                        (default: none)
  --single              Write one HTML report per image instead: the MTF50
                        graph and SFR graphs at the peaks of the channels
  --sfr-max F           Single-image reports: maximum frequency of the SFR
                        graphs in cycles/pixel, 0.5 to 2 (default: 1)
  --sfr-at LIST         Single-image reports: additional X positions for SFR
                        graphs, e.g. -10,0,10, in the unit and from the origin
                        given by --x-unit and --x-origin

image selection:
  --apertures LIST      Include only these f-numbers, e.g. 2.8,5.6,8
  --full-stops          Include only the smallest and largest f-number of each
                        lens and the full stops (1.4, 2, 2.8, 4, 5.6, 8, 11,
                        ...) in between

graph axes:
  --x-origin {center,left}
                        Origin of X positions (graphs, peak positions): the
                        image center (default) or the left image edge
  --x-unit {mm,px}      Unit of X positions: millimeters on the sensor
                        (default; pixels if the pixel pitch is unknown) or
                        pixels
  --x-range {sensor,data}
                        X range of the graphs: the full sensor width
                        (default) or only the range with data points, the
                        same for all graphs of a report and symmetric
                        around the image center unless --x-origin is left

target geometry:
  --distance DIST       Distance from the sensor plane to the center of the
                        target, in cm or with a unit (136, 136cm, 1.36m).
                        Together with --tilt, axial CA and focus shift are
                        reported as distances along the optical axis and in
                        percent of the target distance, instead of as
                        positions on the sensor
  --tilt DEG            Tilt of the target around its vertical axis in
                        degrees; 0 would be parallel to the sensor. Positive
                        if the left end of the edge (as seen in the image)
                        is closer to the camera, negative if the right end is

camera and raw decoding:
  --cameras CAMERAS     Camera configuration file (default: cameras.json in
                        the current directory or in the "locastra" folder of
                        the user configuration directory, e.g.
                        ~/.config/locastra/cameras.json or
                        %APPDATA%\locastra\cameras.json)
  --pitch PITCH         Pixel pitch in micrometers, adds lp/mm (default: from
                        the camera config)
  --cfa CFA             CFA pattern, e.g. RG/GB (default: from the camera
                        config or the raw decoder)
  --decoder {auto,libraw,dcraw}
                        Raw decoder: LibRaw's unprocessed_raw and
                        raw-identify, falling back to dcraw for files LibRaw
                        cannot decode (default: auto), or only one of them

SFR analysis:
  --seg-len SEG_LEN     Segment length in px (default: 200)
  --step STEP           Step size in px (default: 50)
  --roi-half-h ROI_HALF_H
                        ROI half-height perpendicular to edge (default: 32 px)
  --oversample OVERSAMPLE
                        ESF oversampling factor (default: 8)
  --trim TRIM           Fraction to trim from each end (default: 0.05)
  --max-angle MAX_ANGLE
                        Max angle in degrees (default: 25.0)

One output file is written per camera, lens and focal length: by default an
HTML report with one graph per f-number, with --csv a CSV file. With
--compare, one HTML report is written per compared camera (lenses) or lens
(cameras); with --single, one HTML report per image, named after it.

Raw files (.nef, .cr2, .arw, .raf, .dng, ...) are decoded, undemosaiced,
with LibRaw's unprocessed_raw or "dcraw -c -4 -D -t 0" and analyzed per CFA
color channel and for all pixels of the white-balanced image ("Y").
Metadata is read with exiftool (falling back to the raw decoder).
`

func argError(msg string) {
	fmt.Fprint(os.Stderr, usage)
	fmt.Fprintf(os.Stderr, "locastra: error: %s\n", msg)
	os.Exit(2)
}

// parseArgs parses the command line: options may appear anywhere, as
// "--opt value" or "--opt=value", and may be abbreviated.
func parseArgs(args []string) options {
	o := options{segLen: 200, step: 50, roiHalfH: 32, oversample: 8, trim: 0.05, maxAngle: 25, sfrMax: 1,
		xOrigin: "center", xUnit: "mm", xRange: "sensor", align: "none", decoder: "auto", outputDir: "."}
	names := []string{"--seg-len", "--step", "--roi-half-h", "--oversample", "--trim", "--max-angle", "--csv",
		"--output-dir", "--cfa", "--pitch", "--cameras", "--decoder", "--x-origin", "--x-unit", "--x-range", "--compare", "--align", "--apertures", "--jobs", "--cpuprofile", "--full-stops", "--single", "--sfr-max", "--sfr-at", "--distance", "--tilt", "--verbose", "--version", "--help"}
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
	sfrOpt := "" // --sfr-max or --sfr-at, if given
	tiltGiven := false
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
		if a == "-v" {
			o.verbose = true
			continue
		}
		if a == "-V" {
			writeVersion(os.Stdout, useColor(os.Stdout))
			os.Exit(0)
		}
		if strings.HasPrefix(a, "-o") {
			// -o DIR or -oDIR
			if a == "-o" {
				a = "--output-dir"
			} else {
				a = "--output-dir=" + a[2:]
			}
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
			// Negative numbers and unknown dash-arguments containing a
			// space are treated as positionals.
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
		if name == "--version" {
			writeVersion(os.Stdout, useColor(os.Stdout))
			os.Exit(0)
		}
		if name == "--verbose" || name == "--full-stops" || name == "--csv" || name == "--single" {
			if hasVal {
				argError("argument " + name + ": ignored explicit argument '" + val + "'")
			}
			switch name {
			case "--verbose":
				o.verbose = true
			case "--full-stops":
				o.fullStops = true
			case "--single":
				o.single = true
			default:
				o.csv = true
			}
			continue
		}
		if !hasVal {
			if i+1 >= len(args) || (strings.HasPrefix(args[i+1], "-") && args[i+1] != "-" && !looksNumericList(args[i+1])) {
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
		case "--output-dir":
			o.outputDir = val
		case "--cfa":
			o.cfa = val
		case "--pitch":
			o.pitch = parseFloat(name, val)
		case "--cameras":
			o.cameras = val
		case "--decoder":
			o.decoder = choice(name, val, "auto", "libraw", "dcraw")
		case "--cpuprofile":
			o.cpuProfile = val
		case "--x-origin":
			o.xOrigin = choice(name, val, "center", "left")
		case "--x-unit":
			o.xUnit = choice(name, val, "mm", "px")
		case "--x-range":
			o.xRange = choice(name, val, "sensor", "data")
		case "--compare":
			o.compare = choice(name, val, "lens", "camera")
		case "--align":
			o.align = choice(name, val, "none", "peak")
		case "--apertures":
			o.apertures = nil
			for _, f := range strings.Split(val, ",") {
				f = strings.TrimPrefix(strings.TrimSpace(f), "f/")
				v := parseFloat(name, f)
				if v <= 0 {
					argError(fmt.Sprintf("argument %s: invalid f-number: '%s'", name, f))
				}
				o.apertures = append(o.apertures, v)
			}
		case "--sfr-max":
			sfrOpt = name
			o.sfrMax = parseFloat(name, val)
			if !(o.sfrMax >= 0.5 && o.sfrMax <= 2) {
				argError(fmt.Sprintf("argument %s: must be between 0.5 and 2: '%s'", name, val))
			}
		case "--sfr-at":
			sfrOpt = name
			o.sfrAt = nil
			for _, f := range strings.Split(val, ",") {
				o.sfrAt = append(o.sfrAt, parseFloat(name, f))
			}
		case "--distance":
			d, ok := parseDistance(val)
			if !ok {
				argError(fmt.Sprintf("argument %s: invalid distance: '%s'", name, val))
			}
			o.target.distance = d
		case "--tilt":
			tiltGiven = true
			o.target.tiltDeg = parseFloat(name, val)
			if a := math.Abs(o.target.tiltDeg); !(a > 0 && a < 90) {
				argError(fmt.Sprintf("argument %s: must be between 0 and 90 degrees (or 0 and -90): '%s'", name, val))
			}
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
	if o.compare != "" && o.csv {
		argError("argument --compare: not allowed with argument --csv")
	}
	if o.align != "none" && o.compare == "" {
		argError("argument --align: only allowed with argument --compare")
	}
	if sfrOpt != "" && !o.single {
		argError("argument " + sfrOpt + ": only allowed with argument --single")
	}
	if o.single && o.csv {
		argError("argument --single: not allowed with argument --csv")
	}
	if o.single && o.compare != "" {
		argError("argument --single: not allowed with argument --compare")
	}
	if o.target.known() != tiltGiven {
		argError("arguments --distance and --tilt: only allowed together")
	}
	if o.target.known() && o.csv {
		argError("arguments --distance and --tilt: not allowed with argument --csv")
	}
	if o.sfrMax > float64(o.oversample)/4 {
		// The correction for the binning and the derivative divides by
		// sinc(pi*f/oversample)^2 and sinc(2*pi*f/oversample), which
		// approaches 0 at oversample/2.
		argError(fmt.Sprintf("argument --sfr-max: at most %g with --oversample %d", float64(o.oversample)/4, o.oversample))
	}
	if o.compare == "camera" && o.pitch > 0 {
		argError("argument --pitch: not allowed with --compare camera (the cameras' pixel pitches differ)")
	}
	return o
}

// choice validates an option value against its allowed choices.
func choice(name, val string, choices ...string) string {
	for _, c := range choices {
		if val == c {
			return val
		}
	}
	quoted := make([]string, len(choices))
	for i, c := range choices {
		quoted[i] = "'" + c + "'"
	}
	argError(fmt.Sprintf("argument %s: invalid choice: '%s' (choose from %s)", name, val, strings.Join(quoted, ", ")))
	return ""
}

func looksNumeric(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// looksNumericList reports whether s is a comma-separated list of numbers,
// such as "-10,0,10".
func looksNumericList(s string) bool {
	for _, f := range strings.Split(s, ",") {
		if !looksNumeric(strings.TrimSpace(f)) {
			return false
		}
	}
	return true
}

// reprFloat formats a float64 as the shortest string that round-trips,
// in positional notation for exponents -4 to 15 (always with a decimal
// point) and in scientific notation otherwise.
func reprFloat(x float64) string {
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

// roundN rounds x to n decimal places, using the correctly rounded
// decimal representation of x.
func roundN(x float64, n int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', n, 64), 64)
	return r
}

// csvField quotes a field if it contains a comma, quote or line break,
// doubling embedded quotes.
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
	src, err := loadImageSource(path, meta.camera, o, cameras)
	if err != nil {
		r.err = err
		return r
	}
	r.src = src
	if src.pixelPitch == 0 && meta.pixelPitch > 0 {
		src.pixelPitch, src.pitchOrigin = meta.pixelPitch, "EXIF focal plane resolution"
	}
	// "Y" (all pixels, white-balanced) first, as the photographically most
	// relevant channel, then one channel per CFA color.
	var balance pixelValue
	r.wbRef, r.wb, balance = whiteBalance(src.data, src.cfa)
	r.channels = append([]channel{{name: "Y", value: balance}}, src.cfa.channels()...)
	r.segments = analyzeEdgeFalloff(src.data, params, r.channels)
	// Keep only the image size; release the pixel data.
	r.src.data = nil
	for i := range r.channels {
		r.channels[i].include, r.channels[i].value = nil, nil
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
		pitchInfo = fmt.Sprintf(", pixel pitch %.4g µm from %s", src.pixelPitch, src.pitchOrigin)
	}
	fmt.Fprintf(out, "%s: %d SFR segments analyzed (decoded with %s, %dx oversampling, CFA %s from %s%s)\n",
		r.path, len(r.segments), src.decoder, o.oversample, src.cfa, src.cfaOrigin, pitchInfo)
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
	// Per-channel summary: robust maximum along the edge.
	fmt.Fprintln(out, "  Peak MTF50 per channel (c/p"+map[bool]string{true: ", lp/mm", false: ""}[src.pixelPitch > 0]+"):")
	for c, ch := range r.channels {
		peak, n := peakMTF50(r, c)
		switch {
		case n == 0:
			fmt.Fprintf(out, "    %s: -\n", ch.name)
		case src.pixelPitch > 0:
			fmt.Fprintf(out, "    %s: %.4f c/p, %.1f lp/mm (%d segments)\n", ch.name, peak, peak*1000/src.pixelPitch, n)
		default:
			fmt.Fprintf(out, "    %s: %.4f c/p (%d segments)\n", ch.name, peak, n)
		}
	}
}

// groupCSV returns the CSV file contents (MTF data of all segments and
// channels) of one group.
func groupCSV(g *reportGroup) []byte {
	header := []string{"image", "segment_idx", "channel", "mid_x", "mid_y", "signed_pos", "norm_radius",
		"angle_deg", "mtf50_cy_px", "mtf20_cy_px", "contrast", "mtf50_lp_mm", "mtf20_lp_mm"}
	rows := [][]string{header}
	for _, r := range g.images {
		rows = append(rows, csvRows(r)...)
	}
	var sb strings.Builder
	for _, row := range rows {
		for j, f := range row {
			if j > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(csvField(f))
		}
		sb.WriteString("\r\n")
	}
	return []byte(sb.String())
}

// csvRows returns the CSV rows (one per segment and channel) of one image.
func csvRows(r *imageResult) [][]string {
	var rows [][]string
	base := filepath.Base(r.path)
	lpmm := func(cyPx float64) string {
		if r.src.pixelPitch <= 0 {
			return ""
		}
		return reprFloat(roundN(cyPx*1000/r.src.pixelPitch, 2))
	}
	for i, s := range r.segments {
		for c, res := range s.sfr {
			if res == nil {
				continue
			}
			rows = append(rows, []string{
				base, strconv.Itoa(i), r.channels[c].name,
				reprFloat(roundN(s.midpoint[0], 2)),
				reprFloat(roundN(s.midpoint[1], 2)),
				reprFloat(roundN(s.signedPos, 4)),
				reprFloat(roundN(s.normRadius, 4)),
				reprFloat(roundN(s.angleDeg, 4)),
				reprFloat(roundN(res.mtf50, 5)),
				reprFloat(roundN(res.mtf20, 5)),
				reprFloat(roundN(res.contrast, 4)),
				lpmm(res.mtf50), lpmm(res.mtf20),
			})
		}
	}
	return rows
}

// backupNote mentions a backup of a previous output file, if one was made.
func backupNote(backup string) string {
	if backup == "" {
		return ""
	}
	return "; previous version kept as " + backup
}

// exitHook, if set, runs before the program exits on an error (e.g. to
// finish the CPU profile).
var exitHook func()

func fatal(problems []string) {
	for _, p := range problems {
		fmt.Fprintf(os.Stderr, "locastra: error: %s\n", p)
	}
	if exitHook != nil {
		exitHook()
	}
	os.Exit(1)
}

// startCPUProfile starts writing a CPU profile to path and returns the
// function that stops it.
func startCPUProfile(path string) (func(), error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		f.Close()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			pprof.StopCPUProfile()
			f.Close()
		})
	}, nil
}

func main() {
	if len(os.Args) == 1 {
		writeBanner(os.Stderr, useColor(os.Stderr))
	}
	o := parseArgs(os.Args[1:])
	if o.cpuProfile != "" {
		stop, err := startCPUProfile(o.cpuProfile)
		if err != nil {
			fatal([]string{fmt.Sprintf("starting CPU profile: %v", err)})
		}
		exitHook = stop
		defer stop()
	}
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	var cameras []cameraConfig
	cfgPath := o.cameras
	if cfgPath == "" {
		cfgPath = findCameraConfig()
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
	// The per-image tables are only shown with --verbose; otherwise the
	// console just shows the progress.
	showTables := o.verbose
	if cfgPath != "" {
		fmt.Fprintf(out, "Camera config: %s\n", cfgPath)
	} else {
		fmt.Fprintln(out, "Camera config: none found")
	}
	fmt.Fprintf(out, "%d raw %s\n", len(o.images), map[bool]string{true: "file", false: "files"}[len(o.images) == 1])
	fmt.Fprint(out, "Reading metadata... ")
	out.Flush()
	metas := readMetadata(o.images, decoderChain(o.decoder))
	fmt.Fprintln(out, "done")
	out.Flush()
	for i, m := range metas {
		if m.portrait() {
			problems = append(problems, fmt.Sprintf("%s: portrait orientation; only landscape images are supported", o.images[i]))
		}
	}
	if o.single {
		problems = append(problems, checkSingleInputs(o.images)...)
	} else {
		problems = append(problems, checkReportInputs(o.images, metas)...)
	}
	if len(problems) > 0 {
		problems = append(problems, "no output written")
		out.Flush()
		fatal(problems)
	}
	// Group the images (camera, lens, focal length); with --full-stops and
	// --apertures, select the images to analyze.
	pending := make([]*imageResult, len(o.images))
	for i := range o.images {
		pending[i] = &imageResult{path: o.images[i], meta: metas[i]}
	}
	groups := groupResults(pending)
	fmt.Fprintf(out, "%d %s found:\n", len(groups), map[bool]string{true: "group", false: "groups"}[len(groups) == 1])
	selecting := o.fullStops || len(o.apertures) > 0
	keep := map[string]bool{}
	for _, g := range groups {
		n := len(g.images)
		images := map[bool]string{true: "image", false: "images"}[n == 1]
		if !selecting {
			fNums := fmt.Sprintf("f/%g", g.images[0].meta.fNumber)
			if n > 1 {
				fNums += fmt.Sprintf("–f/%g", g.images[n-1].meta.fNumber)
			}
			fmt.Fprintf(out, "  %s: %d %s (%s)\n", g.title(), n, images, fNums)
			continue
		}
		sel := g.images
		if o.fullStops {
			sel = selectFullStops(sel)
		}
		if len(o.apertures) > 0 {
			sel = selectApertures(sel, o.apertures)
		}
		if len(sel) == 0 {
			fmt.Fprintf(out, "  %s: none of %d %s selected\n", g.title(), n, images)
			continue
		}
		fNums := make([]string, len(sel))
		for i, r := range sel {
			keep[r.path] = true
			fNums[i] = fmt.Sprintf("f/%g", r.meta.fNumber)
		}
		fmt.Fprintf(out, "  %s: %d of %d %s (%s)\n", g.title(), len(sel), n, images, strings.Join(fNums, ", "))
	}
	if selecting {
		// Analyze only the selected images.
		var images []string
		var selMetas []imageMeta
		for i, p := range o.images {
			if keep[p] {
				images = append(images, p)
				selMetas = append(selMetas, metas[i])
			}
		}
		if len(images) == 0 {
			out.Flush()
			fatal([]string{"no image taken at the selected apertures; no output written"})
		}
		o.images, metas = images, selMetas
	}
	if problems := targetProblems(o.images, metas, o.target); len(problems) > 0 {
		out.Flush()
		fatal(append(problems, "no output written"))
	}
	out.Flush()

	params := analyzeParams{
		maxAngleDeg:   o.maxAngle,
		trimFraction:  o.trim,
		segmentLength: o.segLen,
		segmentStep:   o.step,
		roiHalfHeight: o.roiHalfH,
		oversample:    o.oversample,
	}
	if o.single {
		params.curveMax = o.sfrMax
	}

	// Analyze in parallel. Tables are printed in input order; otherwise a
	// progress indicator is shown.
	jobs := o.jobs
	if jobs == 0 {
		// Memory use grows with the number of jobs (about 0.5 GB each
		// for 100 MP images), while reading and decoding the raw files
		// limits the speedup beyond a few jobs.
		jobs = min(runtime.NumCPU(), 8)
	}
	n := len(o.images)
	results := make([]*imageResult, n)
	completed := make(chan int, n)
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	start := time.Now()
	for i, p := range o.images {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			results[i] = analyzeImage(p, metas[i], o, cameras, params)
			<-sem
			completed <- i
		}()
	}
	// Progress is shown unless the per-image tables are printed.
	var prog *progress
	if !showTables {
		prog = newProgress(out, os.Stdout, n)
	}
	prog.start()
	ready := make([]bool, n)
	next := 0 // next result to print
	for k := 1; k <= n; k++ {
		ready[<-completed] = true
		if showTables {
			for ; next < n && ready[next]; next++ {
				printResult(out, results[next], o)
				out.Flush()
			}
		} else {
			prog.update(k)
		}
	}
	wg.Wait()
	prog.finish(time.Since(start))

	var failed []string
	var ok []*imageResult
	for _, r := range results {
		switch {
		case r.err != nil:
			failed = append(failed, fmt.Sprintf("%s: %v", r.path, r.err))
		case len(r.segments) == 0:
			failed = append(failed, fmt.Sprintf("%s: no valid SFR segments detected", r.path))
		default:
			ok = append(ok, r)
		}
	}
	if len(failed) > 0 {
		out.Flush()
		fatal(append(failed, "no output written"))
	}
	if problems := depthProblems(ok, o.target); len(problems) > 0 {
		out.Flush()
		fatal(append(problems, "no output written"))
	}
	if err := os.MkdirAll(o.outputDir, 0o755); err != nil {
		out.Flush()
		fatal([]string{err.Error()})
	}
	ropts := reportOptions{xCenter: o.xOrigin == "center", xMM: o.xUnit == "mm", xData: o.xRange == "data", align: o.align == "peak", target: o.target}
	if o.compare != "" {
		comps := groupComparisons(groupResults(ok), o.compare)
		if problems := comparisonProblems(comps); len(problems) > 0 {
			out.Flush()
			fatal(append(problems, "no output written"))
		}
		for _, c := range comps {
			path, backup, unchanged, err := writeComparison(o.outputDir, c, params, ropts)
			if err != nil {
				out.Flush()
				fatal([]string{fmt.Sprintf("writing comparison: %v", err)})
			}
			what := fmt.Sprintf("%d %s", len(c.series), map[string]string{"lens": "lenses", "camera": "cameras"}[c.by])
			if len(c.series) == 1 {
				what = "1 " + c.by
			}
			if unchanged {
				fmt.Fprintf(out, "Comparison %s (%s) is unchanged\n", path, what)
			} else {
				fmt.Fprintf(out, "Wrote comparison %s (%s)%s\n", path, what, backupNote(backup))
			}
		}
		return
	}
	if o.single {
		if problems := singleProblems(ok, params, ropts, o.sfrAt); len(problems) > 0 {
			out.Flush()
			fatal(append(problems, "no output written"))
		}
		for _, r := range ok {
			path, backup, unchanged, err := writeSingleReport(o.outputDir, r, params, ropts, o.sfrAt)
			if err != nil {
				out.Flush()
				fatal([]string{fmt.Sprintf("writing report: %v", err)})
			}
			if unchanged {
				fmt.Fprintf(out, "Report %s is unchanged\n", path)
			} else {
				fmt.Fprintf(out, "Wrote report %s%s\n", path, backupNote(backup))
			}
		}
		return
	}
	kind := "report"
	if o.csv {
		kind = "CSV file"
	}
	for _, g := range groupResults(ok) {
		var path, backup string
		var unchanged bool
		var err error
		if o.csv {
			path = filepath.Join(o.outputDir, reportFileName(g, ".csv"))
			backup, unchanged, err = writeFileWithBackup(path, groupCSV(g))
		} else {
			path, backup, unchanged, err = writeReport(o.outputDir, g, params, ropts)
		}
		if err != nil {
			out.Flush()
			fatal([]string{fmt.Sprintf("writing %s: %v", kind, err)})
		}
		images := map[bool]string{true: "image", false: "images"}[len(g.images) == 1]
		if unchanged {
			fmt.Fprintf(out, "%s %s (%d %s) is unchanged\n", strings.ToUpper(kind[:1])+kind[1:], path, len(g.images), images)
		} else {
			fmt.Fprintf(out, "Wrote %s %s (%d %s)%s\n", kind, path, len(g.images), images, backupNote(backup))
		}
	}
}

// progress shows how many images have been analyzed. On a terminal the
// line is redrawn in place; otherwise only start and end are printed. A
// nil *progress does nothing.
type progress struct {
	out   *bufio.Writer
	total int
	tty   bool
}

func newProgress(out *bufio.Writer, f *os.File, total int) *progress {
	fi, err := f.Stat()
	tty := err == nil && fi.Mode()&os.ModeCharDevice != 0
	return &progress{out: out, total: total, tty: tty}
}

func (p *progress) start() {
	if p == nil {
		return
	}
	if p.tty {
		p.update(0)
	} else {
		fmt.Fprintf(p.out, "Computing MTF of %d images...\n", p.total)
		p.out.Flush()
	}
}

func (p *progress) update(done int) {
	if p == nil || !p.tty {
		return
	}
	const width = 30
	filled := width * done / p.total
	fmt.Fprintf(p.out, "\rComputing MTF [%s%s] %d/%d", strings.Repeat("#", filled), strings.Repeat(".", width-filled), done, p.total)
	p.out.Flush()
}

func (p *progress) finish(elapsed time.Duration) {
	if p == nil {
		return
	}
	if p.tty {
		fmt.Fprintln(p.out)
	}
	fmt.Fprintf(p.out, "Computed MTF of %d images in %.1f s\n", p.total, elapsed.Seconds())
	p.out.Flush()
}
