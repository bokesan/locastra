package main

// Netpbm (PBM/PGM/PPM) reader that mirrors Pillow's PpmImagePlugin, so
// that pixel values match what load_grayscale_array sees in Python. Raw
// files are decoded by dcraw into 16-bit binary PGM, which is read here.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"strconv"
)

func isPNMWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// isPNM reports whether the header looks like a file Pillow opens as PPM.
func isPNM(prefix []byte) bool {
	return len(prefix) >= 2 && prefix[0] == 'P' && bytes.IndexByte([]byte("123456"), prefix[1]) >= 0
}

type pnmHeaderReader struct{ r *bufio.Reader }

func (h pnmHeaderReader) readMagic() string {
	var magic []byte
	for i := 0; i < 6; i++ {
		c, err := h.r.ReadByte()
		if err != nil || isPNMWhitespace(c) {
			break
		}
		magic = append(magic, c)
	}
	return string(magic)
}

func (h pnmHeaderReader) readToken() (string, error) {
	var tok []byte
	for len(tok) <= 10 {
		c, err := h.r.ReadByte()
		if err != nil {
			break
		}
		if isPNMWhitespace(c) {
			if len(tok) == 0 {
				continue
			}
			break
		}
		if c == '#' {
			// Ignore the rest of the line.
			for {
				c, err := h.r.ReadByte()
				if err != nil || c == '\r' || c == '\n' {
					break
				}
			}
			continue
		}
		tok = append(tok, c)
	}
	if len(tok) == 0 {
		return "", errors.New("Reached EOF while reading header")
	}
	if len(tok) > 10 {
		return "", fmt.Errorf("Token too long in file header: %s", tok)
	}
	return string(tok), nil
}

func (h pnmHeaderReader) readInt() (int, error) {
	t, err := h.readToken()
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(t)
	if err != nil {
		return 0, fmt.Errorf("invalid literal in header: %q", t)
	}
	return n, nil
}

var errTruncated = errors.New("image file is truncated")

// plainTokens returns the whitespace-separated data tokens of a plain
// (ASCII) netpbm body, with '#' comments (to CR/LF) removed.
func plainTokens(r io.Reader) ([][]byte, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var clean []byte
	for i := 0; i < len(data); i++ {
		if data[i] == '#' {
			for i < len(data) && data[i] != '\n' && data[i] != '\r' {
				i++
			}
			continue
		}
		clean = append(clean, data[i])
	}
	return bytes.Fields(clean), nil
}

// scaleSample mirrors Pillow's round(value / maxval * out_max).
func scaleSample(v, maxval, outMax int) int {
	return int(math.RoundToEven(float64(float64(v)/float64(maxval)) * float64(outMax)))
}

