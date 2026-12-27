package mcpkit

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

// App mô tả một chương trình MCP server: tên, nơi để cấu hình, và cách chạy. Địa chỉ trang và khóa truy cập nằm trong
// một file dùng chung ở thư mục cá nhân, nên agent nào dùng thì chỉ cần chạy lệnh. Quyền ghi không nằm trong file: nó
// được chọn ở từng nơi gọi bằng tham số -write.
type App struct {
	Program     string // tên chương trình, ví dụ "mantis-mcp"; thư mục cấu hình là ".<Program>" trong thư mục cá nhân
	Product     string // tên hệ thống bên kia để dùng trong lời báo, ví dụ "Mantis"
	Item        string // cách hệ thống đó gọi một việc, ví dụ "ticket" hay "issue"
	EnvPrefix   string // tiền tố biến môi trường, ví dụ "MANTIS" cho MANTIS_URL, MANTIS_CONFIG, MANTIS_WRITE
	SecretField string // tên trường giữ khóa truy cập trong file, ví dụ "token"; "<tên>_env" là trường chỉ tên biến môi trường
	SecretEnv   string // biến môi trường giữ khóa truy cập, ví dụ "MANTIS_TOKEN"
	SecretName  string // cách gọi khóa truy cập trong lời báo, kèm chỗ lấy nó
	// Serve chạy MCP server với cấu hình đã gộp.
	Serve func(ctx context.Context, cfg Config, in io.Reader, out io.Writer) error
	// Check thử kết nối và in vài dòng cho người đọc ra out. Khóa truy cập không bao giờ được in.
	Check func(ctx context.Context, cfg Config, out io.Writer) error
}

// Config là cấu hình đã gộp từ tham số dòng lệnh, biến môi trường và file cấu hình.
type Config struct {
	URL    string // địa chỉ trang
	Secret string // khóa truy cập (API token, API key)
	Write  bool   // cho phép tool làm thay đổi hệ thống bên kia; mặc định chỉ xem
	// Problem khác nil: cấu hình thiếu hoặc hỏng, xem Server.Problem.
	Problem error
}

// Environ là những gì chương trình đọc từ máy, tách ra để bài thử thay được.
type Environ struct {
	Getenv func(string) string
	Home   string // thư mục cá nhân của người dùng; rỗng nếu không biết
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// ConfigPath là nơi đặt file cấu hình khi không chỉ định: nằm trong thư mục cá nhân, ngoài mọi repo.
func (a App) ConfigPath(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, "."+a.Program, "config.json")
}

// Template là file cấu hình mẫu do -init tạo ra.
func (a App) Template() string {
	return fmt.Sprintf("{\n  \"url\": \"https://dia-chi-trang-%s\",\n  %q: \"\"\n}\n", strings.ToLower(a.Product), a.SecretField)
}

type options struct {
	cfg         Config
	path        string // file cấu hình đang dùng; rỗng nếu không có file nào
	init, check bool
}

// resolve gộp tham số dòng lệnh, biến môi trường và file cấu hình. Thứ tự ưu tiên: tham số, biến môi trường, file.
// Khóa truy cập không nhận qua tham số dòng lệnh, vì dòng lệnh của một tiến trình thì chương trình khác trên máy đọc
// được. Lỗi trả về là lỗi dòng lệnh; cấu hình thiếu hay hỏng nằm trong cfg.Problem để báo cho agent ở từng lời gọi tool.
func (a App) resolve(name string, args []string, env Environ) (options, error) {
	urlEnv, configEnv, writeEnv := a.EnvPrefix+"_URL", a.EnvPrefix+"_CONFIG", a.EnvPrefix+"_WRITE"
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	path := fs.String("config", "", fmt.Sprintf("file cấu hình (mặc định: .%s\\config.json trong thư mục cá nhân, hoặc biến %s)", a.Program, configEnv))
	site := fs.String("url", "", fmt.Sprintf("địa chỉ trang %s; ưu tiên hơn biến %s và file cấu hình", a.Product, urlEnv))
	write := fs.Bool("write", false, fmt.Sprintf("cho phép tạo %s và thêm ghi chú; mặc định chỉ xem", a.Item))
	initFile := fs.Bool("init", false, "tạo file cấu hình mẫu rồi thoát")
	check := fs.Bool("check", false, fmt.Sprintf("thử kết nối tới %s bằng cấu hình hiện tại rồi thoát", a.Product))
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		return options{}, fmt.Errorf("tham số lạ: %s", strings.Join(fs.Args(), " "))
	}
	o := options{init: *initFile, check: *check}
	o.cfg.Write = *write || Truthy(env.Getenv(writeEnv))

	explicit := *path != "" || env.Getenv(configEnv) != ""
	o.path = FirstNonEmpty(*path, env.Getenv(configEnv), a.ConfigPath(env.Home))
	file := map[string]string{}
	if o.path != "" && !o.init {
		var err error
		switch file, err = a.readConfigFile(o.path); {
		case errors.Is(err, os.ErrNotExist) && !explicit:
			o.path = "" // chưa có file mặc định: chỉ dùng biến môi trường
		case errors.Is(err, os.ErrNotExist):
			o.cfg.Problem = fmt.Errorf("không thấy file cấu hình %s", o.path)
		case err != nil:
			o.cfg.Problem = fmt.Errorf("file cấu hình %s không đọc được: %v", o.path, err)
		}
	}
	o.cfg.URL = FirstNonEmpty(*site, env.Getenv(urlEnv), file["url"])
	o.cfg.Secret = FirstNonEmpty(env.Getenv(a.SecretEnv), file[a.SecretField])
	if pointer := strings.TrimSpace(file[a.SecretField+"_env"]); o.cfg.Secret == "" && pointer != "" {
		if o.cfg.Secret = env.Getenv(pointer); strings.TrimSpace(o.cfg.Secret) == "" && o.cfg.Problem == nil {
			o.cfg.Problem = fmt.Errorf("biến môi trường %s (ghi ở %s_env trong %s) đang trống", pointer, a.SecretField, o.path)
		}
	}
	if o.cfg.Problem == nil {
		where := "đặt biến môi trường"
		if o.path != "" {
			where = "điền vào file " + o.path + ", hoặc đặt biến môi trường"
		} else if p := a.ConfigPath(env.Home); p != "" {
			where = "điền vào file " + p + " (tạo file mẫu bằng tham số -init), hoặc đặt biến môi trường"
		}
		switch {
		case strings.TrimSpace(o.cfg.URL) == "":
			o.cfg.Problem = fmt.Errorf("chưa có địa chỉ trang %s: hãy %s %s", a.Product, where, urlEnv)
		case strings.TrimSpace(o.cfg.Secret) == "":
			o.cfg.Problem = fmt.Errorf("chưa có %s: hãy %s %s", a.SecretName, where, a.SecretEnv)
		}
	}
	return o, nil
}

