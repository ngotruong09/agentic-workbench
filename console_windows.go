package main

import (
	"syscall"
	"unsafe"
)

// ownConsole báo cửa sổ console này chỉ có mỗi workbench, tức workbench được mở bằng cách bấm đúp chứ không phải gõ
// lệnh trong một terminal có sẵn. Cửa sổ như vậy đóng ngay khi workbench thoát.
func ownConsole() bool {
	var pids [4]uint32
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n == 1
}
