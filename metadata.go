package main

// Image metadata (camera, lens, exposure settings) for the report header
// and for grouping images into reports. Read with exiftool when available;
// raw files fall back to the subset that the raw decoder reports (no lens,
// no orientation).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

type imageMeta struct {
	camera      string
	lens        string
	focalLength string // e.g. "60.0 mm"
	aperture    string // e.g. "f/8.0"
	exposure    string // e.g. "1/50 s"
	iso         string
	date        string

	focalMM     float64 // 0 if unknown
	fNumber     float64 // 0 if unknown
	orientation int     // EXIF orientation 1-8; 0 if unknown
	pixelPitch  float64 // micrometers, from the focal plane resolution; 0 if unknown
}

// portrait reports whether the EXIF orientation rotates the image by 90°.
func (m imageMeta) portrait() bool { return m.orientation >= 5 && m.orientation <= 8 }

// leadingFloat parses the number at the start of s ("60.0 mm", "f/8.0").
func leadingFloat(s string) float64 {
	s = strings.TrimPrefix(strings.TrimSpace(s), "f/")
	end := 0
	for end < len(s) && (s[end] == '.' || (s[end] >= '0' && s[end] <= '9')) {
		end++
	}
	v, _ := strconv.ParseFloat(s[:end], 64)
	return v
}

// readMetadata returns the metadata of each path (same order). All files
// are read with a single exiftool run; if exiftool is unavailable, raw
// files fall back to the first decoder of chain that identifies them.
func readMetadata(paths []string, chain []rawDecoder) []imageMeta {
	metas := make([]imageMeta, len(paths))
	found := exiftoolMetadata(paths)
	for i, p := range paths {
		if m, ok := found[p]; ok {
			metas[i] = m
		} else if isRawFile(p) {
			if md, err := identifyRaw(p, chain); err == nil {
				metas[i] = md.meta
			}
		}
	}
	return metas
}

// exiftoolMetadata returns the metadata found by exiftool, keyed by path.
func exiftoolMetadata(paths []string) map[string]imageMeta {
	res := map[string]imageMeta{}
	args := append([]string{"-json", "-Make", "-Model", "-ExifIFD:LensModel", "-LensID", "-Lens",
		"-FocalLength", "-FNumber", "-ExposureTime", "-ISO", "-DateTimeOriginal", "-Orientation#",
		"-FocalPlaneXResolution#", "-FocalPlaneResolutionUnit#", "--"}, paths...)
	// exiftool exits non-zero if any file fails; the JSON of the others
	// is still valid.
	out, _ := exec.Command("exiftool", args...).Output()
	var recs []map[string]any
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber() // keep "8.0" rather than 8
	if err := dec.Decode(&recs); err != nil {
		return res
	}
	for _, r := range recs {
		get := func(k string) string {
			v, ok := r[k]
			if !ok || v == nil {
				return ""
			}
			return strings.TrimSpace(fmt.Sprint(v))
		}
		var m imageMeta
		m.camera = cameraName(get("Make"), get("Model"))
		// The EXIF LensModel (0xa434) first: it is what the camera or the
		// user (e.g. with exiftool, for an adapted lens) recorded. The
		// composite LensID is exiftool's guess from the lens type, which
		// is wrong for adapted lenses that report the ID of another lens.
		for _, k := range []string{"LensModel", "LensID", "Lens"} {
			if v := get(k); v != "" && !strings.HasPrefix(v, "Unknown") {
				m.lens = v
				break
			}
		}
		m.focalLength = get("FocalLength")
		m.focalMM = leadingFloat(m.focalLength)
		if v := get("FNumber"); v != "" {
			m.aperture = "f/" + v
			m.fNumber = leadingFloat(v)
		}
		if v := get("ExposureTime"); v != "" {
			m.exposure = v + " s"
		}
		m.iso = get("ISO")
		m.date = get("DateTimeOriginal")
		m.orientation, _ = strconv.Atoi(get("Orientation"))
		m.pixelPitch = focalPlanePitch(get("FocalPlaneXResolution"), get("FocalPlaneResolutionUnit"))
		res[get("SourceFile")] = m
	}
	return res
}

// focalPlanePitch derives the pixel pitch (micrometers) from the EXIF
// focal plane X resolution (pixels per unit) and resolution unit
// (2 = inch, 3 = cm, 4 = mm, 5 = µm). It returns 0 if unknown.
func focalPlanePitch(res, unit string) float64 {
	r, err := strconv.ParseFloat(res, 64)
	if err != nil || r <= 0 {
		return 0
	}
	unitMicrons := map[string]float64{"2": 25400, "3": 10000, "4": 1000, "5": 1}[unit]
	if unitMicrons == 0 {
		return 0
	}
	return unitMicrons / r
}

// cameraName joins make and model, avoiding repetitions such as
// "NIKON CORPORATION NIKON Z 7".
func cameraName(make, model string) string {
	if model == "" {
		return make
	}
	if f := strings.Fields(make); len(f) > 0 && strings.HasPrefix(strings.ToUpper(model), strings.ToUpper(f[0])) {
		return model
	}
	return strings.TrimSpace(make + " " + model)
}

// settingsLine summarizes focal length, aperture, exposure time and ISO.
func (m imageMeta) settingsLine() string {
	var settings []string
	for _, s := range []string{m.focalLength, m.aperture, m.exposure} {
		if s != "" {
			settings = append(settings, s)
		}
	}
	if m.iso != "" {
		settings = append(settings, "ISO "+m.iso)
	}
	return strings.Join(settings, ", ")
}

// printMeta writes the metadata header lines (only fields that are known).
func printMeta(w io.Writer, m imageMeta) {
	line := func(label, val string) {
		if val != "" {
			fmt.Fprintf(w, "  %-9s %s\n", label+":", val)
		}
	}
	line("Camera", m.camera)
	line("Lens", m.lens)
	line("Settings", m.settingsLine())
	line("Date", m.date)
}
