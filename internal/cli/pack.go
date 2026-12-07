package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func jsonBytes(v any) ([]byte, error) { return json.Marshal(v) }

// pack builds a tar.gz of a file (under its base name) or a directory,
// skipping .git/ and .DS_Store. Only regular files are included.
func pack(src string) ([]byte, error) {
	st, err := os.Stat(src)
	if err != nil {
		return nil, usageErr("cannot read %s: %s", src, err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name, file string, size int64) error {
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: size, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		return err
	}
	count := 0
	if !st.IsDir() {
		if err := add(filepath.Base(src), src, st.Size()); err != nil {
			return nil, err
		}
		count++
	} else {
		err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() == ".DS_Store" || !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			count++
			return add(filepath.ToSlash(rel), p, info.Size())
		})
		if err != nil {
			return nil, err
		}
	}
	if count == 0 {
		return nil, usageErr("nothing to publish in %s", src)
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// extract unpacks a tar.gz into out and returns the file paths. Names that
// are absolute or climb out of out are rejected.
func extract(archive []byte, out string) ([]string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, &cliErr{1, "internal", "server sent a bad archive"}
	}
	tr := tar.NewReader(gz)
	files := []string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, &cliErr{1, "internal", "server sent a bad archive"}
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(h.Name)
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(h.Name, `\`) {
			return nil, &cliErr{1, "internal", "archive has an unsafe path: " + h.Name}
		}
		target := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
		files = append(files, name)
	}
	return files, nil
}
