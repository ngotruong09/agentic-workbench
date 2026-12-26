package skills

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestSaveListGetDelete(t *testing.T) {
	lib := &Library{Dir: filepath.Join(t.TempDir(), "skills")}
	if list, err := lib.List(); err != nil || len(list) != 0 {
		t.Fatalf("thư viện chưa có thư mục phải rỗng: %v %v", list, err)
	}
	for _, bad := range []string{"", "Có Dấu", "../x", "a b", "-dau", strings.Repeat("a", 65)} {
		if _, err := lib.Save(bad, "mô tả", "nội dung", true); !errors.Is(err, ErrName) {
			t.Errorf("tên %q phải bị từ chối, nhận %v", bad, err)
		}
	}
	s, err := lib.Save("viet-api", `Viết API: dùng khi "tạo endpoint"`, "# Các bước\n1. Đọc code.\n", true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "viet-api" || s.Description != `Viết API: dùng khi "tạo endpoint"` || s.Body != "# Các bước\n1. Đọc code." {
		t.Fatalf("skill vừa tạo: %+v", s)
	}
	if _, err := lib.Save("viet-api", "x", "y", true); !errors.Is(err, ErrExists) {
		t.Fatalf("tạo trùng tên: %v", err)
	}
	if _, err := lib.Save("chua-co", "x", "y", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sửa skill chưa có: %v", err)
	}

	// File đi kèm và các dòng frontmatter lạ được giữ nguyên khi sửa.
	dir := filepath.Join(lib.Dir, "viet-api")
	write(t, filepath.Join(dir, "scripts", "check.py"), "print(1)\n")
	raw, _ := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	write(t, filepath.Join(dir, "SKILL.md"), strings.Replace(string(raw), "---\n\n", "allowed-tools: Read, Grep\n---\n\n", 1))
	s, err = lib.Save("viet-api", "Mô tả mới", "Nội dung mới", false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if s.Description != "Mô tả mới" || s.Body != "Nội dung mới" || len(s.Files) != 1 || s.Files[0] != "scripts/check.py" ||
		!strings.Contains(string(raw), "allowed-tools: Read, Grep") || !strings.HasPrefix(string(raw), "---\nname: viet-api\n") {
		t.Fatalf("sau khi sửa: %+v\n%s", s, raw)
	}

	list, err := lib.List()
	if err != nil || len(list) != 1 || list[0].Name != "viet-api" || list[0].Body != "" {
		t.Fatalf("danh sách: %+v %v", list, err)
	}
	if err := lib.Delete("viet-api"); err != nil || exists(dir) {
		t.Fatalf("xóa: %v", err)
	}
	if err := lib.Delete("viet-api"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("xóa lần hai: %v", err)
	}
}

func TestParseFrontmatterVariants(t *testing.T) {
	for name, tc := range map[string]struct{ raw, desc, body string }{
		"không có frontmatter": {"Chỉ có nội dung.\n", "", "Chỉ có nội dung."},
		"mô tả nhiều dòng":     {"---\nname: x\ndescription: >\n  dòng một\n  dòng hai\nlicense: MIT\n---\nThân bài\n", "dòng một dòng hai", "Thân bài"},
		"nháy đơn và CRLF":     {"---\r\nname: x\r\ndescription: 'it''s ok'\r\n---\r\n\r\nThân\r\n", "it's ok", "Thân"},
		"frontmatter dở dang":  {"---\nname: x\nkhông đóng", "", "---\nname: x\nkhông đóng"},
	} {
		doc := parse(tc.raw)
		if doc.description != tc.desc || doc.body != tc.body {
			t.Errorf("%s: mô tả %q, thân %q", name, doc.description, doc.body)
		}
	}
}

func TestImportCopiesFromSource(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "bao-cao", "SKILL.md"), "---\nname: bao-cao\ndescription: Viết báo cáo\n---\nHướng dẫn\n")
	write(t, filepath.Join(src, "bao-cao", "mau", "khung.md"), "# Khung\n")
	write(t, filepath.Join(src, "bao-cao", ".git", "config"), "bỏ qua")
	write(t, filepath.Join(src, "khong-phai-skill", "README.md"), "x")
	lib := &Library{Dir: filepath.Join(t.TempDir(), "skills"), Source: src}

	found, err := lib.Importable()
	if err != nil || len(found) != 1 || found[0].Name != "bao-cao" || found[0].Imported || found[0].Description != "Viết báo cáo" {
		t.Fatalf("skill nhập được: %+v %v", found, err)
	}
	s, err := lib.Import("bao-cao")
	if err != nil || s.Body != "Hướng dẫn" || len(s.Files) != 1 || s.Files[0] != "mau/khung.md" {
		t.Fatalf("nhập: %+v %v", s, err)
	}
	if exists(filepath.Join(lib.Dir, "bao-cao", ".git")) {
		t.Fatal("không được chép thư mục .git")
	}
	// Sửa bản trong thư viện không đụng tới nguồn; nhập lại thì thay bản trong thư viện.
	if _, err := lib.Save("bao-cao", "Đã sửa", "Khác", false); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(src, "bao-cao", "SKILL.md")); !strings.Contains(string(raw), "Viết báo cáo") {
		t.Fatal("nguồn bị sửa theo")
	}
	if found, _ := lib.Importable(); !found[0].Imported {
		t.Fatal("skill đã nhập phải được đánh dấu")
	}
	if s, err := lib.Import("bao-cao"); err != nil || s.Description != "Viết báo cáo" {
		t.Fatalf("nhập lại: %+v %v", s, err)
	}
	if _, err := lib.Import("khong-phai-skill"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("thư mục không có SKILL.md: %v", err)
	}
}

