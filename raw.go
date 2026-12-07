package main

// Raw file support: CFA patterns, the camera configuration file and loading
// a raw image for the analysis (the decoders are in decoder.go).

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// rawExtensions lists the file extensions of raw files.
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
// printed by classic dcraw and LibRaw (8 rows of 2, e.g. "RGGBRGGBRGGBRGGB")
// is accepted as well.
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
	// Reduce to the shortest repeating set of rows ("RG/GB/RG/GB/..." from
	// the 16-character form becomes "RG/GB").
	for n := 1; n < len(rows); n++ {
		if len(rows)%n != 0 {
			continue
		}
		periodic := true
		for i := n; i < len(rows) && periodic; i++ {
			periodic = rows[i] == rows[i-n]
		}
		if periodic {
			rows = rows[:n]
			break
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
// reported by the raw decoder or exiftool (case-insensitively), or nil.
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

// imageSource is a decoded raw image plus what is known about its sensor.
type imageSource struct {
	data        *image.Gray16 // released after the analysis
	width       int
	height      int
	decoder     string // name of the raw decoder used
	cfa         *cfaPattern
	cfaOrigin   string  // where the CFA pattern came from
	pixelPitch  float64 // micrometers; 0 if unknown
	pitchOrigin string  // where the pixel pitch came from
}

// loadImageSource decodes a raw file with the first decoder of the chain
// selected by --decoder that supports it and yields a CFA pattern. The CFA
// pattern comes from (in order of precedence) the --cfa option, the camera
// configuration, or the decoder's metadata; files without a CFA
// (monochrome sensors) are rejected. The camera configuration entry is
// looked up by the camera name the decoder reports, then by metaCamera
// (from exiftool). The pixel pitch comes from the --pitch option or the
// camera configuration (the caller may fall back to the image metadata).
func loadImageSource(path, metaCamera string, o options, cfgs []cameraConfig) (*imageSource, error) {
	var optCFA *cfaPattern
	if o.cfa != "" {
		p, err := parseCFAPattern(o.cfa)
		if err != nil {
			return nil, err
		}
		optCFA = p
	}
	var src *imageSource
	accept := func(dec rawDecoder, md *rawMetadata) error {
		src = &imageSource{decoder: dec.name, cfa: optCFA, cfaOrigin: "--cfa"}
		if o.pitch > 0 {
			src.pixelPitch, src.pitchOrigin = o.pitch, "--pitch"
		}
		cam := findCamera(cfgs, md.camera)
		if cam == nil && metaCamera != "" {
			cam = findCamera(cfgs, metaCamera)
		}
		if src.pixelPitch == 0 && cam != nil && cam.PixelPitch > 0 {
			src.pixelPitch, src.pitchOrigin = cam.PixelPitch, "camera config"
		}
		if src.cfa != nil {
			return nil
		}
		switch {
		case cam != nil && cam.CFAPattern != "":
			src.cfa, _ = parseCFAPattern(cam.CFAPattern)
			src.cfaOrigin = "camera config"
			if md.filterPattern != "" {
				if p, err := parseCFAPattern(md.filterPattern); err == nil && p.String() != src.cfa.String() {
					fmt.Fprintf(os.Stderr, "%s: warning: camera config CFA pattern %s differs from %s's %s; using %s\n",
						path, src.cfa, dec.name, p, src.cfa)
				}
			}
		case md.filterPattern != "":
			p, err := parseCFAPattern(md.filterPattern)
			if err != nil {
				return fmt.Errorf("%s filter pattern: %w", dec.name, err)
			}
			src.cfa, src.cfaOrigin = p, dec.name
		default:
			return fmt.Errorf("%s: no color filter array pattern (monochrome sensor, or a pattern it cannot report, "+
				"such as X-Trans); specify one with --cfa or the camera configuration", dec.name)
		}
		return nil
	}
	_, data, err := decodeRaw(path, decoderChain(o.decoder), accept)
	if err != nil {
		return nil, err
	}
	src.data = data
	src.width, src.height = data.Rect.Dx(), data.Rect.Dy()
	return src, nil
}
