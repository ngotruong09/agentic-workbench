---
name: them-tool-mcp
description: Thêm hoặc sửa một tool của cổng MCP của workbench (cổng để agent trong Chat và agent ngoài như Codex, Claude Code xem và làm việc trong workbench). Nêu chỗ khai báo, cách chọn nhóm, các con số test đang đếm và tài liệu phải sửa theo. Dùng khi cần cho agent xem hoặc làm thêm một việc qua MCP.
---

# Thêm một tool cho cổng MCP của workbench

Skill này nói về cổng MCP **của chính workbench** (`/mcp`). MCP server cho MantisBT và Redmine là chương trình riêng, ở `internal/mantis` và `internal/redmine`.

## 1. Khai báo

Tool là một phần tử kiểu `mcpTool`:

- Tool về task: mảng `mcpTools` trong `internal/api/mcp.go`.
- Tool còn lại (cụm, skill, lịch, project, mẫu task, …): hàm `mcpMoreTools()` trong `internal/api/mcpmore.go`.

```go
{
    name: "list_backlog", group: store.MCPGroupView, title: "Backlog",
    desc:  "…",
    props: map[string]any{
        "project": pStr("…"),
        "page":    pInt("…"),
    },
    run: (*server).mcpListBacklog,
},
```

| Trường | Ý nghĩa |
|---|---|
| `name` | Tên tiếng Anh, chữ thường, gạch dưới, bắt đầu bằng động từ: `list_`, `get_`, `create_`, `update_`, `delete_` |
| `group` | Nhóm tool, một hằng `store.MCPGroup…`. Người dùng bật tắt theo nhóm ở Cài đặt |
| `desc`, mô tả tham số | Tiếng Việt. Agent chỉ biết tool qua mấy dòng này: nói tool trả gì, khi nào dùng, tên lấy từ tool nào |
| `props`, `required` | Tham số, dựng bằng `pStr`, `pInt`, `pBool`, `pList`, `pInts` |
| `verb` | Khác rỗng nghĩa là tool **thay đổi dữ liệu**; đây là động từ ghi vào Nhật ký ("tạo", "sửa", …). Tool chỉ xem để trống |
| `destructive` | `true` cho tool xóa hoặc bỏ dữ liệu, không làm lại được |
| `run` | `func(s *server, ctx context.Context, a mcpArgs) (ketQua any, taskID int64, err error)` |

Trong hàm `run`:

- Đọc tham số bằng `a.text`, `a.number`, `a.flag`, `a.list`, `a.has`.
- Agent gọi **task bằng số**, còn project, người nhận, cụm, skill, mẫu **bằng tên**. Tìm theo tên dùng `named(…)` và `s.newImporter(ctx)`; tên sai thì trả lỗi kèm gợi ý tool để xem danh sách tên đúng.
- Dùng lại luật kiểm tra của API (`cleanTask`, `cleanTemplate`, `mcpApplyFields`, …). Không viết luật riêng cho MCP.
- Trả `taskID` khác 0 thì việc được tự ghi vào Nhật ký của task đó. Thay đổi không gắn với task thì tự ghi bằng `s.mcpNote(ctx, tool, nil, "…")`.
- Lời báo lỗi viết cho agent đọc và làm tiếp được: nói thiếu gì, sai gì, nên gọi tool nào.

## 2. Chọn nhóm

Các nhóm ở `internal/store/records.go`; nhóm bật sẵn là `defaultMCPGroups`.

- Chỉ xem: nhóm `view`.
- Tạo, sửa: nhóm của loại dữ liệu đó (`task`, `crew`, `skill`, `schedule`, `project`, …).
- **Xóa, bỏ, duyệt thay người dùng, hoặc mở thêm quyền: đặt vào một nhóm đang tắt sẵn** (`decide`, `provider`, `mcp`, `permission`). Người dùng tự bật khi muốn.
- Thêm một nhóm mới là thay đổi lớn (có ô tick mới ở Cài đặt): hỏi người dùng trước.

## 3. Giới hạn cố ý của cổng này

Đừng thêm tool phá các giới hạn sau khi chưa bàn với chủ dự án:

- API key, token, mật khẩu, biến môi trường, header **không đi qua cổng**: tool không nhận và không trả các giá trị đó.
- Không có tool cho agent tự bật thêm nhóm tool.
- Agent chỉ đọc được backlog, không ghi.
- Agent đang chạy task và cụm agent không được nối vào cổng này.

Danh sách đầy đủ ở cuối `docs/mcp-workbench.md`.

## 4. Sửa test

Test đang đếm số tool, nên thêm tool là có test lỗi. Sửa cho khớp:

- `internal/api/mcpmore_test.go`: tổng số tool; số tool khi chỉ bật nhóm `view`; danh sách tool `destructive`.
- `internal/api/mcp_test.go`: số tool bật sẵn (hai chỗ); bảng `writes` gồm mọi tool không phải chỉ xem.

Tìm nhanh các chỗ đó: tìm tên một tool sẵn có cùng loại trong hai file trên.

Viết thêm test cho chính tool mới: gọi được và trả đúng; tham số sai thì báo lỗi rõ; nhóm tắt thì bị từ chối; việc thay đổi dữ liệu có dòng trong Nhật ký. Xem `TestMCPManageTemplates` trong `templates_test.go` làm mẫu.

## 5. Sửa tài liệu

- `docs/mcp-workbench.md`: thêm tool vào bảng theo nhóm; sửa đoạn "cổng này không…" nếu giới hạn đổi.
- Số tool được nhắc trong `README.md` và `docs/mcp-workbench.md`: tìm con số cũ và sửa hết.
- Dòng hướng dẫn chung gửi cho agent (phần instructions trong `mcp.go`) và mô tả nhóm (`mcpGroups`): sửa nếu tool mới mở ra một loại việc mới.
- `docs/su-dung.md`: thêm một đoạn "Nhờ agent…" nếu người dùng nên biết.

## 6. Thử thật

Theo skill `chay-thu`: gọi `tools/list` xem tool hiện ra, gọi `tools/call` với tham số đúng và sai, tắt nhóm rồi gọi lại, và xem Nhật ký.

Agent trong trang Chat chạy trên provider chuẩn OpenAI nhận tool ngay trong tiến trình (`chatTools`), không qua HTTP. Tool mới tự có ở đó, nhưng nên thử cả hai đường nếu được.
