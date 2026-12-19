// Package files expands the file, directory and glob paths that scanners
// are configured with into a sorted list of files.
//
// Every file-based scanner reads its inputs the same way:
//
//   - a file is returned as is, whatever its extension;
//   - a directory is walked, and files with one of the scanner's extensions
//     are returned;
//   - a pattern with *, ? or [ is matched with filepath.Glob, and a matching
//     directory is walked as above;
//   - a pattern with ** matches across directories.
//
// Symlinks to directories are followed. A cycle, a link that cannot be
// stat'ed, and a pattern that matches nothing are errors, so the caller
// counts that input as used instead of silently skipping it.
package files

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ErrNoMatch is returned when a glob pattern matches no files.
var ErrNoMatch = errors.New("no files matched")

// Kind describes which files a scanner reads from a directory.
type Kind struct {
	// Exts are the file extensions to keep when walking a directory, with a
	// leading dot, for example ".yaml". They are compared case-insensitively.
	Exts []string
	// Empty is the error text when a directory holds none of those files,
	// for example "no rule files".
	Empty string
}

// keep reports whether path has one of the kind's extensions.
func (k Kind) keep(path string) bool {
	ext := filepath.Ext(path)
	for _, want := range k.Exts {
		if strings.EqualFold(ext, want) {
			return true
		}
	}
	return false
}

// Expand returns the sorted files that pattern names. Callers may use
// slash-separated paths on every OS.
func Expand(pattern string, kind Kind) ([]string, error) {
	if strings.Contains(pattern, "**") {
		return expandDoubleStar(pattern)
	}
	// Glob and Stat use the OS separator.
	pattern = filepath.FromSlash(pattern)
	info, err := os.Stat(pattern)
	if err == nil && info.IsDir() {
		return inDir(pattern, kind)
	}
	if hasMeta(pattern) {
		matches, gerr := filepath.Glob(pattern)
		if gerr != nil {
			return nil, gerr
		}
		if len(matches) == 0 {
			return nil, ErrNoMatch
		}
		var files []string
		for _, match := range matches {
			info, serr := os.Stat(match)
			if serr != nil {
				return nil, serr
			}
			if info.IsDir() {
				found, derr := inDir(match, kind)
				if derr != nil {
					return nil, derr
				}
				files = append(files, found...)
				continue
			}
			files = append(files, match)
		}
		sort.Strings(files)
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	return []string{pattern}, nil
}

func inDir(dir string, kind Kind) ([]string, error) {
	var files []string
	err := walkTree(dir, func(path string) error {
		if kind.keep(path) {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		empty := kind.Empty
		if empty == "" {
			empty = "no matching files"
		}
		return nil, errors.New(empty)
	}
	sort.Strings(files)
	return files, nil
}

// walkTree lists files under dir. Symlinks to directories are followed.
// A cycle or a link that cannot be stat'ed is an error, so the caller
// counts the whole scan as used instead of skipping the link.
func walkTree(dir string, visit func(path string) error) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return visit(dir)
	}
	visited := map[string]struct{}{}
	walked := map[string]struct{}{}
	return walkDir(dir, 0, visited, walked, visit)
}

const maxWalkDepth = 64

func walkDir(dir string, depth int, visited, walked map[string]struct{}, visit func(path string) error) error {
	if depth > maxWalkDepth {
		return fmt.Errorf("symlink cycle at %s", dir)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	real = filepath.Clean(real)
	if _, ok := visited[real]; ok {
		return fmt.Errorf("symlink cycle at %s", dir)
	}
	if _, ok := walked[real]; ok {
		return nil
	}
	visited[real] = struct{}{}
	defer delete(visited, real)
	walked[real] = struct{}{}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		info, serr := os.Stat(path)
		if serr != nil {
			return serr
		}
		if info.IsDir() {
			if err := walkDir(path, depth+1, visited, walked, visit); err != nil {
				return err
			}
			continue
		}
		if err := visit(path); err != nil {
			return err
		}
	}
	return nil
}

func hasMeta(path string) bool {
	return strings.ContainsAny(path, "*?[")
}

func expandDoubleStar(pattern string) ([]string, error) {
	slash := filepath.ToSlash(pattern)
	root := "."
	if i := strings.Index(slash, "**"); i > 0 {
		root = strings.TrimSuffix(slash[:i], "/")
		if root == "" {
			root = "."
		}
	}
	var matches []string
	err := walkTree(filepath.FromSlash(root), func(path string) error {
		if Match(slash, filepath.ToSlash(path)) {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return nil, ErrNoMatch
	}
	sort.Strings(matches)
	return matches, nil
}

// Match reports whether the slash-separated path matches pattern. A **
// segment matches any number of directories, including none. Other
// segments follow filepath.Match.
func Match(pattern, path string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(path, "/"))
}

func matchSegments(pattern, path []string) bool {
	for {
		if len(pattern) == 0 {
			return len(path) == 0
		}
		if pattern[0] == "**" {
			pattern = pattern[1:]
			if len(pattern) == 0 {
				return true
			}
			for i := 0; i <= len(path); i++ {
				if matchSegments(pattern, path[i:]) {
					return true
				}
			}
			return false
		}
		if len(path) == 0 {
			return false
		}
		ok, err := filepath.Match(pattern[0], path[0])
		if err != nil || !ok {
			return false
		}
		pattern = pattern[1:]
		path = path[1:]
	}
}
