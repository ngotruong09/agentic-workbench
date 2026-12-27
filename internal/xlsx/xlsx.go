// Package xlsx ghi và đọc bảng dữ liệu trong file Excel (.xlsx), chỉ dùng thư viện chuẩn.
//
// File .xlsx là một file zip chứa vài file XML. Phần ghi chỉ viết mức tối thiểu mà Excel, LibreOffice và Google Sheets
// đều đọc được: mỗi sheet có dòng tiêu đề in đậm được ghim, bộ lọc trên dòng tiêu đề, và ba kiểu ô là chữ, số, ngày giờ.
// Phần đọc (read.go) lấy giá trị các ô của một sheet, kể cả file do Excel lưu.
package xlsx

import (
	"archive/zip"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxCell là số ký tự tối đa Excel nhận trong một ô.
const maxCell = 32767

type kind int

const (
	kindEmpty kind = iota
	kindText
	kindInt
	kindDecimal
	kindTime
	kindDate
	kindFixed
)

// Cell là một ô. Giá trị zero là ô trống.
type Cell struct {
	kind kind
	text string
	num  float64
}

// Text là ô chữ. Chuỗi rỗng cho ô trống.
func Text(s string) Cell {
	if s == "" {
		return Cell{}
	}
	return Cell{kind: kindText, text: s}
}

// Int là ô số nguyên, hiện có dấu phân cách hàng nghìn.
func Int(n int64) Cell { return Cell{kind: kindInt, num: float64(n)} }

// Decimal là ô số thập phân, hiện 4 chữ số sau dấu phẩy.
func Decimal(f float64) Cell { return Cell{kind: kindDecimal, num: f} }

// Fixed là ô số thập phân hiện 1 chữ số sau dấu phẩy, dùng cho số giờ, số ngày, tỷ lệ phần trăm.
func Fixed(f float64) Cell { return Cell{kind: kindFixed, num: f} }

// Time là ô ngày giờ theo giờ địa phương của t. Con trỏ nil hoặc thời điểm zero cho ô trống.
func Time(t *time.Time) Cell {
	if t == nil || t.IsZero() {
		return Cell{}
	}
	// Excel đếm ngày từ 30/12/1899 và không biết múi giờ, nên ghi đúng giờ đồng hồ của t.
	_, offset := t.Zone()
	return Cell{kind: kindTime, num: float64(t.Unix()+int64(offset))/86400 + 25569}
}

// Date là ô ngày không kèm giờ, theo giờ địa phương của t. Con trỏ nil hoặc thời điểm zero cho ô trống.
func Date(t *time.Time) Cell {
	c := Time(t)
	if c.kind == kindTime {
		c.kind = kindDate
	}
	return c
}

// Column là một cột: tiêu đề và độ rộng tính bằng số ký tự.
type Column struct {
	Title string
	Width float64
	// AsText đặt cả cột ở định dạng Text, kể cả các ô còn trống: Excel giữ nguyên chữ người dùng gõ thay vì tự đổi
	// thành ngày hay số theo ngôn ngữ của máy. Dùng cho cột để người dùng điền.
	AsText bool
}

// Sheet là một sheet: tên, các cột và các dòng dữ liệu. Dòng ngắn hơn số cột thì các ô còn lại để trống; ô thừa bị bỏ.
type Sheet struct {
	Name string
	Cols []Column
	Rows [][]Cell
}

// Số thứ tự kiểu ô trong styles.xml (cellXfs).
const (
	styleHeader  = 1
	styleTime    = 2
	styleInt     = 3
	styleDecimal = 4
	styleDate    = 5
	styleText    = 6
	styleFixed   = 7
)

const header = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

const rootRels = header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
	`</Relationships>`

const styles = header + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
	`<numFmts count="4"><numFmt numFmtId="164" formatCode="dd/mm/yyyy hh:mm"/><numFmt numFmtId="165" formatCode="#,##0.0000"/>` +
	`<numFmt numFmtId="166" formatCode="dd/mm/yyyy"/><numFmt numFmtId="167" formatCode="#,##0.0"/></numFmts>` +
	`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
	`<fills count="3"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FFE5EBF3"/><bgColor indexed="64"/></patternFill></fill></fills>` +
	`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs count="8">` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
	`<xf numFmtId="0" fontId="1" fillId="2" borderId="0" xfId="0" applyFont="1" applyFill="1"/>` +
	`<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
	`<xf numFmtId="3" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
	`<xf numFmtId="165" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
	`<xf numFmtId="166" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
	`<xf numFmtId="49" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
	`<xf numFmtId="167" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
	`</cellXfs>` +
	`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>` +
	`</styleSheet>`

// Write ghi một file .xlsx có một sheet tên sheet: dòng đầu là tiêu đề các cột, mỗi phần tử của rows là một dòng.
// Dòng ngắn hơn số cột thì các ô còn lại để trống; ô thừa bị bỏ.
func Write(w io.Writer, sheet string, cols []Column, rows [][]Cell) error {
	return WriteBook(w, Sheet{Name: sheet, Cols: cols, Rows: rows})
}

// WriteBook ghi một file .xlsx gồm các sheet theo thứ tự đã cho; sheet đầu là sheet mở ra khi mở file.
func WriteBook(w io.Writer, sheets ...Sheet) error {
	if len(sheets) == 0 {
		return fmt.Errorf("xlsx: file không có sheet nào")
	}
	names := make([]string, len(sheets))
	for i, sh := range sheets {
		if len(sh.Cols) == 0 {
			return fmt.Errorf("xlsx: bảng không có cột nào")
		}
		names[i] = sheetName(sh.Name)
		for _, earlier := range names[:i] {
			if strings.EqualFold(earlier, names[i]) {
				return fmt.Errorf("xlsx: hai sheet trùng tên %q", names[i])
			}
		}
	}
	zw := zip.NewWriter(w)
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", contentTypes(len(sheets))},
		{"_rels/.rels", rootRels},
		{"xl/workbook.xml", workbook(names)},
		{"xl/_rels/workbook.xml.rels", workbookRels(len(sheets))},
		{"xl/styles.xml", styles},
	}
	for _, p := range parts {
		f, err := zw.Create(p.name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(f, p.body); err != nil {
			return err
		}
	}
	for i, sh := range sheets {
		f, err := zw.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1))
		if err != nil {
			return err
		}
		if err := writeSheet(f, sh.Cols, sh.Rows); err != nil {
			return err
		}
	}
	return zw.Close()
}

