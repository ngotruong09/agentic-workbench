//go:build !windows

package main

// ownConsole chỉ có nghĩa trên Windows, nơi bấm đúp vào file chạy mở ra một cửa sổ console riêng.
func ownConsole() bool { return false }
