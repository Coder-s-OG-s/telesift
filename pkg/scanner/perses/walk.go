package perses

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func expand(pattern string) ([]string, error) {
	if strings.Contains(pattern, "**") {
		return expandDoubleStar(pattern)
	}
	pattern = filepath.FromSlash(pattern)
	info, err := os.Stat(pattern)
	if err == nil && info.IsDir() {
		return dashFiles(pattern)
	}
	if hasMeta(pattern) {
		matches, gerr := filepath.Glob(pattern)
		if gerr != nil {
			return nil, gerr
		}
		if len(matches) == 0 {
			return nil, errors.New("no files matched")
		}
		var files []string
		for _, match := range matches {
			info, serr := os.Stat(match)
			if serr != nil {
				return nil, serr
			}
			if info.IsDir() {
				found, derr := dashFiles(match)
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

func dashFiles(dir string) ([]string, error) {
	var files []string
	err := walkTree(dir, func(path string) error {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".yaml", ".yml", ".json":
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("no perses dashboards")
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
		if matchDoubleStar(slash, filepath.ToSlash(path)) {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return nil, errors.New("no files matched")
	}
	sort.Strings(matches)
	return matches, nil
}

func matchDoubleStar(pattern, path string) bool {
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
