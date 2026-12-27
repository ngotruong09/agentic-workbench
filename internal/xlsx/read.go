package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Giới hạn khi đọc, để một file hỏng hoặc cố tình phình to không chiếm hết bộ nhớ.
const (
	maxPartBytes = 32 << 20 // dung lượng đã giải nén của một file XML trong zip
	maxReadCols  = 200      // ô ở cột xa hơn bị bỏ qua
)

// ErrNotXLSX báo dữ liệu không phải file .xlsx đọc được.
var ErrNotXLSX = errors.New("xlsx: không phải file .xlsx hợp lệ")

// ErrEncrypted báo file không phải zip mà là hộp chứa kiểu cũ của Office: file .xlsx đã bị mã hóa (đặt mật khẩu, hoặc
// nhãn bảo mật của tổ chức tự mã hóa khi Excel lưu), hoặc file .xls đời cũ. Cả hai đều không đọc được ở đây.
var ErrEncrypted = errors.New("xlsx: file bị mã hóa hoặc là .xls đời cũ")

// oleMagic là 8 byte đầu của hộp chứa kiểu cũ của Office (Compound File Binary).
var oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// ErrTooManyRows báo sheet có nhiều dòng có dữ liệu hơn mức cho phép.
var ErrTooManyRows = errors.New("xlsx: sheet có quá nhiều dòng")

// Value là giá trị của một ô đọc từ file. Giá trị zero là ô trống.
type Value struct {
	// Text là chữ trong ô. Với ô số, đây là cách Excel lưu con số đó.
	Text string
	// Num là giá trị của ô số; chỉ có nghĩa khi IsNum. Ô ngày giờ cũng là ô số: Excel lưu số ngày, xem SerialTime.
	Num   float64
	IsNum bool
}

// Blank cho biết ô không có gì ngoài khoảng trắng.
func (v Value) Blank() bool { return !v.IsNum && strings.TrimSpace(v.Text) == "" }

// Row là một dòng có dữ liệu của sheet. Cells[i] là ô ở cột thứ i (A là 0); các ô trống cuối dòng không có mặt.
type Row struct {
	Line  int // số dòng như Excel hiện, tính từ 1
	Cells []Value
}

// Cell trả về ô ở cột col (tính từ 0), ô trống nếu dòng không dài tới đó.
func (r Row) Cell(col int) Value {
	if col < 0 || col >= len(r.Cells) {
		return Value{}
	}
	return r.Cells[col]
}

// Table là nội dung một sheet: các dòng có dữ liệu theo thứ tự từ trên xuống, dòng trống bị bỏ.
type Table struct {
	Sheet string // tên sheet đã đọc
	Rows  []Row
	// Date1904 cho biết file đếm ngày từ năm 1904 (file tạo trên Excel for Mac đời cũ); truyền cho SerialTime.
	Date1904 bool
}

// Read đọc một sheet của file .xlsx trong data: sheet tên prefer (không phân biệt hoa thường) nếu có, không thì sheet
// đầu tiên không bị ẩn. Sheet có hơn maxRows dòng có dữ liệu thì trả về ErrTooManyRows; maxRows <= 0 là không giới hạn.
func Read(data []byte, prefer string, maxRows int) (Table, error) {
	if bytes.HasPrefix(data, oleMagic) {
		return Table{}, ErrEncrypted
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Table{}, ErrNotXLSX
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[strings.ToLower(strings.TrimPrefix(f.Name, "/"))] = f
	}
	open := func(name string) (io.ReadCloser, error) {
		f, ok := files[strings.ToLower(name)]
		if !ok {
			return nil, ErrNotXLSX
		}
		rc, err := f.Open()
		if err != nil {
			return nil, ErrNotXLSX
		}
		return struct {
			io.Reader
			io.Closer
		}{io.LimitReader(rc, maxPartBytes), rc}, nil
	}

	wb, err := readWorkbook(open)
	if err != nil {
		return Table{}, err
	}
	pick := -1
	for i, sh := range wb.sheets {
		if prefer != "" && strings.EqualFold(sh.name, prefer) {
			pick = i
			break
		}
		if pick < 0 && !sh.hidden {
			pick = i
		}
	}
	if pick < 0 {
		pick = 0
	}
	var shared []string
	if _, ok := files["xl/sharedstrings.xml"]; ok {
		rc, err := open("xl/sharedStrings.xml")
		if err != nil {
			return Table{}, err
		}
		shared, err = readSharedStrings(rc)
		rc.Close()
		if err != nil {
			return Table{}, err
		}
	}
	rc, err := open(wb.sheets[pick].part)
	if err != nil {
		return Table{}, err
	}
	defer rc.Close()
	rows, err := readSheet(rc, shared, maxRows)
	if err != nil {
		return Table{}, err
	}
	return Table{Sheet: wb.sheets[pick].name, Rows: rows, Date1904: wb.date1904}, nil
}

