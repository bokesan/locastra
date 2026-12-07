package main

// Raw file support: decoding via dcraw, CFA patterns and the camera
// configuration file.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// rawExtensions lists file extensions that are decoded with dcraw.
var rawExtensions = map[string]bool{
	".3fr": true, ".ari": true, ".arw": true, ".bay": true, ".cr2": true, ".cr3": true,
	".crw": true, ".dcr": true, ".dng": true, ".erf": true, ".fff": true, ".iiq": true,
	".k25": true, ".kdc": true, ".mef": true, ".mos": true, ".mrw": true, ".nef": true,
	".nrw": true, ".orf": true, ".pef": true, ".raf": true, ".raw": true, ".rw2": true,
	".rwl": true, ".sr2": true, ".srf": true, ".srw": true, ".x3f": true,
}

func isRawFile(path string) bool {
	return rawExtensions[strings.ToLower(filepath.Ext(path))]
}

// cfaPattern is a color filter array layout: rows[y % len(rows)][x % width]
// is the color of the photosite at (x, y), relative to the decoded image.
type cfaPattern struct {
	rows []string
}

// parseCFAPattern parses patterns written as rows separated by '/', e.g.
// "RG/GB" or the 6x6 X-Trans "GRBGBR/BGGRGG/...". The 16-character form
// printed by classic dcraw (8 rows of 2, e.g. "RGGBRGGBRGGBRGGB") is accepted
// as well.
func parseCFAPattern(s string) (*cfaPattern, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	var rows []string
	if strings.Contains(s, "/") {
		rows = strings.Split(s, "/")
	} else if len(s) == 16 {
		for i := 0; i < 16; i += 2 {
			rows = append(rows, s[i:i+2])
		}
	} else {
		return nil, fmt.Errorf("invalid CFA pattern %q", s)
	}
	for _, r := range rows {
		if len(r) == 0 || len(r) != len(rows[0]) {
			return nil, fmt.Errorf("invalid CFA pattern %q: rows must have equal, non-zero length", s)
		}
		for _, c := range r {
			if c < 'A' || c > 'Z' {
				return nil, fmt.Errorf("invalid CFA pattern %q: unexpected %q", s, c)
			}
		}
	}
	return &cfaPattern{rows: rows}, nil
}

func (p *cfaPattern) String() string { return strings.Join(p.rows, "/") }

func (p *cfaPattern) colorAt(x, y int) byte {
	row := p.rows[y%len(p.rows)]
	return row[x%len(row)]
}

// channels returns one channel per distinct color in the pattern, ordered
// R, G, B first and any other colors in order of appearance.
func (p *cfaPattern) channels() []channel {
	seen := map[byte]bool{}
	var colors []byte
	for _, c := range []byte("RGB") {
		if strings.IndexByte(strings.Join(p.rows, ""), c) >= 0 {
			colors = append(colors, c)
			seen[c] = true
		}
	}
	for _, r := range p.rows {
		for i := 0; i < len(r); i++ {
			if !seen[r[i]] {
				colors = append(colors, r[i])
				seen[r[i]] = true
			}
		}
	}
	chans := make([]channel, len(colors))
	for i, c := range colors {
		chans[i] = channel{name: string(c), include: func(x, y int) bool { return p.colorAt(x, y) == c }}
	}
	return chans
}

// cameraConfig is one entry of the camera configuration file.
type cameraConfig struct {
	Make       string   `json:"make"`
	Models     []string `json:"models"`
	CFAPattern string   `json:"cfaPattern"`
	PixelPitch float64  `json:"pixelPitch"` // micrometers
}

// cameraConfigCandidates lists the locations searched for the camera
// configuration, in order: the current directory, then "locastra/" in the
// user's configuration directories ($XDG_CONFIG_HOME or ~/.config on Unix
// systems including macOS, and the platform directory reported by
// os.UserConfigDir: %AppData% on Windows, ~/Library/Application Support on
// macOS).
func cameraConfigCandidates() []string {
	const name = "cameras.json"
	paths := []string{name}
	var dirs []string
	if runtime.GOOS != "windows" {
		if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
			dirs = append(dirs, x)
		} else if home, err := os.UserHomeDir(); err == nil {
			dirs = append(dirs, filepath.Join(home, ".config"))
		}
	}
	if d, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, d)
	}
	seen := map[string]bool{}
	for _, d := range dirs {
		p := filepath.Join(d, "locastra", name)
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	return paths
}

