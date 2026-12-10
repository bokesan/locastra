package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	var plain, colored strings.Builder
	writeVersion(&plain, false)
	writeVersion(&colored, true)

	p := plain.String()
	if strings.Contains(p, "\x1b") {
		t.Errorf("plain output contains escape sequences:\n%q", p)
	}
	for _, out := range []string{p, colored.String()} {
		if first, _, _ := strings.Cut(out, "\n"); first != "locastra "+version {
			t.Errorf("first line is %q, want %q", first, "locastra "+version)
		}
	}
	for _, code := range []string{"91", "92", "94"} {
		if !strings.Contains(colored.String(), "\x1b["+code+"m") {
			t.Errorf("colored output lacks color %s", code)
		}
	}
	stripped := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(colored.String(), "")
	if stripped != p {
		t.Errorf("colored output without escapes differs from plain:\n%s\n---\n%s", stripped, p)
	}
}

func TestBanner(t *testing.T) {
	var plain, colored strings.Builder
	writeBanner(&plain, false)
	writeBanner(&colored, true)

	p := plain.String()
	if strings.Contains(p, "\x1b") {
		t.Errorf("plain banner contains escape sequences:\n%q", p)
	}
	for _, want := range []string{"LoCAstra", "version " + version} {
		if !strings.Contains(p, want) {
			t.Errorf("banner lacks %q:\n%s", want, p)
		}
	}
	stripped := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(colored.String(), "")
	if stripped != p {
		t.Errorf("colored banner without escapes differs from plain:\n%s\n---\n%s", stripped, p)
	}
}
