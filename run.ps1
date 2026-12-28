# Build giao diện và backend vào bin\ rồi chạy workbench.
# Tham số thêm được chuyển cho workbench.exe, ví dụ: .\run.ps1 -addr 127.0.0.1:7901
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

pnpm --dir web install --frozen-lockfile
if ($LASTEXITCODE) { exit $LASTEXITCODE }
pnpm --dir web build
if ($LASTEXITCODE) { exit $LASTEXITCODE }
# Workbench đang chạy giữ file bin\workbench.exe nên không build đè lên được: yêu cầu nó tắt đàng hoàng trước. Chạy bằng
# mã nguồn hiện tại để bản đang chạy là bản cũ cũng tắt được. Nó đang chạy dở việc thì lệnh này hỏi lại bạn.
go run . -stop @args
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go build -o bin\workbench.exe .
if ($LASTEXITCODE) { exit $LASTEXITCODE }
# MCP server cho MantisBT và Redmine, chạy riêng được mà không cần workbench.
go build -o bin\mantis-mcp.exe .\cmd\mantis-mcp
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go build -o bin\redmine-mcp.exe .\cmd\redmine-mcp
if ($LASTEXITCODE) { exit $LASTEXITCODE }

& .\bin\workbench.exe @args