// readConfigFile đọc file cấu hình. Trường lạ bị từ chối, để một dòng gõ nhầm (hoặc "write": true) không bị lặng lẽ bỏ qua.
func (a App) readConfigFile(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, errors.New("không mở được file")
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // Notepad có khi lưu kèm dấu BOM ở đầu file
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, errors.New("nội dung không phải JSON hợp lệ")
	}
	known := []string{"url", a.SecretField, a.SecretField + "_env"}
	file := map[string]string{}
	for key, value := range data {
		s, isText := value.(string)
		switch {
		case key != known[0] && key != known[1] && key != known[2]:
			return nil, fmt.Errorf("có trường lạ %q; file chỉ nhận %s, %s và %s (quyền ghi bật bằng tham số -write)", key, known[0], known[1], known[2])
		case !isText:
			return nil, fmt.Errorf("trường %q phải là một chuỗi trong dấu nháy kép", key)
		}
		file[key] = s
	}
	return file, nil
}

// Run là điểm vào của chương trình: mặc định chạy MCP server trên stdio; -init tạo file cấu hình mẫu, -check thử kết
// nối và in kết quả cho người đọc. Trả về mã thoát.
func (a App) Run(name string, args []string) int {
	home, _ := os.UserHomeDir()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return a.Exec(ctx, name, args, Environ{Getenv: os.Getenv, Home: home, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
}

// Exec là Run với môi trường cho trước.
func (a App) Exec(ctx context.Context, name string, args []string, env Environ) int {
	o, err := a.resolve(name, args, env)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(env.Stderr, err)
		}
		return 2
	}
	switch {
	case o.init:
		return a.initConfig(o.path, env)
	case o.check:
		return a.checkConfig(ctx, o, env)
	}
	// stdout chỉ dành cho tin MCP; lời báo của chương trình đi ra stderr.
	if err := a.Serve(ctx, o.cfg, env.Stdin, env.Stdout); err != nil {
		fmt.Fprintf(env.Stderr, "MCP server cho %s: %v\n", a.Product, err)
		return 1
	}
	return 0
}

// initConfig tạo file cấu hình mẫu. File đã có thì giữ nguyên, để không ghi đè khóa truy cập đang dùng.
func (a App) initConfig(path string, env Environ) int {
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
	if err := os.WriteFile(path, []byte(a.Template()), 0o600); err != nil {
		fmt.Fprintf(env.Stderr, "Không ghi được file cấu hình: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Đã tạo file cấu hình mẫu: %s\nMở file đó, điền địa chỉ trang %s và %s, rồi chạy lại với -check để thử kết nối.\n",
		path, a.Product, a.SecretField)
	return 0
}

// checkConfig thử kết nối bằng cấu hình hiện tại và in kết quả cho người đọc.
func (a App) checkConfig(ctx context.Context, o options, env Environ) int {
	source := "biến môi trường"
	if o.path != "" {
		source = "file " + o.path
	}
	fmt.Fprintf(env.Stdout, "Cấu hình: %s\n", source)
	if o.cfg.Problem != nil {
		fmt.Fprintf(env.Stdout, "Chưa dùng được: %v\n", o.cfg.Problem)
		return 1
	}
	if err := a.Check(ctx, o.cfg, env.Stdout); err != nil {
		fmt.Fprintf(env.Stdout, "Không kết nối được: %v\n", err)
		return 1
	}
	if o.cfg.Write {
		fmt.Fprintf(env.Stdout, "Quyền ghi: BẬT (agent tạo được %s và thêm ghi chú)\n", a.Item)
	} else {
		fmt.Fprintf(env.Stdout, "Quyền ghi: tắt (chỉ xem). Thêm -write ở nơi khai báo nếu muốn cho tạo %s.\n", a.Item)
	}
	return 0
}
