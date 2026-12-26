// Package gitx bọc các lệnh git mà workbench dùng để cách ly và duyệt kết quả của từng task.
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

// CurrentBranch trả về tên nhánh đang checkout ("HEAD" nếu đang ở trạng thái detached).
func CurrentBranch(ctx context.Context, repo string) string {
	out, err := git(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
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
