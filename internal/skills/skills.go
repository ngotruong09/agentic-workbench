// Package skills giữ thư viện skill của workbench: mỗi skill là một thư mục có file SKILL.md, đúng dạng skill của
// Claude Code. Khi một task chọn skill, thư mục skill được chép vào .claude/skills của worktree trong lúc chạy.
package skills

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	ErrNotFound = errors.New("không tìm thấy skill")
	ErrExists   = errors.New("đã có skill cùng tên")
	ErrName     = errors.New("tên skill chỉ gồm chữ thường không dấu, số và dấu gạch ngang, dài tối đa 64 ký tự")
)

const (
	file       = "SKILL.md"
	marker     = ".workbench-skill" // đánh dấu thư mục skill do workbench chép vào worktree, để dọn mà không đụng skill của repo
	maxBody    = 200_000
	maxFiles   = 2000
	maxCopyLen = 50 << 20 // tổng dung lượng một skill khi nhập
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ValidName cho biết name có dùng làm tên skill được không.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// Library là thư viện skill nằm trong thư mục Dir.
type Library struct {
	Dir    string // mỗi skill một thư mục con có SKILL.md
	Source string // nơi nhập skill có sẵn; rỗng = ~/.claude/skills
}

// Skill là một skill trong thư viện (hoặc một skill có thể nhập).
type Skill struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Body        string   `json:"body"`     // phần hướng dẫn sau frontmatter; chỉ có khi đọc một skill
	Files       []string `json:"files"`    // các file khác đi kèm (script, tài liệu), đường dẫn tương đối
	Imported    bool     `json:"imported"` // với skill có thể nhập: thư viện đã có skill cùng tên
}

// document là nội dung SKILL.md đã tách: các dòng frontmatter khác name và description được giữ nguyên.
type document struct {
	description string
	extra       []string
	body        string
}

func parse(raw string) document {
	raw = strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n")
	if !strings.HasPrefix(raw, "---\n") {
		return document{body: strings.TrimSpace(raw)}
	}
	rest := raw[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return document{body: strings.TrimSpace(raw)}
	}
	var doc document
	body := rest[end+4:]
	if nl := strings.Index(body, "\n"); nl >= 0 {
		body = body[nl+1:]
	} else {
		body = ""
	}
	doc.body = strings.TrimSpace(body)
	lines := strings.Split(rest[:end], "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			doc.extra = append(doc.extra, line)
			continue
		}
		// Giá trị nhiều dòng: các dòng thụt vào ngay sau thuộc về khóa này.
		var more []string
		for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t") || strings.TrimSpace(lines[i+1]) == "") {
			i++
			more = append(more, lines[i])
		}
		switch strings.TrimSpace(key) {
		case "name":
		case "description":
			value = strings.TrimSpace(value)
			if value == ">" || value == "|" || value == ">-" || value == "|-" || value == "" {
				parts := []string{}
				for _, m := range more {
					if m = strings.TrimSpace(m); m != "" {
						parts = append(parts, m)
					}
				}
				value = strings.Join(parts, " ")
			}
			doc.description = unquote(value)
		default:
			doc.extra = append(doc.extra, line)
			doc.extra = append(doc.extra, more...)
		}
	}
	return doc
}

func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(v[1 : len(v)-1])
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return v
}

