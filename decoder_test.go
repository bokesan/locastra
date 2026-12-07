package main

import (
	"encoding/binary"
	"image"
	"testing"
)

func TestParseLibrawIdentify(t *testing.T) {
	out := `Filename: Z7A_0747.NEF
Timestamp: Wed Jan 30 09:04:26 2019
Camera: Nikon Z 7 ID: 0x0
Normalized Make/Model: =Nikon/Z 7= CamMaker ID: 43

EXIF:
	MinFocal: 50.0 mm
	Lens: NIKKOR Z 50mm f/1.8 S

ISO speed: 64
real ISO speed: 62
Shutter: 1/500.0
Aperture: f/1.8
Focal length: 50.0 mm
Camera temperature:  41.00° C
Filter pattern: RGGBRGGBRGGBRGGB
`
	md := parseLibrawIdentify(out)
	if md.camera != "Nikon Z 7" || md.meta.camera != "Nikon Z 7" {
		t.Errorf("camera = %q / %q, want \"Nikon Z 7\"", md.camera, md.meta.camera)
	}
	if md.filterPattern != "RGGBRGGBRGGBRGGB" {
		t.Errorf("filter pattern = %q", md.filterPattern)
	}
	if p, err := parseCFAPattern(md.filterPattern); err != nil || p.String() != "RG/GB" {
		t.Errorf("parsed pattern = %v, %v", p, err)
	}
	m := md.meta
	if m.iso != "64" || m.exposure != "1/500.0 s" || m.fNumber != 1.8 || m.focalMM != 50 || m.date != "Wed Jan 30 09:04:26 2019" {
		t.Errorf("meta = %+v", m)
	}
}

func TestParseLibrawIdentifyXTrans(t *testing.T) {
	// raw-identify cannot describe X-Trans patterns; the 8x2 form it prints
	// does not repeat every two rows.
	md := parseLibrawIdentify("Camera: Fujifilm X-H2 ID: 0x2bd2d\nFilter pattern: GGGGBRGGGGRBGGGG\n")
	if md.camera != "Fujifilm X-H2" {
		t.Errorf("camera = %q", md.camera)
	}
	if md.filterPattern != "" {
		t.Errorf("filter pattern = %q, want none", md.filterPattern)
	}
}

func TestParseDcrawIdentify(t *testing.T) {
	md := parseIdentify("Camera: Nikon Z 7\nShutter: 1/500.0 sec\nFilter pattern: RG/GB\n")
	if md.camera != "Nikon Z 7" || md.meta.exposure != "1/500.0 s" || md.filterPattern != "RG/GB" {
		t.Errorf("got %+v", md)
	}
}

func TestParseUnprocessedRawInfo(t *testing.T) {
	out := `Processing file raw.CR3
Image size: 6984x4660
Raw size: 7128x4732
Margins: top=72, left=144
Unpacked....
Stored to file raw.CR3.pgm
`
	r, err := parseUnprocessedRawInfo(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := image.Rect(144, 72, 144+6984, 72+4660); r != want {
		t.Errorf("visible area = %v, want %v", r, want)
	}
	if _, err := parseUnprocessedRawInfo("Processing file x\n"); err == nil {
		t.Error("missing size and margins: no error")
	}
}

func TestCropGray16(t *testing.T) {
	g := image.NewGray16(image.Rect(0, 0, 5, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 5; x++ {
			binary.BigEndian.PutUint16(g.Pix[g.PixOffset(x, y):], uint16(100*y+x))
		}
	}
	c := cropGray16(g, image.Rect(1, 2, 4, 4))
	if c.Rect != image.Rect(0, 0, 3, 2) {
		t.Fatalf("crop bounds = %v", c.Rect)
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			if got, want := gray16(c, x, y), uint16(100*(y+2)+x+1); got != want {
				t.Errorf("crop(%d, %d) = %d, want %d", x, y, got, want)
			}
		}
	}
}
