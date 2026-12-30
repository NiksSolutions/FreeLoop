package config

import (
	"path"
	"slices"
)

// SandboxImage is what the app builds its sandboxes' containers on (ENV-012): the official
// Node.js image, as most agents are npm packages, with the Node.js the app downloads for them
// elsewhere (BuiltinNode), on Debian. The digest is that of its index, which has the image
// for each kind of processor (DEVELOPING.md, "Moving the pinned Node.js").
const SandboxImage = "node:26.13.1-trixie@sha256:f8e5d4bb28fa55c74f1345166a082a10b7c68f22304350c1ce0d18358ae94996"

// ProjectImage is an official image with the tools of one kind of project, on Debian or
// Ubuntu, for a sandbox's container.
type ProjectImage struct {
	// Tools names what it has, and Files what a project that needs it has at its top, each a
	// name or a pattern as path.Match takes it.
	Tools string
	Files []string
	Image string
}

// ProjectImages are the images a sandbox is made from when its environment names none: the
// first one whose files a project has, and SandboxImage for any other. A project chooses
// among these and names no image itself. Each gets the app's Node.js too, and the tools
// SandboxImage has that are Debian packages.
var ProjectImages = []ProjectImage{
	{"Go", []string{"go.mod", "go.work"}, "golang:1"},
	{"Rust", []string{"Cargo.toml"}, "rust:1"},
	{"Java (Maven)", []string{"pom.xml"}, "maven:3"},
	{"Java (Gradle)", []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"}, "gradle:9"},
	{".NET", []string{"*.sln", "*.slnx", "*.csproj", "*.fsproj"}, "mcr.microsoft.com/dotnet/sdk:10.0"},
	{"Ruby", []string{"Gemfile"}, "ruby:3"},
	{"PHP", []string{"composer.json"}, "php:8"},
	{"Elixir", []string{"mix.exs"}, "elixir:latest"},
	{"Swift", []string{"Package.swift"}, "swift:latest"},
}

// ImageFor is the image for a project with files at its top.
func ImageFor(files []string) (ProjectImage, bool) {
	for _, i := range ProjectImages {
		for _, pattern := range i.Files {
			if slices.ContainsFunc(files, func(f string) bool { ok, _ := path.Match(pattern, f); return ok }) {
				return i, true
			}
		}
	}
	return ProjectImage{}, false
}