func render(name string, doc document) string {
	var sb strings.Builder
	sb.WriteString("---\nname: " + name + "\n")
	desc := strings.Join(strings.Fields(doc.description), " ")
	sb.WriteString(`description: "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(desc) + "\"\n")
	for _, line := range doc.extra {
		if strings.TrimSpace(line) != "" {
			sb.WriteString(line + "\n")
		}
	}
	sb.WriteString("---\n\n" + strings.TrimSpace(doc.body) + "\n")
	return sb.String()
}

func read(dir, name string, withBody bool) (Skill, error) {
	raw, err := os.ReadFile(filepath.Join(dir, name, file))
	if err != nil {
		return Skill{}, ErrNotFound
	}
	doc := parse(string(raw))
	s := Skill{Name: name, Description: doc.description, Files: []string{}}
	if withBody {
		s.Body = doc.body
	}
	root := filepath.Join(dir, name)
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || len(s.Files) >= maxFiles {
			return nil
		}
		if rel, rerr := filepath.Rel(root, path); rerr == nil && rel != file && rel != marker {
			s.Files = append(s.Files, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(s.Files)
	return s, nil
}

func list(dir string) ([]Skill, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Skill{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Skill{}
	for _, e := range entries {
		if !ValidName(e.Name()) {
			continue
		}
		// Stat thay cho e.IsDir để nhận cả thư mục là liên kết.
		if info, err := os.Stat(filepath.Join(dir, e.Name())); err != nil || !info.IsDir() {
			continue
		}
		if s, err := read(dir, e.Name(), false); err == nil {
			out = append(out, s)
		}
	}
	return out, nil
}

// List trả về mọi skill trong thư viện, theo tên.
func (l *Library) List() ([]Skill, error) { return list(l.Dir) }

// Get đọc một skill kèm nội dung hướng dẫn.
func (l *Library) Get(name string) (Skill, error) {
	if !ValidName(name) {
		return Skill{}, ErrNotFound
	}
	return read(l.Dir, name, true)
}

// Save tạo skill mới (create) hoặc ghi lại mô tả và hướng dẫn của skill đã có; các file đi kèm được giữ nguyên.
func (l *Library) Save(name, description, body string, create bool) (Skill, error) {
	if !ValidName(name) {
		return Skill{}, ErrName
	}
	if len(body) > maxBody {
		return Skill{}, fmt.Errorf("nội dung skill dài quá %d byte", maxBody)
	}
	path := filepath.Join(l.Dir, name, file)
	raw, err := os.ReadFile(path)
	switch {
	case create && err == nil:
		return Skill{}, ErrExists
	case !create && err != nil:
		return Skill{}, ErrNotFound
	}
	doc := parse(string(raw))
	doc.description, doc.body = description, body
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Skill{}, err
	}
	if err := os.WriteFile(path, []byte(render(name, doc)), 0o644); err != nil {
		return Skill{}, err
	}
	return l.Get(name)
}

// Delete xóa skill khỏi thư viện, kể cả các file đi kèm.
func (l *Library) Delete(name string) error {
	if !ValidName(name) {
		return ErrNotFound
	}
	dir := filepath.Join(l.Dir, name)
	if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
		return ErrNotFound
	}
	return os.RemoveAll(dir)
}

func (l *Library) source() string {
	if l.Source != "" {
		return l.Source
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude", "skills")
}

// SourceDir là thư mục mà Importable và Import đọc.
func (l *Library) SourceDir() string { return l.source() }

// Importable trả về các skill có ở nơi nhập (mặc định là skill cá nhân của Claude Code trên máy này).
func (l *Library) Importable() ([]Skill, error) {
	src := l.source()
	if src == "" {
		return []Skill{}, nil
	}
	found, err := list(src)
	if err != nil {
		return nil, err
	}
	for i := range found {
		_, err := os.Stat(filepath.Join(l.Dir, found[i].Name, file))
		found[i].Imported = err == nil
	}
	return found, nil
}

// Import chép một skill từ nơi nhập vào thư viện, thay bản đang có nếu trùng tên.
func (l *Library) Import(name string) (Skill, error) {
	src := l.source()
	if !ValidName(name) || src == "" {
		return Skill{}, ErrNotFound
	}
	from := filepath.Join(src, name)
	if _, err := os.Stat(filepath.Join(from, file)); err != nil {
		return Skill{}, ErrNotFound
	}
	if resolved, err := filepath.EvalSymlinks(from); err == nil {
		from = resolved
	}
	to := filepath.Join(l.Dir, name)
	tmp := to + ".importing"
	os.RemoveAll(tmp)
	if err := copyTree(from, tmp); err != nil {
		os.RemoveAll(tmp)
		return Skill{}, err
	}
	if err := os.RemoveAll(to); err != nil {
		os.RemoveAll(tmp)
		return Skill{}, err
	}
	if err := os.Rename(tmp, to); err != nil {
		return Skill{}, err
	}
	return l.Get(name)
}

// copyTree chép các file thường trong from sang to; bỏ qua liên kết và dừng khi skill lớn bất thường.
func copyTree(from, to string) error {
	var total int64
	count := 0
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() || d.Name() == marker {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		count++
		total += info.Size()
		if count > maxFiles || total > maxCopyLen {
			return errors.New("skill quá lớn để chép (quá nhiều file hoặc quá 50 MB)")
		}
		return copyFile(path, target, info.Mode().Perm())
	})
}

func copyFile(from, to string, perm fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Install chép các skill có tên trong names vào .claude/skills của worktree để Claude Code chạy ở đó nhìn thấy.
// Trả về các skill đã chép, lý do bỏ qua của những skill không chép được, và hàm dọn phải gọi khi lần chạy kết thúc
// (trước khi commit) để skill không lọt vào kết quả của task. Skill mà repo đã có sẵn cùng tên thì giữ bản của repo.
func (l *Library) Install(worktree string, names []string) (installed []Skill, skipped []string, cleanup func()) {
	base := filepath.Join(worktree, ".claude", "skills")
	sweep(base) // thư mục còn sót từ một lần chạy bị tắt đột ngột
	var made []string
	for _, name := range names {
		skill, err := l.Get(name)
		if err != nil {
			skipped = append(skipped, name+": không còn trong thư viện skill")
			continue
		}
		target := filepath.Join(base, name)
		if _, err := os.Stat(target); err == nil {
			skipped = append(skipped, name+": repo đã có skill cùng tên, dùng bản của repo")
			continue
		}
		if err := copyTree(filepath.Join(l.Dir, name), target); err != nil {
			os.RemoveAll(target)
			skipped = append(skipped, name+": "+err.Error())
			continue
		}
		os.WriteFile(filepath.Join(target, marker), nil, 0o644)
		made = append(made, target)
		installed = append(installed, skill)
	}
	return installed, skipped, func() {
		for _, dir := range made {
			os.RemoveAll(dir)
		}
		// Chỉ gỡ được khi rỗng, nên thư mục .claude của repo không bị ảnh hưởng.
		os.Remove(base)
		os.Remove(filepath.Dir(base))
	}
}

// sweep xóa các thư mục skill do workbench chép vào trước đó.
func sweep(base string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		dir := filepath.Join(base, e.Name())
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			os.RemoveAll(dir)
		}
	}
}
