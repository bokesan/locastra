# LoCAstra

LoCAstra measures how the sharpness of a camera lens changes across the
image and with the aperture. It analyzes raw photos of a slanted edge
using the ISO 12233 slanted-edge method and reports the MTF50, the spatial
frequency at which contrast drops to 50 %, along the edge.

[Requirements](#requirements) ·
[Usage](#usage) ·
[Example reports](#example-reports) ·
[Taking the test images](#taking-the-test-images)

The measurement works on the undemosaiced raw data, so the result does
not depend on a raw converter's demosaicing or sharpening. Each color
channel of the sensor's color filter array (R, G, B) is analyzed
separately. A white-balanced combination of all pixels (Y) is analyzed as
well. Comparing the channels shows chromatic aberrations. Comparing the
apertures of a lens shows focus shift when stopping down.

The name is a play on LoCA, longitudinal chromatic aberration, and the
moth of the same name. The executable is called `locastra`.

LoCAstra measures the **sagittal MTF only**. The edge runs horizontally
through the image center, i.e., along the image radius, so the measured
contrast is that of detail oriented radially (sagittal). The tangential
(meridional) MTF, which often differs considerably toward the image
edges, is not measured. This holds as long as the edge passes close to
the image center; an edge far above or below it is not radial, and the
measurement then mixes sagittal and tangential components.

Also, the whole approach relies on the assumption that the
lens has a completely flat (sagittal) field. That is **never** the case
for real lenses. Many lenses even exhibit a mustache-curved field, 
and in that case, the resulting plots may even have multiple peaks.
This is often visible in the plots when the aperture is stopped
further down, for example at f/11.

## Acknowledgements

I've used a previous version of this program written in Haskell since 2016.
Many sources were used when writing that original program:
Among others, the ISO 12233 standard, MTF articles on the Lensrentals blog,
Frans van den Bergh's blog posts about MTF mapper,
and the dpreview "Science and Technology" forum.

As far as I can tell, the original idea to plot many segments of one large edge
separately for each raw channel to visualize axial CA was mine.

This much more refined Go implementation was written using extensive help from Claude Code.

## Requirements

- [Go](https://go.dev/) 1.27 or later, to build the program (not needed
  with a prebuilt binary from the
  [releases page](https://github.com/bokesan/locastra/releases))
- A raw decoder, in `PATH`; preferably both:
  - the sample programs of [LibRaw](https://www.libraw.org/)
    (`unprocessed_raw` and `raw-identify`; in many Linux distributions a
    separate package, e.g. `LibRaw-samples` on Fedora), which support
    most current cameras, and
  - [dcraw](https://github.com/bokesan/dcraw), used for files that LibRaw
    cannot decode, or whose CFA pattern LibRaw cannot report (X-Trans).
- [ExifTool](https://exiftool.org/), in `PATH` (recommended), to read the
  camera, lens and exposure metadata. Without it, LoCAstra falls back to
  the metadata reported by the raw decoder, which lacks the lens name and
  image orientation.

**Note for macOS users:** the prebuilt binaries are not signed, so macOS
refuses to run a downloaded `locastra` at first. To allow it, remove the
quarantine attribute in the directory where you unpacked it:

```sh
xattr -d com.apple.quarantine locastra
```

## Building

```sh
go build
```

This produces the `locastra` executable in the current directory.

Alternatively, download a prebuilt binary for Linux, macOS or Windows
from the [releases page](https://github.com/bokesan/locastra/releases).

## Usage

```sh
locastra [options] images...
```

The images must be raw files that LibRaw or dcraw can decode (`.nef`,
`.cr2`, `.cr3`, `.arw`, `.raf`, `.dng`, ...) from a camera with a color filter array,
taken in landscape orientation. Each image should show one
near-horizontal edge (within ±25°).

Create HTML reports for a series of shots in the directory `reports`
(without `--output-dir`, in the current directory):

```sh
locastra --cameras cameras.json --output-dir reports *.NEF
```

The images are grouped by camera, lens and focal length, and one report
is written per group. Each report contains:

- a summary table with the peak MTF50 per channel and the axial CA for
  each f-number: the distance between the leftmost and the rightmost color
  channel peak, and the channels from left to right with dashes showing
  their relative distances (`R-G---B`),
- one graph per f-number showing the MTF50 of the Y, R, G and B channels
  across the image; the legend gives the offsets of the R, G and B peaks
  from the Y peak,
- one focus-shift graph per channel, showing the MTF50 of all f-numbers.
  With a tilted target, a focus shift moves the peak of the curve
  sideways; the legend gives the peak position for each f-number.

With `--compare lens`, one comparison report per camera is written
instead, comparing all lenses (and focal lengths) taken with it; with
`--compare camera`, one per lens and focal length, comparing all cameras
it was used on:

```sh
locastra --compare lens --apertures 2.8,4,5.6,8 --output-dir reports *.3FR
```

A comparison report contains:

- summary tables with the peak MTF50 Y of each lens or camera at its
  widest aperture and at every aperture that at least two of them share
  (the best value in bold),
- the peak MTF50 by aperture, for Y and each color channel, with one line
  per lens or camera,
- the axial CA by aperture: the distance between the leftmost and the
  rightmost color channel peak,
- one graph per shared aperture (and one for each lens wide open) with the
  MTF50 Y curves of all lenses or cameras; with `--align peak`, the curves
  are shifted so that their peaks are at 0, comparing the sharp zones
  independently of where each lens was focused,
- the focus shift: the Y peak positions at the widest and the smallest
  aperture.

Lenses on one camera are compared in cycles/pixel (and lp/mm, if the
pixel pitch is known). Cameras are compared in lp/mm, so the pixel pitch
of every camera must be known, from the camera configuration or the EXIF
data (`--pitch` cannot be used for this).

With `--single`, one report per image is written instead, named after the
image file (`_DSC2038.ARW` gives `_DSC2038.html`):

```sh
locastra --single --sfr-at -10,0,10 --output-dir reports _DSC2038.ARW
```

A single-image report contains:

- the graph of the MTF50 of the Y, R, G and B channels across the image,
  as in the per-lens reports, with the positions of the SFR graphs marked
  by numbered dotted lines,
- the SFR (MTF) curves of the Y, R, G and B channels at the edge segments
  nearest to the MTF50 peak of each channel, one graph per segment (a
  segment that is the peak of several channels is shown once), from 0 to
  1 cycle/pixel (`--sfr-max` selects another maximum between 0.5 and 2), with
  the Nyquist frequency marked by a dotted line,
- one more SFR graph for each X position given with `--sfr-at`, in the
  unit and from the origin of the graphs (`--x-unit`, `--x-origin`). With
  millimeters, the pixel pitch must be known, and each position must lie
  within the measured part of the edge.

Above 1 cycle/pixel, the SFR shows mainly noise: photosites that cover the
whole pixel area have an MTF of 0 at 1 cycle/pixel.

With `--csv`, a CSV file with the MTF data of all segments and channels
is written per group instead of the HTML report, named like the report
but with the extension `.csv`.

Each combination of camera, lens, focal length and f-number may occur
only once among the input images (except with `--single`), and every image
must yield a result.
Otherwise no output is written. `-v` additionally prints the MTF50 of
every edge segment of each image.

Existing report and CSV files are not lost: before an output file is
replaced, the previous version is renamed to the same name with `~`
appended (replacing an older backup). If the output did not change, the
file is left as it is.

### Example reports

Reports for a series of shots with the Hasselblad CFV 100C/907X:

- [NIKKOR-H.C 1:2.8 f=75mm](https://bokesan.github.io/locastra/examples/Hasselblad_CFV_100C_907X_NIKKOR-H.C_1_2.8_f_75mm.html)
  (`locastra <raw files...>`)
- [Lens comparison of five lenses](https://bokesan.github.io/locastra/examples/Hasselblad_CFV_100C_907X_lens_comparison.html)
  (`locastra --compare lens --full-stops <raw files...>`)

The HTML files are in [docs/examples](docs/examples).

### Options

#### General

| Option | Description |
|---|---|
| `-o DIR`, `--output-dir DIR` | Directory for the output files (default: the current directory) |
| `--jobs N` | Number of images analyzed in parallel (default: number of CPUs, at most 8). Each job holds a decoded image in memory, about 0.5 GB for a 100 MP sensor, while more than a few jobs hardly speed things up, because reading and decoding the raw files becomes the bottleneck |
| `-v`, `--verbose` | Also print the MTF50 of every edge segment |
| `-V`, `--version` | Show the program version and exit |
| `-h`, `--help` | Show a summary of all options and exit |

#### Report format

| Option | Description |
|---|---|
| `--csv` | Write CSV files with the MTF data of all segments and channels instead of HTML reports |
| `--compare lens\|camera` | Write comparison reports: of all lenses per camera, or of all cameras per lens and focal length |
| `--align none\|peak` | Comparison reports: shift the MTF50 curves so that their Y peaks are at 0 (default: `none`) |
| `--single` | Write one HTML report per image instead, with the MTF50 graph and SFR graphs at the peaks of the channels (see [Usage](#usage)) |
| `--sfr-max F` | Single-image reports: maximum frequency of the SFR graphs in cycles/pixel, 0.5 to 2 (default: 1) |
| `--sfr-at LIST` | Single-image reports: additional X positions for SFR graphs, e.g. `-10,0,10`, in the unit and from the origin given by `--x-unit` and `--x-origin` |

#### Image selection

| Option | Description |
|---|---|
| `--apertures LIST` | Include only these f-numbers, e.g. `2.8,5.6,8` |
| `--full-stops` | Include only the smallest and largest f-number of each lens and the full stops (1.4, 2, 2.8, 4, 5.6, 8, 11, ...) in between; useful for series taken in 1/3 stops |

#### Graph axes

| Option | Description |
|---|---|
| `--x-origin center\|left` | Origin of X positions (graphs and peak positions): the image center (default) or the left image edge |
| `--x-unit mm\|px` | Unit of X positions: millimeters on the sensor (default; falls back to pixels if the pixel pitch is unknown) or pixels |
| `--x-range sensor\|data` | X range of the graphs: the full sensor width (default) or only the range with data points. The range is the same for all graphs of a report and, unless `--x-origin left` is given, symmetric around the image center |

#### Target geometry

| Option | Description |
|---|---|
| `--distance DIST` | Distance from the sensor plane to the center of the target, in cm or with a unit (`136`, `136cm`, `1.36m`) |
| `--tilt DEG` | Tilt of the target around its vertical axis in degrees (0 would be parallel to the sensor): positive if the left end of the edge is closer to the camera, negative if the right end is |

The two options must be given together, see
[Actual axial CA and focus shift](#actual-axial-ca-and-focus-shift).

#### Camera and raw decoding

| Option | Description |
|---|---|
| `--cameras FILE` | Camera configuration file (default: see [Camera configuration](#camera-configuration)) |
| `--pitch UM` | Pixel pitch in micrometers; adds lp/mm values (default: from the camera configuration or the EXIF focal plane resolution) |
| `--cfa PATTERN` | CFA pattern, e.g. `RG/GB` (default: from the camera configuration or the raw decoder) |
| `--decoder auto\|libraw\|dcraw` | Raw decoder (default: `auto`, see [Raw decoding](#raw-decoding)) |

#### SFR analysis

Parameters of the slanted-edge analysis; the defaults rarely need changing.

| Option | Description |
|---|---|
| `--seg-len PX` | Length of the edge segments (default: 200) |
| `--step PX` | Distance between segment starts (default: 50). Smaller steps give denser, smoother-looking curves, but no additional precision: overlapping segments share most of their pixels |
| `--roi-half-h PX` | Half-height of the analyzed region across the edge (default: 32) |
| `--oversample N` | Oversampling factor of the edge spread function (default: 8) |
| `--trim F` | Fraction of the detected edge ignored at each end (default: 0.05) |
| `--max-angle DEG` | Maximum edge angle (default: 25) |

`locastra -h` shows all options.

### Actual axial CA and focus shift

By default, axial CA and focus shift are given as distances on the sensor,
which depend on the tilt of the target and on the magnification. If you
know the distance and the tilt angle of the target, pass them to get the
actual distances along the optical axis at the target, and the same in
percent of the target distance:

```sh
locastra --distance 136cm --tilt 10 *.NEF
```

This changes the axial CA values, the peak positions and offsets in the
graph legends, and the focus-shift table of comparison reports. Positions
are relative to the center of the target; positive values are farther from
the camera. The X axes of the graphs still show positions on the sensor.

With the target distance *D*, the focal length *f* and the tilt angle *θ*,
the object distance *u* and the image distance *v* follow from the thin lens
equation (*u* + *v* = *D*, 1/*u* + 1/*v* = 1/*f*). The position *x* on the
sensor, measured from the image center, then corresponds to the distance

*z* = *u* *x* tan *θ* / (*v* − *x* tan *θ*)

behind the center of the target. Some things to note:

- The distance is measured from the sensor plane (marked ⌀ on many
  cameras), like the distance scale of lenses, not from the front of the
  lens.
- The focal length is the one in the metadata. Many lenses, especially
  those with internal focusing, have a shorter focal length at close
  distances, and the thin lens is an approximation, so expect errors of
  several percent of the values.
- An error of the tilt angle changes the results almost in proportion: 1°
  at 10° tilt is 10 %.
- All images of an invocation must have been taken with the same distance
  and tilt, and the pixel pitch must be known.
- The options cannot be combined with `--csv`.

### Camera configuration

The camera configuration file supplies the color filter array pattern
and the pixel pitch per camera model. The pixel pitch is needed to report
the resolution in line pairs per millimeter (lp/mm) and to scale the
graphs' X axis in millimeters. Without an entry, the CFA pattern reported
by the raw decoder is used, and the pixel pitch is derived from the EXIF focal plane
resolution if the camera records it (Nikon cameras, for example, do not).
If the pitch is unknown, results are given in cycles per pixel and the X
axis in pixels.

```json
[
    {
        "make": "NIKON",
        "models": ["D850", "Z 7", "Z 7_2", "Z 8", "Z 9"],
        "pixelPitch": 4.34,
        "cfaPattern": "RG/GB"
    }
]
```

Unless `--cameras` is given, LoCAstra uses the first `cameras.json` found
in:

1. the current directory,
2. `$XDG_CONFIG_HOME/locastra/` or, if that variable is not set,
   `~/.config/locastra/` (Linux and macOS),
3. the platform's configuration directory: `%APPDATA%\locastra\` on
   Windows, `~/Library/Application Support/locastra/` on macOS.

`make` and `models` are matched case-insensitively against the camera
name reported by the raw decoder (e.g. "Nikon Z 7") or, if that does not
match, by ExifTool. `pixelPitch` is in
micrometers. `cfaPattern` lists the rows of the pattern, separated by
`/`; X-Trans patterns (6×6) are supported as well. See
`resources/cameras.json` for more examples.

### Raw decoding

LibRaw's `unprocessed_raw` is tried first, dcraw (`dcraw -c -4 -D -t 0`)
second. Both extract the undemosaiced sensor data without any scaling;
where both support a file, the pixel values are identical, but the crop
of the visible image area may differ by a few pixels. dcraw is used if
LibRaw cannot decode the file, or if it cannot report the file's CFA
pattern (X-Trans) and none is given with `--cfa` or in the camera
configuration. The other order would not work: for some formats it does
not support, dcraw does not fail but returns an all-zero or garbled image.

`--decoder libraw` or `--decoder dcraw` uses only one of them. CFA
patterns in the camera configuration and given with `--cfa` refer to the
decoder's crop; this matters only for X-Trans sensors, whose 6×6 pattern
may be shifted if the two decoders crop differently.

## Taking the test images

1. **Target.** Use a target with a single straight edge. The best target
   is a backlit knife edge, but a printed target works too.

   For a printed target, use smooth paper, such as satin or glossy photo
   paper, and light it evenly from the front. The texture of matte or
   fibrous paper is resolved by sharp lenses and adds noise to every
   measurement, so the MTF curves become jagged; light from the side makes
   this worse because it emphasizes the texture. Increasing the distance
   to the target helps, too: the texture then becomes finer than a pixel.
   With images of a textured target, `--roi-half-h 16` and `--seg-len 400`
   reduce the noise. The narrower ROI overestimates the MTF50 of very
   blurry edges (below about 0.05 cycles/pixel); the longer segments
   lower the peaks of strongly curved MTF curves a little.
2. **Edge orientation.** Mount the target so that the edge runs roughly
   horizontally, slanted by about 5°. Anything from 2° to 15° works.
3. **Target tilt.** Tilt the target around its vertical axis so that one
   end of the edge (usually the left one) is closer to the camera than the
   other. This is essential: the position of the sharpest part of the edge
   then shows where the lens focuses, which is what the focus-shift and
   axial CA (LoCA) results are based on.

   How much to tilt depends on the lens. For lenses with little LoCA and
   focus shift, a small tilt is enough and spreads the sharpness peak over
   a larger part of the image. Lenses with more LoCA or focus shift need a
   larger tilt, so that the peaks do not wander outside the image area. If
   a curve's peak lies at the end of the measured part of the edge, the
   tilt was too small.

   If you measure the tilt angle and the distance from the sensor plane to
   the center of the target, LoCAstra can report the
   [actual axial CA and focus shift](#actual-axial-ca-and-focus-shift).
4. **Camera support.** Use a tripod or an optical bench, and take all
   images in landscape orientation.
5. **Alignment.** Align the camera so that the edge runs through the
   center of the image.
6. **Focus.** Set the camera or lens to manual focus and focus on the
   center of the target. With a backlit target, light the camera side of
   the target with a flashlight while focusing; that makes focusing much
   easier.

   If your camera allows stopped-down focusing, it is often best to focus
   one or two stops below the maximum aperture. With good lenses, focusing
   wide open is fine, but older lenses in particular often benefit from
   stopping down for focusing.
7. **Camera settings.** Set the camera to record raw images at base ISO,
   in aperture-priority mode without exposure compensation. The camera's
   metering then leaves the bright side of the edge unclipped in the raw
   data, without further adjustment. Use a remote release, a shutter delay
   or the self-timer to prevent vibrations.
8. **Shooting.** Take a single shot at each aperture (full, half or third
   stops, as you like) without changing the focus. When comparing lenses,
   do not move the camera when changing lenses.
9. **Analysis.** Pass all images of the session to a single `locastra`
   invocation, e.g. `locastra --output-dir reports *.NEF`, and look at the
   reports.
