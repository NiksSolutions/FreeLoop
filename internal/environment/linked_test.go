package environment

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// linkedTree is boxTree in which a file whose name ends in " =" has another name in a store
// beside the projects, as a package manager gives it one.
func linkedTree(t *testing.T, names ...string) string {
	t.Helper()
	var linked []string
	for i, n := range names {
		if p, is := strings.CutSuffix(n, " ="); is {
			names[i], linked = p, append(linked, p)
		}
	}
	base := boxTree(t, append(names, "store/")...)
	for i, p := range linked {
		if err := os.Link(filepath.Join(base, filepath.FromSlash(p)), filepath.Join(base, "store", fmt.Sprint(i))); err != nil {
			t.Skip("no hard links here: ", err)
		}
	}
	return base
}

// linkedIn is what FindLinked found below base: each folder with its packages, * for all of it,
// and the caches in it after a bar.
func linkedIn(t *testing.T, base string, c Confinement) []string {
	t.Helper()
	found, all := c.FindLinked()
	if !all {
		t.Error("it did not get to every folder")
	}
	var out []string
	for _, l := range found {
		in := func(ps []string) string {
			var names []string
			for _, p := range ps {
				rel, _ := filepath.Rel(l.In, p)
				names = append(names, filepath.ToSlash(rel))
			}
			return strings.Join(names, " ")
		}
		folder, _ := filepath.Rel(base, l.In)
		line := filepath.ToSlash(folder) + ": " + in(l.ReadOnly)
		if l.Whole {
			line = filepath.ToSlash(folder) + ": *"
		}
		if len(l.Caches) > 0 {
			line += " | " + in(l.Caches)
		}
		out = append(out, line)
	}
	return out
}