type bookSheet struct {
	name   string
	part   string // đường dẫn file XML của sheet trong zip
	hidden bool
}

type book struct {
	sheets   []bookSheet
	date1904 bool
}

func attr(el xml.StartElement, local string) string {
	for _, a := range el.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// readWorkbook đọc danh sách sheet và file XML của từng sheet.
func readWorkbook(open func(string) (io.ReadCloser, error)) (book, error) {
	// Bảng quan hệ của workbook: r:id của sheet -> file XML.
	targets := map[string]string{}
	if rc, err := open("xl/_rels/workbook.xml.rels"); err == nil {
		dec := xml.NewDecoder(rc)
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "Relationship" {
				target := attr(el, "Target")
				if strings.HasPrefix(target, "/") {
					target = strings.TrimPrefix(target, "/")
				} else {
					target = path.Join("xl", target)
				}
				targets[attr(el, "Id")] = target
			}
		}
		rc.Close()
	}

	rc, err := open("xl/workbook.xml")
	if err != nil {
		return book{}, err
	}
	defer rc.Close()
	var wb book
	dec := xml.NewDecoder(rc)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return book{}, ErrNotXLSX
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch el.Name.Local {
		case "workbookPr":
			v := attr(el, "date1904")
			wb.date1904 = v == "1" || v == "true"
		case "sheet":
			sh := bookSheet{name: attr(el, "name"), hidden: attr(el, "state") != "" && attr(el, "state") != "visible"}
			// Thuộc tính r:id: tên cục bộ là "id", khác với sheetId.
			for _, a := range el.Attr {
				if a.Name.Local == "id" && a.Name.Space != "" {
					sh.part = targets[a.Value]
				}
			}
			if sh.part == "" {
				sh.part = fmt.Sprintf("xl/worksheets/sheet%d.xml", len(wb.sheets)+1)
			}
			wb.sheets = append(wb.sheets, sh)
		}
	}
	if len(wb.sheets) == 0 {
		return book{}, ErrNotXLSX
	}
	return wb, nil
}

// richText đọc phần chữ của một phần tử chứa chữ có định dạng (si hoặc is), khi bộ đọc vừa qua thẻ mở của nó:
// nối các <t> lại, bỏ phần phiên âm (rPh) mà Excel thêm cho chữ Nhật.
func richText(dec *xml.Decoder) (string, error) {
	var sb strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "rPh", "phoneticPr":
				if err := dec.Skip(); err != nil {
					return "", err
				}
			case "t":
				s, err := charData(dec)
				if err != nil {
					return "", err
				}
				sb.WriteString(s)
			}
		case xml.EndElement:
			if t.Name.Local == "si" || t.Name.Local == "is" {
				return unescape(sb.String()), nil
			}
		}
	}
}

// charData đọc chữ bên trong phần tử hiện tại cho tới thẻ đóng của nó.
func charData(dec *xml.Decoder) (string, error) {
	var sb strings.Builder
	for depth := 1; depth > 0; {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			sb.Write(t)
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	return sb.String(), nil
}

var escapedChar = regexp.MustCompile(`_x[0-9A-Fa-f]{4}_`)

// unescape đổi các ký tự Excel viết dạng _xHHHH_ (ví dụ _x000D_ cho \r) về ký tự thật, rồi bỏ \r.
func unescape(s string) string {
	if strings.Contains(s, "_x") {
		s = escapedChar.ReplaceAllStringFunc(s, func(m string) string {
			n, err := strconv.ParseUint(m[2:6], 16, 32)
			if err != nil {
				return m
			}
			return string(rune(n))
		})
	}
	return strings.ReplaceAll(s, "\r", "")
}

func readSharedStrings(r io.Reader) ([]string, error) {
	var out []string
	dec := xml.NewDecoder(r)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, ErrNotXLSX
		}
		if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "si" {
			s, err := richText(dec)
			if err != nil {
				return nil, ErrNotXLSX
			}
			out = append(out, s)
		}
	}
}

