// Package gitx bọc các lệnh git mà workbench dùng để xem thay đổi của từng task trong thư mục dự án có dùng git, và để
// xử lý nốt các task cũ còn worktree riêng.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("git %s: %s", args[0], msg)
	}
	return stdout.String(), nil
}

// RepoRoot trả về thư mục gốc của repo git chứa path.
func RepoRoot(ctx context.Context, path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", errors.New("thư mục không tồn tại")
	}
	out, err := git(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New("thư mục không nằm trong repo git nào")
	}
	return strings.TrimSpace(out), nil
}

// IsRepo cho biết path có nằm trong một repo git hay không. Máy không cài git cũng tính là không.
func IsRepo(ctx context.Context, path string) bool {
	out, err := git(ctx, path, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// CurrentBranch trả về tên nhánh đang checkout ("HEAD" nếu đang ở trạng thái detached).
func CurrentBranch(ctx context.Context, repo string) string {
	out, err := git(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// emptyTree là mã của cây rỗng trong git, dùng làm mốc so sánh cho repo chưa có commit nào.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Head trả về commit đang checkout của repo; repo chưa có commit nào thì trả về mã của cây rỗng.
func Head(ctx context.Context, repo string) string {
	out, err := git(ctx, repo, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return emptyTree
	}
	return strings.TrimSpace(out)
}

// AddWorktree tạo worktree mới tại path trên nhánh branch, tách từ HEAD hiện tại của repo, và trả về commit gốc.
func AddWorktree(ctx context.Context, repo, path, branch string) (string, error) {
	base, err := git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return "", errors.New("repo chưa có commit nào nên chưa tạo được worktree")
	}
	base = strings.TrimSpace(base)
	if _, err := git(ctx, repo, "worktree", "add", "-b", branch, path, base); err != nil {
		return "", err
	}
	return base, nil
}

// CommitAll commit mọi thay đổi trong worktree (kể cả file mới); trả về false nếu không có gì để commit.
// Đây là commit lưu tạm trên nhánh riêng của task nên bỏ qua hook pre-commit của repo.
func CommitAll(ctx context.Context, worktree, message string) (bool, error) {
	if _, err := git(ctx, worktree, "add", "-A"); err != nil {
		return false, err
	}
	if _, err := git(ctx, worktree, "diff", "--cached", "--quiet"); err == nil {
		return false, nil
	}
	args := []string{}
	if email, _ := git(ctx, worktree, "config", "user.email"); strings.TrimSpace(email) == "" {
		args = append(args, "-c", "user.name=workbench", "-c", "user.email=workbench@localhost")
	}
	args = append(args, "commit", "--no-verify", "-m", message)
	if _, err := git(ctx, worktree, args...); err != nil {
		return false, err
	}
	return true, nil
}

type Diff struct {
	Stat      string `json:"stat"`
	Patch     string `json:"patch"`
	Truncated bool   `json:"truncated"`
}

// DiffSince trả về thay đổi đã commit trên worktree so với commit base.
func DiffSince(ctx context.Context, worktree, base string, maxBytes int) (Diff, error) {
	stat, err := git(ctx, worktree, "diff", "--stat", base, "HEAD")
	if err != nil {
		return Diff{}, err
	}
	patch, err := git(ctx, worktree, "diff", base, "HEAD")
	if err != nil {
		return Diff{}, err
	}
	d := Diff{Stat: strings.TrimRight(stat, "\n"), Patch: patch}
	if len(d.Patch) > maxBytes {
		d.Patch, d.Truncated = strings.ToValidUTF8(d.Patch[:maxBytes], ""), true
	}
	return d, nil
}

// maxNewFiles là số file mới (chưa được git theo dõi) tối đa được in nội dung trong DiffWorking.
const maxNewFiles = 200

// DiffWorking trả về mọi thay đổi trong thư mục làm việc của repo so với commit base: phần đã commit sau base, phần chưa
// commit và cả file mới chưa được git theo dõi (trừ file bị .gitignore bỏ qua). Hàm chỉ đọc, không đụng vào index của repo.
func DiffWorking(ctx context.Context, repo, base string, maxBytes int) (Diff, error) {
	stat, err := git(ctx, repo, "diff", "--stat", base)
	if err != nil {
		return Diff{}, err
	}
	patch, err := git(ctx, repo, "diff", base)
	if err != nil {
		return Diff{}, err
	}
	others, err := git(ctx, repo, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return Diff{}, err
	}
	// Tóm tắt: các dòng file của git, rồi các file mới, cuối cùng là một dòng tổng kết.
	lines, summary := []string{}, ""
	if stat = strings.TrimRight(stat, "\n"); stat != "" {
		lines = strings.Split(stat, "\n")
		lines, summary = lines[:len(lines)-1], strings.TrimSpace(lines[len(lines)-1])
	}
	var d Diff
	var sb strings.Builder
	sb.WriteString(patch)
	added := 0
	for _, path := range strings.Split(strings.TrimRight(others, "\x00"), "\x00") {
		if path == "" {
			continue
		}
		added++
		lines = append(lines, " "+path+" | file mới")
		if added > maxNewFiles || sb.Len() > maxBytes {
			d.Truncated = true
			continue
		}
		// git diff --no-index trả mã thoát 1 khi hai bên khác nhau, nên chỉ cần phần in ra.
		out, _ := git(ctx, repo, "diff", "--no-index", "--", os.DevNull, path)
		sb.WriteString(out)
	}
	if added > 0 {
		if summary != "" {
			summary += ", "
		}
		summary += fmt.Sprintf("%d file mới chưa được git theo dõi", added)
	}
	if summary != "" {
		lines = append(lines, " "+summary)
	}
	d.Stat, d.Patch = strings.Join(lines, "\n"), sb.String()
	if len(d.Patch) > maxBytes {
		d.Patch, d.Truncated = strings.ToValidUTF8(d.Patch[:maxBytes], ""), true
	}
	return d, nil
}

// Merge gộp branch vào nhánh đang checkout của repo; nếu xung đột thì hủy merge và trả lỗi, repo giữ nguyên.
func Merge(ctx context.Context, repo, branch, message string) error {
	args := []string{}
	if email, _ := git(ctx, repo, "config", "user.email"); strings.TrimSpace(email) == "" {
		args = append(args, "-c", "user.name=workbench", "-c", "user.email=workbench@localhost")
	}
	args = append(args, "merge", "--no-ff", "--no-edit", "-m", message, branch)
	if _, err := git(ctx, repo, args...); err != nil {
		git(ctx, repo, "merge", "--abort")
		return err
	}
	return nil
}

// RemoveWorktree gỡ worktree (kể cả khi còn thay đổi chưa commit) và dọn bản ghi worktree đã mất thư mục.
func RemoveWorktree(ctx context.Context, repo, path string) error {
	if _, err := os.Stat(path); err == nil {
		if _, err := git(ctx, repo, "worktree", "remove", "--force", path); err != nil {
			return err
		}
	}
	_, err := git(ctx, repo, "worktree", "prune")
	return err
}

// DeleteBranch xóa nhánh, kể cả khi chưa được merge.
func DeleteBranch(ctx context.Context, repo, branch string) error {
	_, err := git(ctx, repo, "branch", "-D", branch)
	return err
}