// ENV-009: a package whose files are hard links into a store that all projects share is found in
// each kind of folder that package managers fill, and nothing beside it is taken for one.
func TestFindLinked(t *testing.T) {
	base := linkedTree(t,
		// pnpm has all packages in one folder, and leads to them from the others.
		"p/node_modules/.modules.yaml", "p/node_modules/.pnpm/lock.yaml", "p/node_modules/.pnpm/a@1/node_modules/a/package.json =",
		"p/node_modules/.pnpm/@s+b@1/node_modules/@s/b/index.js =",
		// Bun has them side by side. It copied one, which has a package of its own.
		"p/web/node_modules/left/package.json =", "p/web/node_modules/left/index.js =", "p/web/node_modules/@s/right/lib/index.js =", "p/web/node_modules/@s/copied/index.js",
		"p/web/node_modules/built/package.json", "p/web/node_modules/built/node_modules/deep/package.json =",
		"p/web/node_modules/.vite/deps/a.js", "p/web/node_modules/.cache/a =", "p/web/node_modules/.bin/left",
		// uv has single files among them, and programs beside them.
		"p/.venv/bin/activate", "p/.venv/bin/ruff =", "p/.venv/lib/python3.13/site-packages/six.py =", "p/.venv/lib/python3.13/site-packages/mine/__init__.py",
		"p/.venv/lib/python3.13/site-packages/six-1.dist-info/INSTALLER", "p/.venv/lib/python3.13/site-packages/six-1.dist-info/METADATA =",
		// npm copies, and what nobody installed is not looked at.
		"p/api/node_modules/left/package.json", "p/dist/app.js =", "p/.git/node_modules/a/package.json =", "q/node_modules/a/package.json =",
	)
	want := []string{
		"p/.venv: bin/ruff", "p/.venv/lib/python3.13/site-packages: six-1.dist-info six.py", "p/node_modules: .pnpm",
		"p/web/node_modules: @s/right built/node_modules/deep left",
	}
	project := filepath.Join(base, "p")
	if got := linkedIn(t, base, Confinement{Write: []string{project, filepath.Join(project, "web")}}); !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The session's own folder is no package, whatever the one around it is called.
	base = linkedTree(t, "q/vendor/app/main.go =", "q/vendor/app/node_modules/a/package.json =")
	project = filepath.Join(base, "q", "vendor", "app")
	want = []string{"q/vendor/app/node_modules: a"}
	if got := linkedIn(t, base, Confinement{Write: []string{project, filepath.Join(base, "q")}}); !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

// Where more packages are linked than a sandbox is to mount, the folder with the most of them is
// read-only as a whole, and the caches in it can still be written. No tool can make its own in
// there then, so the usual ones are made for them: Vite builds nothing without its .vite-temp.
func TestManyLinkedPackagesAreOneFolder(t *testing.T) {
	names := []string{"p/node_modules/.bin/a", "p/node_modules/.mine/a", "p/node_modules/.vite/a", "p/web/node_modules/a/package.json =", "p/web/node_modules/b/package.json =", "p/web/node_modules/.vite/a"}
	for i := range mostLinked - 1 {
		names = append(names, fmt.Sprintf("p/node_modules/m%d/package.json =", i))
	}
	base := linkedTree(t, names...)
	c := Confinement{Write: []string{filepath.Join(base, "p")}}
	want := []string{"p/node_modules: * | .mine .vite .cache .vite-temp .vitest-cache .tmp .astro .nitro", "p/web/node_modules: a b"}
	if got := linkedIn(t, base, c); !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
	for _, name := range usualCaches {
		if fi, err := os.Lstat(filepath.Join(base, "p", "node_modules", name)); err != nil || !fi.IsDir() {
			t.Errorf("%s is no folder: %v", name, err)
		}
		// Where packages are read-only one by one, tools make their own.
		if name != ".vite" && Exists(filepath.Join(base, "p", "web", "node_modules", name)) {
			t.Errorf("%s was made in a folder that tools can write in", name)
		}
	}
	// They are there the next time, and found with the others.
	want[0] = "p/node_modules: * | .astro .cache .mine .nitro .tmp .vite .vite-temp .vitest-cache"
	if got := linkedIn(t, base, c); !slices.Equal(got, want) {
		t.Errorf("the next time it found %q, want %q", got, want)
	}
}

// In a sandbox pnpm makes a store in the project, which no other has: what it installs there
// stays to be written. One package from elsewhere, and it is read-only.
func TestLinkedIntoTheProjectsOwnStore(t *testing.T) {
	base := linkedTree(t, "p/.pnpm-store/v10/files/aa/bb", "p/node_modules/.pnpm/a@1/node_modules/a/", "p/node_modules/.pnpm/b@1/node_modules/b/")
	file := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	link := func(from, to string) {
		t.Helper()
		if err := os.Link(file(from), file(to)); err != nil {
			t.Skip("no hard links here: ", err)
		}
	}
	c := Confinement{Write: []string{file("p")}}
	link("p/.pnpm-store/v10/files/aa/bb", "p/node_modules/.pnpm/a@1/node_modules/a/package.json")
	if got := linkedIn(t, base, c); len(got) != 0 {
		t.Errorf("packages from the project's own store are read-only: %q", got)
	}
	put(t, base, map[string]string{"store/b": "{}"})
	link("store/b", "p/node_modules/.pnpm/b@1/node_modules/b/package.json")
	if got, want := linkedIn(t, base, c), []string{"p/node_modules: .pnpm"}; !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

// The app's own file tools are in no sandbox. One that writes such a file gives the project one of
// its own, and the store keeps what every other project has. Hard links that are nobody's
// installed packages are the user's, and stay what they are.
func TestWritingALinkedPackagesFile(t *testing.T) {
	base := linkedTree(t, "p/node_modules/a/cli.js =", "p/data/b.js =")
	file := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	if err := os.Chmod(file("store/0"), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := NewLocal(LocalOptions{Root: file("p"), Guard: denyGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{"node_modules/a/cli.js": "p/node_modules/a/cli.js", "data/b.js": "mine"} {
		if err := l.FS().WriteFile(p, []byte("mine")); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(file("p/" + p)); err != nil || string(b) != "mine" {
			t.Errorf("%s is %q, %v", p, b, err)
		}
		stored := map[string]string{"node_modules/a/cli.js": "store/0", "data/b.js": "store/1"}[p]
		if b, err := os.ReadFile(file(stored)); err != nil || string(b) != want {
			t.Errorf("%s was written, and the store has %q, want %q: %v", p, b, want, err)
		}
	}
	// It is as it was but for what it says, and nothing else was left beside it.
	if fi, err := os.Stat(file("p/node_modules/a/cli.js")); err != nil {
		t.Error(err)
	} else if runtime.GOOS != "windows" && fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("the program cannot be run any more: %s", fi.Mode())
	}
	if in, err := os.ReadDir(file("p/node_modules/a")); err != nil || len(in) != 1 {
		t.Errorf("beside it are %v, %v", in, err)
	}
}

// The folders above a linked package keep their place up to the folder the sandbox writes, but
// for those in one that is read-only, where nothing can be moved.
func TestAboveLinked(t *testing.T) {
	at := func(p string) string { return filepath.Join(Canonical(os.TempDir()), "home", filepath.FromSlash(p)) }
	c := Confinement{Write: []string{at("p")}, Linked: []LinkedPackages{
		{In: at("p/web/node_modules"), ReadOnly: []string{at("p/web/node_modules/@s/a"), at("p/web/node_modules/@s/b")}},
		{In: at("p/.venv"), Whole: true, ReadOnly: []string{at("p/.venv")}},
		{In: at("p/.venv/lib/site-packages"), ReadOnly: []string{at("p/.venv/lib/site-packages/c")}},
	}}
	if got, want := c.AboveLinked(), []string{at("p/web/node_modules/@s"), at("p/web/node_modules"), at("p/web")}; !slices.Equal(got, want) {
		t.Errorf("kept in place: %q, want %q", got, want)
	}
}