// loadPNM decodes a netpbm file into a 16-bit grayscale image the way
// load_grayscale_array does after Image.open: "1" images become 0/1,
// "L"/"I" keep their values, and "RGB" is converted with Pillow's L.
func loadPNM(r *bufio.Reader) (*image.Gray16, error) {
	h := pnmHeaderReader{r}
	magic := h.readMagic()
	modes := map[string]string{"P1": "1", "P2": "L", "P3": "RGB", "P4": "1", "P5": "L", "P6": "RGB"}
	mode, ok := modes[magic]
	if !ok {
		return nil, fmt.Errorf("unsupported netpbm variant %q", magic)
	}
	w, err := h.readInt()
	if err != nil {
		return nil, err
	}
	ht, err := h.readInt()
	if err != nil {
		return nil, err
	}
	if w <= 0 || ht <= 0 {
		return nil, fmt.Errorf("invalid image size %dx%d", w, ht)
	}
	plain := magic == "P1" || magic == "P2" || magic == "P3"
	g := image.NewGray16(image.Rect(0, 0, w, ht))
	set := func(i int, v uint16) { binary.BigEndian.PutUint16(g.Pix[2*i:], v) }
	n := w * ht

	switch mode {
	case "1":
		// Pillow inverts PBM bits (1 = black -> 0); numpy then sees a bool
		// array, so pixels become 1.0 for white and 0.0 for black.
		if plain {
			toks, err := plainTokens(r)
			if err != nil {
				return nil, err
			}
			digits := bytes.Join(toks, nil)
			if len(digits) < n {
				return nil, errTruncated
			}
			for i := 0; i < n; i++ {
				switch digits[i] {
				case '0':
					set(i, 1)
				case '1':
					set(i, 0)
				default:
					return nil, fmt.Errorf("Invalid token for this mode: %c", digits[i])
				}
			}
			return g, nil
		}
		rowBytes := (w + 7) / 8
		buf := make([]byte, rowBytes*ht)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, errTruncated
		}
		for y := 0; y < ht; y++ {
			for x := 0; x < w; x++ {
				bit := buf[y*rowBytes+x/8] >> (7 - uint(x%8)) & 1
				set(y*w+x, uint16(1-bit))
			}
		}
		return g, nil

	}

	maxval, err := h.readInt()
	if err != nil {
		return nil, err
	}
	if maxval <= 0 || maxval >= 65536 {
		return nil, errors.New("maxval must be greater than 0 and less than 65536")
	}
	bands := 1
	if mode == "RGB" {
		bands = 3
	}
	outMax := 255
	if mode == "L" && maxval > 255 {
		outMax = 65535 // Pillow mode "I"
	}

	// Fast paths for binary grayscale stored without rescaling. 16-bit data
	// (dcraw -4 -D output) has exactly the layout of image.Gray16.Pix and is
	// read in one pass.
	if !plain && bands == 1 && maxval == outMax {
		if maxval == 65535 {
			if _, err := io.ReadFull(r, g.Pix); err != nil {
				return nil, errTruncated
			}
			return g, nil
		}
		row := make([]byte, w)
		for y := 0; y < ht; y++ {
			if _, err := io.ReadFull(r, row); err != nil {
				return nil, errTruncated
			}
			for x, v := range row {
				set(y*w+x, uint16(v))
			}
		}
		return g, nil
	}

	// Raw channel samples, already scaled the way Pillow does.
	samples := make([]int, n*bands)
	if plain {
		toks, err := plainTokens(r)
		if err != nil {
			return nil, err
		}
		if len(toks) < len(samples) {
			return nil, errTruncated
		}
		for i := range samples {
			if len(toks[i]) > 10 {
				return nil, fmt.Errorf("Token too long found in data: %s", toks[i][:11])
			}
			v, err := strconv.Atoi(string(toks[i]))
			if err != nil {
				return nil, fmt.Errorf("invalid data token %q", toks[i])
			}
			if v < 0 {
				return nil, fmt.Errorf("Channel value is negative: %d", v)
			}
			if v > maxval {
				return nil, fmt.Errorf("Channel value too large for this mode: %d", v)
			}
			samples[i] = scaleSample(v, maxval, outMax)
		}
	} else {
		bpc := 1
		if maxval >= 256 {
			bpc = 2
		}
		buf := make([]byte, len(samples)*bpc)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, errTruncated
		}
		for i := range samples {
			v := int(buf[i])
			if bpc == 2 {
				v = int(binary.BigEndian.Uint16(buf[2*i:]))
			}
			if maxval != outMax {
				v = min(outMax, scaleSample(v, maxval, outMax))
			}
			samples[i] = v
		}
	}

	if bands == 1 {
		for i, v := range samples {
			set(i, uint16(v))
		}
	} else {
		for i := 0; i < n; i++ {
			r, gg, b := uint32(samples[3*i]), uint32(samples[3*i+1]), uint32(samples[3*i+2])
			set(i, uint16((r*19595+gg*38470+b*7471+0x8000)>>16))
		}
	}
	return g, nil
}
