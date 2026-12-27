package mantis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

// ConfigFile là dạng của file cấu hình: địa chỉ trang và token nằm ở một chỗ, agent nào dùng thì chỉ cần chạy lệnh.
// Quyền ghi không nằm trong file: nó được chọn ở từng nơi gọi bằng tham số -write.
type ConfigFile struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	// TokenEnv là tên một biến môi trường giữ token, cho người không muốn ghi token vào file. Chỉ dùng khi Token trống.
	TokenEnv string `json:"token_env"`
}

// configTemplate là file cấu hình mẫu do -init tạo ra.
const configTemplate = `{
  "url": "https://dia-chi-trang-mantis",
  "token": ""
}
`

// Environ là những gì chương trình đọc từ máy, tách ra để bài thử thay được.
type Environ struct {
	Getenv func(string) string
	Home   string // thư mục cá nhân của người dùng; rỗng nếu không biết
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// DefaultConfigPath là nơi đặt file cấu hình khi không chỉ định: nằm trong thư mục cá nhân, ngoài mọi repo.
func DefaultConfigPath(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".mantis-mcp", "config.json")
}

type options struct {
	cfg         Config
	path        string // file cấu hình đang dùng; rỗng nếu không có file nào
	init, check bool
}

// resolve gộp tham số dòng lệnh, biến môi trường và file cấu hình. Thứ tự ưu tiên: tham số, biến môi trường, file.
// Token không nhận qua tham số dòng lệnh, vì dòng lệnh của một tiến trình thì chương trình khác trên máy đọc được.
// Lỗi trả về là lỗi dòng lệnh; cấu hình thiếu hay hỏng nằm trong cfg.Problem để báo cho agent ở từng lời gọi tool.
func resolve(name string, args []string, env Environ) (options, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	path := fs.String("config", "", "file cấu hình (mặc định: .mantis-mcp\\config.json trong thư mục cá nhân, hoặc biến MANTIS_CONFIG)")
	site := fs.String("url", "", "địa chỉ trang MantisBT; ưu tiên hơn biến MANTIS_URL và file cấu hình")
	write := fs.Bool("write", false, "cho phép tạo ticket và thêm ghi chú; mặc định chỉ xem")
	initFile := fs.Bool("init", false, "tạo file cấu hình mẫu rồi thoát")
	check := fs.Bool("check", false, "thử kết nối tới Mantis bằng cấu hình hiện tại rồi thoát")
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		return options{}, fmt.Errorf("tham số lạ: %s", strings.Join(fs.Args(), " "))
	}
	o := options{init: *initFile, check: *check}
	o.cfg.Write = *write || truthy(env.Getenv("MANTIS_WRITE"))

	explicit := *path != "" || env.Getenv("MANTIS_CONFIG") != ""
	o.path = firstNonEmpty(*path, env.Getenv("MANTIS_CONFIG"), DefaultConfigPath(env.Home))
	var file ConfigFile
	if o.path != "" && !o.init {
		var err error
		switch file, err = readConfigFile(o.path); {
		case errors.Is(err, os.ErrNotExist) && !explicit:
			o.path = "" // chưa có file mặc định: chỉ dùng biến môi trường
		case errors.Is(err, os.ErrNotExist):
			o.cfg.Problem = fmt.Errorf("không thấy file cấu hình %s", o.path)
		case err != nil:
			o.cfg.Problem = fmt.Errorf("file cấu hình %s không đọc được: %v", o.path, err)
		}
	}
	o.cfg.URL = firstNonEmpty(*site, env.Getenv("MANTIS_URL"), file.URL)
	o.cfg.Token = firstNonEmpty(env.Getenv("MANTIS_TOKEN"), file.Token)
	if o.cfg.Token == "" && strings.TrimSpace(file.TokenEnv) != "" {
		if o.cfg.Token = env.Getenv(strings.TrimSpace(file.TokenEnv)); strings.TrimSpace(o.cfg.Token) == "" && o.cfg.Problem == nil {
			o.cfg.Problem = fmt.Errorf("biến môi trường %s (ghi ở token_env trong %s) đang trống", strings.TrimSpace(file.TokenEnv), o.path)
		}
	}
	if o.cfg.Problem == nil {
		where := "đặt biến môi trường"
		if o.path != "" {
			where = "điền vào file " + o.path + ", hoặc đặt biến môi trường"
		} else if p := DefaultConfigPath(env.Home); p != "" {
			where = "điền vào file " + p + " (tạo file mẫu bằng tham số -init), hoặc đặt biến môi trường"
		}
		switch {
		case strings.TrimSpace(o.cfg.URL) == "":
			o.cfg.Problem = fmt.Errorf("chưa có địa chỉ trang Mantis: hãy %s MANTIS_URL", where)
		case strings.TrimSpace(o.cfg.Token) == "":
			o.cfg.Problem = fmt.Errorf("chưa có API token của Mantis (tạo ở My Account → API Tokens trên Mantis): hãy %s MANTIS_TOKEN", where)
		}
	}
	return o, nil
}

