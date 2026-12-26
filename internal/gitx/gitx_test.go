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

// DiffWorking thấy mọi thay đổi trong thư mục dự án so với mốc: phần đã commit sau mốc, phần chưa commit, file mới chưa
// được git theo dõi; bỏ qua file bị .gitignore; và không đụng vào index của repo.
func TestDiffWorkingSeesEverythingSinceBase(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t)
	base := Head(ctx, repo)
	if base != testutil.Git(t, repo, "rev-parse", "HEAD") {
		t.Fatalf("Head: %q", base)
	}
	if d, err := DiffWorking(ctx, repo, base, 1<<20); err != nil || d.Stat != "" || d.Patch != "" {
		t.Fatalf("repo chưa đổi gì: %+v %v", d, err)
	}

	testutil.Write(t, filepath.Join(repo, ".gitignore"), "*.log\n")
	testutil.Git(t, repo, "add", "-A")
	testutil.Git(t, repo, "commit", "-q", "-m", "đã commit sau mốc")
	testutil.Write(t, filepath.Join(repo, "README.md"), "# demo\nchưa commit\n")
	testutil.Write(t, filepath.Join(repo, "thư mục", "ghi chú.txt"), "file mới\n")
	testutil.Write(t, filepath.Join(repo, "rác.log"), "bỏ qua\n")
	before := testutil.Git(t, repo, "status", "--porcelain")

	d, err := DiffWorking(ctx, repo, base, 1<<20)
	if err != nil {
		t.Fatalf("DiffWorking: %v", err)
	}
	for _, want := range []string{"+*.log", "+chưa commit", "+file mới", "thư mục/ghi chú.txt"} {
		if !strings.Contains(d.Patch, want) {
			t.Errorf("patch thiếu %q:\n%s", want, d.Patch)
		}
	}
	if strings.Contains(d.Patch, "bỏ qua") || strings.Contains(d.Stat, "rác.log") {
		t.Errorf("file bị .gitignore bỏ qua không được hiện:\n%s", d.Stat)
	}
	if !strings.Contains(d.Stat, "thư mục/ghi chú.txt | file mới") || !strings.HasSuffix(d.Stat, "2 files changed, 2 insertions(+), 1 file mới chưa được git theo dõi") {
		t.Errorf("tóm tắt: %q", d.Stat)
	}
	if after := testutil.Git(t, repo, "status", "--porcelain"); after != before {
		t.Errorf("DiffWorking không được đổi trạng thái của repo: trước %q, sau %q", before, after)
	}
	if d, _ := DiffWorking(ctx, repo, base, 20); !d.Truncated || len(d.Patch) > 20 {
		t.Errorf("diff dài phải bị cắt: %+v", d)
	}

	// Repo chưa có commit nào: mốc là cây rỗng, mọi file đều là mới.
	empty := filepath.Join(t.TempDir(), "trống")
	testutil.Write(t, filepath.Join(empty, "a.txt"), "a\n")
	testutil.Git(t, empty, "init", "-q", "-b", "main")
	if d, err := DiffWorking(ctx, empty, Head(ctx, empty), 1<<20); err != nil || !strings.Contains(d.Patch, "+a") {
		t.Fatalf("repo chưa có commit: %+v %v", d, err)
	}
}