func contentTypes(sheets int) string {
	var sb strings.Builder
	sb.WriteString(header + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)
	for i := 1; i <= sheets; i++ {
		fmt.Fprintf(&sb, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i)
	}
	sb.WriteString(`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`)
	return sb.String()
}

// workbookRels nối workbook với từng sheet (rId1, rId2, …) và với bảng kiểu ô (rId kế tiếp).
func workbookRels(sheets int) string {
	var sb strings.Builder
	sb.WriteString(header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := 1; i <= sheets; i++ {
		fmt.Fprintf(&sb, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, i, i)
	}
	fmt.Fprintf(&sb, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`, sheets+1)
	return sb.String()
}

// workbook nhận tên sheet đã qua sheetName.
func workbook(names []string) string {
	var sb strings.Builder
	sb.WriteString(header + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`)
	for i, name := range names {
		fmt.Fprintf(&sb, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, escape(name), i+1, i+1)
	}
	sb.WriteString(`</sheets></workbook>`)
	return sb.String()
}

// sheetName bỏ các ký tự Excel cấm trong tên sheet và cắt còn 31 ký tự.
func sheetName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) {
			return -1
		}
		return r
	}, s)
	s = strings.Trim(strings.TrimSpace(s), "'")
	if r := []rune(s); len(r) > 31 {
		s = string(r[:31])
	}
	if s == "" {
		return "Sheet1"
	}
	return s
}

