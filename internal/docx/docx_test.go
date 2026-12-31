package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"testing"
)

// file dựng một file zip trong bộ nhớ từ các phần có tên và nội dung cho sẵn, như một file .docx tối thiểu.
func file(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const head = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`
const tail = `</w:body></w:document>`

// Đoạn văn, xuống dòng, tab và bảng ra đúng dòng; chữ đã xóa, mã trường và đầu trang không được lấy.
func TestTextReadsParagraphsAndTables(t *testing.T) {
	body := head +
		`<w:p><w:r><w:t>Yêu cầu: sửa </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">nút Lưu</w:t></w:r></w:p>` +
		`<w:p/><w:p/>` +
		`<w:p><w:r><w:t>Dòng một</w:t><w:br/><w:t>dòng hai</w:t><w:tab/><w:t>sau tab</w:t></w:r></w:p>` +
		`<w:p><w:r><w:delText>chữ đã xóa</w:delText><w:instrText>PAGE</w:instrText></w:r></w:p>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Màn hình</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Lỗi</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>Đơn hàng</w:t></w:r></w:p><w:p><w:r><w:t>(trang 2)</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>A &amp; B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><w:t>Hết.</w:t></w:r></w:p>` + tail
	got, err := Text(file(t, map[string]string{"[Content_Types].xml": "<Types/>", "word/document.xml": body, "word/header1.xml": head + `<w:p><w:r><w:t>đầu trang</w:t></w:r></w:p>` + tail}))
	if err != nil {
		t.Fatal(err)
	}
	want := "Yêu cầu: sửa nút Lưu\n\nDòng một\ndòng hai\tsau tab\n\nMàn hình | Lỗi\nĐơn hàng (trang 2) | A & B\nHết."
	if got != want {
		t.Fatalf("chữ đọc được:\n%q\nmuốn:\n%q", got, want)
	}
}

// File mã hóa, file không phải Word và file hỏng được báo bằng lỗi riêng, không trả về chữ rác.
func TestTextRejectsUnreadableFiles(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"file bị mã hóa hoặc .doc cũ": {append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 64)...), ErrEncrypted},
		"không phải zip":              {[]byte("chỉ là chữ"), ErrNotDocx},
		"zip không có thân tài liệu":  {file(t, map[string]string{"xl/workbook.xml": "<a/>"}), ErrNotDocx},
		"thân tài liệu hỏng":          {file(t, map[string]string{"word/document.xml": head + `<w:p><w:r>`}), ErrNotDocx},
	} {
		if _, err := Text(c.data); !errors.Is(err, c.want) {
			t.Errorf("%s: lỗi %v, muốn %v", name, err, c.want)
		}
	}
}
