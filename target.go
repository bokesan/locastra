package main

// Target geometry: with the distance and the tilt angle of the target known
// (--distance, --tilt), a position along the edge corresponds to a distance
// along the optical axis, so axial CA and focus shift can be reported as
// actual distances instead of positions on the sensor.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// targetGeometry describes the setup of the target; the zero value means
// unknown.
type targetGeometry struct {
	distance float64 // mm from the sensor plane to the target's center
	tiltDeg  float64 // angle to the sensor plane; positive: left end closer
}

func (t targetGeometry) known() bool { return t.distance > 0 }

// parseDistance parses a distance with an optional unit (mm, cm or m;
// default cm) and returns it in millimeters.
func parseDistance(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	scale := 10.0
	for _, u := range []struct {
		name string
		mm   float64
	}{{"mm", 1}, {"cm", 10}, {"m", 1000}} {
		if n, ok := strings.CutSuffix(s, u.name); ok {
			s, scale = strings.TrimSpace(n), u.mm
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	v *= scale
	return v, err == nil && v > 0 && !math.IsInf(v, 0)
}

// conjugates returns the object and image distance (mm) of a thin lens
// focused on the target's center; ok is false if a lens of this focal
// length cannot focus at the target's distance.
func (t targetGeometry) conjugates(focalMM float64) (u, v float64, ok bool) {
	// u + v = distance and 1/u + 1/v = 1/focal.
	disc := t.distance * (t.distance - 4*focalMM)
	if focalMM <= 0 || disc < 0 {
		return 0, 0, false
	}
	u = (t.distance + math.Sqrt(disc)) / 2
	return u, t.distance - u, true
}

// describe describes the setup for the report header.
func (t targetGeometry) describe() string {
	closer := "left"
	if t.tiltDeg < 0 {
		closer = "right"
	}
	return fmt.Sprintf("%g cm from the sensor plane, tilted by %g° with the %s end closer to the camera",
		roundN(t.distance/10, 3), math.Abs(t.tiltDeg), closer)
}

// targetProblems checks, before the analysis, that the geometry can be
// applied to every image. It returns one message per problem.
func targetProblems(paths []string, metas []imageMeta, t targetGeometry) []string {
	if !t.known() {
		return nil
	}
	var problems []string
	for i, m := range metas {
		if m.focalMM <= 0 {
			problems = append(problems, fmt.Sprintf("%s: --distance needs the focal length, which the metadata lacks", paths[i]))
		} else if _, _, ok := t.conjugates(m.focalMM); !ok {
			problems = append(problems, fmt.Sprintf("%s: --distance %g cm is too short for a focal length of %g mm (at least 4 times the focal length is needed)",
				paths[i], roundN(t.distance/10, 3), m.focalMM))
		}
	}
	return problems
}

// depthProblems checks, after the analysis, that the positions along the
// edge can be converted to distances. It returns one message per problem.
func depthProblems(results []*imageResult, t targetGeometry) []string {
	if !t.known() {
		return nil
	}
	var problems []string
	for _, r := range results {
		if r.src.pixelPitch <= 0 {
			problems = append(problems, fmt.Sprintf("%s: --distance needs the pixel pitch, which is unknown; use --pitch or add the camera to the camera configuration", r.path))
			continue
		}
		s := newPeakScale(reportOptions{target: t}, r)
		for _, seg := range r.segments {
			if s.denominator(seg.midpoint[0]) <= 0 {
				problems = append(problems, fmt.Sprintf("%s: --tilt %g is impossible: the target would not be visible at X = %.0f px", r.path, t.tiltDeg, seg.midpoint[0]))
				break
			}
		}
	}
	return problems
}

// peakScale maps peak positions (sensor X in pixels) to the values given in
// the reports: distances along the optical axis if the target geometry is
// known, positions on the graphs' X axis otherwise.
type peakScale struct {
	ax     xAxis
	target targetGeometry
	pitch  float64 // mm per pixel
	u, v   float64 // object and image distance in mm
	tan    float64 // of the tilt angle
}

// newPeakScale returns the scale for images like r. If the target geometry
// is known, targetProblems and depthProblems must have accepted r.
func newPeakScale(o reportOptions, r *imageResult) peakScale {
	s := peakScale{ax: newXAxis(o, r)}
	u, v, ok := o.target.conjugates(r.meta.focalMM)
	if !o.target.known() || !ok || r.src.pixelPitch <= 0 {
		return s
	}
	s.target, s.u, s.v = o.target, u, v
	s.pitch = r.src.pixelPitch / 1000
	s.tan = math.Tan(o.target.tiltDeg * math.Pi / 180)
	return s
}

// depth reports whether values are distances along the optical axis.
func (s peakScale) depth() bool { return s.target.known() }

func (s peakScale) sensorMM(px float64) float64 {
	return (px - s.ax.width/2) * s.pitch
}

// denominator is the divisor in pos; it is positive for all points of the
// target in front of the camera.
func (s peakScale) denominator(px float64) float64 {
	return s.v - s.sensorMM(px)*s.tan
}

// pos maps the sensor position px. Distances along the optical axis are
// relative to the target's center, with positive values behind it.
//
// A target point at lateral position X has the depth z = X*tan(tilt) and is
// projected to x = v*X/(u+z) on the sensor. Solved for z, this gives
// z = u*x*tan(tilt) / (v - x*tan(tilt)).
func (s peakScale) pos(px float64) float64 {
	if !s.depth() {
		return s.ax.pos(px)
	}
	return s.u * s.sensorMM(px) * s.tan / s.denominator(px)
}

// peak returns the position of the MTF50 peak of channel c of r; ok is
// false without data.
func (s peakScale) peak(r *imageResult, c int) (float64, bool) {
	px, ok := peakPosition(r, c, xAxis{})
	return s.pos(px), ok
}

func (s peakScale) unit() string {
	if s.depth() {
		return "mm"
	}
	return s.ax.unit()
}

// decimals returns the number of decimals shown: for distances along the
// optical axis 0.1 mm, or 0.01 mm for targets closer than half a meter.
func (s peakScale) decimals() int {
	switch {
	case s.depth() && s.target.distance >= 500:
		return 1
	case s.depth() || s.ax.mmPerPx > 0:
		return 2
	}
	return 0
}

// format formats a position (without unit).
func (s peakScale) format(v float64) string {
	if s.depth() {
		return s.formatDelta(v)
	}
	return s.ax.format(v)
}

// formatDelta formats a difference of positions, with sign.
func (s peakScale) formatDelta(d float64) string {
	return noNegativeZero(fmt.Sprintf("%+.*f", s.decimals(), d))
}

// formatSpread formats a distance between positions, without sign.
func (s peakScale) formatSpread(d float64) string {
	return noNegativeZero(fmt.Sprintf("%.*f", s.decimals(), d))
}

// percent returns d in percent of the target distance in parentheses, with
// a leading space, or "" if the target geometry is unknown.
func (s peakScale) percent(d float64, signed bool) string {
	if !s.depth() {
		return ""
	}
	f := "%.2f"
	if signed {
		f = "%+.2f"
	}
	return " (" + noNegativeZero(fmt.Sprintf(f, d/s.target.distance*100)) + "%)"
}

// description explains the position values for the report text.
func (s peakScale) description() string {
	if s.depth() {
		return "millimeters along the optical axis, relative to the center of the target (positive: farther from the camera)"
	}
	return s.ax.description()
}