// column đọc số thứ tự cột (A là 0) từ địa chỉ ô kiểu "BC12"; -1 nếu địa chỉ không có chữ cái cột.
func column(ref string) int {
	n := 0
	for _, r := range ref {
		switch {
		case r >= 'A' && r <= 'Z':
			n = n*26 + int(r-'A') + 1
		case r >= 'a' && r <= 'z':
			n = n*26 + int(r-'a') + 1
		default:
			return n - 1
		}
		if n > 1<<20 {
			return n - 1
		}
	}
	return n - 1
}

func readSheet(r io.Reader, shared []string, maxRows int) ([]Row, error) {
	var (
		rows  []Row
		line  int     // dòng đang đọc
		cells []Value // các ô của dòng đang đọc
		col   = -1    // cột của ô đang đọc
		typ   string  // kiểu của ô đang đọc (thuộc tính t)
		val   Value   // giá trị của ô đang đọc
		inRow bool
	)
	dec := xml.NewDecoder(r)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, ErrNotXLSX
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				line++
				if n, err := strconv.Atoi(attr(t, "r")); err == nil && n >= line {
					line = n
				}
				cells, col, inRow = nil, -1, true
			case "c":
				if !inRow {
					continue
				}
				col++
				if n := column(attr(t, "r")); n >= col {
					col = n
				}
				typ, val = attr(t, "t"), Value{}
			case "v":
				if !inRow {
					continue
				}
				s, err := charData(dec)
				if err != nil {
					return nil, ErrNotXLSX
				}
				val = cellValue(typ, s, shared)
			case "is":
				if !inRow {
					continue
				}
				s, err := richText(dec)
				if err != nil {
					return nil, ErrNotXLSX
				}
				val = Value{Text: s}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "c":
				if inRow && !val.Blank() && col < maxReadCols {
					for len(cells) < col {
						cells = append(cells, Value{})
					}
					cells = append(cells, val)
				}
				val = Value{}
			case "row":
				inRow = false
				if len(cells) == 0 {
					continue
				}
				if maxRows > 0 && len(rows) >= maxRows {
					return nil, ErrTooManyRows
				}
				rows = append(rows, Row{Line: line, Cells: cells})
			case "sheetData":
				return rows, nil
			}
		}
	}
}

// cellValue đổi nội dung thẻ <v> của một ô kiểu typ thành giá trị.
func cellValue(typ, v string, shared []string) Value {
	switch typ {
	case "s":
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && i >= 0 && i < len(shared) {
			return Value{Text: shared[i]}
		}
		return Value{}
	case "str", "inlineStr", "e", "d":
		return Value{Text: unescape(v)}
	case "b":
		if strings.TrimSpace(v) == "1" {
			return Value{Text: "TRUE"}
		}
		return Value{Text: "FALSE"}
	}
	v = strings.TrimSpace(v)
	if n, err := strconv.ParseFloat(v, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
		return Value{Text: v, Num: n, IsNum: true}
	}
	return Value{Text: v}
}

// SerialTime đổi một ô ngày giờ (Excel lưu là số ngày, phần lẻ là giờ trong ngày) thành giờ đồng hồ đó tại loc, làm tròn
// tới giây. date1904 lấy từ Table.Date1904. Trả về false nếu số nằm ngoài khoảng ngày Excel dùng (1/3/1900 đến năm 9999).
func SerialTime(serial float64, date1904 bool, loc *time.Location) (time.Time, bool) {
	year, day := 1899, 30 // Excel đếm từ 30/12/1899 (đúng với mọi ngày từ 1/3/1900)
	month := time.December
	if date1904 {
		year, month, day = 1904, time.January, 1
	} else if serial < 61 {
		return time.Time{}, false
	}
	if serial < 0 || serial >= 2958466 {
		return time.Time{}, false
	}
	secs := int64(math.Round(serial * 86400))
	days, rest := int(secs/86400), int(secs%86400)
	return time.Date(year, month, day+days, rest/3600, rest%3600/60, rest%60, 0, loc), true
}
