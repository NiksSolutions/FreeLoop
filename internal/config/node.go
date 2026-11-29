package config

// Node.js for the agents (HRN-022). Most agent presets start their agent with npx,
// which needs a Node.js new enough for the agent's package. When the login PATH has
// none, or one too old, the app downloads the official build from nodejs.org on the
// user's click, pinned by version, size and checksum, into its own caches, and starts
// those agents with it. Nothing goes on the PATH another program sees. A file cannot
// name another build.

// NodeBuild is one platform's archive of the pinned Node.js.
type NodeBuild struct {
	URL    string
	SHA256 string
	Size   int64
	// Folder is the archive's top folder, which holds the whole build.
	Folder string
}

// NodeRuntime is the Node.js the app can download.
type NodeRuntime struct {
	Version string
	// Builds are the archives by AssetKey; a system without one gets no offer.
	Builds map[string]NodeBuild
}

// BuiltinNode is the pinned Node.js: 26.13.1, the active LTS ("Lithium") and a
// security release, with the SHA-256 from nodejs.org's SHASUMS256.txt for
// v26.13.1, whose signature was checked against the Node.js release keys
// (DEVELOPING.md, "Moving the pinned Node.js"). A Mac on Intel has no build: the
// app runs on Apple silicon (OQ-021).
func BuiltinNode() NodeRuntime {
	const version = "26.13.1"
	const dist = "https://nodejs.org/dist/v" + version + "/"
	build := func(platform, ext, sha string, size int64) NodeBuild {
		folder := "node-v" + version + "-" + platform
		return NodeBuild{URL: dist + folder + ext, SHA256: sha, Size: size, Folder: folder}
	}
	return NodeRuntime{
		Version: version,
		Builds: map[string]NodeBuild{
			"darwin/arm64":  build("darwin-arm64", ".tar.gz", "aec2514ea1ceb2ba52455e9ec65986f6749a06dd759e5db2a72e6889668c9735", 58340590),
			"linux/amd64":   build("linux-x64", ".tar.gz", "518674de2b621728a5e4486f5fb3b7d2900bb3cc4aa97969edaa463db99f9778", 62904977),
			"linux/arm64":   build("linux-arm64", ".tar.gz", "80a330b35415382878df18d41afbd106ea89bfb3be0087d6608e289a14c5cc7d", 62600078),
			"windows/amd64": build("win-x64", ".zip", "e2edda75bfb089654705cf65a13b58933bfd5f57148e8ebda916f58a2474f1f7", 41166246),
			"windows/arm64": build("win-arm64", ".zip", "181ebe431b90787113a9e4fc80d38ce86d37888a353a0386de44d2872e48cb97", 37036542),
		},
	}
}

// NodeMajor is the major version of the pinned Node.js.
func (n NodeRuntime) NodeMajor() int {
	major := 0
	for _, c := range n.Version {
		if c < '0' || c > '9' {
			break
		}
		major = major*10 + int(c-'0')
	}
	return major
}
