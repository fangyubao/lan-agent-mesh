package transfer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var ErrUnsafePath = errors.New("unsafe or out-of-scope path")

func SafeJoin(root, relative string) (string, error) {
	if strings.ContainsRune(relative, 0) {
		return "", ErrUnsafePath
	}
	relative = filepath.FromSlash(relative)
	if relative != "" && !filepath.IsLocal(relative) {
		return "", ErrUnsafePath
	}
	clean := filepath.Clean(relative)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", ErrUnsafePath
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	resolvedRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", err
	}
	candidateAbs, err := filepath.Abs(filepath.Join(rootAbs, clean))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootAbs, candidateAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", ErrUnsafePath
	}
	// Resolve the nearest existing ancestor. This also catches symlinked parent
	// directories when the final destination does not exist yet.
	for current := candidateAbs; ; current = filepath.Dir(current) {
		resolved, resolveErr := filepath.EvalSymlinks(current)
		if resolveErr == nil {
			resolvedRel, relErr := filepath.Rel(resolvedRoot, resolved)
			if relErr != nil || resolvedRel == ".." || strings.HasPrefix(resolvedRel, ".."+string(os.PathSeparator)) {
				return "", ErrUnsafePath
			}
			break
		}
		if !os.IsNotExist(resolveErr) {
			return "", resolveErr
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", ErrUnsafePath
		}
	}
	return candidateAbs, nil
}

func EnsureNoSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ErrUnsafePath
	}
	return nil
}
