package main

// Image metadata (camera, lens, exposure settings) for the report header.
// Read with exiftool when available; raw files fall back to the subset that
// "dcraw -i -v" reports (no lens).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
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
}

func (m imageMeta) empty() bool { return m == imageMeta{} }

// readMetadata returns whatever metadata can be found for the image.
func readMetadata(path string) imageMeta {
	if m, ok := exiftoolMetadata(path); ok {
		return m
	}
	if isRawFile(path) {
		if md, err := dcrawIdentify(path); err == nil {
			return md.meta
		}
	}
	return imageMeta{}
}

func exiftoolMetadata(path string) (imageMeta, bool) {
	out, err := exec.Command("exiftool", "-json", "-Make", "-Model", "-LensID", "-LensModel", "-Lens",
		"-FocalLength", "-FNumber", "-ExposureTime", "-ISO", "-DateTimeOriginal", "--", path).Output()
	if err != nil {
		return imageMeta{}, false
	}
	var recs []map[string]any
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber() // keep "8.0" rather than 8
	if err := dec.Decode(&recs); err != nil || len(recs) == 0 {
		return imageMeta{}, false
	}
	r := recs[0]
	get := func(k string) string {
		v, ok := r[k]
		if !ok || v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}

	var m imageMeta
	m.camera = cameraName(get("Make"), get("Model"))
	for _, k := range []string{"LensID", "LensModel", "Lens"} {
		if v := get(k); v != "" && !strings.HasPrefix(v, "Unknown") {
			m.lens = v
			break
		}
	}
	m.focalLength = get("FocalLength")
	if v := get("FNumber"); v != "" {
		m.aperture = "f/" + v
	}
	if v := get("ExposureTime"); v != "" {
		m.exposure = v + " s"
	}
	m.iso = get("ISO")
	m.date = get("DateTimeOriginal")
	return m, true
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

// printMeta writes the metadata header lines (only fields that are known).
func printMeta(w io.Writer, m imageMeta) {
	line := func(label, val string) {
		if val != "" {
			fmt.Fprintf(w, "  %-9s %s\n", label+":", val)
		}
	}
	line("Camera", m.camera)
	line("Lens", m.lens)
	var settings []string
	for _, s := range []string{m.focalLength, m.aperture, m.exposure} {
		if s != "" {
			settings = append(settings, s)
		}
	}
	if m.iso != "" {
		settings = append(settings, "ISO "+m.iso)
	}
	line("Settings", strings.Join(settings, ", "))
	line("Date", m.date)
}
