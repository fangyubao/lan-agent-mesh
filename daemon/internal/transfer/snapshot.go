package transfer

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Snapshot struct {
	Path     string
	Kind     string
	FileName string
	SHA256   string
	Size     int64
}

func CreateSnapshot(sourcePath, snapshotPath string) (Snapshot, error) {
	info, err := os.Lstat(sourcePath)
	if err != nil {
		return Snapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return Snapshot{}, ErrUnsafePath
	}
	if err := os.MkdirAll(filepath.Dir(snapshotPath), 0700); err != nil {
		return Snapshot{}, err
	}
	out, err := os.OpenFile(snapshotPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return Snapshot{}, err
	}
	h := sha256.New()
	writer := io.MultiWriter(out, h)
	kind := "file"
	fileName := info.Name()
	if info.IsDir() {
		kind = "directory"
		fileName = info.Name()
		gz := gzip.NewWriter(writer)
		tarWriter := tar.NewWriter(gz)
		err = filepath.Walk(sourcePath, func(path string, fi os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if path == sourcePath {
				return nil
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				return ErrUnsafePath
			}
			rel, relErr := filepath.Rel(sourcePath, path)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			if rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
				return ErrUnsafePath
			}
			header, headerErr := tar.FileInfoHeader(fi, "")
			if headerErr != nil {
				return headerErr
			}
			header.Name = rel
			if fi.IsDir() {
				header.Name = strings.TrimSuffix(header.Name, "/") + "/"
			}
			if headerErr = tarWriter.WriteHeader(header); headerErr != nil {
				return headerErr
			}
			if fi.Mode().IsRegular() {
				f, openErr := os.Open(path)
				if openErr != nil {
					return openErr
				}
				_, copyErr := io.Copy(tarWriter, f)
				closeErr := f.Close()
				if copyErr != nil {
					return copyErr
				}
				if closeErr != nil {
					return closeErr
				}
			}
			return nil
		})
		if closeErr := tarWriter.Close(); err == nil {
			err = closeErr
		}
		if closeErr := gz.Close(); err == nil {
			err = closeErr
		}
	} else if info.Mode().IsRegular() {
		in, openErr := os.Open(sourcePath)
		if openErr != nil {
			err = openErr
		} else {
			_, err = io.Copy(writer, in)
			if closeErr := in.Close(); err == nil {
				err = closeErr
			}
		}
	} else {
		err = errors.New("only regular files and directories can be transferred")
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(snapshotPath)
		return Snapshot{}, err
	}
	st, err := os.Stat(snapshotPath)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Path: snapshotPath, Kind: kind, FileName: fileName, SHA256: hex.EncodeToString(h.Sum(nil)), Size: st.Size()}, nil
}

func ExtractDirectorySnapshot(archivePath, destination string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	root, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	for {
		h, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return nextErr
		}
		name := filepath.FromSlash(h.Name)
		if !filepath.IsLocal(name) {
			return ErrUnsafePath
		}
		clean := filepath.Clean(name)
		if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
			return ErrUnsafePath
		}
		target := filepath.Join(root, clean)
		rel, relErr := filepath.Rel(root, target)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return ErrUnsafePath
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return errors.New("archive contains unsupported entry type")
		}
	}
	return nil
}
