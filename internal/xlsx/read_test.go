package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"testing"
	"time"
)

func zipOf(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range parts {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadGetsBackWhatWriteBookWrote(t *testing.T) {
	at := time.Date(2027, 3, 9, 14, 5, 0, 0, time.Local)
	var buf bytes.Buffer
	err := WriteBook(&buf,
		Sheet{Name: "Task", Cols: []Column{{Title: "Tiêu đề"}, {Title: "Giờ", AsText: true}, {Title: "Số"}}, Rows: [][]Cell{
			{Text("Sửa lỗi <đăng nhập> & \"thoát\""), Time(&at), Int(42)},
			{},
			{Text("Dòng hai\nxuống dòng"), Text("09/03/2027 14:05"), Decimal(1.5)},
		}},
		Sheet{Name: "Hướng dẫn", Cols: []Column{{Title: "Cột"}}, Rows: [][]Cell{{Text("ví dụ")}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	files := unzip(t, buf.Bytes())
	for _, name := range []string{"xl/worksheets/sheet1.xml", "xl/worksheets/sheet2.xml"} {
		if files[name] == "" {
			t.Fatalf("thiếu %s", name)
		}
	}

	table, err := Read(buf.Bytes(), "task", 0)
	if err != nil {
		t.Fatal(err)
	}
	if table.Sheet != "Task" || len(table.Rows) != 3 {
		t.Fatalf("sheet %q có %d dòng, muốn Task với 3 dòng (dòng trống bị bỏ)", table.Sheet, len(table.Rows))
	}
	head, first, second := table.Rows[0], table.Rows[1], table.Rows[2]
	if head.Line != 1 || head.Cell(0).Text != "Tiêu đề" || head.Cell(2).Text != "Số" {
		t.Errorf("dòng tiêu đề = %+v", head)
	}
	if first.Line != 2 || first.Cell(0).Text != `Sửa lỗi <đăng nhập> & "thoát"` {
		t.Errorf("dòng 2 = %+v", first)
	}
	if got, ok := SerialTime(first.Cell(1).Num, table.Date1904, time.Local); !first.Cell(1).IsNum || !ok || !got.Equal(at) {
		t.Errorf("ô ngày giờ đọc lại = %v (%v), muốn %v", got, ok, at)
	}
	if !first.Cell(2).IsNum || first.Cell(2).Num != 42 {
		t.Errorf("ô số = %+v", first.Cell(2))
	}
	if second.Line != 4 || second.Cell(0).Text != "Dòng hai\nxuống dòng" || second.Cell(1).IsNum || second.Cell(1).Text != "09/03/2027 14:05" {
		t.Errorf("dòng 4 = %+v", second)
	}
	if !second.Cell(9).Blank() {
		t.Error("ô ngoài dòng phải là ô trống")
	}

	// Không có sheet tên đó thì đọc sheet đầu; có thì đọc đúng sheet đó.
	if other, err := Read(buf.Bytes(), "Không có", 0); err != nil || other.Sheet != "Task" {
		t.Errorf("sheet mặc định = %q, %v", other.Sheet, err)
	}
	if guide, err := Read(buf.Bytes(), "HƯỚNG DẪN", 0); err != nil || guide.Sheet != "Hướng dẫn" || len(guide.Rows) != 2 {
		t.Errorf("sheet hướng dẫn = %+v, %v", guide, err)
	}
	if _, err := Read(buf.Bytes(), "Task", 2); !errors.Is(err, ErrTooManyRows) {
		t.Errorf("quá số dòng: lỗi = %v", err)
	}
}

// File do Excel lưu khác file do gói này ghi: chữ nằm trong bảng chữ dùng chung, sheet có tên file tùy ý, sheet ẩn,
// ô thiếu địa chỉ, chữ nhiều định dạng và ký tự viết dạng _xHHHH_.
func TestReadUnderstandsFilesSavedByExcel(t *testing.T) {
	raw := zipOf(t, map[string]string{
		"xl/workbook.xml": `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<workbookPr date1904="1"/><sheets>` +
			`<sheet name="Ẩn" sheetId="1" state="hidden" r:id="rId7"/><sheet name="Việc" sheetId="2" r:id="rId3"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId7" Type="x" Target="worksheets/sheet1.xml"/><Relationship Id="rId3" Type="x" Target="/xl/worksheets/data.xml"/></Relationships>`,
		"xl/sharedStrings.xml": `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<si><t>Tiêu đề</t></si>` +
			`<si><r><rPr><b/></rPr><t>Viết </t></r><r><t xml:space="preserve">báo cáo</t></r><rPh sb="0" eb="1"><t>bỏ</t></rPh></si>` +
			`<si><t>dòng một_x000D_
dòng hai</t></si><si><t>   </t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>sai sheet</t></is></c></row></sheetData></worksheet>`,
		"xl/worksheets/data.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
			`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="str"><f>"a"&amp;"b"</f><v>ab</v></c></row>` +
			`<row r="2" s="3"><c r="A2" s="3"/><c r="B2" t="s"><v>3</v></c></row>` +
			`<row r="5"><c t="s"><v>1</v></c><c t="s"><v>2</v></c><c><v>1.5</v></c><c t="b"><v>1</v></c><c r="ZZ5"><v>9</v></c></row>` +
			`<row><c r="B6" t="s"><v>99</v></c><c r="D6"><v>44000.25</v></c></row>` +
			`</sheetData><mergeCells><mergeCell ref="A1:B1"/></mergeCells></worksheet>`,
	})
	table, err := Read(raw, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if table.Sheet != "Việc" || !table.Date1904 || len(table.Rows) != 3 {
		t.Fatalf("đọc được sheet %q, date1904 %v, %d dòng: %+v", table.Sheet, table.Date1904, len(table.Rows), table.Rows)
	}
	head, body, last := table.Rows[0], table.Rows[1], table.Rows[2]
	if head.Line != 1 || head.Cell(0).Text != "Tiêu đề" || !head.Cell(1).Blank() || head.Cell(2).Text != "ab" {
		t.Errorf("dòng 1 = %+v", head)
	}
	// Dòng 2 chỉ có ô định dạng sẵn và ô toàn khoảng trắng nên bị bỏ.
	if body.Line != 5 || body.Cell(0).Text != "Viết báo cáo" || body.Cell(1).Text != "dòng một\ndòng hai" ||
		!body.Cell(2).IsNum || body.Cell(2).Num != 1.5 || body.Cell(3).Text != "TRUE" || len(body.Cells) != 4 {
		t.Errorf("dòng 5 = %+v", body)
	}
	if last.Line != 6 || !last.Cell(1).Blank() || last.Cell(3).Num != 44000.25 {
		t.Errorf("dòng 6 = %+v", last)
	}
}

func TestReadRejectsWhatIsNotAWorkbook(t *testing.T) {
	for name, raw := range map[string][]byte{
		"không phải zip":   []byte("Tiêu đề,Nội dung\nviệc,làm"),
		"zip khác":         zipOf(t, map[string]string{"readme.txt": "xin chào"}),
		"workbook hỏng":    zipOf(t, map[string]string{"xl/workbook.xml": `<workbook><sheets><sheet name="A"`}),
		"không có sheet":   zipOf(t, map[string]string{"xl/workbook.xml": `<workbook><sheets/></workbook>`}),
		"thiếu file sheet": zipOf(t, map[string]string{"xl/workbook.xml": `<workbook><sheets><sheet name="A" sheetId="1"/></sheets></workbook>`}),
		"sheet hỏng": zipOf(t, map[string]string{
			"xl/workbook.xml":          `<workbook><sheets><sheet name="A" sheetId="1"/></sheets></workbook>`,
			"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row r="1"><c r="A1"><v>1</v>`,
		}),
	} {
		if _, err := Read(raw, "", 0); !errors.Is(err, ErrNotXLSX) {
			t.Errorf("%s: lỗi = %v, muốn ErrNotXLSX", name, err)
		}
	}
}

func TestReadTellsAnEncryptedFileApart(t *testing.T) {
	// File .xlsx đã mã hóa và file .xls cũ đều bắt đầu bằng 8 byte này, không phải bằng chữ ký của zip.
	raw := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 504)...)
	if _, err := Read(raw, "", 0); !errors.Is(err, ErrEncrypted) {
		t.Errorf("lỗi = %v, muốn ErrEncrypted", err)
	}
}

func TestSerialTime(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	for _, c := range []struct {
		serial   float64
		date1904 bool
		want     time.Time
	}{
		{61, false, time.Date(1900, 3, 1, 0, 0, 0, 0, loc)},
		{46748, false, time.Date(2027, 12, 27, 0, 0, 0, 0, loc)},
		{46748.58680555555, false, time.Date(2027, 12, 27, 14, 5, 0, 0, loc)}, // 14:05 lưu thiếu một chút: làm tròn tới giây
		{46748.999999999, false, time.Date(2027, 12, 28, 0, 0, 0, 0, loc)},
		{0.5, true, time.Date(1904, 1, 1, 12, 0, 0, 0, loc)},
	} {
		got, ok := SerialTime(c.serial, c.date1904, loc)
		if !ok || !got.Equal(c.want) {
			t.Errorf("SerialTime(%v, %v) = %v (%v), muốn %v", c.serial, c.date1904, got, ok, c.want)
		}
	}
	for _, bad := range []float64{-1, 0, 60, 2958466, 1e12} {
		if _, ok := SerialTime(bad, false, loc); ok {
			t.Errorf("SerialTime(%v) phải báo ngoài khoảng", bad)
		}
	}
}
