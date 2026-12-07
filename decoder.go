package main

// Raw decoders: external programs that identify a raw file and extract its
// undemosaiced, unscaled sensor data as a 16-bit image.
//
// LibRaw's sample programs (raw-identify, unprocessed_raw) are tried first:
// they support far more recent cameras than dcraw. dcraw is the fallback for
// files LibRaw cannot decode. Where both succeed, the pixel values are
// identical; only the crop of the visible area may differ by a few pixels.
// The order matters: on some formats it does not support, dcraw exits
// successfully with garbage (e.g. Fujifilm compressed RAF) or an all-zero
// image (Canon CR3).

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// rawMetadata is the subset of a decoder's identify output we use.
type rawMetadata struct {
	camera        string // make and model, e.g. "Nikon Z 7"
	filterPattern string // e.g. "RG/GB"; empty if none or not representable
	meta          imageMeta
}

// rawDecoder is an external raw decoder.
type rawDecoder struct {
	name     string
	identify func(path string) (*rawMetadata, error)
	// decode returns the sensor data of the visible area. The CFA pattern
	// reported by identify applies to its coordinates.
	decode func(path string) (*image.Gray16, error)
}

var (
	librawDecoder = rawDecoder{name: "LibRaw", identify: librawIdentify, decode: librawDecode}
	dcrawDecoder  = rawDecoder{name: "dcraw", identify: dcrawIdentify, decode: dcrawDecode}
)

// decoderChain returns the decoders to try, in order, for the --decoder
// option value: "auto" (LibRaw, then dcraw), "libraw" or "dcraw".
func decoderChain(choice string) []rawDecoder {
	switch choice {
	case "libraw":
		return []rawDecoder{librawDecoder}
	case "dcraw":
		return []rawDecoder{dcrawDecoder}
	}
	return []rawDecoder{librawDecoder, dcrawDecoder}
}

// chainError combines the errors of all decoders tried.
func chainError(errs []error) error {
	if len(errs) == 1 {
		return errs[0]
	}
	msgs := make([]string, len(errs))
	for i, e := range errs {
		msgs[i] = e.Error()
	}
	return errors.New(strings.Join(msgs, "; "))
}

// identifyRaw returns the metadata from the first decoder of chain that
// identifies the file.
func identifyRaw(path string, chain []rawDecoder) (*rawMetadata, error) {
	var errs []error
	for _, d := range chain {
		md, err := d.identify(path)
		if err == nil {
			return md, nil
		}
		errs = append(errs, err)
	}
	return nil, chainError(errs)
}

// decodeRaw identifies and decodes the file with the first decoder of
// chain that can do both. After identifying the file, it calls accept,
// which can reject the decoder's metadata (e.g. if it has no usable CFA
// pattern) to try the next decoder instead.
func decodeRaw(path string, chain []rawDecoder, accept func(rawDecoder, *rawMetadata) error) (rawDecoder, *image.Gray16, error) {
	var errs []error
	for _, d := range chain {
		md, err := d.identify(path)
		if err == nil {
			err = accept(d, md)
		}
		if err == nil {
			var img *image.Gray16
			if img, err = d.decode(path); err == nil {
				return d, img, nil
			}
		}
		errs = append(errs, err)
	}
	return rawDecoder{}, nil, chainError(errs)
}

// toolError describes the failure of an external program.
func toolError(tool string, err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s not found in PATH", tool)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return fmt.Errorf("%s: %s", tool, strings.TrimSpace(string(ee.Stderr)))
	}
	return fmt.Errorf("%s: %w", tool, err)
}

// runTool runs an external program and returns its standard output. The
// LibRaw samples exit with status 0 even if they fail, so any message on
// standard error counts as a failure.
func runTool(tool string, args ...string) (string, error) {
	cmd := exec.Command(tool, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%s: %s", tool, msg)
		}
		return "", toolError(tool, err)
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return "", fmt.Errorf("%s: %s", tool, msg)
	}
	return stdout.String(), nil
}

// parseIdentify parses the "Key: value" lines that dcraw -i -v and
// raw-identify -v have in common.
func parseIdentify(out string) *rawMetadata {
	md := &rawMetadata{}
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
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
	return md
}

// --- dcraw ---