func writeSheet(w io.Writer, cols []Column, rows [][]Cell) error {
	var sb strings.Builder
	sb.WriteString(header)
	sb.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	// Ghim dòng tiêu đề để cuộn xuống vẫn thấy tên cột.
	sb.WriteString(`<sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`)
	sb.WriteString(`<cols>`)
	for i, c := range cols {
		width := c.Width
		if width <= 0 {
			width = 12
		}
		style := ""
		if c.AsText {
			style = fmt.Sprintf(` style="%d"`, styleText)
		}
		fmt.Fprintf(&sb, `<col min="%d" max="%d" width="%s"%s customWidth="1"/>`, i+1, i+1, strconv.FormatFloat(width, 'f', -1, 64), style)
	}
	sb.WriteString(`</cols><sheetData>`)
	if _, err := io.WriteString(w, sb.String()); err != nil {
		return err
	}

	sb.Reset()
	sb.WriteString(`<row r="1">`)
	for i, c := range cols {
		textCell(&sb, ref(i, 1), c.Title, styleHeader)
	}
	sb.WriteString(`</row>`)
	for n, row := range rows {
		line := n + 2
		fmt.Fprintf(&sb, `<row r="%d">`, line)
		for i, c := range row {
			if i >= len(cols) {
				break
			}
			switch c.kind {
			case kindText:
				style := 0
				if cols[i].AsText {
					style = styleText
				}
				textCell(&sb, ref(i, line), c.text, style)
			case kindInt:
				numCell(&sb, ref(i, line), c.num, styleInt)
			case kindDecimal:
				numCell(&sb, ref(i, line), c.num, styleDecimal)
			case kindTime:
				numCell(&sb, ref(i, line), c.num, styleTime)
			case kindDate:
				numCell(&sb, ref(i, line), c.num, styleDate)
			case kindFixed:
				numCell(&sb, ref(i, line), c.num, styleFixed)
			}
		}
		sb.WriteString(`</row>`)
		// Ghi dần ra để bảng lớn không nằm trọn trong bộ nhớ.
		if sb.Len() > 64<<10 {
			if _, err := io.WriteString(w, sb.String()); err != nil {
				return err
			}
			sb.Reset()
		}
	}
	sb.WriteString(`</sheetData>`)
	fmt.Fprintf(&sb, `<autoFilter ref="A1:%s"/>`, ref(len(cols)-1, len(rows)+1))
	sb.WriteString(`</worksheet>`)
	_, err := io.WriteString(w, sb.String())
	return err
}

func textCell(sb *strings.Builder, ref, text string, style int) {
	sb.WriteString(`<c r="` + ref + `" t="inlineStr"`)
	if style != 0 {
		sb.WriteString(` s="` + strconv.Itoa(style) + `"`)
	}
	sb.WriteString(`><is><t xml:space="preserve">` + escape(clip(text)) + `</t></is></c>`)
}

func numCell(sb *strings.Builder, ref string, v float64, style int) {
	sb.WriteString(`<c r="` + ref + `" s="` + strconv.Itoa(style) + `"><v>` + strconv.FormatFloat(v, 'f', -1, 64) + `</v></c>`)
}

// ref trả về địa chỉ ô kiểu A1 của cột col (tính từ 0) ở dòng row (tính từ 1).
func ref(col, row int) string {
	name := ""
	for n := col + 1; n > 0; n = (n - 1) / 26 {
		name = string(rune('A'+(n-1)%26)) + name
	}
	return name + strconv.Itoa(row)
}

// clip cắt chuỗi về giới hạn số ký tự của một ô Excel.
func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxCell {
		return s
	}
	return string([]rune(s)[:maxCell-1]) + "…"
}

// escape viết chuỗi cho an toàn trong XML: thay ký tự đặc biệt và bỏ ký tự điều khiển mà XML 1.0 không cho phép.
func escape(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			sb.WriteString("&amp;")
		case r == '<':
			sb.WriteString("&lt;")
		case r == '>':
			sb.WriteString("&gt;")
		case r == '"':
			sb.WriteString("&quot;")
		case r == '\r':
			// Xuống dòng kiểu Windows: giữ \n là đủ, \r để nguyên sẽ hiện thành ký tự lạ trong Excel.
		case r == '\t' || r == '\n':
			sb.WriteRune(r)
		case r < 0x20 || r == 0xFFFE || r == 0xFFFF || r == utf8.RuneError:
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}