// findCameraConfig returns the first existing camera configuration file
// among the candidates, or "" if there is none.
func findCameraConfig() string {
	for _, p := range cameraConfigCandidates() {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

func loadCameraConfigs(path string) ([]cameraConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfgs []cameraConfig
	if err := json.Unmarshal(b, &cfgs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, c := range cfgs {
		if c.CFAPattern != "" {
			if _, err := parseCFAPattern(c.CFAPattern); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", path, c.Make, err)
			}
		}
	}
	return cfgs, nil
}

// findCamera returns the entry whose "make model" matches the camera name
// reported by dcraw (case-insensitively), or nil.
func findCamera(cfgs []cameraConfig, camera string) *cameraConfig {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	cam := norm(camera)
	for i := range cfgs {
		for _, m := range cfgs[i].Models {
			if norm(cfgs[i].Make+" "+m) == cam {
				return &cfgs[i]
			}
		}
	}
	return nil
}

// rawMetadata is the subset of `dcraw -i -v` output we use.
type rawMetadata struct {
	camera        string // make and model, e.g. "Nikon Z 7"
	filterPattern string // e.g. "RG/GB"; empty if none
	meta          imageMeta
}

func dcrawIdentify(path string) (*rawMetadata, error) {
	out, err := exec.Command("dcraw", "-i", "-v", path).Output()
	if err != nil {
		return nil, dcrawError(err)
	}
	md := &rawMetadata{}
	for _, line := range strings.Split(string(out), "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case "Camera":
			md.camera = val
			md.meta.camera = val
		case "Filter pattern":
			md.filterPattern = val
		case "ISO speed":
			md.meta.iso = val
		case "Shutter":
			md.meta.exposure = strings.TrimSuffix(val, " sec") + " s"
		case "Aperture":
			md.meta.aperture = val
			md.meta.fNumber = leadingFloat(val)
		case "Focal length":
			md.meta.focalLength = val
			md.meta.focalMM = leadingFloat(val)
		case "Timestamp":
			md.meta.date = val
		}
	}
	return md, nil
}

// dcrawDecode decodes the raw sensor data, undemosaiced and unscaled, by
// streaming `dcraw -c -4 -D -t 0` into the PGM reader. "-t 0" keeps the
// sensor orientation so that the CFA pattern applies to image coordinates.
func dcrawDecode(path string) (*image.Gray16, error) {
	cmd := exec.Command("dcraw", "-c", "-4", "-D", "-t", "0", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, dcrawError(err)
	}
	img, decErr := loadPNM(bufio.NewReaderSize(stdout, 1<<20))
	io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("dcraw: %s", msg)
		}
		return nil, dcrawError(err)
	}
	if decErr != nil {
		return nil, fmt.Errorf("reading dcraw output: %w", decErr)
	}
	return img, nil
}

func dcrawError(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("dcraw not found in PATH (needed to decode raw files)")
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return fmt.Errorf("dcraw: %s", strings.TrimSpace(string(ee.Stderr)))
	}
	return fmt.Errorf("dcraw: %w", err)
}

// imageSource is a decoded raw image plus what is known about its sensor.
type imageSource struct {
	data        *image.Gray16 // released after the analysis
	width       int
	height      int
	cfa         *cfaPattern
	cfaOrigin   string  // where the CFA pattern came from
	pixelPitch  float64 // micrometers; 0 if unknown
	pitchOrigin string  // where the pixel pitch came from
}

// loadImageSource decodes a raw file with dcraw. The CFA pattern comes from
// (in order of precedence) the --cfa option, the camera configuration, or
// dcraw's metadata; files without a CFA (monochrome sensors) are rejected.
// The pixel pitch comes from the --pitch option or the camera configuration
// (the caller may fall back to the image metadata).
func loadImageSource(path string, o options, cfgs []cameraConfig) (*imageSource, error) {
	src := &imageSource{}
	if o.pitch > 0 {
		src.pixelPitch, src.pitchOrigin = o.pitch, "--pitch"
	}
	if o.cfa != "" {
		p, err := parseCFAPattern(o.cfa)
		if err != nil {
			return nil, err
		}
		src.cfa, src.cfaOrigin = p, "--cfa"
	}
	md, err := dcrawIdentify(path)
	if err != nil {
		return nil, err
	}
	cam := findCamera(cfgs, md.camera)
	if src.cfa == nil {
		switch {
		case cam != nil && cam.CFAPattern != "":
			src.cfa, _ = parseCFAPattern(cam.CFAPattern)
			src.cfaOrigin = "camera config"
			if md.filterPattern != "" {
				if p, err := parseCFAPattern(md.filterPattern); err == nil && p.String() != src.cfa.String() {
					fmt.Fprintf(os.Stderr, "%s: warning: camera config CFA pattern %s differs from dcraw's %s; using %s\n",
						path, src.cfa, p, src.cfa)
				}
			}
		case md.filterPattern != "":
			p, err := parseCFAPattern(md.filterPattern)
			if err != nil {
				return nil, fmt.Errorf("dcraw filter pattern: %w", err)
			}
			src.cfa, src.cfaOrigin = p, "dcraw"
		}
	}
	if src.cfa == nil {
		return nil, errors.New("no color filter array pattern (monochrome sensor?); use --cfa to specify one")
	}
	if src.pixelPitch == 0 && cam != nil && cam.PixelPitch > 0 {
		src.pixelPitch, src.pitchOrigin = cam.PixelPitch, "camera config"
	}
	if src.data, err = dcrawDecode(path); err != nil {
		return nil, err
	}
	src.width, src.height = src.data.Rect.Dx(), src.data.Rect.Dy()
	return src, nil
}
