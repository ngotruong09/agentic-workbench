# workbench

Bảng việc cá nhân có agent AI làm thay. Bạn ghi việc cần làm thành task, giao cho Claude Code, cho một model qua endpoint chuẩn OpenAI, hoặc cho một cụm nhiều agent; agent làm ngay trong thư mục dự án, còn bạn xem thay đổi và duyệt. Workbench giới hạn lượng token agent được dùng và không bao giờ tự commit.

Backend Go, dữ liệu SQLite, giao diện React; build ra một file chạy duy nhất, chỉ nghe trên localhost.

## Mục lục

**Bắt đầu**

- [Cài đặt](#cài-đặt)
- [Tính năng](#tính-năng)
- [Bắt đầu dùng](#bắt-đầu-dùng)

**Dùng hằng ngày**

- [Bảng task](#bảng-task)
- [Chat với agent](#chat-với-agent)
- [Agent làm việc ở đâu](#agent-làm-việc-ở-đâu)
- [Phiên làm việc và lịch sử](#phiên-làm-việc-và-lịch-sử)
- [Điều khiển việc chạy](#điều-khiển-việc-chạy)
- [Theo dõi agent đang chạy](#theo-dõi-agent-đang-chạy)
- [Kiểm soát token](#kiểm-soát-token)
- [Báo cáo](#báo-cáo)

**Mở rộng**

- [Provider và quyền của agent](#provider-và-quyền-của-agent)
- [Skill và MCP server](#skill-và-mcp-server)
- [Cụm agent](#cụm-agent)
- [Nối agent khác vào workbench (MCP)](#nối-agent-khác-vào-workbench-mcp)
- [Telegram](#telegram)

**Tham khảo**

- [Log chi tiết](#log-chi-tiết)
- [Bảo mật](#bảo-mật)
- [Phát triển](#phát-triển)
- [API](#api)

## Cài đặt

Hướng dẫn cho một máy Windows mới: Windows 10 trở lên, bản 64-bit, có internet. Làm lần lượt ba bước.

### Bước 1: Cài các thành phần

| Thành phần | Workbench dùng để làm gì | Có cần không |
|---|---|---|
| **Git** | Đọc thay đổi của agent trong thư mục dự án | Bắt buộc |
| **Claude Code** | Chạy agent bằng lệnh `claude` | Cần nếu giao việc cho Claude Code |
| **uv** | Tải Python và CrewAI cho cụm agent | Cần nếu dùng trang Cụm agent |

Không cần tự cài Python; uv tự tải bản phù hợp.

Mở PowerShell rồi chạy từng dòng:

```powershell
winget install --id Git.Git -e
winget install --id Anthropic.ClaudeCode -e
winget install --id astral-sh.uv -e
```

Đóng PowerShell và mở một cửa sổ mới, để máy nhận các lệnh vừa cài. Kiểm tra:

```powershell
git --version
claude --version
uv --version
```

Cả ba lệnh in ra số phiên bản là được. Sau đó đăng nhập Claude Code một lần: gõ `claude`, làm theo hướng dẫn mở ra trên trình duyệt, xong thì thoát. Claude Code cần gói Claude trả phí hoặc tài khoản Console; gói miễn phí không dùng được.

Máy không có `winget` thì cài theo cách khác:

| Thành phần | Cách cài không dùng winget |
|---|---|
| Git | Tải bộ cài tại [git-scm.com/download/win](https://git-scm.com/download/win) |
| Claude Code | `irm https://claude.ai/install.ps1 \| iex` ([hướng dẫn](https://code.claude.com/docs/en/setup)) |
| uv | `powershell -ExecutionPolicy ByPass -c "irm https://astral.sh/uv/install.ps1 \| iex"` ([hướng dẫn](https://docs.astral.sh/uv/getting-started/installation/)) |

### Bước 2: Lấy workbench về máy

Chọn một trong hai cách.

**Cách A: đã có file `workbench.exe`** (chép từ một máy đã build). Tạo một thư mục riêng, ví dụ `D:\workbench`, rồi chép file vào đó. Không cần cài gì thêm.

**Cách B: build từ mã nguồn.** Cần thêm Go, Node.js và pnpm:

```powershell
winget install --id GoLang.Go -e
winget install --id OpenJS.NodeJS.LTS -e
```

Mở một cửa sổ PowerShell mới rồi chạy:

```powershell
npm install -g pnpm@9
git clone https://github.com/ngotruong09/agentic-workbench.git workbench
cd workbench
.\run.ps1
```

`run.ps1` build giao diện, build `bin\workbench.exe` rồi chạy luôn. Mỗi lần đổi code thì chạy lại lệnh này. File `bin\workbench.exe` tạo ra ở đây chính là file để chép sang máy khác theo cách A.

### Bước 3: Chạy và thiết lập lần đầu

1. Mở PowerShell tại thư mục chứa workbench rồi chạy `.\workbench.exe` (cách A) hoặc `.\run.ps1` (cách B). Giữ cửa sổ này mở; bấm `Ctrl+C` để tắt workbench.
2. Mở `http://127.0.0.1:7900` trên trình duyệt.
3. Nếu dùng cụm agent: vào trang **Cụm agent**, bấm **Cài môi trường** và chờ lệnh cài xong. Lần đầu tải khoảng 600 MB nên mất vài phút. Việc này chỉ làm một lần trên mỗi máy.
4. Làm tiếp theo mục [Bắt đầu dùng](#bắt-đầu-dùng).

Workbench tạo hai thư mục ngay tại nơi bạn đứng khi chạy lệnh: `data` (task, project, cấu hình) và `crew` (môi trường của cụm agent). Vì vậy hãy luôn chạy từ cùng một thư mục; chạy từ chỗ khác thì workbench mở ra trống.

### Chuyển dữ liệu từ máy cũ

Task, project, cụm agent và cấu hình đều nằm trong thư mục `data`, không nằm trong file exe. Muốn mang theo thì chép cả thư mục `data` sang, đặt cạnh `workbench.exe`.

- Đường dẫn project trong đó là của máy cũ. Nếu máy mới để repo ở chỗ khác thì thêm lại project trong **Cài đặt**.
- `data\workbench.db` chứa token bot Telegram và API key của provider, không mã hóa. Đừng gửi file này qua kênh không an toàn.
- Không chạy cùng một bot Telegram trên hai máy cùng lúc: Telegram chỉ giao tin của một bot cho một nơi nhận.

### Cập nhật bản mới

Tắt workbench, chép đè file `workbench.exe` mới (cách A) hoặc `git pull` rồi chạy lại `.\run.ps1` (cách B). Thư mục `data` được giữ nguyên.

Bản mới có thể nâng cấp `data\workbench.db` ở lần chạy đầu. Sau đó bản workbench cũ không mở được database này nữa, nên nếu định quay lại bản cũ thì chép thư mục `data` ra một chỗ trước khi cập nhật.

Nếu trang Cụm agent báo môi trường cần cập nhật thì bấm **Cài môi trường** lần nữa. Điều này xảy ra khi bản mới dùng thư viện Python khác bản cũ.

### Lỗi thường gặp

| Hiện tượng | Cách xử lý |
|---|---|
| Gõ `git`, `claude` hoặc `uv` thì báo không tìm thấy lệnh | Đóng PowerShell rồi mở cửa sổ mới. Vẫn lỗi thì cài lại thành phần đó |
| PowerShell báo “running scripts is disabled” khi chạy `.\run.ps1` hoặc `pnpm` | Chạy một lần: `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`, rồi thử lại |
| Windows chặn `workbench.exe` với thông báo SmartScreen | File không có chữ ký số. Bấm **More info** rồi **Run anyway** |
| Báo cổng 7900 đang được dùng | Workbench đang chạy ở cửa sổ khác, hoặc đổi cổng: `.\workbench.exe -addr 127.0.0.1:7901` |
| Trang Cụm agent báo máy chưa có `uv` | Cài uv theo bước 1; nút **Cài môi trường** tự bật lên |
| Cài môi trường báo lỗi | Đọc phần kết quả hiện ngay dưới nút, thường là lỗi mạng; bấm **Cài lại** |
| Mở workbench thấy trống, mất task cũ | Bạn đang chạy từ thư mục khác. Chạy lại từ thư mục có sẵn `data` |

### Tham số dòng lệnh

Thêm sau `.\workbench.exe` hoặc `.\run.ps1`, hoặc đặt bằng biến môi trường.

| Tham số | Biến môi trường | Mặc định | Ý nghĩa |
|---|---|---|---|
| `-addr` | `WORKBENCH_ADDR` | `127.0.0.1:7900` | Địa chỉ nghe |
| `-db` | `WORKBENCH_DB` | `data\workbench.db` | File SQLite. Thư viện skill nằm cạnh file này, trong `skills\` |
| `-claude` | `WORKBENCH_CLAUDE` | `claude` | Lệnh chạy Claude Code |
| `-crew` | `WORKBENCH_CREW` | `crew` | Thư mục chứa mã Python và `.venv` của cụm agent |
| `-uv` | `WORKBENCH_UV` | `uv` | Lệnh chạy uv, dùng khi bấm **Cài môi trường** |

## Tính năng

| Trang | Việc làm được |
|---|---|
| **Task** | Bảng bốn cột (Cần làm, Đang làm, Chờ duyệt, Xong); tạo task, giao cho bạn, cho agent hoặc cho cụm agent; xem log, thay đổi và trả lời của agent; bình luận để agent làm tiếp |
| **Danh sách** | Mọi task dạng lưới có phân trang: lọc, sắp xếp theo cột, xuất báo cáo Excel, nhập nhiều task từ file Excel |
| **Chat** | Trò chuyện với agent, đính kèm file và ảnh làm ngữ cảnh, rồi chốt cuộc trò chuyện thành danh sách task |
| **Gantt** | Các task theo thời gian: kế hoạch, lần agent chạy thực tế, mũi tên phụ thuộc |
| **Cụm agent** | Dựng nhóm agent làm việc nối tiếp (CrewAI); các cụm giao việc cho nhau qua A2A |
| **Skill** | Thư viện skill của workbench: tạo, sửa, xóa, nhập từ `~/.claude/skills` |
| **Lịch** | Tạo task định kỳ theo biểu thức cron |
| **Mức dùng** | Token theo ngày, theo model, theo task và phiên chat |
| **Báo cáo** | Kết quả theo tuần, tháng hoặc năm, so với kỳ trước: task tạo mới và task xong, lần chạy của agent, token và chi phí, task quá hạn, sự cố; xuất ra Excel |
| **Nhật ký** | Mọi sự kiện, mới nhất trước, có phân trang |
| **Cài đặt** | Project, provider, MCP server, trần token, ngưỡng cảnh báo agent kẹt, quyền của agent, bot Telegram, thư mục log |

## Bắt đầu dùng

1. Vào **Cài đặt**, thêm một **project**: đường dẫn tới một repo git trên máy. Agent sẽ làm việc ngay trong thư mục này.
2. Provider **Claude Code** có sẵn. Muốn dùng endpoint chuẩn OpenAI thì thêm **provider** (base URL, API key, tên model, đơn giá) rồi bấm **Thử kết nối**.
3. Ở trang **Task**, bấm **Task mới**, viết việc cần làm và chọn **người nhận**:
   - **Chưa gán** hoặc **Tôi**: task chỉ nằm trong danh mục, bạn tự chuyển trạng thái.
   - **Agent: tên provider**: chọn thêm model và project.
   - **Cụm: tên cụm**: giao cho một cụm đã dựng ở trang Cụm agent.
4. Chọn phase ban đầu. Để **Đang làm** rồi bấm **Tạo và chạy ngay** thì agent vào hàng chờ luôn. Để **Cần làm** thì agent chưa chạy cho tới giờ bắt đầu của task, hoặc khi bạn bấm chạy.
5. Khi task sang cột **Chờ duyệt**, mở task để đọc trả lời của agent và xem phần **Thay đổi**. Sau đó:
   - **Nhận kết quả**: đánh dấu task xong.
   - **Gửi và chạy tiếp**: viết bình luận để agent sửa thêm.
   - **Bỏ task**: đóng task lại.

Workbench không commit. Khi thấy ổn, bạn tự commit trong thư mục dự án.

## Bảng task

Mỗi thẻ hiện người nhận, project, độ ưu tiên, hạn chót và số token đã dùng. Lọc được theo project, người nhận, độ ưu tiên, và tìm theo tiêu đề, nội dung hoặc `#số`. Bảng vừa khít chiều cao màn hình: cột nào nhiều thẻ thì cột đó tự cuộn.

| Cột | Task bạn tự làm | Task giao cho agent hoặc cụm |
|---|---|---|
| Cần làm | `Cần làm` | `Cần làm`, `Lỗi`, `Đã hủy` |
| Đang làm | `Đang làm` | `Trong hàng chờ`, `Agent đang chạy` |
| Chờ duyệt | `Chờ duyệt` | `Chờ duyệt`, hoặc agent đang chờ bạn duyệt plan hay trả lời câu hỏi |
| Xong | `Xong` | `Xong` (đã nhận kết quả), `Đã bỏ` (ẩn, trừ khi tích “Hiện task đã bỏ”) |

**Vòng đời của task giao cho agent.** `Cần làm` → `Trong hàng chờ` → `Agent đang chạy` → `Chờ duyệt` → `Xong` hoặc `Đã bỏ`. Lần chạy lỗi hoặc bị dừng đưa task về `Lỗi` hoặc `Đã hủy`; từ đó chạy tiếp được, phần đã làm vẫn còn. Hàng chờ chạy task ưu tiên cao trước; cùng độ ưu tiên thì task vào hàng trước chạy trước.

**Kéo thẻ giữa các cột.**

- Task bạn tự làm: thả vào cột nào thì nhận trạng thái của cột đó. Thả một task chưa gán vào “Đang làm” thì workbench hỏi ai làm.
- Task của agent: thả vào “Đang làm” là cho agent chạy hoặc chạy tiếp; thả một task đang chờ lượt về “Cần làm” là rút nó khỏi hàng chờ.
- Dừng agent đang chạy, nhận kết quả, bỏ task, duyệt plan và trả lời câu hỏi của agent thì làm trong trang của task.

**Tìm trong từng cột.** Dưới tên mỗi cột có ô **Tìm trong cột**, chỉ lọc các thẻ của cột đó. Ô này dò trong số task, tiêu đề, nội dung giao việc, người nhận, project, trạng thái, độ ưu tiên và skill; gõ nhiều từ thì thẻ phải có đủ các từ đó. Không phân biệt hoa thường và dấu: gõ `nghien cuu` vẫn ra “Nghiên cứu”. Khi đang lọc, số ở góc cột hiện dạng `3 / 11`. Chữ đã gõ được giữ khi bạn mở một task rồi quay lại.

**Chọn nhiều task và xóa một lần.** Mỗi thẻ có một ô tick ở góc trên phải; ô tick cạnh ô tìm của cột chọn mọi thẻ đang hiện trong cột đó (sau khi lọc). Khi có task được chọn, phía trên bảng hiện thanh **Đã chọn N task** với nút **Xóa N task** (bấm thêm một lần để xác nhận) và **Bỏ chọn**.

- Quy tắc xóa giống xóa từng task ở trang chi tiết: không xóa được task đang chạy hoặc trong hàng chờ, task đã từng chạy, và task đang có task khác chờ nó xong.
- Task xóa được thì bị xóa; task không xóa được thì ở lại và được liệt kê kèm lý do. Hai task chờ nhau mà cùng được chọn thì xóa được cả hai.
- Thẻ đã tick mà bị bộ lọc ẩn đi vẫn được tính là đã chọn.
- Trang Danh sách cũng có cột tick để chọn nhiều và xóa; task đã tick được giữ khi lật trang.

**Trang Danh sách.** Cùng các task đó ở dạng lưới, hợp cho việc tra cứu và làm báo cáo.

- Lọc theo từ khóa (tiêu đề, nội dung, `#số`), trạng thái (chọn nhiều), project, người nhận (kể cả từng provider, từng cụm), độ ưu tiên, khoảng ngày tạo và khoảng hạn chót. Lọc theo hạn chót thì task không có hạn bị loại.
- Bấm tiêu đề cột để sắp xếp, bấm lần nữa để đảo chiều. Mỗi trang 20, 50, 100 hoặc 200 task.
- **Xuất Excel** tải về file `.xlsx` gồm mọi task khớp bộ lọc (không chỉ trang đang xem), theo thứ tự đang sắp xếp. File có thêm các cột giờ bắt đầu, lúc agent chạy, chi phí, skill, lỗi và nội dung giao việc; ngày giờ là ô ngày thật của Excel nên lọc và sắp xếp tiếp được.
- **Nhập Excel** tạo nhiều task một lúc từ file `.xlsx`. Bấm **Tải file mẫu**, điền mỗi dòng một task ở sheet `Task` (sheet `Hướng dẫn` giải thích từng cột và liệt kê các tên project, cụm agent, provider, skill đang có), rồi chọn file. Workbench cho xem trước từng dòng kèm lỗi; bấm **Tạo N task** thì mới tạo.
  - Các cột: `Tiêu đề` (bắt buộc), `Nội dung giao việc`, `Người nhận` (để trống, `Tôi`, `Cụm <tên cụm>` hoặc `<tên provider> · <model>`), `Project`, `Ưu tiên` (`Cao`, `Thường`, `Thấp`), `Giờ bắt đầu` và `Hạn chót` (dạng `27/12/2027 14:05`, hoặc ô ngày của Excel), `Skill` (cách nhau bằng dấu phẩy).
  - Cột được nhận theo tên, trùng với tên cột của file Xuất Excel, nên file xuất ra sửa lại rồi nhập vào được; cột khác bị bỏ qua.
  - Task nhập vào nằm ở **Cần làm** và chưa chạy. Task giao cho agent hoặc cụm agent có giờ bắt đầu thì tới giờ tự chạy; giờ bắt đầu đã qua bị báo lỗi.
  - File còn dòng lỗi thì không task nào được tạo. Nhập chỉ tạo task mới, không sửa task cũ. Mỗi file tối đa 500 task và 5 MB.
  - File phải là `.xlsx` không mã hóa. Nếu Excel của bạn tự mã hóa file khi lưu (đặt mật khẩu, hoặc nhãn bảo mật của công ty), workbench báo lỗi và không đọc được file đó.
- Bộ lọc được giữ khi bạn mở một task rồi quay lại, cho tới khi đóng tab.

Mở một task từ trang nào thì nút quay về ở đầu trang chi tiết đưa về đúng trang đó (Bảng task, Danh sách, Gantt, Mức dùng hay Nhật ký), và địa chỉ cũng theo trang đó, ví dụ `#/list/12`.

**Sửa và xóa.**

- Task đang trong hàng chờ hoặc đang chạy thì không sửa được.
- Khi agent đã bắt đầu làm, hoặc task đã đóng, không đổi được nội dung, người nhận, model và project. Agent nối tiếp phiên cũ nên không đọc lại đề bài; muốn đổi yêu cầu thì viết bình luận.
- Đổi người nhận đưa task về `Cần làm`.
- Chỉ xóa được task chưa từng chạy. Task đã chạy thì dùng **Bỏ task**, để số token nó đã dùng vẫn được tính vào mức dùng.

## Chat với agent

Trang **Chat** dùng để trao đổi với agent trước khi giao việc: làm rõ yêu cầu, đưa tài liệu, rồi để agent soạn danh sách task cho bạn duyệt.

**Mở phiên.** Bấm **Phiên mới**, chọn agent (Claude Code hoặc một provider), model, và project nếu muốn agent đọc code của project đó. Agent và project giữ nguyên suốt phiên; model và MCP server đổi được giữa chừng. Các phiên được lưu lại ở cột bên trái, đổi tên và xóa được.

**Agent trong phiên chat không sửa file.** Nó đọc được file bạn đính kèm và thư mục của project đã gắn, không sửa file và không chạy lệnh. Với Claude Code, nếu **Cài đặt** đang bật “dùng mọi tool” thì agent tra thêm được web. Trong lúc agent trả lời, các bước nó làm hiện ngay trong khung chat; bấm **Dừng** để ngắt.

**Agent biết workbench đang có gì.** Phiên chat được nối sẵn vào [cổng MCP của workbench](#nối-agent-khác-vào-workbench-mcp), nên bạn hỏi thẳng được: “có project X không”, “task nào đang lỗi”, “hôm nay dùng bao nhiêu token”. Agent cũng tạo, sửa, cho chạy và dừng task khi bạn bảo, ví dụ “tạo task … giao cho Claude Code, project Demo, rồi cho chạy luôn”; tạo và sửa cụm agent, skill, tạo lịch, thêm project cũng được. Agent được làm những gì là do bạn tick ở **Cài đặt**, xem [Chọn agent được làm gì](#chọn-agent-được-làm-gì).

- Agent làm các việc đó ngay, không hỏi lại. Mỗi việc nó làm đều được ghi ở **Nhật ký**, kèm số của phiên chat.
- Cho task chạy nghĩa là một agent khác sẽ sửa file thật trong project của task.
- Phiên chat mở từ bản workbench cũ cũng có các tool này từ tin nhắn kế tiếp.

**Nối thêm MCP server.** Phiên chạy bằng Claude Code dùng được các [MCP server bạn đã khai báo](#skill-và-mcp-server) ở **Cài đặt**, ví dụ một MCP server của Kubernetes để hỏi “có pod nào đang lỗi không”. Tick server lúc mở phiên, hoặc bấm **MCP: …** trên đầu phiên để tick và bỏ giữa chừng; thay đổi có hiệu lực từ tin nhắn sau. Phiên nào không tick thì không có server nào, và phiên mới không tự lấy lại lựa chọn của phiên trước.

- Agent được dùng **mọi tool** của server đã tick mà không hỏi lại, kể cả tool làm thay đổi hệ thống thật. Workbench không biết tool nào chỉ xem, tool nào thay đổi, nên việc “agent trong phiên chat không sửa file” không che được phần này. Nếu chỉ cần tra cứu, hãy cấp cho server tài khoản chỉ xem.
- Mỗi tin nhắn gửi đi kèm một lời dặn agent: chỉ gọi tool làm thay đổi khi bạn yêu cầu rõ, việc không làm lại được thì chờ bạn đồng ý. Đây là lời dặn, không phải khóa cứng.
- Server bị xóa ở **Cài đặt** thì các phiên đang tick nó tự bỏ qua. Phiên chạy bằng provider chuẩn OpenAI không nối được MCP server.

**Đính kèm.** Bấm **Đính kèm**, kéo thả file vào ô nhập, hoặc dán ảnh. Mỗi tin nhắn tối đa 10 file, mỗi file tối đa 10 MB.

- Claude Code nhận file chữ, ảnh, PDF và Excel.
- Provider chuẩn OpenAI chỉ nhận file chữ và Excel, mỗi file tối đa 200 KB chữ.
- File Excel phải không mã hóa, giống như ở Nhập Excel.
- File nằm trong `data\chats\<số phiên>\` và bị xóa cùng phiên. Nội dung tin nhắn và file được gửi tới provider của phiên, nên đừng đính kèm mật khẩu, khóa API hay dữ liệu cá nhân của người khác.

**Chốt thành task.**

1. Khi đã trao đổi xong, bấm **Chốt danh sách task**. Agent tổng hợp cuộc trò chuyện thành một bảng task: tiêu đề, nội dung giao việc, người nhận, project, độ ưu tiên, giờ bắt đầu, hạn chót, skill.
2. Workbench kiểm tra từng task theo đúng quy tắc của Nhập Excel và ghi lỗi ngay trên dòng. Muốn sửa thì nhắn agent rồi chốt lại; bảng mới nhất nằm ở cuối.
3. Bỏ tick những task chưa muốn tạo, rồi bấm **Tạo N task**. Chưa bấm thì chưa có task nào được tạo.
4. Task vào cột **Cần làm** và chưa chạy; khung chat ghi lại số của từng task kèm đường dẫn. Task giao cho agent hoặc cụm agent có giờ bắt đầu thì tới giờ tự chạy.

Mỗi task trong một bảng chỉ tạo được một lần. Một bảng tối đa 100 task. File đính kèm trong phiên chat không tự đi theo task: điều gì task cần biết thì phải nằm trong nội dung giao việc.

**Phiên dài.** Cạnh tên model có dòng **Ngữ cảnh N%**: agent đang mang theo bao nhiêu phần sức chứa của nó; rê chuột để xem số token. Gần đầy thì phần trò chuyện cũ được tự tóm gọn, và khung chat hiện một dòng báo tại đúng chỗ đó. Bạn cũng bấm **Tóm gọn** được bất cứ lúc nào, ví dụ trước khi chuyển sang chủ đề khác. Tin nhắn trên trang vẫn còn đủ để đọc lại; chỉ thứ agent mang theo là gọn đi. Chi tiết ở mục [Khi phiên quá dài](#khi-phiên-quá-dài-tóm-gọn-ngữ-cảnh).

**Token.** Chat chạy ngay, không xếp vào hàng chờ của task. Token của chat tính vào trần token mỗi ngày và hiện ở **Mức dùng**; chạm trần thì lượt trả lời đang chạy bị dừng và không gửi thêm được cho tới ngày hôm sau hoặc tới khi nâng trần.

## Agent làm việc ở đâu

Mọi task, kể cả task của cụm, chạy thẳng trong thư mục repo của project, trên nhánh đang checkout. Workbench không tạo worktree hay nhánh riêng và **không commit**: thay đổi của agent nằm đó ở dạng chưa commit, lẫn với phần bạn đang sửa dở, để bạn tự xem và commit.

Hệ quả cần biết:

- **Mỗi project chỉ chạy một task một lúc.** Task khác của cùng project nằm chờ trong hàng cho tới khi task đang chạy dừng. Task của project khác vẫn chạy song song.
- **Không có lớp cách ly.** Agent sửa file thật của bạn ngay khi chạy, trước khi bạn duyệt. Muốn an toàn thì commit việc của bạn trước khi cho agent chạy, hoặc bật “Duyệt plan trước”.
- **Phần “Thay đổi” của task** là mọi thay đổi trong thư mục dự án kể từ lần chạy đầu của task: phần đã commit sau mốc đó, phần chưa commit và file mới. Nó gồm cả phần bạn hoặc task khác sửa trong thời gian đó.
- **Nhận kết quả** chỉ đánh dấu task `Xong`, để task phụ thuộc chạy được. Không merge, không commit.
- **Bỏ task** chỉ đóng task lại. Workbench không hoàn tác phần agent đã sửa, vì nó nằm lẫn với việc của bạn; muốn bỏ phần đó thì bạn tự làm bằng git.

Task tạo từ bản workbench cũ, đã có worktree riêng trong `data\worktrees\`, vẫn theo cách cũ: làm tiếp trong worktree đó, tự commit sau mỗi lần chạy, merge khi nhận kết quả, xóa worktree và nhánh khi bỏ.

## Phiên làm việc và lịch sử

Mỗi task là một phiên trò chuyện riêng với agent, giống mỗi lần bạn mở một chat mới trong Claude Code.

| Việc trong workbench | Tương đương khi dùng Claude Code trực tiếp |
|---|---|
| Tạo task mới | Mở một chat mới |
| Bình luận rồi **Gửi và chạy tiếp**, hoặc chạy lại task | Mở lại chat cũ để nói tiếp |
| Task b chạy sau task a trên cùng project | Chat mới: không nhớ chat cũ, chỉ thấy file trong thư mục |

**Task của Claude Code.**

- Claude Code tự lưu phiên, tại `~/.claude/projects/<đường dẫn thư mục dự án>/<id phiên>.jsonl`. Trong tên thư mục, các ký tự không phải chữ và số của đường dẫn được thay bằng `-`, ví dụ `D:\GITHUB\hana` thành `D--GITHUB-hana`. Đây cũng là nơi lưu các phiên bạn mở bằng Claude Code (terminal hoặc VS Code) ở thư mục đó.
- Workbench chỉ giữ id phiên của từng task. Lần chạy sau của task, workbench gọi `claude -p --resume <id phiên>` và chỉ gửi thêm các bình luận agent chưa đọc; Claude Code tự nạp lại cuộc trò chuyện cũ.
- Task càng nhiều lượt thì mỗi lượt sau càng tốn token, vì lịch sử cũ được nạp lại. Việc mới không liên quan thì nên tạo task mới.
- Muốn task b biết việc task a đã làm: bình luận tiếp vào task a, hoặc ghi rõ trong đề bài của task b.
- Nối tiếp một phiên của workbench từ terminal: chạy `claude --resume <id phiên>` trong thư mục dự án. Giao diện chưa hiện id phiên; id là tên file `.jsonl` trong thư mục nói trên. Chưa kiểm chứng việc các phiên này có hiện trong danh sách lịch sử của plugin VS Code hay không.

**Task của provider chuẩn OpenAI.** Workbench tự lưu cuộc trò chuyện của task trong file database và gửi lại cả cuộc trò chuyện ở mỗi lần gọi model.

**Task của cụm agent.** Cụm không nối phiên: mỗi lần chạy lại, cụm nhận lại cả đề bài kèm mọi bình luận của bạn.

**Phiên chat** lưu và nối phiên theo đúng cách của task: Claude Code giữ phiên của nó và workbench chỉ giữ id phiên; với provider chuẩn OpenAI thì workbench giữ cả cuộc trò chuyện.

### Khi phiên quá dài: tóm gọn ngữ cảnh

Mỗi model chỉ nhận được một lượng chữ nhất định trong một lần gọi (ngữ cảnh). Phiên càng dài thì càng gần giới hạn đó. Tóm gọn là thay phần trò chuyện cũ bằng một bản tóm tắt, phần gần nhất giữ nguyên văn, để phiên đi tiếp được. Việc này áp dụng cho cả phiên chat và task.

| | Claude Code | Provider chuẩn OpenAI |
|---|---|---|
| Ai tóm gọn | Claude Code tự làm khi gần đầy | Workbench làm, vì provider không tự làm |
| Khi nào | Do Claude Code quyết định | Khi cuộc trò chuyện chiếm quá khoảng 70% chỗ dành cho nó trong giới hạn ngữ cảnh của provider |
| Cách làm | Tóm tắt phần cũ | Nấc 1: thay kết quả tool cũ bằng một dòng ghi chú, không tốn lần gọi model nào. Nấc 2, nếu vẫn dài: nhờ chính model đó tóm tắt phần cũ |
| Nút **Tóm gọn** ở Chat | Gửi lệnh `/compact` vào phiên | Tóm tắt ngay phần cũ |

Điều cần biết:

- **Trang Chat và log của task vẫn giữ đủ.** Chỉ thứ agent mang theo là gọn đi. Tại chỗ tóm gọn có một dòng báo kèm số token trước và sau; ở Chat, bấm **Xem bản tóm tắt agent đang giữ** để đọc đúng thứ agent còn nhớ.
- **Sau khi tóm gọn, agent chỉ còn nhớ bản tóm tắt của phần cũ.** Bản tóm tắt được dặn giữ yêu cầu của bạn, các quyết định đã chốt, danh sách task đang bàn, tên file và việc đang làm dở; chi tiết từng câu chữ có thể không còn. Điều gì quan trọng mà bạn thấy thiếu trong bản tóm tắt thì nhắn lại cho agent.
- **Tóm gọn tốn token.** Mỗi lần tóm tắt là một lần gọi model, tính vào mức dùng của phiên hoặc task và vào trần ngày.
- **Giới hạn ngữ cảnh của provider chuẩn OpenAI** đặt ở **Cài đặt**, mục provider, ô **Giới hạn ngữ cảnh (token)**. Để trống là 100.000. Model có ngữ cảnh nhỏ hơn thì nhập đúng con số của nó, nếu không endpoint sẽ từ chối trước khi workbench kịp tóm gọn. Trong trường hợp đó workbench tóm gọn rồi gửi lại một lần.
- **Workbench đếm token của provider chuẩn OpenAI bằng số endpoint báo về**, phần chưa có số thì ước lượng khoảng 3 byte một token. Con số ở dòng **Ngữ cảnh N%** vì thế là gần đúng.
- **Cụm agent** không nối phiên nên không có gì để tóm gọn.

## Điều khiển việc chạy

Agent chỉ chạy khi bạn bấm chạy, gửi bình luận kèm chạy tiếp, duyệt plan (trên web hoặc qua Telegram), hoặc khi tới giờ bắt đầu của task hay giờ của lịch. Workbench không có nhịp tự chạy nền.

**Giờ bắt đầu.** Task ở cột “Cần làm” có thể hẹn giờ bắt đầu, mịn tới phút. Tới giờ, task giao cho agent hoặc cụm tự vào hàng chờ; task bạn tự làm chuyển sang “Đang làm”. Giờ đã lỡ lúc workbench tắt được chạy bù khi mở lại. Task còn phải chờ task khác thì vẫn chờ, dù đã tới giờ.

**Phụ thuộc.** Task có thể khai báo phải chờ task khác. Nó nằm trong hàng chờ cho tới khi mọi task nó phụ thuộc đã xong: task của agent thì kết quả đã được nhận, task bạn tự làm thì bạn đã đánh dấu xong. Workbench không cho tạo vòng chờ lẫn nhau.

**Duyệt plan trước khi làm.** Tùy chọn cho task giao cho một agent; cụm không có. Cho tới khi bạn duyệt, mỗi lần chạy agent chỉ có tool đọc và tìm kiếm (thêm tra cứu web nếu đang bật “dùng mọi tool”), không được cấp MCP server hay Chrome, và kết thúc bằng một bản plan. Bấm **Duyệt plan** để agent làm thật, hoặc viết bình luận rồi **Gửi và chạy tiếp** để agent sửa plan.

**Agent hỏi lại.** Agent được dặn không đoán khi thiếu thông tin mà dừng lại, kết thúc câu trả lời bằng một dòng `CẦN HỎI:`. Workbench thấy dòng đó thì đưa task sang cột “Chờ duyệt” để bạn trả lời bằng bình luận và **Gửi và chạy tiếp**.

**Tự nhận kết quả.** Tùy chọn cho task của agent hoặc cụm: chạy xong thì task chuyển luôn sang `Xong`, không chờ bạn duyệt. Hợp với chuỗi task phụ thuộc nhau. Task đang chờ duyệt plan hoặc chờ trả lời thì chưa được nhận.

**Lịch định kỳ.** Mỗi lịch có một biểu thức cron (5 trường, hoặc `@every 2h`, `@daily`), tính theo giờ của máy. Tới giờ, lịch tạo một task mới giao cho **người nhận** của lịch, là một agent (provider và model) hoặc một cụm agent, rồi đưa vào hàng chờ. Lịch cũng chọn được skill cho task của nó, giống hộp thoại task; skill bị xóa khỏi thư viện sau đó thì được bỏ qua. Lịch không chạy bù các lần bị lỡ khi workbench tắt, và bỏ lượt nếu task của lần trước chưa chạy xong.

**Biểu đồ Gantt.** Vẽ kế hoạch (giờ bắt đầu tới hạn chót), lần agent chạy thực tế và mũi tên phụ thuộc. Xem theo giờ, ngày hoặc tuần, lọc theo project. Task chưa có mốc thời gian nào được liệt kê riêng bên dưới.

**Mở thư mục.** Nút mở thư mục của project có ở Cài đặt và ở trang của task; thư mục mở bằng trình quản lý file của máy.

## Theo dõi agent đang chạy

Một lần chạy lâu có thể là agent đang làm thật, cũng có thể là đang kẹt. Trong lúc task chạy, thẻ của task trên bảng và trang của task hiện một dòng tình trạng, tự cập nhật:

> Bước 2/3 · Người review · Chạy 4 phút · động tĩnh cuối 20 giây trước · 12 lượt · 35.000 token · Đang: gọi Bash {"command":"go test ./..."}

- **Bước** và vai trò chỉ có ở task giao cho cụm agent; task giao cho một agent thì dòng bắt đầu từ thời gian chạy.
- **Động tĩnh cuối** là lúc gần nhất agent có một sự kiện: gọi tool, nhận kết quả, viết trả lời, hoặc dùng thêm token.

Workbench cảnh báo trong hai trường hợp:

| Cảnh báo | Mặc định | Khi nào |
|---|---|---|
| Im lặng | 10 phút | Lần chạy không có động tĩnh nào trong ngần ấy phút |
| Lặp | 5 lần | Agent gọi cùng một thao tác (cùng tool, cùng tham số) ngần ấy lần liên tiếp |

Cảnh báo hiện ngay trên dòng tình trạng (đổi sang màu vàng), thành một dòng ở **Nhật ký** (`run.stalled`, `run.looping`), và gửi qua Telegram nếu đã ghép đôi, kèm nút **Dừng agent**. Mỗi loại chỉ báo một lần cho một lần chạy.

- **Workbench chỉ báo, không tự dừng agent.** Một lệnh build hay test dài cũng im lặng như một agent bị treo, nên lời cảnh báo nói “có thể đang kẹt”. Bạn xem log của lần chạy rồi quyết định bấm **Dừng agent** hay để chạy tiếp.
- Hai ngưỡng đổi được ở **Cài đặt**, mục **Giới hạn**, phần “Cảnh báo khi agent có vẻ kẹt”; đặt 0 là tắt cảnh báo đó. Số mới áp dụng từ lần chạy sau.
- Agent nối qua MCP đọc được tình trạng này bằng `get_task` (trường `progress`).

## Kiểm soát token

Trần tính trên **token mới**: token vào không lấy từ cache cộng token ra. Token đọc từ cache được ghi riêng và không tính vào trần. Cách tính này áp dụng cho cả Claude Code chạy bằng gói subscription, nơi không có hóa đơn theo token.

| Giới hạn | Mặc định | Khi chạm |
|---|---|---|
| Trần token mỗi ngày | 5.000.000 | Agent đang chạy bị dừng (kể cả lượt trả lời trong Chat), hàng chờ tạm nghỉ tới ngày hôm sau hoặc tới khi nâng trần |
| Trần token cho một task | 1.000.000 | Lần chạy bị dừng, task chuyển sang `Lỗi`; nâng trần mới chạy tiếp được |
| Số agent chạy cùng lúc | 2 | Task còn lại nằm chờ |
| Số lượt tối đa của một lần chạy | 50 | Lần chạy bị dừng, phần đã làm được giữ lại |

Trong lúc Claude Code đang chạy, số token ra của tin nhắn đang sinh được ước lượng từ độ dài nội dung; con số chính xác được ghi lại khi lần chạy kết thúc bình thường.

## Báo cáo

Trang **Báo cáo** tổng hợp kết quả của một kỳ để bạn xem lại hoặc mang đi báo cáo. Chọn **Tuần**, **Tháng** hoặc **Năm**, bấm mũi tên để lùi về kỳ trước hay tới kỳ sau, và lọc theo project nếu cần. Tuần tính từ thứ hai tới chủ nhật, theo giờ của máy.

| Phần | Nội dung |
|---|---|
| **Tổng quan** | Task xong (đúng hạn, trễ hạn, thời gian hoàn thành trung bình), task tạo mới, task bị bỏ, task còn mở và quá hạn, lần chạy của agent và tỷ lệ thành công, token mới, chi phí, thời gian agent chạy, số sự cố, số lần agent cần bạn (hỏi lại, plan chờ duyệt). Mỗi số kèm mức tăng giảm so với kỳ liền trước |
| **Theo thời gian** | Hai biểu đồ cột (task tạo mới và task xong; token mới) kèm bảng số liệu. Kỳ tuần và tháng chia theo ngày, kỳ năm chia theo tháng |
| **Theo project** | Mỗi project một dòng: task tạo mới, xong, trễ hạn, còn mở, quá hạn, lần chạy, tỷ lệ thành công, token, chi phí, thời gian agent chạy |
| **Theo người nhận** | Cùng các cột đó cho từng người nhận: bạn, từng agent (provider và model), từng cụm agent, và một dòng riêng cho trang Chat |
| **Theo model** | Lần chạy, lượt chat, token vào, ra, từ cache và chi phí của từng model |
| **Task xong trong kỳ** | Từng task: xong lúc nào, mất bao lâu, đúng hay trễ hạn, token đã dùng |
| **Task quá hạn chưa xong** | Task còn mở mà đã qua hạn chót, trễ nhiều nhất đứng trước |
| **Sự cố** | Lần chạy lỗi, lần bị ngắt giữa chừng, cảnh báo agent im lặng hoặc lặp, lần chạm trần token |

**Xuất Excel.** Nút **Xuất Excel** tải file `.xlsx` của kỳ đang xem, mỗi phần ở trên là một sheet (8 sheet), sheet đầu đặt số của kỳ này cạnh kỳ trước và mức chênh lệch. Ngày giờ và con số là ô ngày, ô số thật của Excel nên lọc, sắp xếp và tính tiếp được.

**Nhờ agent viết báo cáo.** Agent trong trang Chat và agent ngoài đã nối đọc được báo cáo bằng tool `get_report` (nhóm **Xem**, bật sẵn), với tham số `period` (`week`, `month`, `year`), `date` (một ngày trong kỳ) và `project` (tên project). Ví dụ hỏi trong Chat: “tổng kết tuần này giúp tôi, so với tuần trước” hay “viết báo cáo tháng 11 của project Demo”. Tool trả cùng số liệu với trang Báo cáo; danh sách task xong, task quá hạn và sự cố mỗi loại tối đa 50 dòng.

Cần biết khi đọc số:

- Một task tính là **xong** ở thời điểm nó chuyển sang cột Xong (bạn nhận kết quả, hoặc tự đánh dấu xong). Với database tạo từ bản cũ, task đã xong từ trước lấy giờ của dòng nhật ký nhận kết quả, không có thì lấy lần sửa cuối.
- **Còn mở** và **quá hạn** tính ở cuối kỳ; kỳ đang diễn ra thì tính ở lúc lập báo cáo. Task đã xong rồi được mở lại coi như chưa từng xong.
- Lần chạy tính vào kỳ theo lúc nó bắt đầu. Tỷ lệ thành công tính trên các lần chạy có kết quả (thành công hoặc lỗi), không tính lần bạn bấm dừng.
- Token và chi phí gồm cả lượt trả lời trong trang Chat. “Token mới” là token vào không lấy từ cache cộng token ra, như ở trang Mức dùng.
- Task đã xóa không còn trong báo cáo, kể cả báo cáo của kỳ cũ.

## Provider và quyền của agent

**Claude Code** gọi `claude -p --output-format stream-json` trong thư mục dự án, dùng phiên đăng nhập sẵn có. Workbench luôn thêm `--strict-mcp-config`, nên agent không dùng các MCP server cá nhân của bạn; muốn cấp server nào thì khai báo riêng (xem [Skill và MCP server](#skill-và-mcp-server)).

**Chuẩn OpenAI** là bất kỳ endpoint nào có `POST <base URL>/chat/completions` và model hỗ trợ gọi tool (function calling). Workbench tự chạy vòng lặp agent với bộ tool `list_files`, `read_file`, `write_file`, `edit_file`, `search`. Mọi đường dẫn bị giới hạn trong thư mục dự án, và thư mục `.git` bị chặn. API key lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện. Mỗi provider có ô **Giới hạn ngữ cảnh (token)**, dùng để [tóm gọn phiên dài](#khi-phiên-quá-dài-tóm-gọn-ngữ-cảnh).

Các quyền chỉnh trong **Cài đặt**:

| Cài đặt | Mặc định | Tác dụng |
|---|---|---|
| Cho agent Claude Code dùng mọi tool | Bật | Chạy `--permission-mode acceptEdits` kèm `--allowedTools` liệt kê mọi tool, nên agent không bị từ chối giữa chừng. Tắt thì agent chỉ đọc và sửa file |
| Tool được cấp thêm | Trống | Ví dụ `Bash(git log *), Bash(npm test)`: cho phép vài lệnh khi đã tắt “dùng mọi tool”. Không áp dụng cho các bước của cụm |
| Tool bị cấm | Trống | Ví dụ `WebSearch, Bash(rm *)`: luôn bị từ chối, kể cả khi bật “dùng mọi tool”. Áp dụng cho cả các bước của cụm |
| Cho agent Claude Code điều khiển Chrome | Tắt | Thêm cờ `--chrome` và cấp các tool `mcp__claude-in-chrome` |
| Cho agent của provider chuẩn OpenAI chạy lệnh shell | Tắt | Thêm tool `run_command` |

Hai ô tool viết theo cú pháp quyền của Claude Code, cách nhau bằng dấu phẩy.

**Khi bật “dùng mọi tool”.** Danh sách tool là `claudeTools` trong `internal/runner/claude.go`. Nó gồm lệnh shell (`Bash`, `PowerShell`), web (`WebSearch`, `WebFetch`), agent con, hẹn giờ, và các tool đưa nội dung ra dịch vụ bên ngoài bằng tài khoản Claude của bạn. Lệnh shell chạy với quyền của bạn và không bị giới hạn trong thư mục dự án. Nội dung trang web là dữ liệu bên ngoài, có thể chứa chỉ dẫn gài sẵn. Nếu sau khi nâng cấp Claude Code mà log báo “requested permissions to use X”, thêm `X` vào `claudeTools`.

**Khi bật điều khiển Chrome.** Agent mở tab, bấm, gõ và đọc trang trong Chrome của bạn qua extension Claude in Chrome, bằng các phiên bạn đang đăng nhập. Cần Chrome đang mở, extension đã cài và đăng nhập cùng tài khoản Claude; trang nào extension chưa được phép vào thì bạn cho phép trong Chrome. Nội dung trang và tin nhắn là dữ liệu bên ngoài, nên chỉ bật khi task cần trình duyệt.

**Lệnh shell của provider chuẩn OpenAI.** `run_command` chạy với quyền của bạn và không bị giới hạn trong thư mục dự án. Provider chuẩn OpenAI chưa có tool web.

## Skill và MCP server

Cả hai được chọn cho từng task trong hộp thoại task, phần **Tùy chọn cho agent**. Skill còn chọn được cho từng lịch ở trang **Lịch**; MCP server còn chọn được cho từng phiên ở trang **Chat**, xem [Chat với agent](#chat-với-agent); task tạo bằng `/new` trên Telegram thì không kèm skill hay MCP server nào. Chúng là kho riêng của workbench, tách khỏi skill và MCP server bạn cài cho Claude Code: thêm ở bên này thì bên kia không thấy.

**Skill** là bản hướng dẫn cách làm một loại việc: một thư mục có file `SKILL.md`, đúng dạng skill của Claude Code. Trang **Skill** quản lý thư viện: tạo mới, sửa, xóa, hoặc nhập từ `~/.claude/skills` (bản nhập là bản sao, thay bản trùng tên trong thư viện). Mặc định agent tự chọn skill phù hợp trong các skill của task; tích “Bắt buộc dùng skill đã chọn” thì đề bài yêu cầu agent phải dùng.

- Claude Code: skill được chép vào `.claude/skills` của thư mục dự án trong lúc chạy và gỡ ra ngay khi chạy xong. Repo đã có skill cùng tên thì dùng bản của repo.
- Provider chuẩn OpenAI: nội dung hướng dẫn được ghép vào đề bài; các file đi kèm skill không dùng được.

**MCP server** cho agent thêm tool, ví dụ tra cứu database hay gọi hệ thống nội bộ. Workbench kèm sẵn một server cho [MantisBT](#mcp-server-có-sẵn-cho-mantisbt) và một cho [Redmine](#mcp-server-có-sẵn-cho-redmine). Chỉ dùng được khi task hoặc phiên chat chạy bằng Claude Code, kể cả cụm. Khai báo trong **Cài đặt**: chạy một lệnh trên máy (stdio) hoặc nối tới server từ xa (HTTP, SSE).

- Lúc chạy, workbench ghi các server của task vào một file cấu hình tạm và truyền cho `claude -p` bằng `--mcp-config`. File bị xóa khi phiên kết thúc.
- Agent chỉ thấy các server mà task (hoặc phiên chat) chọn, và được dùng **mọi tool** của chúng mà không hỏi lại. Hãy cân nhắc quyền của tài khoản mà server dùng, nhất là với database.
- Biến môi trường và header lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện.

### MCP server có sẵn cho MantisBT

Repo này kèm một MCP server cho [MantisBT](https://www.mantisbt.org/): agent xem project và ticket, và khi bạn cho phép thì tạo ticket và thêm ghi chú. Nó là một chương trình riêng, `bin\mantis-mcp.exe`, không cần workbench đang chạy, nên agent ngoài như Codex hay Claude Code cũng dùng được. Nó gọi REST API của Mantis (bản 2.x) bằng API token của bạn, nên agent chỉ thấy và làm được những gì tài khoản đó được phép.

**Cấu hình một lần.** Địa chỉ trang và token nằm trong một file dùng chung, mặc định là `C:\Users\<bạn>\.mantis-mcp\config.json` (ngoài mọi repo). Nơi nào cần dùng chỉ việc gọi lệnh, không phải chép token vào từng chỗ.

1. Trên Mantis, vào **My Account → API Tokens** và tạo một token.
2. Chạy `.\bin\mantis-mcp.exe -init` để tạo file mẫu, rồi mở file và điền:

   ```json
   {
     "url": "https://địa-chỉ-trang-mantis",
     "token": "<token vừa tạo>"
   }
   ```

3. Chạy `.\bin\mantis-mcp.exe -check`. Nó in ra tài khoản, quyền và số project xem được; token không bao giờ được in.

File lưu token dạng chữ thường. Không muốn vậy thì thay dòng `token` bằng `"token_env": "TÊN_BIẾN"` và đặt token vào biến môi trường Windows có tên đó. Đừng dán token vào chat, và đừng để file này trong thư mục có git.

**Khai báo ở nơi dùng.** Trong **Cài đặt** của workbench, mục MCP server, thêm một server loại “Lệnh trên máy”, rồi tick nó cho task hoặc phiên chat cần dùng:

| Ô | Chỉ xem | Được tạo ticket |
|---|---|---|
| Tên | `mantis` | `mantis-ghi` |
| Lệnh | Đường dẫn đầy đủ tới `mantis-mcp.exe` | Như bên trái |
| Tham số | Để trống | `-write` |
| Biến môi trường | Để trống | Để trống |

Với agent ngoài cũng vậy: lệnh là `mantis-mcp.exe`, thêm tham số `-write` nếu cho tạo ticket. Ví dụ trong `config.toml` của Codex:

```toml
[mcp_servers.mantis]
command = "D:\\GITHUB\\workbench\\bin\\mantis-mcp.exe"
```

**Mặc định chỉ xem.** Không có `-write` thì hai tool ghi không tồn tại. Workbench cho agent dùng mọi tool của server đã tick, nên đây là khóa thật; vì vậy nên khai báo hai server như bảng trên và chỉ tick `mantis-ghi` khi cần tạo ticket. Quyền ghi không đặt được trong file cấu hình.

| Tham số | Biến môi trường | Ý nghĩa |
|---|---|---|
| `-config <file>` | `MANTIS_CONFIG` | Dùng file cấu hình khác thay cho file mặc định |
| `-url <địa chỉ>` | `MANTIS_URL` | Địa chỉ trang Mantis; thắng giá trị trong file |
| | `MANTIS_TOKEN` | API token; thắng giá trị trong file. Token không có tham số dòng lệnh |
| `-write` | `MANTIS_WRITE=1` | Cho tạo ticket và thêm ghi chú |
| `-init` | | Tạo file cấu hình mẫu rồi thoát; file đã có thì giữ nguyên |
| `-check` | | Thử kết nối bằng cấu hình hiện tại rồi thoát |

Lệnh `workbench.exe mantis-mcp` làm đúng những việc trên với cùng tham số và cùng file cấu hình, cho máy chỉ có `workbench.exe`.

| Tool | Làm gì |
|---|---|
| `whoami` | Token thuộc tài khoản nào, quyền gì, server có được ghi không. Dùng để kiểm tra kết nối |
| `list_projects`, `get_project` | Project xem được; category, phiên bản và trường tùy chỉnh (trường nào bắt buộc) của một project |
| `list_filters` | Các bộ lọc đã lưu trên Mantis |
| `list_issues` | Một trang ticket theo project và bộ lọc (`assigned`, `reported`, `monitored`, `unassigned`, hoặc id bộ lọc đã lưu) |
| `search_issues` | Tìm ticket theo cụm chữ, không phân biệt hoa thường và dấu tiếng Việt |
| `get_issue` | Toàn bộ một ticket: mô tả, trường tùy chỉnh, ghi chú, tên file đính kèm, ticket liên quan, link |
| `create_issue` | Tạo ticket (chỉ khi có `-write`) |
| `add_note` | Thêm ghi chú công khai hoặc riêng tư vào ticket (chỉ khi có `-write`) |

- **Tìm theo chữ là đọc rồi lọc.** REST API của Mantis không tìm theo từ khóa, nên `search_issues` đọc lần lượt từng trang 50 ticket (mặc định 5 trang, nhiều nhất 20) và lọc ở máy bạn. Kết quả ghi rõ đã đọc bao nhiêu ticket và còn ticket chưa đọc hay không; thu hẹp bằng project hoặc bộ lọc thì nhanh và đủ hơn.
- **Tạo ticket là việc người khác nhìn thấy**, và Mantis có thể gửi email cho người liên quan. Tool không xóa, không đổi trạng thái, không giao lại người xử lý và không tải file lên. Trường bắt buộc do trang Mantis của bạn quy định; Mantis từ chối thì lời báo của nó được trả nguyên cho agent.
- Nội dung file đính kèm và lịch sử thay đổi của ticket không được trả về; mô tả và ghi chú quá dài bị cắt bớt, ticket nhiều hơn 60 ghi chú thì chỉ hiện 60 ghi chú mới nhất.
- Nội dung ticket là dữ liệu của tổ chức bạn và được gửi tới model mà agent đang dùng. Hãy hỏi người phụ trách hệ thống trước khi nối, và ưu tiên token của tài khoản chỉ xem khi chỉ cần tra cứu.
- Cấu hình thiếu hoặc hỏng thì server vẫn chạy và mỗi lời gọi tool báo rõ thiếu gì, để agent nói lại được cho bạn.

### MCP server có sẵn cho Redmine

Repo này cũng kèm một MCP server cho [Redmine](https://www.redmine.org/), làm theo đúng cách của server Mantis ở trên: một chương trình riêng `bin\redmine-mcp.exe`, không cần workbench đang chạy, mặc định chỉ xem. Nó gọi REST API của Redmine bằng API key của bạn, nên agent chỉ thấy và làm được những gì tài khoản đó được phép. Trang Redmine phải bật REST API (quản trị bật ở **Administration → Settings → API**).

**Cấu hình một lần.** File dùng chung mặc định là `C:\Users\<bạn>\.redmine-mcp\config.json`.

1. Trên Redmine, vào **My account**, phần **API access key** ở cột bên phải, bấm **Show** để lấy key.
2. Chạy `.\bin\redmine-mcp.exe -init` để tạo file mẫu, rồi mở file và điền:

   ```json
   {
     "url": "https://địa-chỉ-trang-redmine",
     "api_key": "<key vừa lấy>"
   }
   ```

3. Chạy `.\bin\redmine-mcp.exe -check`. Nó in ra tài khoản và số project xem được; key không bao giờ được in.

File lưu key dạng chữ thường. Không muốn vậy thì thay dòng `api_key` bằng `"api_key_env": "TÊN_BIẾN"` và đặt key vào biến môi trường Windows có tên đó. Đừng dán key vào chat, và đừng để file này trong thư mục có git.

**Khai báo ở nơi dùng** giống hệt Mantis: trong **Cài đặt** thêm server loại “Lệnh trên máy” tên `redmine` với lệnh là đường dẫn đầy đủ tới `redmine-mcp.exe`; muốn cho tạo issue thì thêm một server nữa tên `redmine-ghi` với tham số `-write` và chỉ tick nó khi cần. Agent ngoài cũng dùng đúng lệnh đó.

| Tham số | Biến môi trường | Ý nghĩa |
|---|---|---|
| `-config <file>` | `REDMINE_CONFIG` | Dùng file cấu hình khác thay cho file mặc định |
| `-url <địa chỉ>` | `REDMINE_URL` | Địa chỉ trang Redmine; thắng giá trị trong file |
| | `REDMINE_API_KEY` | API key; thắng giá trị trong file. Key không có tham số dòng lệnh |
| `-write` | `REDMINE_WRITE=1` | Cho tạo issue và thêm ghi chú |
| `-init` | | Tạo file cấu hình mẫu rồi thoát; file đã có thì giữ nguyên |
| `-check` | | Thử kết nối bằng cấu hình hiện tại rồi thoát |

| Tool | Làm gì |
|---|---|
| `whoami` | Key thuộc tài khoản nào, server có được ghi không. Dùng để kiểm tra kết nối |
| `list_projects`, `get_project` | Project xem được; tracker, category, phiên bản, trường tùy chỉnh và thành viên của một project |
| `list_options` | Tracker, trạng thái, mức ưu tiên và bộ lọc đã lưu của trang Redmine |
| `list_issues` | Một trang issue kèm tổng số, lọc theo project, trạng thái, người xử lý, người tạo, tracker, mức ưu tiên, bộ lọc đã lưu hoặc chữ trong tiêu đề. Mặc định chỉ lấy issue đang mở |
| `search_issues` | Tìm theo từ khóa trong tiêu đề, mô tả và ghi chú, bằng ô tìm kiếm của chính Redmine |
| `get_issue` | Toàn bộ một issue: mô tả, trường tùy chỉnh, ghi chú và lịch sử thay đổi, tên file đính kèm, issue con, issue liên quan, link |
| `create_issue` | Tạo issue (chỉ khi có `-write`) |
| `add_note` | Thêm ghi chú công khai hoặc riêng tư vào issue (chỉ khi có `-write`) |

- **Gọi bằng tên là được.** Project nhận tên, mã hoặc id; trạng thái, tracker, mức ưu tiên, category, phiên bản và bộ lọc đã lưu nhận tên hoặc id. Người xử lý nhận `me`, id, hoặc tên một thành viên của project (khi đó phải cho biết project).
- **Tìm theo chữ do Redmine làm**, nên nhanh và có tổng số, nhưng có khớp chữ không dấu với chữ có dấu hay không là tùy máy chủ Redmine. Redmine cũ hơn 3.3 không tìm được qua API; khi đó dùng `list_issues` với `subject`.
- **Tạo issue là việc người khác nhìn thấy**, và Redmine có thể gửi email cho người liên quan. Tool không xóa, không đổi trạng thái, không giao lại người xử lý, không ghi giờ làm và không tải file lên. Trường bắt buộc do trang Redmine của bạn quy định; Redmine từ chối thì lời báo của nó được trả nguyên cho agent.
- Nội dung file đính kèm không được trả về; mô tả và ghi chú quá dài bị cắt bớt, issue có hơn 60 lần sửa thì chỉ hiện 60 lần mới nhất. API key và email mà Redmine trả kèm thông tin tài khoản không bao giờ được chuyển cho agent.
- Giá trị được chọn và trường nào bắt buộc của trường tùy chỉnh chỉ hiện khi tài khoản là quản trị; tài khoản thường chỉ thấy tên trường.
- Nội dung issue là dữ liệu của tổ chức bạn và được gửi tới model mà agent đang dùng. Hãy hỏi người phụ trách hệ thống trước khi nối.

## Cụm agent

Trước khi dùng, cài môi trường cho cụm một lần: xem bước 3 của [Cài đặt](#cài-đặt).

Một **cụm** là một nhóm agent có tên riêng, cùng làm một task theo các bước nối tiếp, ví dụ lập trình viên → người review → người bàn giao. [CrewAI](https://docs.crewai.com) điều phối thứ tự các bước và chuyển kết quả bước trước cho bước sau.

| Provider của cụm | Mỗi bước chạy thế nào | Tool của agent |
|---|---|---|
| **Claude Code** | Một phiên `claude -p` riêng trong thư mục dự án, dùng gói đăng nhập sẵn có | Tool của chính Claude Code, giới hạn theo quyền của agent |
| **Chuẩn OpenAI** | CrewAI gọi thẳng endpoint; model phải hỗ trợ gọi tool | Bộ tool file của workbench, giới hạn trong thư mục dự án |

**Dựng cụm** ở trang **Cụm agent**:

- **Agent**: vai trò, mục tiêu, bối cảnh, model (trống thì dùng model mặc định của cụm) và quyền: đọc file, ghi file, chạy lệnh. Quyền chạy lệnh chỉ có hiệu lực khi cài đặt tương ứng của provider đang bật: “Cho agent Claude Code dùng mọi tool” hoặc “Cho agent của provider chuẩn OpenAI chạy lệnh shell”.
- **Bước**: mỗi bước giao cho một agent, chạy theo thứ tự từ trên xuống; bước sau nhận kết quả của bước trước. Viết `{yeu_cau}` trong mô tả bước để chèn đề bài của task vào đó; nếu không bước nào có `{yeu_cau}` thì đề bài được gắn vào bước đầu.
- Nút **Điền mẫu** tạo sẵn cụm code → review → bàn giao để sửa lại.

**Giao task cho cụm.** Ở Task mới, chọn người nhận **Cụm: tên cụm** và project. Task của cụm đi đúng vòng đời của task giao cho agent. Log của lần chạy chia theo từng bước, kèm số token của bước; kết quả ghi vào task là phần trả lời của từng bước.

**Các cụm gọi nhau (A2A).** Trong phần “Cụm được giao việc sang” của một cụm, chọn các cụm mà nó được phép giao việc. Agent của cụm đó có thêm tool `call_crew`; khi agent gọi, workbench chạy cụm kia theo giao thức [A2A](https://a2a-protocol.org) (JSON-RPC `message/send`) rồi trả kết quả về cho agent đã gọi. Hãy viết trong mô tả bước khi nào cần giao việc và giao cho cụm nào.

- Cụm được giao làm việc trong cùng thư mục dự án với cụm gọi nó. Log của nó hiện trong cùng lần chạy, mang tên cụm; token của nó cộng vào lần chạy, nên các trần token vẫn có hiệu lực.
- Mỗi cụm chạy bằng provider và model của chính nó.
- Một chuỗi giao việc dài tối đa 3 cụm, một cụm không nhận việc từ chuỗi đang chờ chính nó, và mỗi lần chạy giao việc tối đa 10 lần.
- Mỗi cụm có thẻ A2A ở `/a2a/crews/{id}/.well-known/agent-card.json`. Chỉ cụm đang chạy một task mới giao việc được: workbench cấp cho nó một token dùng riêng cho lần chạy đó. Chương trình bên ngoài không khởi động được cụm qua A2A.

**Cụm chạy bằng Claude Code.** Với mỗi bước, tiến trình của cụm gửi đề bài của bước (vai trò, mục tiêu, việc cần làm, kết quả các bước trước) về workbench; workbench chạy một phiên `claude -p` và trả câu trả lời cuối về cho CrewAI. Không cần dịch vụ trung gian nào khác. Log, token và trần token của phiên được tính như một task Claude Code thường.

| Quyền của agent | Tool Claude Code có trong phiên |
|---|---|
| Đọc file | `Read`, `Glob`, `Grep` |
| Sửa file | `Edit`, `Write`, `NotebookEdit` |
| Chạy lệnh (cần bật “dùng mọi tool”) | `Bash`, `PowerShell`, `Monitor` |
| Bật “dùng mọi tool” | Thêm `WebSearch`, `WebFetch` cho mọi agent; agent có đủ ba quyền được mọi tool như một task Claude Code thường |

- Tool nằm ngoài danh sách thì không tồn tại trong phiên (cờ `--tools`), nên agent chỉ có quyền đọc không sửa được file.
- Cụm được giao việc sang cụm khác thì phiên có thêm tool `mcp__workbench__call_crew`, do một server MCP nhỏ của workbench cung cấp (`crew/call_crew_mcp.py`). Cấu hình MCP của phiên, có chứa token của lần chạy, nằm trong một file tạm và bị xóa khi phiên kết thúc.
- Mỗi bước là một phiên mới phải nạp lại ngữ cảnh, nên cụm tốn token hơn một agent đơn làm cùng việc.

**Cách chạy.** Mỗi lần chạy cụm là một tiến trình Python riêng (`crew/run_crew.py`), khởi động mất khoảng 10 giây. Với provider chuẩn OpenAI, API key được truyền cho tiến trình qua stdin, không ghi ra file. Telemetry và trace của CrewAI bị tắt.

**Môi trường Python của cụm.** Cần cho mọi cụm, kể cả cụm chạy bằng Claude Code; chưa cài thì các phần khác của workbench vẫn chạy bình thường. Nút **Cài môi trường** chạy `uv sync --frozen` trong thư mục `crew`, tức là cài đúng các phiên bản ghi trong `crew/uv.lock`; tự chạy `uv sync` trong thư mục đó cũng được.

- Mã Python của cụm nằm sẵn trong `workbench.exe`. Khi thư mục `crew` chưa có, workbench bung mã ra đó và đặt file `.workbench-embedded` để đánh dấu. Thư mục có dấu này được ghi đè mỗi lần khởi động cho khớp với bản exe; `.venv` thì được giữ.
- Thư mục `crew` của mã nguồn không có dấu đó nên workbench không đụng vào: sửa file Python ở đây có hiệu lực ngay.

## Nối agent khác vào workbench (MCP)

Workbench tự là một MCP server. Agent nối vào thì hỏi thẳng được workbench đang có gì và làm việc trong đó (task, cụm agent, skill, lịch, …), thay vì bạn phải mở giao diện. Hai nơi dùng nó:

- **Agent trong trang Chat** được nối sẵn, không cần làm gì.
- **Agent ngoài** như Codex hay Claude Code chạy ở terminal: nối theo hướng dẫn trong **Cài đặt**, mục **Nối agent khác vào workbench**. Mục đó có sẵn lệnh và đoạn cấu hình đúng với máy của bạn để chép.

| Cách nối | Dùng khi | Cấu hình |
|---|---|---|
| HTTP | Agent nối được MCP qua địa chỉ web | `http://127.0.0.1:7900/mcp`. Claude Code: `claude mcp add --transport http workbench http://127.0.0.1:7900/mcp` |
| Chạy một lệnh (stdio) | Agent chỉ nối MCP bằng cách chạy một lệnh | Lệnh `workbench.exe mcp`. Codex: thêm vào `config.toml` mục `[mcp_servers.workbench]` với `command` là đường dẫn tới `workbench.exe` và `args = ["mcp"]` |

`workbench.exe mcp` chỉ là cầu nối: nó chuyển lời gọi của agent tới workbench đang chạy. Workbench chưa chạy thì agent nhận được lỗi nói rõ điều đó. Nếu workbench nghe ở địa chỉ khác mặc định thì thêm `-addr <địa chỉ>` sau `mcp`.

### Chọn agent được làm gì

Tool của cổng này chia thành 10 nhóm. Trong **Cài đặt**, mục **Nối agent khác vào workbench**, phần **Agent được làm gì**, bạn tick nhóm nào thì agent dùng được tool của nhóm đó. Nhóm bỏ tick thì agent không thấy tool, và có gọi thẳng tên tool cũng bị từ chối.

- Lựa chọn này áp dụng chung cho agent trong trang Chat và mọi agent ngoài (Codex, Claude Code ở terminal, …), có hiệu lực ngay. Agent ngoài đang nối sẵn phải nối lại mới thấy tool của nhóm vừa bật.
- Chỉ bạn đổi được lựa chọn này, trên giao diện. Không có tool nào cho agent tự bật thêm nhóm.
- Bỏ tick hết thì phiên Chat không còn tool nào của workbench.

| Nhóm | Mặc định | Tool | Việc |
|---|---|---|---|
| **Xem** | Bật | `overview` | Tình trạng chung: số task theo trạng thái, hàng chờ, token hôm nay, tên các project, người nhận việc, skill |
| | | `list_projects`, `list_assignees`, `list_skills`, `list_schedules` | Project; người nhận việc (provider và model, cụm agent); thư viện skill; lịch định kỳ |
| | | `list_tasks`, `get_task` | Tìm task theo từ khóa, trạng thái, project, người nhận, độ ưu tiên; đọc một task kèm các lần chạy và bình luận |
| | | `get_crew`, `get_skill` | Định nghĩa đầy đủ của một cụm agent; nội dung một skill |
| | | `get_usage`, `list_activity`, `get_permissions` | Mức dùng token; nhật ký; quyền agent chạy task đang có |
| | | `get_report` | Báo cáo của một tuần, tháng hoặc năm, kèm số của kỳ trước (xem [Báo cáo](#báo-cáo)) |
| | | `get_logs` | Log chi tiết của workbench để tìm lỗi: lọc theo ngày, mức, từ khóa, số task (xem [Log chi tiết](#log-chi-tiết)) |
| **Task** | Bật | `create_task`, `update_task` | Tạo task ở Cần làm (kèm `run` thì chạy ngay); sửa task |
| | | `run_task`, `stop_task` | Đưa task vào hàng chờ chạy; dừng agent đang chạy hoặc rút task khỏi hàng chờ |
| **Duyệt và xóa task** | Tắt | `approve_plan`, `accept_task` | Duyệt plan để agent làm thật; nhận kết quả của task đang chờ duyệt |
| | | `discard_task`, `delete_task` | Bỏ task; xóa hẳn task chưa từng chạy. Cả hai không làm lại được |
| **Cụm agent** | Bật | `create_crew`, `update_crew` | Tạo cụm (agent, bước việc, cụm được gọi sang); sửa cụm có sẵn |
| **Skill** | Bật | `create_skill`, `update_skill` | Thêm skill vào thư viện; sửa mô tả hoặc nội dung skill |
| **Lịch định kỳ** | Bật | `create_schedule` | Tạo lịch: tới giờ, lịch tự tạo task và cho agent hoặc cụm agent chạy |
| **Project** | Bật | `create_project` | Thêm project trỏ tới một thư mục git đã có trên máy |
| **Provider** | Tắt | `create_provider` | Thêm provider chuẩn OpenAI, không kèm API key |
| **MCP server cho agent** | Tắt | `list_mcp_servers`, `create_mcp_server` | Xem và khai báo MCP server cho agent Claude Code, không kèm biến môi trường hay header |
| **Quyền của agent** | Tắt | `update_permissions` | Bật tắt: Claude Code dùng mọi tool, điều khiển Chrome, provider chuẩn OpenAI chạy lệnh shell, tool cấp thêm, tool cấm |

Bốn nhóm tắt sẵn là những nhóm nên cân nhắc trước khi bật:

- **Duyệt và xóa task**: bỏ và xóa task không làm lại được; duyệt plan và nhận kết quả vốn là chỗ bạn kiểm tra việc của agent.
- **Provider**: task giao cho một provider sẽ gửi nội dung giao việc và file trong project tới địa chỉ của provider đó.
- **MCP server cho agent**: server loại stdio là một lệnh sẽ chạy trên máy bạn. Server do agent khai báo chỉ chạy khi bạn chọn nó cho một task trong hộp thoại task; tool của cổng này không gắn MCP server vào task.
- **Quyền của agent**: bật nhóm này là agent tự mở được quyền cho các task chạy sau đó, ví dụ cho chạy lệnh shell hoặc điều khiển Chrome.

Vài điều giống nhau ở mọi nhóm:

- Agent gọi task bằng số, còn project, người nhận, cụm, skill **bằng tên**, đúng như khi nhập Excel: người nhận là `Tôi`, `Cụm <tên cụm>` hoặc `<tên provider> · <model>`. Tên sai thì agent nhận lại lỗi nói rõ sai ở đâu và không có gì được tạo.
- **API key và token không đi qua cổng này.** `create_provider` tạo provider chưa có key, `create_mcp_server` không nhận biến môi trường hay header, và không tool nào trả các giá trị đó về. Bạn tự điền chúng ở **Cài đặt**, mục Provider và MCP server.
- Cổng này không xóa project, provider, cụm, skill, lịch hay MCP server, không sửa lịch và provider đã có, và không đổi trần token. Những việc đó vẫn do bạn làm trên giao diện.
- Agent nối vào làm các việc đang bật mà không hỏi lại bạn. Mỗi việc làm thay đổi dữ liệu được ghi ở **Nhật ký** kèm tên agent, ví dụ “Agent ngoài (codex) cho chạy task #12” hay “Agent của phiên chat #3 tạo cụm agent "Dev-UAT"”.
- Agent chạy task và cụm agent không được nối vào cổng này.

## Telegram

Workbench có thể báo cho bạn qua một bot Telegram khi task cần bạn, và nhận lệnh từ điện thoại. Workbench tự gọi ra Telegram (long polling) nên không mở cổng nào trên máy; bot không gọi model nên không tốn thêm token.

**Thiết lập.**

1. Trong Telegram, mở chat với **@BotFather** (tài khoản có dấu tick), gửi `/newbot` để tạo bot và nhận token. Nên gửi thêm `/setjoingroups` rồi chọn **Disable** để bot không bị thêm vào nhóm.
2. Trong **Cài đặt** của workbench, mục **Telegram**: dán token, tích **Bật Telegram**, bấm **Lưu**. Trạng thái chuyển sang “Đã nối @tên_bot”.
3. Bấm **Tạo mã ghép đôi**, rồi gửi mã đó cho bot từ tài khoản Telegram của bạn (hoặc bấm link “Mở Telegram và gửi mã”). Mã dùng một lần, hết hạn sau 10 phút, và bị hủy sau 5 lần gửi sai.
4. Bấm **Gửi thử** để kiểm tra.

**Bot báo khi nào.** Agent lập xong plan, agent hỏi lại, agent chạy xong (chờ duyệt, hoặc đã tự nhận kết quả), lần chạy lỗi hoặc chạm trần token, lần chạy có vẻ kẹt (im lặng quá lâu hoặc lặp một thao tác, xem [Theo dõi agent đang chạy](#theo-dõi-agent-đang-chạy)), hàng chờ tạm dừng vì trần ngày, và khi tới giờ bắt đầu một task bạn tự làm. Việc bạn đã xử lý trên web thì bot không báo lại. Không gửi được (mất mạng) thì bot thử lại trong 15 phút rồi bỏ.

**Thao tác.** Mỗi thông báo kèm các nút hợp với tình trạng của task: Duyệt plan, Nhận kết quả, Xem diff, Chạy tiếp, Dừng agent, Bỏ task. Muốn trả lời agent, góp ý cho plan hoặc yêu cầu sửa thì **reply vào tin nhắn của task**: nội dung thành bình luận và agent chạy tiếp.

| Lệnh | Việc |
|---|---|
| `/status` | Số task đang chạy, đang chờ, chờ bạn; token hôm nay |
| `/tasks` | Task còn mở; bấm `/t12` trong danh sách để mở task 12 |
| `/task 12` | Thẻ của task kèm các nút |
| `/new tiêu đề` | Tạo task: dòng đầu là tiêu đề, phần sau là nội dung; rồi chọn người nhận, project, model bằng nút |
| `/run 12`, `/stop 12` | Chạy hoặc chạy tiếp; dừng agent hoặc rút khỏi hàng chờ |
| `/approve 12` | Duyệt plan |
| `/accept 12`, `/discard 12` | Nhận kết quả hoặc bỏ task; cả hai đều hỏi lại |
| `/diff 12` | Tóm tắt thay đổi và file diff |
| `/c 12 nội dung` | Gửi bình luận cho task |

**Các chốt an toàn.**

- Bot chỉ nghe đúng một tài khoản đã ghép đôi, trong chat riêng. Tin của người khác và tin trong nhóm bị bỏ qua, không có phản hồi.
- Nhận kết quả và bỏ task luôn qua một bước xác nhận. Nút duyệt plan và nhận kết quả gắn với lần chạy mà tin nhắn mô tả: task đã chạy thêm thì nút cũ bị từ chối, để bạn không duyệt thứ chưa đọc.
- Những gì bạn gửi lúc workbench chưa chạy bị bỏ qua khi workbench mở lại, và tin tới trễ quá 10 phút cũng vậy; bot báo để bạn gửi lại.
- Lệnh làm đổi trạng thái task phải có số task sau một khoảng trắng. Chữ `/lệnh` trong một tin nhắn Telegram bấm vào là gửi đi ngay, nên dạng bấm được chỉ có `/t12`, là lệnh mở thẻ.

**Cần biết.**

- Tài khoản đã ghép đôi cho agent chạy được trên máy này, mà agent có thể có quyền chạy lệnh shell. Hãy bật xác minh 2 bước cho Telegram; mất quyền kiểm soát tài khoản thì bấm **Bỏ ghép đôi** hoặc **Xóa token** trong Cài đặt.
- Mặc định bật “Gửi kèm nội dung”: plan, câu hỏi, trả lời của agent và diff đi qua máy chủ của Telegram (chat với bot không mã hóa đầu cuối). Tắt đi thì tin nhắn chỉ có tên task, trạng thái và các nút. Tên task luôn được gửi.
- Token của bot lưu trong file database, không mã hóa, và không bao giờ được trả về giao diện hay ghi vào log. Lộ token thì gửi `/revoke` cho BotFather.
- Bot chỉ hoạt động khi workbench đang chạy và máy gọi được `api.telegram.org`. Mỗi bot chỉ nối được với một workbench.

## Log chi tiết

Workbench ghi lại chi tiết những gì nó làm vào file chữ, để khi có lỗi thì bạn, hoặc một agent, lần lại được chuyện gì đã xảy ra.

- **Nơi lưu.** Thư mục `logs\` cạnh file database (mặc định `data\logs\`), mỗi ngày một file `workbench-NĂM-THÁNG-NGÀY.log`. File quá 14 ngày tự bị xóa. **Cài đặt** có nút **Mở thư mục log**.
- **Ghi bất đồng bộ.** Log dùng `log/slog` của Go; việc che bí mật và ghi file do một goroutine nền làm, nên không giữ chân agent hay API. Khi log dồn quá 8192 dòng chờ ghi, dòng mới bị bỏ và log có một dòng `WARN  [log] thiếu N dòng log`. Tắt workbench bình thường thì mọi dòng đều được ghi nốt; bị tắt ngang (crash, End task) thì các dòng cuối đang chờ có thể mất.
- **Ghi những gì.** Workbench bật và tắt; mỗi lần chạy của task (bắt đầu, từng sự kiện của agent, kết thúc, thời gian, token, lỗi); từng bước của cụm agent; lịch tới giờ; lượt trả lời trong Chat; tin bot Telegram gửi đi và lệnh nhận về; từng lời gọi qua cổng MCP (ai gọi, tool nào, được hay lỗi); request thay đổi dữ liệu tới API; mọi dòng của Nhật ký; và lỗi nội bộ.
- **Không ghi.** API key, token của bot, biến và header của MCP server được che thành `***` trước khi ghi. Nội dung file đính kèm, nội dung tin nhắn Telegram bạn gửi và tham số của lời gọi MCP không được ghi.
- **Có trong log.** Đường dẫn trên máy, nội dung giao việc, lệnh agent chạy và phần đầu kết quả của lệnh. Hãy xem qua trước khi gửi file log cho người khác.

Mỗi dòng có dạng `ngày giờ MỨC [mảng] nội dung`, với bốn mức `DEBUG`, `INFO`, `WARN`, `ERROR`:

```text
2026-12-27 14:38:29 INFO  [nhật ký] run.started task #15: Bắt đầu lần chạy #3 bằng Claude Code (CLI) · haiku.
2026-12-27 14:38:51 DEBUG [lần chạy] task #15 lần chạy #3 tool: PowerShell {"command":"git status"}
2026-12-27 14:40:01 WARN  [nhật ký] run.stalled task #15: Lần chạy #3 không có động tĩnh nào trong 1 phút …
```

**Đọc log qua MCP.** Tool `get_logs` thuộc nhóm **Xem** (bật sẵn), nên agent trong Chat và agent ngoài đã nối đều đọc được. Tham số, đều không bắt buộc: `date` (ngày `YYYY-MM-DD`, mặc định hôm nay), `level` (mức thấp nhất: `error`, `warn`, `info`, `debug`; mặc định `info`), `q` (từ khóa), `task` (số task), `limit` (số dòng mới nhất, mặc định 200, tối đa 500). Ví dụ hỏi agent: “task 15 chạy lâu thế, xem log giúp tôi nó đang làm gì”.

## Bảo mật

- API chỉ nhận request tới localhost và từ origin localhost; request thay đổi dữ liệu phải có `Content-Type: application/json`. Địa chỉ A2A của các cụm (`/a2a/...`) chịu cùng giới hạn này.
- Workbench không có đăng nhập, nên đừng đổi `-addr` sang địa chỉ mà máy khác truy cập được.
- Kênh duy nhất nhận lệnh từ ngoài máy là bot Telegram, nếu bạn bật.
- Cổng MCP (`/mcp`) chịu cùng giới hạn localhost như API và cũng không có đăng nhập: chương trình nào chạy trên máy bạn cũng nối vào được, và làm được mọi việc thuộc các nhóm tool đang bật (mặc định: xem, quản lý task, cụm agent, skill, lịch, project; xem [Chọn agent được làm gì](#chọn-agent-được-làm-gì)). Cho task chạy là cho một agent sửa file trong project. Chỉ bật các nhóm tắt sẵn (duyệt và xóa task, provider, MCP server, quyền của agent) khi bạn thật sự cần. Agent trong Chat đọc file và (nếu bật “dùng mọi tool”) đọc trang web, là nội dung có thể chứa chỉ dẫn gài sẵn; hãy xem Nhật ký nếu thấy task lạ.
- Log chi tiết nằm trong `data\logs\`, không mã hóa, có đường dẫn trên máy và nội dung giao việc; agent nối qua MCP đọc được khi nhóm **Xem** đang bật.
- File đính kèm của các phiên chat nằm trong `data\chats\`, không mã hóa, và được gửi tới provider của phiên đó.
- API key của provider, biến của MCP server và token của bot Telegram nằm trong file database, không mã hóa. Thư mục `data\` đã nằm trong `.gitignore`; đừng đưa nó vào nơi đồng bộ hoặc chia sẻ chung.

## Phát triển

Chạy hai tiến trình, giao diện tự nạp lại khi sửa code:

```powershell
go run .                # backend ở 127.0.0.1:7900
pnpm --dir web dev      # giao diện ở http://localhost:5173, chuyển /api sang backend
```

Kiểm tra:

```powershell
go test ./...           # mất khoảng 5 đến 7 phút trên Windows
pnpm --dir web build    # gồm cả kiểm tra kiểu TypeScript
cd crew; .venv\Scripts\python.exe -X utf8 -m unittest discover -s tests
```

Test không gọi model thật:

- Runner Claude Code: một lệnh `claude` giả phát lại các sự kiện stream-json.
- Runner chuẩn OpenAI: một server HTTP giả.
- Engine: một runner giả trên repo git tạm.
- Bot Telegram: một máy chủ Telegram giả.
- Cụm agent: CrewAI thật với một LLM giả (`crew/tests/fake_llm.py`) trả lời theo chỉ thị trong prompt; cụm chạy bằng Claude Code dùng một runner Claude Code giả. Các bài này tự bỏ qua khi chưa có `crew\.venv`.

**Cấu trúc mã nguồn.**

| Đường dẫn | Nội dung |
|---|---|
| `main.go` | Đọc cấu hình, khởi động engine và server; lệnh con `mcp` chạy cầu nối stdio tới MCP server, lệnh con `mantis-mcp` chạy MCP server cho MantisBT |
| `internal/store` | SQLite: migration và truy vấn |
| `internal/skills` | Thư viện skill: đọc, ghi, nhập, chép vào thư mục làm việc |
| `internal/xlsx` | Ghi và đọc file Excel bằng thư viện chuẩn, dùng cho báo cáo task và nhập task |
| `internal/gitx` | Các lệnh git: đọc thay đổi trong thư mục dự án; worktree, commit, merge cho task tạo từ bản cũ |
| `internal/runner` | Ba cách chạy (Claude Code, chuẩn OpenAI, cụm agent), bộ tool của runner chuẩn OpenAI, và phần bung mã, cài môi trường cho cụm agent (`crewenv.go`) |
| `internal/engine` | Hàng chờ, phụ thuộc, giờ bắt đầu, trần token, duyệt plan và kết quả, lịch định kỳ, giao việc giữa các cụm, lượt trả lời của phiên chat (`chat.go`), tiến độ và cảnh báo kẹt của lần chạy (`progress.go`) |
| `internal/telegram` | Bot Telegram: thông báo, ghép đôi, lệnh và nút bấm |
| `internal/mcpkit` | Phần chung của các MCP server chạy riêng: giao thức MCP trên stdio, đọc file cấu hình và biến môi trường, `-init`, `-check`, `-write` |
| `internal/mantis` | MCP server cho MantisBT: gọi REST API của Mantis, tool xem và tool ghi |
| `internal/redmine` | MCP server cho Redmine: gọi REST API của Redmine, tool xem và tool ghi |
| `cmd/mantis-mcp`, `cmd/redmine-mcp` | Chương trình riêng `mantis-mcp.exe` và `redmine-mcp.exe` |
| `internal/applog` | Log chi tiết ra file (`log/slog`, ghi bất đồng bộ): mỗi ngày một file, tự xóa file cũ, che API key và token, đọc lại theo bộ lọc |
| `internal/api` | REST API, luồng log SSE, địa chỉ A2A của các cụm, MCP server của workbench (`mcp.go`, các tool ngoài phần task ở `mcpmore.go`, cầu nối stdio ở `mcpbridge.go`), báo cáo theo kỳ và xuất Excel (`report.go`) và phục vụ giao diện |
| `crew/` | Python: dựng và chạy cụm CrewAI (`workbench_crew`), tool `call_crew` gọi cụm khác qua A2A, và test. `embed.go` nhúng mã này vào binary |
| `web/` | Giao diện React + Vite; `web/dist` được nhúng vào binary |

## API

Mọi đường dẫn nằm dưới `/api`. Request thay đổi dữ liệu gửi body JSON (dùng `{}` nếu không có tham số). Lỗi do trạng thái hiện tại không cho phép thao tác trả về 409.

**Project, provider, cài đặt**

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/health`, `/status` | `status`: số task đang chạy, đang chờ, chờ duyệt; token hôm nay; lý do hàng chờ tạm dừng |
| GET, POST | `/projects` | POST `{"repoPath", "name"}` |
| DELETE | `/projects/{id}` | 409 nếu còn task hoặc lịch dùng |
| POST | `/projects/{id}/open` | Mở thư mục repo trên máy |
| GET, POST | `/providers` | POST `{"name", "baseUrl", "apiKey", "models", "priceIn", "priceOut", "contextLimit"}`. `contextLimit` là giới hạn ngữ cảnh tính bằng token: 0 là mặc định 100.000, nhỏ nhất 8.000 |
| PUT, DELETE | `/providers/{id}` | PUT với `apiKey` rỗng thì giữ key cũ |
| POST | `/providers/{id}/test` | `{"model"}`; thử kết nối và khả năng gọi tool |
| GET, PUT | `/settings` | Các giới hạn và quyền của agent; `stallMinutes` (0–1440) và `loopRepeats` (0, hoặc 2–100) là hai ngưỡng cảnh báo agent kẹt, 0 là tắt |
| GET | `/usage?days=14` | Tổng theo ngày, theo model, theo task và phiên chat (dòng của phiên chat có `chatId`) |
| GET | `/reports?period=week&date=2026-12-27&project=1` | Báo cáo của một kỳ. `period` là `week` (mặc định), `month` hoặc `year`; `date` là một ngày bất kỳ trong kỳ, bỏ trống là kỳ đang diễn ra; `project` bỏ trống là mọi project. Trả `period`, `summary`, `previous` (kỳ liền trước), `buckets`, `projects`, `assignees`, `models`, `doneTasks`, `overdueTasks`, `problems` |
| GET | `/reports/export` | Cùng tham số, trả file `.xlsx` của báo cáo |
| GET | `/activity?page=1&pageSize=50` | Một trang nhật ký, mới nhất trước. `pageSize` từ 1 đến 200. Trả `{"activity", "total", "page", "pageSize", "pages"}` |
| GET | `/logs` | Log chi tiết: `?date=YYYY-MM-DD&level=info&q=từ khóa&task=12&limit=200`, mọi tham số đều không bắt buộc. Trả `{"dir", "day", "lines", "matched", "days"}` |
| POST | `/logs/open` | Mở thư mục log trên máy |

**Task và lần chạy**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/tasks` | POST: xem các trường bên dưới |
| GET | `/tasks/search` | Một trang task đã lọc: `{"tasks", "total", "page", "pageSize", "pages"}`. Tham số: `q`, `status` (nhiều giá trị cách nhau bằng dấu phẩy), `project`, `who` (`none`, `me`, `agent`, `crew`, `agent:<id provider>`, `crew:<id cụm>`), `priority`, `createdFrom`, `createdTo`, `dueFrom`, `dueTo` (`YYYY-MM-DD`, giờ của máy), `sort` (`id`, `title`, `status`, `assignee`, `project`, `priority`, `due`, `created`, `updated`, `tokens`), `dir` (`asc`, `desc`), `page`, `pageSize` (tối đa 200) |
| GET | `/tasks/export` | File `.xlsx` gồm mọi task khớp bộ lọc; nhận các tham số lọc và sắp xếp của `/tasks/search`, bỏ qua `page` và `pageSize` |
| GET | `/tasks/import-template` | File `.xlsx` mẫu để điền task: sheet `Task` chỉ có dòng tên cột, sheet `Hướng dẫn` giải thích từng cột |
| POST | `/tasks/import` | Nhập task từ file `.xlsx`. Body: `{"name": "<tên file>", "data": "<nội dung file dạng base64>", "dryRun": true}`. `dryRun` là chỉ kiểm tra: trả về từng dòng kèm lỗi (`rows`, `valid`, `invalid`, `ignoredColumns`) mà chưa tạo gì. Không có `dryRun` thì tạo mọi task ở Cần làm và trả thêm `created`, `firstId`, `lastId`; còn dòng lỗi thì trả 400 và không tạo task nào |
| GET | `/tasks/{id}` | Task, bình luận và các lần chạy. Task đang chạy có thêm `progress`: bước, việc đang làm, lúc có động tĩnh cuối, `stalled`, `looping` |
| PATCH | `/tasks/{id}` | Sửa các trường như POST; trường không gửi thì giữ nguyên. `"status"` chỉ cho task không giao cho agent; `"run": true` để giao luôn cho agent |
| DELETE | `/tasks/{id}` | Chỉ xóa được task chưa từng chạy |
| POST | `/tasks/delete` | Xóa nhiều task một lần: `{"ids": [..]}`, tối đa 500. Trả `{"deleted": [id], "failed": [{"id", "title", "reason"}]}`; task không xóa được thì để nguyên |
| POST | `/tasks/{id}/run`, `/cancel`, `/accept`, `/discard` | |
| POST | `/tasks/{id}/approve-plan` | Duyệt plan và cho agent làm; lỗi nếu không có plan nào đang chờ |
| POST | `/tasks/{id}/comments` | `{"body", "run"}` |
| GET | `/tasks/{id}/diff` | Thay đổi trong thư mục dự án kể từ lần chạy đầu của task; `direct` là `true` với task chạy thẳng trong thư mục dự án |
| POST | `/tasks/{id}/open` | `{"worktree"}`: `false` mở thư mục dự án của task; `true` mở worktree riêng, chỉ task tạo từ bản cũ mới có |
| GET | `/runs/{id}/events?after=` | Log của lần chạy |
| GET | `/runs/{id}/stream` | Log trực tiếp qua SSE, kết thúc bằng sự kiện `done` |

Các trường của `POST /tasks`:

| Trường | Giá trị |
|---|---|
| `title`, `prompt` | Tiêu đề và đề bài |
| `assignee` | `""`, `"me"`, `"agent"` (cần `projectId`, `providerId`) hoặc `"crew"` (cần `projectId`, `crewId`) |
| `model` | Tên model của provider |
| `priority` | `low`, `normal`, `high` |
| `dueDate` | `YYYY-MM-DD` hoặc `YYYY-MM-DDTHH:MM` |
| `startAt` | RFC 3339; rỗng là không hẹn |
| `dependsOn` | Id các task phải xong trước |
| `planFirst`, `autoAccept` | Duyệt plan trước; tự nhận kết quả |
| `mcpIds`, `skills`, `skillsRequired` | Id MCP server; tên skill; bắt buộc dùng skill |
| `status` | Phase ban đầu: `todo`, `doing`, `review`, `done`. Task của agent chỉ nhận `todo`, hoặc `doing` để chạy ngay |
| `run` | `true`: đưa vào hàng chờ ngay |

**Cụm agent, lịch, skill, MCP server, Telegram**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/crews` | GET trả `{"crews", "runtime"}`, với `runtime` như ở `/crews/runtime`. POST `{"name", "description", "providerId", "model", "agents": [{"key", "role", "goal", "backstory", "model", "tools"}], "steps": [{"agent", "description", "expectedOutput"}], "calls"}`. `tools`: `read`, `write`, `commands`; `calls`: id các cụm được giao việc sang |
| PUT, DELETE | `/crews/{id}` | 409 nếu còn task hoặc lịch dùng cụm |
| GET | `/crews/runtime` | Tình trạng môi trường chạy cụm: `{"ready", "message", "installing", "canInstall", "uvMissing", "failed", "log"}`. `log` là phần cuối những gì uv in ra ở lần cài gần nhất |
| POST | `/crews/runtime/install` | Bắt đầu cài môi trường ở nền (`uv sync --frozen`) rồi trả tình trạng. 400 nếu đang cài dở, máy chưa có uv, hoặc thư mục crew không có mã nguồn |
| GET, POST | `/schedules` | POST `{"name", "cron", "prompt", "projectId", "providerId", "model", "crewId", "skills", "skillsRequired", "enabled"}`. Có `crewId` thì lịch giao cho cụm đó, bỏ qua `providerId` và `model`. `skills`: tên các skill trong thư viện |
| PUT, DELETE | `/schedules/{id}` | |
| POST | `/schedules/{id}/run` | Chạy ngay một lần |
| GET, POST | `/skills` | POST `{"name", "description", "body"}` |
| GET, PUT, DELETE | `/skills/{name}` | PUT `{"description", "body"}`; các file đi kèm được giữ nguyên |
| GET, POST | `/skill-imports` | GET: skill có thể nhập từ Claude Code. POST `{"names"}` để nhập |
| GET, POST | `/mcp-servers` | POST `{"name", "kind", "command", "args", "url", "vars"}`. `kind`: `stdio` (dùng `command`, `args`), `http` hoặc `sse` (dùng `url`); `vars`: biến môi trường hoặc header. GET chỉ trả tên biến (`varKeys`) |
| PUT, DELETE | `/mcp-servers/{id}` | PUT: biến có giá trị rỗng thì giữ giá trị cũ, biến không gửi thì bị xóa |
| GET, PUT, DELETE | `/telegram` | GET: trạng thái kết nối, không bao giờ có token. PUT `{"token", "enabled", "details"}`; token rỗng thì giữ token cũ, đổi token thì phải ghép đôi lại. DELETE: xóa token và ghép đôi |
| POST | `/telegram/pair`, `/telegram/unpair`, `/telegram/test` | Tạo mã ghép đôi; bỏ ghép đôi; gửi một tin thử |

**Chat**

| Method | Path | Ghi chú |
|---|---|---|
| GET, POST | `/chats` | GET trả `{"chats", "total"}`, phiên vừa hoạt động đứng trước; thêm `?limit=30` thì chỉ trả chừng đó phiên đầu, `total` vẫn là tổng số phiên. POST `{"title", "providerId", "model", "projectId", "mcpIds"}`; `title`, `projectId` và `mcpIds` bỏ trống được. `mcpIds` là id các MCP server của phiên, chỉ nhận khi provider là Claude Code (400 nếu không); id không tồn tại thì bị bỏ |
| GET | `/chats/{id}?after=<id tin nhắn>` | `{"chat", "messages"}`; có `after` thì chỉ trả tin nhắn mới hơn. `chat` có `contextTokens`, `contextLimit` (mức đầy ngữ cảnh, 0 là chưa biết) và `hasSession`. `kind` của tin nhắn: `user`, `text`, `tool`, `tool_result`, `system`, `error`, `tasks_created`, `compact` (ngữ cảnh vừa được tóm gọn: dòng đầu là lời báo, sau một dòng trống là bản tóm tắt). Tin nhắn có danh sách task mang thêm `proposal` (`rows`, `valid`, `invalid`, `error`), tin `tasks_created` mang `created` (`messageId`, `tasks`) |
| PATCH | `/chats/{id}` | `{"title", "model", "mcpIds"}`; trường không gửi thì giữ nguyên. `mcpIds` thay cả danh sách và có hiệu lực từ tin nhắn sau |
| DELETE | `/chats/{id}` | Xóa phiên cùng file đính kèm. 409 nếu agent đang trả lời |
| POST | `/chats/{id}/messages` | `{"text", "files": [{"name", "data": "<base64>"}], "finalize"}`. `finalize: true` là nhờ agent chốt danh sách task. Trả tin nhắn của bạn ngay; câu trả lời của agent đọc qua GET. 409 nếu agent đang trả lời hoặc đã chạm trần token ngày |
| POST | `/chats/{id}/stop` | Dừng lượt trả lời đang chạy; trả `{"stopped"}` |
| POST | `/chats/{id}/compact` | Nhờ agent tóm gọn ngữ cảnh của phiên; chạy ở nền như một lượt trả lời và trả về phiên. 409 nếu agent đang trả lời, phiên chưa có gì để tóm gọn, hoặc đã chạm trần token ngày |
| POST | `/chats/{id}/tasks` | `{"messageId", "lines"}`: tạo các task có số thứ tự trong `lines` từ danh sách ở tin nhắn `messageId`, vào Cần làm. Còn task lỗi hoặc đã tạo rồi thì trả 400 và không tạo task nào |
| GET | `/chats/{id}/files/{name}` | Một file đính kèm của phiên |

**Ngoài `/api`**

| Method | Path | Ghi chú |
|---|---|---|
| GET | `/a2a/crews/{id}/.well-known/agent-card.json` | Thẻ của cụm: tên, mô tả, địa chỉ nhận việc |
| POST | `/mcp` | MCP server của workbench (Streamable HTTP): mỗi request một tin JSON-RPC 2.0, trả lời bằng JSON, không có luồng SSE. Hỗ trợ `initialize`, `ping`, `tools/list`, `tools/call`. Thêm `?from=chat-<id>` để nhật ký ghi là phiên chat đó gọi |
| GET | `/api/mcp-info` | Cách nối agent ngoài vào MCP server và các nhóm tool: `{"name", "url", "command", "args", "tools", "groups"}`. `tools` là tên các tool đang bật; mỗi nhóm có `key`, `label`, `description`, `risky`, `enabled`, `tools` |
| PUT | `/api/mcp-groups` | Đặt các nhóm tool đang bật: `{"groups": ["view", "task", …]}`. Các nhóm: `view`, `task`, `decide`, `crew`, `skill`, `schedule`, `project`, `provider`, `mcp`, `permission`. Trả về như `/api/mcp-info`. `PUT /api/settings` không đổi được lựa chọn này |
| POST | `/a2a/crews/{id}` | JSON-RPC 2.0, chỉ có `message/send`; cần `Authorization: Bearer <token của lần chạy>`. Trả lời một lần khi cụm làm xong, không streaming |
| POST | `/api/crew-runs/claude` | Nội bộ: tiến trình của một cụm chạy bằng Claude Code gọi để chạy một bước, `{"agent", "prompt"}`; cần token của lần chạy |