func dcrawIdentify(path string) (*rawMetadata, error) {
	out, err := exec.Command("dcraw", "-i", "-v", path).Output()
	if err != nil {
		return nil, toolError("dcraw", err)
	}
	return parseIdentify(string(out)), nil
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
		return nil, toolError("dcraw", err)
	}
	img, decErr := loadPNM(bufio.NewReaderSize(stdout, 1<<20))
	io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("dcraw: %s", msg)
		}
		return nil, toolError("dcraw", err)
	}
	if decErr != nil {
		return nil, fmt.Errorf("reading dcraw output: %w", decErr)
	}
	return img, nil
}

// --- LibRaw ---

// librawCameraID matches the camera ID that raw-identify appends to the
// camera name ("Nikon Z 7 ID: 0x0").
var librawCameraID = regexp.MustCompile(`\s+ID:\s*0x[0-9A-Fa-f]+$`)

func librawIdentify(path string) (*rawMetadata, error) {
	out, err := runTool("raw-identify", "-v", path)
	if err != nil {
		return nil, err
	}
	return parseLibrawIdentify(out), nil
}

// parseLibrawIdentify parses the output of raw-identify -v.
func parseLibrawIdentify(out string) *rawMetadata {
	md := parseIdentify(out)
	md.camera = librawCameraID.ReplaceAllString(md.camera, "")
	md.meta.camera = md.camera
	// raw-identify prints the pattern as 8 rows of 2 colors. That only
	// describes Bayer-like patterns repeating every 2 rows; for X-Trans
	// sensors it prints something meaningless.
	if p := md.filterPattern; len(p) == 16 {
		for i := 4; i < 16; i++ {
			if p[i] != p[i-4] {
				md.filterPattern = ""
				break
			}
		}
	}
	return md
}

// librawDecode extracts the sensor data with unprocessed_raw and crops it
// to the visible area. unprocessed_raw writes "<input>.pgm" next to its
// input and has no option for another destination, so it is run on a link
// to (or, failing that, a copy of) the raw file in a temporary directory.
func librawDecode(path string) (*image.Gray16, error) {
	dir, err := os.MkdirTemp("", "locastra-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "raw"+filepath.Ext(path))
	if err := linkOrCopy(path, input); err != nil {
		return nil, err
	}
	out, err := runTool("unprocessed_raw", input)
	if err != nil {
		return nil, err
	}
	visible, err := parseUnprocessedRawInfo(out)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(input + ".pgm")
	if err != nil {
		return nil, fmt.Errorf("unprocessed_raw: no output: %w", err)
	}
	defer f.Close()
	img, err := loadPNM(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("reading unprocessed_raw output: %w", err)
	}
	if !visible.In(img.Rect) {
		return nil, fmt.Errorf("unprocessed_raw: visible area %v outside the raw image %v", visible, img.Rect)
	}
	return cropGray16(img, visible), nil
}

// parseUnprocessedRawInfo returns the visible area from the "Image size:"
// and "Margins:" lines that unprocessed_raw prints.
func parseUnprocessedRawInfo(out string) (image.Rectangle, error) {
	var w, h, top, left int
	var haveSize, haveMargins bool
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "Image size:"); ok {
			ws, hs, _ := strings.Cut(strings.TrimSpace(v), "x")
			var err1, err2 error
			w, err1 = strconv.Atoi(ws)
			h, err2 = strconv.Atoi(hs)
			haveSize = err1 == nil && err2 == nil && w > 0 && h > 0
		} else if v, ok := strings.CutPrefix(line, "Margins:"); ok {
			n, err := fmt.Sscanf(strings.TrimSpace(v), "top=%d, left=%d", &top, &left)
			haveMargins = err == nil && n == 2 && top >= 0 && left >= 0
		}
	}
	if !haveSize || !haveMargins {
		return image.Rectangle{}, fmt.Errorf("unprocessed_raw: image size or margins missing in its output")
	}
	return image.Rect(left, top, left+w, top+h), nil
}

// cropGray16 copies the area r of g into a new image with origin (0, 0).
func cropGray16(g *image.Gray16, r image.Rectangle) *image.Gray16 {
	if r == g.Rect && r.Min == (image.Point{}) {
		return g
	}
	out := image.NewGray16(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		src := g.PixOffset(r.Min.X, r.Min.Y+y)
		copy(out.Pix[y*out.Stride:(y+1)*out.Stride], g.Pix[src:src+2*r.Dx()])
	}
	return out
}

// linkOrCopy makes the file src available as dst: as a symbolic link, a
// hard link, or (e.g. on Windows without the privilege to create symbolic
// links, across volumes) a copy.
func linkOrCopy(src, dst string) error {
	abs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	if os.Symlink(abs, dst) == nil || os.Link(abs, dst) == nil {
		return nil
	}
	in, err := os.Open(abs)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
