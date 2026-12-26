package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

type sheetXML struct {
	Cols []struct {
		Width float64 `xml:"width,attr"`
	} `xml:"cols>col"`
	Rows []struct {
		R     int `xml:"r,attr"`
		Cells []struct {
			R string `xml:"r,attr"`
			T string `xml:"t,attr"`
			S int    `xml:"s,attr"`
			V string `xml:"v"`
			I string `xml:"is>t"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
	Filter struct {
		Ref string `xml:"ref,attr"`
	} `xml:"autoFilter"`
	Pane struct {
		State string `xml:"state,attr"`
	} `xml:"sheetViews>sheetView>pane"`
}

func unzip(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("file không phải zip: %v", err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(body)
		// Mọi phần đều phải là XML đúng cú pháp, nếu không Excel sẽ báo file hỏng.
		dec := xml.NewDecoder(bytes.NewReader(body))
		for {
			if _, err := dec.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s không phải XML hợp lệ: %v", f.Name, err)
			}
		}
	}
	return files
}

func TestWriteProducesAReadableWorkbook(t *testing.T) {
	at := time.Date(2026, 12, 26, 8, 30, 0, 0, time.FixedZone("ICT", 7*3600))
	var buf bytes.Buffer
	err := Write(&buf, "Task: tuần này?", []Column{{Title: "#", Width: 7}, {Title: "Tiêu đề", Width: 40.5}, {Title: "Lúc"}, {Title: "Ngày"}, {Title: "Phí"}}, [][]Cell{
		{Int(1234567), Text("Sửa <b> & \"trích dẫn\"\r\ndòng hai\x00\x1f"), Time(&at), Date(&at), Decimal(0.0123)},
		{Int(2), Text(""), Time(nil), Date(nil)},                // dòng ngắn và ô trống
		{Int(3), Text("x"), {}, {}, Decimal(1), Text("ô thừa")}, // ô vượt số cột bị bỏ
	})
	if err != nil {
		t.Fatal(err)
	}
	files := unzip(t, buf.Bytes())
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/worksheets/sheet1.xml"} {
		if files[name] == "" {
			t.Fatalf("thiếu %s trong file", name)
		}
	}
	if !strings.Contains(files["xl/workbook.xml"], `name="Task tuần này"`) {
		t.Fatalf("tên sheet phải bỏ ký tự Excel cấm: %s", files["xl/workbook.xml"])
	}

	var sheet sheetXML
	if err := xml.Unmarshal([]byte(files["xl/worksheets/sheet1.xml"]), &sheet); err != nil {
		t.Fatal(err)
	}
	if len(sheet.Rows) != 4 || sheet.Filter.Ref != "A1:E4" || sheet.Pane.State != "frozen" {
		t.Fatalf("sheet: %d dòng, lọc %q, ghim %q", len(sheet.Rows), sheet.Filter.Ref, sheet.Pane.State)
	}
	if len(sheet.Cols) != 5 || sheet.Cols[1].Width != 40.5 || sheet.Cols[2].Width != 12 {
		t.Fatalf("độ rộng cột: %+v", sheet.Cols)
	}
	head := sheet.Rows[0].Cells
	if len(head) != 5 || head[1].R != "B1" || head[1].I != "Tiêu đề" || head[1].S != styleHeader || head[1].T != "inlineStr" {
		t.Fatalf("dòng tiêu đề: %+v", head)
	}
	row := sheet.Rows[1].Cells
	if len(row) != 5 || row[0].V != "1234567" || row[0].S != styleInt {
		t.Fatalf("ô số nguyên: %+v", row)
	}
	// Ký tự đặc biệt được giữ đúng nghĩa; \r và ký tự điều khiển bị bỏ.
	if row[1].I != "Sửa <b> & \"trích dẫn\"\ndòng hai" {
		t.Fatalf("ô chữ: %q", row[1].I)
	}
	// 26/12/2026 08:30 theo giờ của chính thời điểm đó, không đổi sang UTC.
	want := time.Date(2026, 12, 26, 8, 30, 0, 0, time.UTC).Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours() / 24
	var got float64
	if err := xml.Unmarshal([]byte("<v>"+row[2].V+"</v>"), &got); err != nil || math.Abs(got-want) > 1e-9 || row[2].S != styleTime {
		t.Fatalf("ô ngày giờ: %q (muốn %v), kiểu %d", row[2].V, want, row[2].S)
	}
	if row[3].S != styleDate || row[4].S != styleDecimal || row[4].V != "0.0123" {
		t.Fatalf("ô ngày và ô thập phân: %+v", row[3:])
	}
	if short := sheet.Rows[2].Cells; len(short) != 1 || short[0].R != "A3" {
		t.Fatalf("dòng ngắn chỉ ghi ô có giá trị: %+v", short)
	}
	if extra := sheet.Rows[3].Cells; len(extra) != 3 || extra[2].R != "E4" {
		t.Fatalf("ô trống ở giữa bị bỏ qua, ô thừa bị cắt: %+v", extra)
	}
}

func TestWriteEdgeCases(t *testing.T) {
	if err := Write(io.Discard, "x", nil, nil); err == nil {
		t.Fatal("bảng không có cột phải báo lỗi")
	}
	var buf bytes.Buffer
	if err := Write(&buf, " [] ", []Column{{Title: "A"}}, nil); err != nil {
		t.Fatal(err)
	}
	files := unzip(t, buf.Bytes())
	if !strings.Contains(files["xl/workbook.xml"], `name="Sheet1"`) || !strings.Contains(files["xl/worksheets/sheet1.xml"], `<autoFilter ref="A1:A1"/>`) {
		t.Fatalf("bảng rỗng: %s", files["xl/worksheets/sheet1.xml"])
	}
	if ref(0, 1) != "A1" || ref(25, 2) != "Z2" || ref(26, 3) != "AA3" || ref(701, 4) != "ZZ4" || ref(702, 5) != "AAA5" {
		t.Fatal("địa chỉ ô sai")
	}
	long := strings.Repeat("ă", maxCell+10)
	if got := []rune(clip(long)); len(got) != maxCell || got[maxCell-1] != '…' {
		t.Fatalf("ô quá dài phải cắt còn %d ký tự, nhận %d", maxCell, len(got))
	}
}