// readConfigFile đọc file cấu hình. Trường lạ bị từ chối, để một dòng gõ nhầm (hoặc "write": true) không bị lặng lẽ bỏ qua.
func readConfigFile(path string) (ConfigFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ConfigFile{}, os.ErrNotExist
		}
		return ConfigFile{}, errors.New("không mở được file")
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // Notepad có khi lưu kèm dấu BOM ở đầu file
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var file ConfigFile
	if err := dec.Decode(&file); err != nil {
		if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			return ConfigFile{}, fmt.Errorf("có trường lạ %s; file chỉ nhận url, token và token_env (quyền ghi bật bằng tham số -write)", field)
		}
		return ConfigFile{}, errors.New("nội dung không phải JSON hợp lệ")
	}
	return file, nil
}

// Run là điểm vào của chương trình mantis-mcp (và của lệnh con `workbench mantis-mcp`): mặc định chạy MCP server trên
// stdio; -init tạo file cấu hình mẫu, -check thử kết nối và in kết quả cho người đọc. Trả về mã thoát.
func Run(name string, args []string) int {
	home, _ := os.UserHomeDir()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return run(ctx, name, args, Environ{Getenv: os.Getenv, Home: home, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
}

func run(ctx context.Context, name string, args []string, env Environ) int {
	o, err := resolve(name, args, env)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(env.Stderr, err)
		}
		return 2
	}
	switch {
	case o.init:
		return initConfig(o.path, env)
	case o.check:
		return checkConfig(ctx, o, env)
	}
	// stdout chỉ dành cho tin MCP; lời báo của chương trình đi ra stderr.
	if err := Serve(ctx, env.Stdin, env.Stdout, o.cfg); err != nil {
		fmt.Fprintf(env.Stderr, "MCP server cho Mantis: %v\n", err)
		return 1
	}
	return 0
}

// initConfig tạo file cấu hình mẫu. File đã có thì giữ nguyên, để không ghi đè token đang dùng.
func initConfig(path string, env Environ) int {
	if path == "" {
		fmt.Fprintln(env.Stderr, "Không biết thư mục cá nhân của bạn ở đâu. Hãy chỉ chỗ đặt file bằng -config <đường dẫn>.")
		return 1
	}
	if _, err := os.Stat(path); err == nil {
		fmt.Fprintf(env.Stdout, "File cấu hình đã có, giữ nguyên: %s\n", path)
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		fmt.Fprintf(env.Stderr, "Không tạo được thư mục cho file cấu hình: %v\n", err)
		return 1
	}
	if err := os.WriteFile(path, []byte(configTemplate), 0o600); err != nil {
		fmt.Fprintf(env.Stderr, "Không ghi được file cấu hình: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Đã tạo file cấu hình mẫu: %s\nMở file đó, điền địa chỉ trang Mantis và API token, rồi chạy lại với -check để thử kết nối.\n", path)
	return 0
}

// checkConfig thử kết nối bằng cấu hình hiện tại và in kết quả cho người đọc. Token không bao giờ được in ra.
func checkConfig(ctx context.Context, o options, env Environ) int {
	source := "biến môi trường"
	if o.path != "" {
		source = "file " + o.path
	}
	fmt.Fprintf(env.Stdout, "Cấu hình: %s\n", source)
	if o.cfg.Problem != nil {
		fmt.Fprintf(env.Stdout, "Chưa dùng được: %v\n", o.cfg.Problem)
		return 1
	}
	client, err := NewClient(o.cfg.URL, o.cfg.Token)
	if err != nil {
		fmt.Fprintf(env.Stdout, "Chưa dùng được: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Trang Mantis: %s\n", client.site)
	me, err := whoami(ctx, client, nil)
	if err != nil {
		fmt.Fprintf(env.Stdout, "Không kết nối được: %v\n", err)
		return 1
	}
	account, _ := me.(map[string]any)
	fmt.Fprintf(env.Stdout, "Kết nối được. Tài khoản: %s, quyền: %s\n", text(account["name"]), text(account["access_level"]))
	if projects, err := client.Projects(ctx); err == nil {
		fmt.Fprintf(env.Stdout, "Số project xem được: %d\n", len(projects))
	}
	if o.cfg.Write {
		fmt.Fprintln(env.Stdout, "Quyền ghi: BẬT (agent tạo được ticket và thêm ghi chú)")
	} else {
		fmt.Fprintln(env.Stdout, "Quyền ghi: tắt (chỉ xem). Thêm -write ở nơi khai báo nếu muốn cho tạo ticket.")
	}
	return 0
}

// truthy đọc một biến môi trường kiểu bật/tắt: 1, true, yes, on (không phân biệt hoa thường) là bật.
func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
