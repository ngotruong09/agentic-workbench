//go:build !windows

package app

import (
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// portOwner chỉ tra được trên Windows; ở hệ khác thông báo lỗi sẽ không có tên chương trình giữ cổng.
func portOwner(string) (int, string) { return 0, "" }

// waitExit chờ tiến trình pid thoát, tối đa limit. Trả về true nếu nó đã thoát.
func waitExit(pid int, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		if err := syscall.Kill(pid, 0); err != nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// openURL mở url bằng trình duyệt mặc định.
func openURL(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Start()
	}
	return exec.Command("xdg-open", url).Start()
}
