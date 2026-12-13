package main

import (
	"image"
	"math"
	"slices"
)

type sfrResult struct {
	mtf50, mtf20, contrast float64
	// The SFR curve up to the curveMax passed to computeISO12233SFR; nil
	// if it was 0.
	freqs, mtf []float64
}

// pixelFilter reports whether the pixel at (x, y) takes part in the edge
// profile sampling. A nil filter includes every pixel.
type pixelFilter func(x, y int) bool

// pixelValue maps the raw value v of the pixel at (x, y) to the value used
// for the edge profile (e.g. white balancing). A nil pixelValue uses the
// raw values.
type pixelValue func(x, y int, v uint16) float32

// channel is a subset of the pixels (e.g. one CFA color) whose SFR is
// computed separately. An unnamed channel with a nil filter stands for the
// whole image. If value is set, it maps the pixel values first.
type channel struct {
	name    string
	include pixelFilter
	value   pixelValue
}

type segment struct {
	p1, p2, midpoint [2]float64
	angleDeg         float64
	normRadius       float64
	signedPos        float64
	// sfr holds one result per analyzed channel (same order as the channels
	// passed to analyzeEdgeFalloff); nil where the SFR could not be computed.
	sfr []*sfrResult
}

// tukeyAlpha is the tapered fraction of the Tukey window applied to the LSF.
const tukeyAlpha = 0.6

// floorInt / ceilInt return floor(v) / ceil(v) as an int.
func floorInt(v float64) int { return int(math.Floor(v)) }
func ceilInt(v float64) int  { return int(math.Ceil(v)) }

// roundHalfEven rounds v to the nearest int, ties to even.
func roundHalfEven(v float64) int { return int(math.RoundToEven(v)) }

