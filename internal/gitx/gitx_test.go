package gitx

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"workbench/internal/testutil"
)

func TestWorktreeCommitDiffMerge(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")

	root, err := RepoRoot(ctx, repo)
	if err != nil || filepath.Base(root) != "repo" {
		t.Fatalf("RepoRoot: %q %v", root, err)
	}
	if _, err := RepoRoot(ctx, t.TempDir()); err == nil {
		t.Fatal("RepoRoot của thư mục không phải repo phải lỗi")
	}

	base, err := AddWorktree(ctx, repo, wt, "workbench/task-1")
	if err != nil {
		t.Fatalf("AddWorktree: %v", err)
	}
	if head := testutil.Git(t, repo, "rev-parse", "HEAD"); base != head {
		t.Fatalf("base = %s, muốn %s", base, head)
	}

	if committed, err := CommitAll(ctx, wt, "rỗng"); err != nil || committed {
		t.Fatalf("CommitAll khi chưa đổi gì: %v %v", committed, err)
	}
	testutil.Write(t, filepath.Join(wt, "ghi chú.txt"), "xin chào\n")
	testutil.Write(t, filepath.Join(wt, "README.md"), "# demo\nthêm dòng\n")
	if committed, err := CommitAll(ctx, wt, "thay đổi"); err != nil || !committed {
		t.Fatalf("CommitAll: %v %v", committed, err)
	}

	d, err := DiffSince(ctx, wt, base, 1<<20)
	if err != nil {
		t.Fatalf("DiffSince: %v", err)
	}
	if !strings.Contains(d.Patch, "+xin chào") || !strings.Contains(d.Patch, "+thêm dòng") || !strings.Contains(d.Stat, "ghi chú.txt") || d.Truncated {
		t.Fatalf("diff thiếu nội dung: %+v", d)
	}
	if small, _ := DiffSince(ctx, wt, base, 20); !small.Truncated || len(small.Patch) > 20 {
		t.Fatalf("diff phải bị cắt: %+v", small)
	}

	// Repo gốc chưa bị đụng tới cho tới khi merge.
	if testutil.Exists(filepath.Join(repo, "ghi chú.txt")) {
		t.Fatal("file mới không được xuất hiện ở repo gốc trước khi merge")
	}
	if err := Merge(ctx, repo, "workbench/task-1", "Merge task 1"); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if got := testutil.Read(t, filepath.Join(repo, "ghi chú.txt")); got != "xin chào\n" {
		t.Fatalf("nội dung sau merge: %q", got)
	}
	if CurrentBranch(ctx, repo) != "main" {
		t.Fatalf("nhánh hiện tại: %s", CurrentBranch(ctx, repo))
	}

	if err := RemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
	if testutil.Exists(wt) {
		t.Fatal("worktree vẫn còn")
	}
	if err := DeleteBranch(ctx, repo, "workbench/task-1"); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	if out := testutil.Git(t, repo, "branch", "--list", "workbench/*"); out != "" {
		t.Fatalf("nhánh vẫn còn: %s", out)
	}
}

func TestMergeConflictLeavesRepoUntouched(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	if _, err := AddWorktree(ctx, repo, wt, "workbench/task-2"); err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, filepath.Join(wt, "README.md"), "# agent sửa\n")
	if _, err := CommitAll(ctx, wt, "agent"); err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, filepath.Join(repo, "README.md"), "# người sửa\n")
	testutil.Git(t, repo, "commit", "-qam", "người")
	head := testutil.Git(t, repo, "rev-parse", "HEAD")

	if err := Merge(ctx, repo, "workbench/task-2", "Merge task 2"); err == nil {
		t.Fatal("merge xung đột phải trả lỗi")
	}
	if got := testutil.Git(t, repo, "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD đổi sau merge lỗi: %s → %s", head, got)
	}
	if status := testutil.Git(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("repo không sạch sau khi hủy merge: %s", status)
	}
	if got := testutil.Read(t, filepath.Join(repo, "README.md")); got != "# người sửa\n" {
		t.Fatalf("file bị đổi: %q", got)
	}
}