func TestInstallAndCleanup(t *testing.T) {
	lib := &Library{Dir: filepath.Join(t.TempDir(), "skills")}
	for _, name := range []string{"mot", "hai"} {
		if _, err := lib.Save(name, "mô tả "+name, "nội dung "+name, true); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(lib.Dir, "mot", "tool.sh"), "echo 1\n")
	worktree := t.TempDir()
	// Repo đã có sẵn skill "hai" của riêng nó, và còn sót một thư mục skill từ lần chạy bị tắt đột ngột.
	base := filepath.Join(worktree, ".claude", "skills")
	write(t, filepath.Join(base, "hai", "SKILL.md"), "bản của repo")
	write(t, filepath.Join(base, "sot-lai", "SKILL.md"), "cũ")
	write(t, filepath.Join(base, "sot-lai", marker), "")

	installed, skipped, cleanup := lib.Install(worktree, []string{"mot", "hai", "da-xoa"})
	if len(installed) != 1 || installed[0].Name != "mot" || len(skipped) != 2 {
		t.Fatalf("đã chép %+v, bỏ qua %v", installed, skipped)
	}
	if !exists(filepath.Join(base, "mot", "SKILL.md")) || !exists(filepath.Join(base, "mot", "tool.sh")) || exists(filepath.Join(base, "sot-lai")) {
		t.Fatal("skill chưa được chép đủ, hoặc thư mục sót lại chưa được dọn")
	}
	cleanup()
	if exists(filepath.Join(base, "mot")) {
		t.Fatal("skill phải được gỡ sau lần chạy")
	}
	if raw, _ := os.ReadFile(filepath.Join(base, "hai", "SKILL.md")); string(raw) != "bản của repo" {
		t.Fatal("skill của repo bị đụng tới")
	}

	// Worktree không có .claude: sau khi dọn không còn lại thư mục nào.
	clean := t.TempDir()
	_, _, cleanup = lib.Install(clean, []string{"mot"})
	cleanup()
	if exists(filepath.Join(clean, ".claude")) {
		t.Fatal("thư mục .claude do workbench tạo phải được gỡ")
	}
}