// computeISO12233SFR computes the ISO 12233 SFR for the edge segment p1-p2,
// sampling only the pixels accepted by include (all pixels if nil), with
// values mapped by value (raw values if nil). The SFR curve is kept up to
// curveMax cycles/pixel (not at all if 0); MTF50 and MTF20 are searched up
// to 1 cycle/pixel.
func computeISO12233SFR(data *image.Gray16, p1, p2 [2]float64, roiHalfHeight, oversample int, include pixelFilter, value pixelValue, curveMax float64) *sfrResult {
	h, w := data.Rect.Dy(), data.Rect.Dx()
	x1, y1 := p1[0], p1[1]
	x2, y2 := p2[0], p2[1]
	if x2 <= x1+10 {
		return nil
	}
	roi := float64(roiHalfHeight)

	m := (y2 - y1) / (x2 - x1)
	c := y1 - m*x1
	cosTheta := 1 / math.Sqrt(1+m*m)

	ixMin := max(0, floorInt(x1))
	ixMax := min(w-1, ceilInt(x2))
	iyMin := max(0, floorInt(math.Min(y1, y2)-roi))
	iyMax := min(h-1, ceilInt(math.Max(y1, y2)+roi))
	if ixMax-ixMin < 20 || iyMax-iyMin < 16 {
		return nil
	}

	capacity := (ixMax - ixMin + 1) * (iyMax - iyMin + 1)
	dVals := make([]float64, 0, capacity)
	pVals := make([]float32, 0, capacity)
	for yy := iyMin; yy <= iyMax; yy++ {
		for xx := ixMin; xx <= ixMax; xx++ {
			if include != nil && !include(xx, yy) {
				continue
			}
			dist := (float64(yy) - (m*float64(xx) + c)) * cosTheta
			if math.Abs(dist) <= roi {
				raw := gray16(data, xx, yy)
				v := float32(raw)
				if value != nil {
					v = value(xx, yy, raw)
				}
				dVals = append(dVals, dist)
				pVals = append(pVals, v)
			}
		}
	}
	if len(dVals) < 100 {
		return nil
	}

	// Ensure edge goes from dark (negative dist) to bright (positive dist).
	hi := make([]float32, 0, len(pVals))
	lo := make([]float32, 0, len(pVals))
	for i, d := range dVals {
		if d > 2.0 {
			hi = append(hi, pVals[i])
		}
		if d < -2.0 {
			lo = append(lo, pVals[i])
		}
	}
	if mean32(hi) < mean32(lo) {
		for i := range pVals {
			pVals[i] = -pVals[i]
		}
	}

	// 1. Bin into oversampled ESF. The bins have width 1/oversample and
	// cover [-roi, roi). Each sample is given a footprint one bin wide,
	// centered at its distance, and is split between the two bins that
	// footprint overlaps, in proportion to the overlap (i.e. linearly by its
	// distance to the two nearest bin centers). Each bin holds the weighted
	// mean of its samples. Compared to assigning each sample to the one bin
	// containing it, this reduces the error from the sample positions
	// within the bins, most visibly beyond the Nyquist frequency.
	nBins := 2 * roiHalfHeight * oversample
	sums := make([]float64, nBins)
	counts := make([]float64, nBins)
	for i, d := range dVals {
		u := (d+roi)*float64(oversample) - 0.5 // in bin centers: bin j's center is at j
		j := floorInt(u)
		fr := u - float64(j)
		v := float64(pVals[i])
		if j >= 0 && j < nBins {
			sums[j] += (1 - fr) * v
			counts[j] += 1 - fr
		}
		if j+1 >= 0 && j+1 < nBins {
			sums[j+1] += fr * v
			counts[j+1] += fr
		}
	}

	esf := make([]float64, nBins)
	xpNZ := make([]float64, 0, nBins)
	fpNZ := make([]float64, 0, nBins)
	for i := range esf {
		if counts[i] > 1e-9 {
			esf[i] = sums[i] / counts[i]
			xpNZ = append(xpNZ, float64(i))
			fpNZ = append(fpNZ, esf[i])
		}
	}
	if float64(len(xpNZ)) < float64(nBins)*0.55 {
		// Edge angle is too close to 0 deg to populate the phase bins.
		return nil
	}
	if len(xpNZ) != nBins {
		xBins := make([]float64, nBins)
		for i := range xBins {
			xBins[i] = float64(i)
		}
		esf = interp(xBins, xpNZ, fpNZ)
	}

	// Local Michelson contrast across the ROI.
	lowVal := mean64(esf[:oversample*4])
	highVal := mean64(esf[nBins-oversample*4:])
	denomContrast := math.Abs(highVal) + math.Abs(lowVal)
	contrast := 0.0
	if denomContrast > 1e-6 {
		contrast = math.Abs(highVal-lowVal) / denomContrast
	}
	if contrast < 0.05 {
		return nil
	}

	// 2. Differentiate ESF with [-0.5, 0, +0.5].
	lsf := make([]float64, nBins)
	for i := 1; i < nBins-1; i++ {
		lsf[i] = 0.5 * (esf[i+1] - esf[i-1])
	}
	lsf[0] = esf[1] - esf[0]
	lsf[nBins-1] = esf[nBins-1] - esf[nBins-2]

	// 3. Center LSF at peak and apply a Tukey window. Its flat middle leaves
	// the LSF undistorted, so wide LSFs are not narrowed the way a Hamming
	// window narrows them, which overestimates MTF50 of blurry edges. See
	// https://mtfmapper.blogspot.com/2015/06/improved-apodization-and-bias-correction.html
	peakIdx := lsfPeak(lsf, oversample)
	shift := nBins/2 - peakIdx
	lsfCentered := make([]float64, nBins)
	for i := range lsf {
		lsfCentered[((i+shift)%nBins+nBins)%nBins] = lsf[i]
	}
	if shift > 0 {
		for i := 0; i < shift; i++ {
			lsfCentered[i] = 0
		}
	} else if shift < 0 {
		for i := nBins + shift; i < nBins; i++ {
			lsfCentered[i] = 0
		}
	}
	window := tukey(nBins, tukeyAlpha)
	lsfWin := make([]float64, nBins)
	for i := range lsfWin {
		lsfWin[i] = lsfCentered[i] * window[i]
	}
	if sum64(lsfWin) <= 1e-9 {
		return nil
	}

	// 4. FFT, then divide out the transfer functions of the processing
	// itself: the central-difference derivative over +-1 bin,
	// sin(2*pi*f*d)/(2*pi*f*d), and the weighted averaging of the samples
	// into bins of width d, a triangle filter of base 2d with transfer
	// function (sin(pi*f*d)/(pi*f*d))^2.
	nFFT := max(2048, 1<<int(math.Ceil(math.Log2(float64(nBins*4)))))
	nOut := nFFT/2 + 1
	fftMag := rfftMag(lsfWin, nFFT, nOut)
	d := 1.0 / float64(oversample)
	val := 1 / (float64(nFFT) * d)
	fMax := math.Max(1, curveMax)
	freqs := make([]float64, 0, nOut)
	mtf := make([]float64, 0, nOut)
	for k := 0; k < nOut; k++ {
		f := float64(k) * val
		if f <= fMax {
			freqs = append(freqs, f)
			mtf = append(mtf, fftMag[k]/fftMag[0])
		}
	}
	for i, f := range freqs {
		b := sinc(math.Pi * f * d)
		mtf[i] /= sinc(2*math.Pi*f*d) * b * b
	}
	mtf[0] = 1.0

	// 5. Interpolate MTF50 and MTF20, up to 1 cycle/pixel.
	nSearch := len(freqs)
	for nSearch > 0 && freqs[nSearch-1] > 1 {
		nSearch--
	}
	interpMTFFreq := func(target float64) float64 {
		idx := -1
		for i, v := range mtf[:nSearch] {
			if v <= target {
				idx = i
				break
			}
		}
		if idx < 0 {
			return freqs[nSearch-1]
		}
		if idx == 0 {
			return 0.0
		}
		f0, f1 := freqs[idx-1], freqs[idx]
		m0, m1 := mtf[idx-1], mtf[idx]
		if math.Abs(m0-m1) < 1e-9 {
			return f0
		}
		return f0 + (target-m0)*(f1-f0)/(m1-m0)
	}

	res := &sfrResult{
		mtf50:    interpMTFFreq(0.50),
		mtf20:    interpMTFFreq(0.20),
		contrast: contrast,
	}
	if curveMax > 0 {
		n := len(freqs)
		for n > 0 && freqs[n-1] > curveMax {
			n--
		}
		res.freqs, res.mtf = slices.Clone(freqs[:n]), slices.Clone(mtf[:n])
	}
	return res
}

