package main

import (
	"io"
	"os"
	"strings"
)

// mothLines is the program's logo, a LoCAstra moth. Each line is split
// into left wing, body and right wing, which are drawn in red, green and
// blue, like the color channels the program analyzes.
var mothLines = [][3]string{
	{"", `     \  ^  /`, ""},
	{`  .--'`, `\ # /`, `'--.`},
	{` / :~' `, `\V/`, ` '~: \`},
	{`'.,.,' `, `/#\`, ` '.,.,'`},
	{`      `, `'-V-'`, ""},
}

// writeVersion writes the version line followed by the logo. The first
// line is always "locastra x.y.z", so other programs can parse it. With
// color, the wings and body are colored with ANSI escape sequences.
func writeVersion(w io.Writer, color bool) {
	io.WriteString(w, "locastra "+version+"\n\n"+moth(color, nil))
}

// writeBanner writes the logo with the program name and version to its
// right, shown above the usage text when locastra is run without
// arguments.
func writeBanner(w io.Writer, color bool) {
	io.WriteString(w, moth(color, []string{"", "LoCAstra", "version " + version})+"\n")
}

// moth returns the logo, colored with ANSI escape sequences if color is
// set. Each line of text, if not empty, is written to the right of the
// corresponding line of the logo.
func moth(color bool, text []string) string {
	width := 0
	for _, l := range mothLines {
		width = max(width, len(l[0]+l[1]+l[2]))
	}
	var b strings.Builder
	paint := func(code, s string) {
		if color && strings.TrimSpace(s) != "" {
			b.WriteString("\x1b[" + code + "m" + s + "\x1b[0m")
		} else {
			b.WriteString(s)
		}
	}
	for i, l := range mothLines {
		paint("91", l[0])
		paint("92", l[1])
		paint("94", l[2])
		if i < len(text) && text[i] != "" {
			b.WriteString(strings.Repeat(" ", width-len(l[0]+l[1]+l[2])+3) + text[i])
		}
		b.WriteString("\n")
	}
	return b.String()
}

// useColor reports whether output to f should be colored: only on a
// terminal, and not when the NO_COLOR environment variable is set.
func useColor(f *os.File) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
