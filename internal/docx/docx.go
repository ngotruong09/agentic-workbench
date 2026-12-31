// Package docx lấy phần chữ của file Word (.docx) bằng thư viện chuẩn, để agent đọc được file Word người dùng đính kèm.
package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

const maxPartBytes = 32 << 20 // dung lượng đã giải nén của phần chữ trong file

// ErrNotDocx báo dữ liệu không phải file .docx đọc được.
var ErrNotDocx = errors.New("docx: không phải file .docx hợp lệ")

// ErrEncrypted báo file không phải zip mà là hộp chứa kiểu cũ của Office: file .docx đã bị mã hóa (đặt mật khẩu, hoặc
// nhãn bảo mật của tổ chức tự mã hóa khi Word lưu), hoặc file .doc đời cũ. Cả hai đều không đọc được ở đây.
var ErrEncrypted = errors.New("docx: file bị mã hóa hoặc là .doc đời cũ")

// oleMagic là 8 byte đầu của hộp chứa kiểu cũ của Office (Compound File Binary).
var oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// Text trả về phần chữ của thân tài liệu: mỗi đoạn một dòng, mỗi dòng của bảng một dòng với các ô cách nhau bằng " | ".
// Hình, đầu trang, chân trang và ghi chú không được lấy.
func Text(data []byte) (string, error) {
	if bytes.HasPrefix(data, oleMagic) {
		return "", ErrEncrypted
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", ErrNotDocx
	}
	var part *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			part = f
			break
		}
	}
	if part == nil {
		return "", ErrNotDocx
	}
	rc, err := part.Open()
	if err != nil {
		return "", ErrNotDocx
	}
	defer rc.Close()

	var out []byte
	inText := false
	cells := 0 // đang ở trong bao nhiêu ô bảng lồng nhau
	dec := xml.NewDecoder(io.LimitReader(rc, maxPartBytes))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", ErrNotDocx
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "t":
				inText = true
			case "tab":
				out = append(out, '\t')
			case "br", "cr":
				out = append(out, '\n')
			case "tc":
				cells++
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "t":
				inText = false
			case "p":
				// Trong ô bảng, các đoạn của cùng một ô nằm chung một dòng.
				if cells > 0 {
					out = append(out, ' ')
				} else {
					out = append(out, '\n')
				}
			case "tc":
				cells--
				out = append(bytes.TrimRight(out, " "), " | "...)
			case "tr":
				if cells == 0 {
					out = append(bytes.TrimSuffix(bytes.TrimRight(out, " "), []byte(" |")), '\n')
				}
			}
		case xml.CharData:
			if inText {
				out = append(out, el...)
			}
		}
	}

	// Bỏ khoảng trắng cuối dòng và gộp các dòng trống liền nhau thành một.
	var sb strings.Builder
	blank := true
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			if !blank {
				sb.WriteString("\n")
			}
			blank = true
			continue
		}
		sb.WriteString(line + "\n")
		blank = false
	}
	return strings.TrimSpace(sb.String()), nil
}
