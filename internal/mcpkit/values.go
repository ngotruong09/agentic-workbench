package mcpkit

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Args là tham số của một lời gọi tool. Model có khi gửi số dưới dạng chuỗi và ngược lại, nên các hàm đọc đều nhận cả hai.
type Args map[string]any

// Str đọc một tham số dạng chữ (hoặc số), đã bỏ khoảng trắng hai đầu.
func (a Args) Str(key string) string { return strings.TrimSpace(Text(a[key])) }

// Num đọc một số nguyên; thiếu hoặc không phải số thì trả về fallback.
func (a Args) Num(key string, fallback int) int {
	if n, err := strconv.Atoi(a.Str(key)); err == nil {
		return n
	}
	return fallback
}

// Flag đọc một tham số đúng/sai.
func (a Args) Flag(key string) bool {
	b, err := strconv.ParseBool(a.Str(key))
	return err == nil && b
}

// ID đọc số của một ticket hay issue: chỉ gồm chữ số, có thể có dấu # đứng trước.
func (a Args) ID(key string) (string, error) {
	s := strings.TrimPrefix(a.Str(key), "#")
	if n, err := strconv.ParseUint(s, 10, 63); err != nil || n == 0 {
		return "", fmt.Errorf("thiếu %s: số của ticket", key)
	}
	return s, nil
}

// Strs đọc một danh sách chuỗi: mảng, hoặc một chuỗi ngăn bằng dấu phẩy.
func (a Args) Strs(key string) []string {
	var out []string
	switch v := a[key].(type) {
	case []any:
		for _, it := range v {
			if s := strings.TrimSpace(Text(it)); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// Text đổi một giá trị JSON đơn (chuỗi, số, đúng/sai) thành chuỗi; thứ khác thành rỗng.
func Text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// Clip cắt chuỗi còn tối đa n ký tự, có dấu báo đã cắt.
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf("… (đã cắt, còn %d ký tự)", len(r)-n)
}

// Compact bỏ các trường trống để kết quả gọn.
func Compact(m map[string]any) map[string]any {
	for key, v := range m {
		switch x := v.(type) {
		case nil:
			delete(m, key)
		case string:
			if x == "" {
				delete(m, key)
			}
		}
	}
	return m
}

// Objects trả về các phần tử là object của một mảng JSON.
func Objects(v any) []map[string]any {
	list, _ := v.([]any)
	var out []map[string]any
	for _, it := range list {
		if o, ok := it.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

// Name lấy tên của một giá trị kiểu {"id", "name"} (trạng thái, project, category…); chuỗi thì giữ nguyên.
func Name(v any) string {
	if m, ok := v.(map[string]any); ok {
		return Text(m["name"])
	}
	return Text(v)
}

// Names lấy tên của từng phần tử trong một mảng; kết quả không bao giờ là nil.
func Names(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, it := range list {
		if s := Name(it); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Bảng bỏ dấu tiếng Việt, để tìm "loi dang nhap" ra "Lỗi đăng nhập".
var accents = func() *strings.Replacer {
	groups := map[string]string{
		"a": "àáạảãâầấậẩẫăằắặẳẵ", "e": "èéẹẻẽêềếệểễ", "i": "ìíịỉĩ", "o": "òóọỏõôồốộổỗơờớợởỡ", "u": "ùúụủũưừứựửữ", "y": "ỳýỵỷỹ", "d": "đ",
	}
	var pairs []string
	for plain, marked := range groups {
		for _, r := range marked {
			pairs = append(pairs, string(r), plain)
		}
	}
	return strings.NewReplacer(pairs...)
}()

// Fold đưa chuỗi về chữ thường, không dấu, khoảng trắng gọn, để so sánh.
func Fold(s string) string {
	return accents.Replace(strings.ToLower(strings.Join(strings.Fields(s), " ")))
}

// Truthy đọc một giá trị kiểu bật/tắt: 1, true, yes, on (không phân biệt hoa thường) là bật.
func Truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// FirstNonEmpty trả về chuỗi đầu tiên không trống.
func FirstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
