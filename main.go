// Command locastra is a Go port of sfr_falloff.py: an 8x-oversampled
// ISO 12233 slanted-edge SFR falloff analyzer.
package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
}

const usage = `usage: locastra [-h] [--seg-len SEG_LEN] [--step STEP] [--roi-half-h ROI_HALF_H]
                [--oversample OVERSAMPLE] [--trim TRIM] [--max-angle MAX_ANGLE]
                [--csv CSV]
                images [images ...]
`

const help = `
8x-oversampled ISO 12233 slanted-edge SFR falloff analyzer.

positional arguments:
  images                Path to images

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
	names := []string{"--seg-len", "--step", "--roi-half-h", "--oversample", "--trim", "--max-angle", "--csv", "--help"}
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

func main() {
	o := parseArgs(os.Args[1:])
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	var csvRows [][]string
	params := analyzeParams{
		maxAngleDeg:   o.maxAngle,
		trimFraction:  o.trim,
		segmentLength: o.segLen,
		segmentStep:   o.step,
		roiHalfHeight: o.roiHalfH,
		oversample:    o.oversample,
	}

	for _, imgPath := range o.images {
		if _, err := os.Stat(imgPath); err != nil {
			continue
		}
		out.Flush() // keep stdout/stderr ordering sensible
		segments := analyzeEdgeFalloff(imgPath, params)
		if len(segments) == 0 {
			fmt.Fprintf(out, "%s: No valid SFR segments detected.\n", imgPath)
			continue
		}
		fmt.Fprintf(out, "%s: %d SFR segments analyzed (%dx oversampling)\n", imgPath, len(segments), o.oversample)
		fmt.Fprintf(out, "  %3s | %9s | %7s | %11s | %11s | %8s\n", "Seg", "SignedPos", "Angle", "MTF50 (c/p)", "MTF20 (c/p)", "Contrast")
		fmt.Fprintf(out, "  %s\n", strings.Repeat("-", 62))
		for i, s := range segments {
			fmt.Fprintf(out, "  %03d | %+9.3f | %+6.2f° | %11.4f | %11.4f | %8.3f\n",
				i, s.signedPos, s.angleDeg, s.mtf50, s.mtf20, s.contrast)
			csvRows = append(csvRows, []string{
				filepath.Base(imgPath),
				strconv.Itoa(i),
				pyRepr(pyRoundN(s.midpoint[0], 2)),
				pyRepr(pyRoundN(s.midpoint[1], 2)),
				pyRepr(pyRoundN(s.signedPos, 4)),
				pyRepr(pyRoundN(s.normRadius, 4)),
				pyRepr(pyRoundN(s.angleDeg, 4)),
				pyRepr(pyRoundN(s.mtf50, 5)),
				pyRepr(pyRoundN(s.mtf20, 5)),
				pyRepr(pyRoundN(s.contrast, 4)),
			})
		}
	}

	if o.csvPath != "" && len(csvRows) > 0 {
		var sb strings.Builder
		header := []string{"image", "segment_idx", "mid_x", "mid_y", "signed_pos", "norm_radius",
			"angle_deg", "mtf50_cy_px", "mtf20_cy_px", "contrast"}
		for _, row := range append([][]string{header}, csvRows...) {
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
			fmt.Fprintf(os.Stderr, "Error writing %s: %v\n", o.csvPath, err)
			os.Exit(1)
		}
		fmt.Fprintf(out, "Saved falloff data to %s\n", o.csvPath)
	}
}
