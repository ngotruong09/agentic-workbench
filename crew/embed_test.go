package crew

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Bản nhúng phải gồm đúng những file mà một máy chỉ có file chạy cần để cài và chạy cụm agent:
// mọi file Python ngoài thư mục tests, cùng pyproject.toml và uv.lock.
func TestEmbeddedFilesMatchSource(t *testing.T) {
	var want []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".venv" || name == "tests" || name == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".py") || name == "pyproject.toml" || name == "uv.lock" {
			want = append(want, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	err = fs.WalkDir(Files(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		got = append(got, path)
		disk, rerr := os.ReadFile(filepath.FromSlash(path))
		if rerr != nil {
			return rerr
		}
		embedded, rerr := fs.ReadFile(Files(), path)
		if rerr != nil {
			return rerr
		}
		if string(disk) != string(embedded) {
			t.Errorf("%s: bản nhúng khác file trên đĩa", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("bản nhúng lệch với mã nguồn\n nhúng: %v\n đĩa:   %v", got, want)
	}
	for _, must := range []string{"run_crew.py", "call_crew_mcp.py", "workbench_crew/__init__.py"} {
		if !slices.Contains(got, must) {
			t.Fatalf("bản nhúng thiếu %s", must)
		}
	}
}
