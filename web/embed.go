// Package web nhúng giao diện React đã build (web/dist) vào binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist trả về nội dung thư mục dist. Trước khi build giao diện, nó chỉ có file giữ chỗ.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