// lsfPeak returns the index of the LSF peak, used to center the LSF in the
// window. The LSF of a blurry or low-contrast edge is low and wide, and its
// individual bins are noisy, so the highest bin can lie far from the edge,
// even at an end of the ROI (whose one-sided differences are the noisiest),
// and centering on it cuts the LSF apart. Instead, the maximum of the LSF
// smoothed by a moving average over +-1 px is used, searched only within
// the middle half of the ROI: the fitted edge, at distance 0, lies at its
// center.
func lsfPeak(lsf []float64, oversample int) int {
	n := len(lsf)
	lo, hi := n/4, n-n/4 // search range [lo, hi)
	half := oversample   // +-1 px
	best, bestSum := n/2, math.Inf(-1)
	for i := lo; i < hi; i++ {
		sum := 0.0
		for j := max(0, i-half); j <= min(n-1, i+half); j++ {
			sum += lsf[j]
		}
		if sum > bestSum {
			best, bestSum = i, sum
		}
	}
	return best
}

type analyzeParams struct {
	maxAngleDeg   float64
	trimFraction  float64
	segmentLength float64
	segmentStep   float64
	roiHalfHeight int
	oversample    int
	curveMax      float64 // keep the SFR curves up to this frequency; 0: not at all
}

// analyzeEdgeFalloff detects and tracks edges and computes their SFR. Edge
// detection and tracking use all pixels; the SFR of each segment is computed
// once per channel. A segment is reported if at least one channel succeeds.
func analyzeEdgeFalloff(data *image.Gray16, p analyzeParams, channels []channel) []segment {
	origH, origW := data.Rect.Dy(), data.Rect.Dx()
	if origH < 50 || origW < 50 {
		return nil
	}

	// --- PHASE 1: COARSE GLOBAL LINE DETECTION ---
	stride := max(1, origW/600)
	h := (origH + stride - 1) / stride
	w := (origW + stride - 1) / stride
	small := make([]float32, h*w)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			small[y*w+x] = grayAt(data, x*stride, y*stride)
		}
	}

	kernelX := []float32{0.1, 0.2, 0.3, 0.2, 0.1}
	smoothed := make([]float32, h*w)
	for y := 0; y < h; y++ {
		copy(smoothed[y*w:(y+1)*w], convolveSame32(small[y*w:(y+1)*w], kernelX))
	}
	gh := h - 2
	gradY := make([]float32, gh*w)
	for y := 0; y < gh; y++ {
		for x := 0; x < w; x++ {
			v := smoothed[(y+2)*w+x] - smoothed[y*w+x]
			if v < 0 {
				v = -v
			}
			gradY[y*w+x] = v
		}
	}
	gAt := func(y, x int) float32 { return gradY[y*w+x] }

	nh := gh - 2
	nms := make([]float32, nh*w)
	for y := 0; y < nh; y++ {
		for x := 0; x < w; x++ {
			c := gAt(y+1, x)
			if c >= gAt(y, x) && c > gAt(y+2, x) {
				nms[y*w+x] = c
			}
		}
	}

	// The dynamic range sets the edge threshold. Taken between the 5th and
	// 95th percentiles, it ignores small, much brighter areas (e.g. a
	// clipped window in the background); with them, the threshold can rise
	// above the gradient of the test edge, which then gets hardly any votes.
	dynamicRange := percentile(small, 95) - percentile(small, 5)
	if dynamicRange <= 0 {
		return nil
	}
	var positive []float32
	for _, v := range nms {
		if v > 0 {
			positive = append(positive, v)
		}
	}
	if len(positive) == 0 {
		return nil
	}

	edgeThresh := dynamicRange * 0.10
	if p75 := percentile(positive, 75); p75 > edgeThresh {
		edgeThresh = p75
	}
	// The votes are weighted by the gradient, but at most twice the
	// threshold: a long edge of moderate contrast (the test edge) must win
	// over a short one of high contrast (e.g. the sill of a clipped window).
	maxWeight := 2 * edgeThresh
	var xs, ys []int
	var weights []float32
	for y := 0; y < nh; y++ {
		for x := 0; x < w; x++ {
			if v := nms[y*w+x]; v >= edgeThresh {
				xs = append(xs, x)
				ys = append(ys, y+2)
				weights = append(weights, min(v, maxWeight))
			}
		}
	}
	if len(xs) < 20 {
		return nil
	}

	cx, cy := float64(w)/2.0, float64(h)/2.0
	degs := linspace(-p.maxAngleDeg, p.maxAngleDeg, 251)
	d2r := math.Pi / 180
	slopes := make([]float64, len(degs))
	for i, a := range degs {
		slopes[i] = math.Tan(a * d2r)
	}

	accumulator := make([]float64, len(slopes)*h)
	for a, s := range slopes {
		row := accumulator[a*h : (a+1)*h]
		for n := range xs {
			dx := float64(xs[n]) - cx
			y0 := float64(ys[n]) - dx*s
			bin := roundHalfEven(y0)
			if bin >= 0 && bin < h {
				row[bin] += float64(weights[n])
			}
		}
	}

	bestA, bestY0 := 0, 0
	bestScore := math.Inf(-1)
	first := true
	hHalf := float64(h) * 0.5
	for a := range slopes {
		for y := 0; y < h; y++ {
			t := math.Abs(float64(y)-cy) / hHalf
			penalty := 1 + 3*t*t
			score := accumulator[a*h+y] / penalty
			if first || score > bestScore {
				bestScore, bestA, bestY0, first = score, a, y, false
			}
		}
	}
	mCoarse := slopes[bestA]
	cCoarse := float64(bestY0) - mCoarse*cx

	// --- PHASE 2: ENDPOINT DETECTION & TRIMMING ---
	colStrength := make([]float32, w)
	for x := 0; x < w; x++ {
		yc := roundHalfEven(mCoarse*float64(x) + cCoarse)
		if yc >= 3 && yc < h-3 {
			mx := gAt(yc-2, x)
			for y := yc - 1; y <= yc; y++ {
				if v := gAt(y, x); v > mx {
					mx = v
				}
			}
			colStrength[x] = mx
		}
	}
	segThresh := colStrength[argmax32(colStrength)] * 0.35
	var activeX []int
	for x, v := range colStrength {
		if v > segThresh {
			activeX = append(activeX, x)
		}
	}
	if len(activeX) < 10 {
		return nil
	}

	gap := max(4, w/40)
	var bestRun []int
	runStart := 0
	for i := 1; i <= len(activeX); i++ {
		if i == len(activeX) || activeX[i]-activeX[i-1] > gap {
			if run := activeX[runStart:i]; len(run) > len(bestRun) {
				bestRun = run
			}
			runStart = i
		}
	}

	rawX1 := float64(bestRun[0] * stride)
	rawX2 := float64(bestRun[len(bestRun)-1] * stride)
	segSpan := rawX2 - rawX1
	trimPx := segSpan * math.Min(math.Max(p.trimFraction, 0.0), 0.35)
	xStart := math.Max(float64(p.roiHalfHeight+5), rawX1+trimPx)
	xEnd := math.Min(float64(origW-p.roiHalfHeight-5), rawX2-trimPx)
	if xEnd-xStart < p.segmentLength {
		return nil
	}

	// --- PHASE 3: FULL-RESOLUTION SUB-PIXEL DISTORTION TRACKING ---
	const sampleStep = 4
	halfWin := max(25, origW/180)
	derivKernel := []float32{-1.0, -3.0, -4.0, 0.0, 4.0, 3.0, 1.0}
	var tx, ty []float64
	for ix := roundHalfEven(xStart); ix < roundHalfEven(xEnd)+1; ix += sampleStep {
		ryEst := (mCoarse*(float64(ix)/float64(stride)) + cCoarse) * float64(stride)
		y0 := max(4, roundHalfEven(ryEst)-halfWin)
		y1 := min(origH-4, roundHalfEven(ryEst)+halfWin)
		if y1-y0 < 9 {
			continue
		}
		strip := make([]float32, y1-y0)
		for i := range strip {
			strip[i] = grayAt(data, ix, y0+i)
		}
		grad := convolveSame32(strip, derivKernel)
		for i := range grad {
			if grad[i] < 0 {
				grad[i] = -grad[i]
			}
		}
		n := len(grad)
		for i := 0; i < 3 && i < n; i++ {
			grad[i] = 0
			grad[n-1-i] = 0
		}

		pk := argmax32(grad)
		if grad[pk] <= 0 {
			continue
		}
		// Sub-pixel peak position from a parabola through the peak and its
		// neighbours, clipped to half a pixel.
		delta := 0.0
		if pk > 0 && pk < n-1 {
			gm, gz, gp := float64(grad[pk-1]), float64(grad[pk]), float64(grad[pk+1])
			if denom := 2 * (gm - 2*gz + gp); math.Abs(denom) > 1e-6 {
				delta = math.Min(math.Max((gm-gp)/denom, -0.5), 0.5)
			}
		}
		tx = append(tx, float64(ix))
		ty = append(ty, float64(y0+pk)+delta)
	}
	if len(tx) < 20 {
		return nil
	}

	poly := polyfit(tx, ty, 3)
	residuals := make([]float64, len(tx))
	for i := range tx {
		residuals[i] = math.Abs(ty[i] - polyval(poly, tx[i]))
	}
	inlierThresh := math.Max(2.0, percentile(residuals, 90))
	{
		var ntx, nty []float64
		for i, r := range residuals {
			if r < inlierThresh {
				ntx = append(ntx, tx[i])
				nty = append(nty, ty[i])
			}
		}
		tx, ty = ntx, nty
	}

	// --- PHASE 4: SEGMENTATION & ISO 12233 SFR CALCULATION ---
	imgCx, imgCy := float64(origW)/2.0, float64(origH)/2.0
	maxRadius := math.Hypot(imgCx, imgCy)
	cosM := math.Cos(math.Atan(mCoarse))
	approxDx := p.segmentLength * cosM
	stepDx := p.segmentStep * cosM
	r2d := 180 / math.Pi

	results := []segment{}
	for curX := xStart; curX+approxDx <= xEnd; curX += stepDx {
		segX1 := curX
		segX2 := curX + approxDx
		var mx, my []float64
		for i, t := range tx {
			if t >= segX1 && t <= segX2 {
				mx = append(mx, t)
				my = append(my, ty[i])
			}
		}
		if len(mx) < 12 {
			continue
		}
		lin := polyfit(mx, my, 1)
		mLoc, cLoc := lin[0], lin[1]
		angleLoc := math.Atan(mLoc) * r2d
		if math.Abs(angleLoc) > p.maxAngleDeg {
			continue
		}
		y1 := mLoc*segX1 + cLoc
		y2 := mLoc*segX2 + cLoc
		p1 := [2]float64{segX1, y1}
		p2 := [2]float64{segX2, y2}
		sfrs := make([]*sfrResult, len(channels))
		anyValid := false
		for i, ch := range channels {
			sfrs[i] = computeISO12233SFR(data, p1, p2, p.roiHalfHeight, p.oversample, ch.include, ch.value, p.curveMax)
			anyValid = anyValid || sfrs[i] != nil
		}
		if !anyValid {
			continue
		}
		midX := 0.5 * (segX1 + segX2)
		midY := 0.5 * (y1 + y2)
		rad := math.Hypot(midX-imgCx, midY-imgCy) / maxRadius
		sign := 0.0
		if d := midX - imgCx; d > 0 {
			sign = 1
		} else if d < 0 {
			sign = -1
		}
		results = append(results, segment{
			p1: p1, p2: p2,
			midpoint:   [2]float64{midX, midY},
			angleDeg:   angleLoc,
			normRadius: rad,
			signedPos:  sign * rad,
			sfr:        sfrs,
		})
	}
	return results
}
