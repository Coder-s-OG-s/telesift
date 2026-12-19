package files

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var yamlKind = Kind{Exts: []string{".yaml", ".yml"}, Empty: "no rule files"}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// rel turns absolute results into slash paths relative to root, so the
// expected values read the same on every OS.
func rel(t *testing.T, root string, paths []string) []string {
	t.Helper()
	out := make([]string, len(paths))
	for i, p := range paths {
		r, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = filepath.ToSlash(r)
	}
	return out
}

func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{
		"a.yaml",
		"b.YML",
		"notes.txt",
		"sub/c.yaml",
		"sub/deep/d.yml",
		"sub/deep/e.json",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)))
	}
	return root
}

func TestExpandFile(t *testing.T) {
	root := tree(t)
	// A named file is returned whatever its extension.
	got, err := Expand(filepath.Join(root, "notes.txt"), yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"notes.txt"}; !reflect.DeepEqual(rel(t, root, got), want) {
		t.Fatalf("got %v, want %v", rel(t, root, got), want)
	}
	// Slash paths work on every OS.
	if _, err := Expand(filepath.ToSlash(filepath.Join(root, "a.yaml")), yamlKind); err != nil {
		t.Fatalf("slash path: %v", err)
	}
}

func TestExpandDirectory(t *testing.T) {
	root := tree(t)
	got, err := Expand(root, yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a.yaml", "b.YML", "sub/c.yaml", "sub/deep/d.yml"}
	if !reflect.DeepEqual(rel(t, root, got), want) {
		t.Fatalf("got %v, want %v", rel(t, root, got), want)
	}

	json, err := Expand(root, Kind{Exts: []string{".json"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sub/deep/e.json"}; !reflect.DeepEqual(rel(t, root, json), want) {
		t.Fatalf("got %v, want %v", rel(t, root, json), want)
	}
}

func TestExpandStar(t *testing.T) {
	root := tree(t)
	got, err := Expand(filepath.Join(root, "*.yaml"), yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.yaml"}; !reflect.DeepEqual(rel(t, root, got), want) {
		t.Fatalf("got %v, want %v", rel(t, root, got), want)
	}

	// A directory matched by a glob is walked with the kind's extensions.
	dirs, err := Expand(filepath.Join(root, "s*"), yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sub/c.yaml", "sub/deep/d.yml"}; !reflect.DeepEqual(rel(t, root, dirs), want) {
		t.Fatalf("got %v, want %v", rel(t, root, dirs), want)
	}

	if _, err := Expand("[", yamlKind); err == nil {
		t.Fatal("bad glob should fail")
	}
}

func TestExpandDoubleStar(t *testing.T) {
	root := tree(t)
	got, err := Expand(filepath.ToSlash(root)+"/**/*.yaml", yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.yaml", "sub/c.yaml"}; !reflect.DeepEqual(rel(t, root, got), want) {
		t.Fatalf("got %v, want %v", rel(t, root, got), want)
	}

	all, err := Expand(filepath.ToSlash(root)+"/sub/**", yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sub/c.yaml", "sub/deep/d.yml", "sub/deep/e.json"}; !reflect.DeepEqual(rel(t, root, all), want) {
		t.Fatalf("got %v, want %v", rel(t, root, all), want)
	}
}

func TestExpandNoMatch(t *testing.T) {
	root := tree(t)
	if _, err := Expand(filepath.Join(root, "none-*.yaml"), yamlKind); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("star: %v", err)
	}
	if _, err := Expand(filepath.ToSlash(root)+"/**/*.toml", yamlKind); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("double star: %v", err)
	}
	if _, err := Expand(filepath.Join(root, "missing.yaml"), yamlKind); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}

	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Expand(empty, yamlKind); err == nil || err.Error() != "no rule files" {
		t.Fatalf("empty dir: %v", err)
	}
	if _, err := Expand(empty, Kind{Exts: []string{".yaml"}}); err == nil || err.Error() != "no matching files" {
		t.Fatalf("empty dir, default text: %v", err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
}

func TestExpandSymlinks(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	writeFile(t, filepath.Join(real, "a.yaml"))
	scan := filepath.Join(root, "scan")
	if err := os.Mkdir(scan, 0o755); err != nil {
		t.Fatal(err)
	}
	symlink(t, real, filepath.Join(scan, "link"))

	// A symlinked directory is followed.
	got, err := Expand(scan, yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"link/a.yaml"}; !reflect.DeepEqual(rel(t, scan, got), want) {
		t.Fatalf("got %v, want %v", rel(t, scan, got), want)
	}

	// The same directory reached twice is walked once.
	symlink(t, real, filepath.Join(scan, "again"))
	twice, err := Expand(scan, yamlKind)
	if err != nil {
		t.Fatal(err)
	}
	if len(twice) != 1 {
		t.Fatalf("walked a directory twice: %v", rel(t, scan, twice))
	}

	// A symlink used as the root is followed.
	if _, err := Expand(filepath.Join(scan, "link"), yamlKind); err != nil {
		t.Fatalf("symlink root: %v", err)
	}

	// A cycle is an error, not an endless walk.
	symlink(t, scan, filepath.Join(real, "loop"))
	if _, err := Expand(scan, yamlKind); err == nil || !strings.Contains(err.Error(), "symlink cycle") {
		t.Fatalf("cycle: %v", err)
	}
}

func TestExpandBrokenSymlink(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.yaml"))
	symlink(t, filepath.Join(root, "no-such.yaml"), filepath.Join(root, "broken.yaml"))
	// A link that cannot be stat'ed fails the whole directory, so the caller
	// counts it as used instead of skipping it.
	if _, err := Expand(root, yamlKind); err == nil {
		t.Fatal("broken symlink was skipped")
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"a/**/b.json", "a/x/y/b.json", true},
		{"a/**/b.yaml", "a/b.yaml", true},
		{"a/*.json", "a/x/b.json", false},
		{"a/**", "a/b.json", true},
		{"a/**", "a", true},
		{"a/**", "b/a.json", false},
		{"**", "a/b", true},
		{"rules/**/*.yaml", "rules/a/b.yml", false},
		{"a/**/*.log", "a/x/q.log", true},
		{"a/[", "a/[", false},
	}
	for _, c := range cases {
		if got := Match(c.pattern, c.path); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}
