package environment

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// A program the app downloads as a whole folder, Node.js for the agents (HRN-022):
// unpacked from its archive on disk, never held in memory, and kept only whole.

// What UnpackTree writes at most: Node.js is about 200 MB in some 6,000 files.
const (
	maxTreeBytes = 1 << 30
	maxTreeFiles = 50000
)

// UnpackTree makes dir hold what the archive at archive holds under its top folder
// top, or all of it when top is empty, whole or not at all: a .tar.gz or .tar.bz2,
// or a .zip as Windows builds come. Every name stays inside dir, and a symbolic link
// may only point at a name inside it; an archive with anything else is refused.
func UnpackTree(dir, archive, top string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	tmp := dir + ".tmp"
	os.RemoveAll(tmp)
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	head := make([]byte, 4)
	f, err := os.Open(archive)
	if err == nil {
		_, err = io.ReadFull(f, head)
		f.Close()
	}
	if err == nil {
		t := &tree{root: tmp, top: top}
		if bytes.Equal(head, []byte("PK\x03\x04")) {
			err = t.unzip(archive)
		} else {
			err = t.untar(archive)
		}
	}
	if err == nil {
		err = linksStayIn(tmp)
	}
	if err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("environment: unpack %s: %w", filepath.Base(archive), err)
	}
	os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}

// InstallBinary makes dir hold only the program at file, under name, executable:
// an agent published as a bare program rather than an archive (HRN-015).
func InstallBinary(dir, file, name string) error {
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return fmt.Errorf("environment: %q is not a plain name", name)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	tmp := dir + ".tmp"
	os.RemoveAll(tmp)
	err := os.Mkdir(tmp, 0o700)
	if err == nil {
		var in *os.File
		if in, err = os.Open(file); err == nil {
			err = (&tree{root: tmp}).file(name, in, fileSize(in), true)
			in.Close()
		}
	}
	if err == nil {
		os.RemoveAll(dir)
		err = os.Rename(tmp, dir)
	}
	if err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}

// MarkExecutable lets the user run the program at path, as an archive made on
// Windows does not say to.
func MarkExecutable(path string) error {
	fi, err := os.Stat(path)
	if err == nil {
		err = os.Chmod(path, fi.Mode().Perm()|0o700)
	}
	if err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}

func fileSize(f *os.File) int64 {
	if fi, err := f.Stat(); err == nil {
		return fi.Size()
	}
	return -1
}

// RemoveFile deletes a file the app made for itself, such as a finished download.
func RemoveFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("environment: %w", err)
	}
	return nil
}

// linksStayIn refuses a tree with a link that leads outside it once all of it is
// there. Each link was checked by its own name, but one through another ("a" to
// "b/..", with "b" a link to ".") leads elsewhere than its name says.
func linksStayIn(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if real, err := filepath.EvalSymlinks(p); err == nil && !Within(real, root) {
				return fmt.Errorf("%s links outside its folder", filepath.Base(p))
			}
		}
		return nil
	})
}

// tree writes an archive's entries under root.
type tree struct {
	root, top    string
	files, bytes int64
}

// place maps an entry's name to its name inside the tree, "" for the top folder
// itself, and refuses one outside it.
func (t *tree) place(name string) (string, error) {
	name = strings.TrimPrefix(strings.ReplaceAll(name, `\`, "/"), "./")
	rel, ok := strings.CutPrefix(name, t.top+"/")
	if t.top == "" {
		rel, ok = name, true
	}
	if !ok {
		if strings.TrimSuffix(name, "/") == t.top {
			return "", nil
		}
		return "", fmt.Errorf("%q is outside %s", name, t.top)
	}
	rel = strings.TrimSuffix(rel, "/")
	if rel == "" {
		return "", nil
	}
	if path.IsAbs(rel) || strings.Contains(rel, ":") || path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%q is not a plain name", name)
	}
	return rel, nil
}

func (t *tree) counted(n int64) error {
	t.files++
	t.bytes += n
	if t.files > maxTreeFiles || t.bytes > maxTreeBytes {
		return errors.New("it is larger than expected")
	}
	return nil
}

// guard refuses to write inside folder d when the deepest part of it that exists
// leads outside the tree, through a link the archive made.
func (t *tree) guard(d string) error {
	for {
		if _, err := os.Lstat(d); err == nil {
			break
		}
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	if !Within(d, t.root) {
		return fmt.Errorf("%s leads outside its folder", d)
	}
	return nil
}

func (t *tree) dir(rel string) error {
	p := filepath.Join(t.root, filepath.FromSlash(rel))
	if err := t.guard(p); err != nil {
		return err
	}
	return os.MkdirAll(p, 0o700)
}

func (t *tree) file(rel string, r io.Reader, size int64, exec bool) error {
	if err := t.counted(size); err != nil {
		return err
	}
	p := filepath.Join(t.root, filepath.FromSlash(rel))
	if err := t.guard(filepath.Dir(p)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if exec {
		mode = 0o700
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = fmt.Errorf("%s is not the size its archive says", rel)
	}
	return err
}

// link makes rel a symbolic link to target, which must name something inside the
// tree, relative to rel's folder.
func (t *tree) link(rel, target string) error {
	if err := t.counted(0); err != nil {
		return err
	}
	to := path.Join(path.Dir(rel), target)
	if target == "" || path.IsAbs(target) || strings.Contains(target, `\`) || to == ".." || strings.HasPrefix(to, "../") {
		return fmt.Errorf("%s links outside its folder", rel)
	}
	p := filepath.Join(t.root, filepath.FromSlash(rel))
	if err := t.guard(filepath.Dir(p)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.Symlink(target, p)
}

func (t *tree) untar(archive string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	// gzip's or bzip2's, by how the file starts.
	br := bufio.NewReader(f)
	var r io.Reader
	if head, _ := br.Peek(3); bytes.Equal(head, []byte("BZh")) {
		r = bzip2.NewReader(br)
	} else if r, err = gzip.NewReader(br); err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := t.place(h.Name)
		if err != nil {
			return err
		}
		if rel == "" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = t.dir(rel)
		case tar.TypeReg:
			err = t.file(rel, tr, h.Size, h.Mode&0o111 != 0)
		case tar.TypeSymlink:
			err = t.link(rel, h.Linkname)
		default:
			err = fmt.Errorf("%s is neither a file, a folder nor a link", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func (t *tree) unzip(archive string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		rel, err := t.place(f.Name)
		if err != nil {
			return err
		}
		if rel == "" {
			continue
		}
		switch mode := f.Mode(); {
		case mode.IsDir():
			err = t.dir(rel)
		case mode.IsRegular():
			if f.UncompressedSize64 > maxTreeBytes {
				return errors.New("it is larger than expected")
			}
			var rc io.ReadCloser
			if rc, err = f.Open(); err == nil {
				err = t.file(rel, rc, int64(f.UncompressedSize64), mode&0o111 != 0)
				rc.Close()
			}
		default:
			err = fmt.Errorf("%s is neither a file nor a folder", f.Name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
