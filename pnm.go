package main

// Reader for binary PGM (netpbm P5) images. Raw files are decoded by dcraw
// into 16-bit binary PGM, which is read here.

import (
	"bufio"
	"errors"
	"fmt"
	"image"
	"io"
	"strconv"
)

func isPNMWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

type pnmHeaderReader struct{ r *bufio.Reader }

// readToken returns the next whitespace-separated header token, skipping
// '#' comments up to the end of the line. It consumes the single whitespace
// character that ends the token, so after the last header field the reader
// is positioned at the start of the pixel data.
func (h pnmHeaderReader) readToken() (string, error) {
	var tok []byte
	for {
		c, err := h.r.ReadByte()
		if err != nil {
			if len(tok) > 0 {
				return string(tok), nil
			}
			return "", errors.New("unexpected end of file in header")
		}
		switch {
		case c == '#':
			for c != '\n' && c != '\r' {
				if c, err = h.r.ReadByte(); err != nil {
					break
				}
			}
			if len(tok) > 0 {
				return string(tok), nil
			}
		case isPNMWhitespace(c):
			if len(tok) > 0 {
				return string(tok), nil
			}
		default:
			if len(tok) >= 10 {
				return "", fmt.Errorf("header token too long: %s", tok)
			}
			tok = append(tok, c)
		}
	}
}

func (h pnmHeaderReader) readInt() (int, error) {
	t, err := h.readToken()
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(t)
	if err != nil {
		return 0, fmt.Errorf("invalid number in header: %q", t)
	}
	return n, nil
}

var errTruncated = errors.New("image file is truncated")

// loadPNM decodes a binary PGM image into a 16-bit grayscale image. Sample
// values are kept as stored, without scaling to the full 16-bit range.
func loadPNM(r *bufio.Reader) (*image.Gray16, error) {
	h := pnmHeaderReader{r}
	magic, err := h.readToken()
	if err != nil {
		return nil, err
	}
	if magic != "P5" {
		return nil, fmt.Errorf("unsupported netpbm variant %q (want binary PGM, P5)", magic)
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
	maxval, err := h.readInt()
	if err != nil {
		return nil, err
	}
	if maxval <= 0 || maxval >= 65536 {
		return nil, errors.New("maxval must be greater than 0 and less than 65536")
	}

	g := image.NewGray16(image.Rect(0, 0, w, ht))
	if maxval >= 256 {
		// Two bytes per sample, big-endian: exactly the layout of
		// image.Gray16.Pix.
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
		line := g.Pix[y*g.Stride:]
		for x, v := range row {
			line[2*x+1] = v // high byte stays 0
		}
	}
	return g, nil
}
