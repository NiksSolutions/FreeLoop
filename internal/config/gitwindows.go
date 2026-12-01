package config

// Git for Windows, which every command runs through on Windows (OQ-043): without it
// no agent can run one. On a Windows that has none, the app offers to install it on
// the user's click: the official installer from GitHub, pinned by version, size and
// checksum, run silently for the user's account only, into the folder the app looks
// in for Git Bash. It is then the user's own Git, which Git's own updater keeps up
// to date. A file cannot name another build.

// GitInstallerBuild is one architecture's pinned installer.
type GitInstallerBuild struct {
	URL    string
	SHA256 string
	Size   int64
}

// GitForWindows is the Git for Windows the app can install.
type GitForWindows struct {
	Version string
	// Builds are the installers by AssetKey; only Windows has any.
	Builds map[string]GitInstallerBuild
}

// BuiltinGitForWindows is the pinned Git for Windows: 2.56.1(2), with the SHA-256
// GitHub records for each installer of the release v2.56.1.windows.2 (published
// 2026-11-30), the same as the checksums in its release notes (DEVELOPING.md,
// "Moving the pinned Git for Windows").
func BuiltinGitForWindows() GitForWindows {
	const version = "2.56.1.2"
	const dist = "https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/"
	return GitForWindows{
		Version: version,
		Builds: map[string]GitInstallerBuild{
			"windows/amd64": {URL: dist + "Git-" + version + "-64-bit.exe", SHA256: "4666c08263a3d9e2b2631cc27a4b4b4fac67ce9815470b8fe10219dc09bd8b1f", Size: 75244576},
			"windows/arm64": {URL: dist + "Git-" + version + "-arm64.exe", SHA256: "5ff5bb442ad5cfead030b4a3e490dc7e7d74b83f3a6b1ed85c8e66529c36cbff", Size: 72881112},
		},
	}
}
