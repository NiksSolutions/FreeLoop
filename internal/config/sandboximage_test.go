package config

import (
	"regexp"
	"strings"
	"testing"
)

// ENV-012: a sandbox's container has the Node.js the app downloads for agents elsewhere, so
// the two pins move together, and it is one image and no other.
func TestSandboxImage(t *testing.T) {
	if !strings.HasPrefix(SandboxImage, "node:"+BuiltinNode().Version+"-") {
		t.Errorf("%s is not of Node.js %s (DEVELOPING.md, \"Moving the pinned Node.js\")", SandboxImage, BuiltinNode().Version)
	}
	if !regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(SandboxImage) {
		t.Errorf("%s names no digest", SandboxImage)
	}
}

// A project gets the image its files at the top ask for, and names none itself.
func TestImageFor(t *testing.T) {
	for files, want := range map[string]string{
		"README.md go.mod":        "golang:1",
		"Cargo.toml":              "rust:1",
		"build.gradle.kts src":    "gradle:9",
		"Shop.sln Shop":           "mcr.microsoft.com/dotnet/sdk:10.0",
		"Package.swift":           "swift:latest",
		"package.json composer":   "",
		"go.mod.bak my.go.mod":    "",
		"":                        "",
		"package.json go.mod web": "golang:1",
	} {
		if got, ok := ImageFor(strings.Fields(files)); got.Image != want || ok != (want != "") {
			t.Errorf("%q: %q, want %q", files, got.Image, want)
		}
	}
	for _, i := range ProjectImages {
		if !sandboxImage.MatchString(i.Image) || i.Tools == "" {
			t.Errorf("%+v", i)
		}
	}
}
