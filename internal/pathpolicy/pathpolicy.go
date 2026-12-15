// Package pathpolicy validates local filesystem boundaries shared by Story's
// application services. Persisted relative paths are untrusted input too.
package pathpolicy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var ErrPathNotAllowed = errors.New("path_not_allowed")

// NormalizeRelative accepts portable relative paths, normalizing either
// separator. Parent traversal, volumes, UNC paths and alternate data streams
// are rejected on every platform, rather than only on the current host OS.
func NormalizeRelative(value string) (string, error) {
	value = strings.ReplaceAll(value, "\\", "/")
	if value == "" || strings.ContainsRune(value, 0) || strings.Contains(value, ":") || path.IsAbs(value) || filepath.IsAbs(value) {
		return "", fmt.Errorf("%w: expected a relative path", ErrPathNotAllowed)
	}
	for _, component := range strings.Split(value, "/") {
		if component == ".." || unsafeComponent(component) {
			return "", fmt.Errorf("%w: unsafe path component", ErrPathNotAllowed)
		}
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: expected a nonempty relative path", ErrPathNotAllowed)
	}
	return clean, nil
}

// CheckPath rejects links in existing path components. Missing descendants are
// allowed so callers can validate a destination before creating anything.
func CheckPath(value string) error {
	abs, err := filepath.Abs(value)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrPathNotAllowed, err)
	}
	abs = filepath.Clean(abs)
	var components []string
	for current := abs; ; current = filepath.Dir(current) {
		components = append(components, current)
		if filepath.Dir(current) == current {
			break
		}
	}
	for i := len(components) - 1; i >= 0; i-- {
		if filepath.Dir(components[i]) != components[i] && unsafeComponent(filepath.Base(components[i])) {
			return fmt.Errorf("%w: unsafe path component", ErrPathNotAllowed)
		}
		info, err := os.Lstat(components[i])
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symbolic link or junction in path %s", ErrPathNotAllowed, components[i])
		}
		if i > 0 && !info.IsDir() {
			return fmt.Errorf("%w: non-directory ancestor %s", ErrPathNotAllowed, components[i])
		}
	}
	return nil
}

func unsafeComponent(component string) bool {
	if component == "" || component == "." {
		return false
	}
	if strings.HasSuffix(component, ".") || strings.HasSuffix(component, " ") {
		return true
	}
	base := strings.ToUpper(strings.SplitN(component, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9'
}

// Resolve confines a relative path to root and validates existing ancestors.
// It does not create the root or any child.
func Resolve(root, relative string) (string, error) {
	rel, err := NormalizeRelative(relative)
	if err != nil {
		return "", err
	}
	absRoot, err := Canonical(root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absRoot, filepath.FromSlash(rel))
	return Canonical(target)
}

// Canonical expands aliases in existing ancestors after rejecting links.
// In particular, Windows short/long filename aliases must compare as the same
// authority. Missing descendants are appended without creating them.
func Canonical(value string) (string, error) {
	if err := CheckPath(value); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	var missing []string
	existing := filepath.Clean(abs)
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", fmt.Errorf("%w: no existing path ancestor", ErrPathNotAllowed)
		}
		missing = append(missing, filepath.Base(existing))
		existing = parent
	}
	canonical, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	for i := len(missing) - 1; i >= 0; i-- {
		canonical = filepath.Join(canonical, missing[i])
	}
	return filepath.Clean(canonical), nil
}

// CheckTree validates a file or directory tree before a multi-file operation.
// Unsupported special files and all links are rejected before any copy/delete.
func CheckTree(root string) error {
	if err := CheckPath(root); err != nil {
		return err
	}
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := CheckPath(name); err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symbolic link or junction in tree %s", ErrPathNotAllowed, name)
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return fmt.Errorf("%w: unsupported file %s", ErrPathNotAllowed, name)
		}
		return nil
	})
}

// Disjoint rejects equal paths and ancestor/descendant overlap before an
// operation can copy a project into itself or consume its source.
func Disjoint(first, second string) error {
	a, err := Canonical(first)
	if err != nil {
		return err
	}
	b, err := Canonical(second)
	if err != nil {
		return err
	}
	inside := func(root, value string) bool {
		rel, err := filepath.Rel(root, value)
		return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
	}
	if inside(a, b) || inside(b, a) {
		return fmt.Errorf("%w: source and destination overlap", ErrPathNotAllowed)
	}
	return nil
}
