// Package hostpath tìm config.yaml của máy chủ CPA và giữ MỘT câu trả lời cho
// cả plugin.
//
// VÌ SAO TÌM ĐƯỢC CHÍNH XÁC chứ không phải đoán. Plugin là thư viện nạp VÀO
// tiến trình CPA, nên os.Args, biến môi trường và thư mục làm việc ở đây là
// của chính CPA. Áp lại đúng quy tắc CPA dùng để chọn tệp của nó
// (cmd/server/main.go của CPA 8: store Postgres, rồi store object, rồi store
// git, rồi cờ -config, cuối cùng là <thư mục làm việc>/config.yaml) là ra tệp
// CPA đang chạy, với mọi kiểu cài: chạy tay, systemd, Docker chính thức.
//
// Năm chỗ dùng tệp này (danh mục, combo, bảng giá, cổng API, quản trị) hỏi
// Path() lúc cần, không giữ đường dẫn từ lúc khởi động: người vận hành sửa
// đường dẫn trong trang quản trị thì có hiệu lực ngay.
package hostpath

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
)

// Nguồn của một đường dẫn, theo thứ tự ưu tiên khi chọn.
const (
	SourceManual  = "manual"  // nhập tay trong trang quản trị
	SourcePlugin  = "plugin"  // cpa_config_path trong cấu hình plugin của CPA
	SourceStore   = "store"   // chế độ lưu trữ Postgres, object hoặc git của CPA
	SourceFlag    = "flag"    // cờ -config của tiến trình CPA
	SourceWorkdir = "workdir" // <thư mục làm việc của CPA>/config.yaml
)

// SettingKey là khoá trong bảng cài đặt giữ đường dẫn nhập tay.
const SettingKey = "cpa_config_path"

// Candidate là một chỗ đã thử. Reason rỗng nghĩa là dùng được.
type Candidate struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	Port   int    `json:"port,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Result là câu trả lời đang dùng. Path rỗng nghĩa là chưa tìm thấy.
type Result struct {
	Path   string      `json:"path"`
	Source string      `json:"source"`
	Port   int         `json:"port"`
	Tried  []Candidate `json:"tried"`
}

var (
	current    atomic.Pointer[Result]
	pluginPath atomic.Value // string
)

// Path trả đường dẫn đang dùng, rỗng khi chưa tìm thấy.
func Path() string {
	if r := current.Load(); r != nil {
		return r.Path
	}
	return ""
}

// Current trả câu trả lời đang dùng.
func Current() Result {
	if r := current.Load(); r != nil {
		return *r
	}
	return Result{}
}

// SetPluginPath ghi đường dẫn khai trong cấu hình plugin của CPA.
func SetPluginPath(path string) { pluginPath.Store(strings.TrimSpace(path)) }

func pluginConfigured() string {
	v, _ := pluginPath.Load().(string)
	return v
}

// Check xác nhận một tệp là config.yaml của CPA: đường dẫn tuyệt đối, tệp
// thường, đọc được và khai cổng của máy chủ. Trả cổng ấy.
func Check(path string) (int, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return 0, errors.New("đường dẫn trống")
	}
	if !filepath.IsAbs(path) {
		return 0, errors.New("cần đường dẫn tuyệt đối, bắt đầu bằng /")
	}
	info, errStat := os.Stat(path)
	if errStat != nil {
		if errors.Is(errStat, os.ErrNotExist) {
			return 0, errors.New("không có tệp này")
		}
		return 0, fmt.Errorf("không xem được tệp: %v", errStat)
	}
	if info.IsDir() {
		return 0, errors.New("đây là thư mục, cần trỏ tới tệp config.yaml")
	}
	var cfg struct {
		Port int `yaml:"port"`
	}
	if errRead := hostcfg.Read(path, &cfg); errRead != nil {
		return 0, fmt.Errorf("không đọc được tệp: %v", errRead)
	}
	if cfg.Port <= 0 {
		return 0, errors.New("tệp không khai cổng của CPA (port hoặc server.port), có lẽ không phải config.yaml của CPA")
	}
	return cfg.Port, nil
}

// Auto trả ứng viên mà CPA tự chọn cho tiến trình đang chạy.
func Auto() []Candidate {
	wd, _ := os.Getwd()
	return AutoCandidates(os.Args, os.Getenv, wd)
}

// AutoCandidates áp quy tắc chọn tệp của CPA lên đối số, biến môi trường và
// thư mục làm việc cho trước. CPA chỉ dùng MỘT tệp, nên kết quả có đúng một
// ứng viên; thiếu thư mục làm việc thì không có ứng viên nào.
func AutoCandidates(args []string, getenv func(string) string, wd string) []Candidate {
	env := func(name string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return strings.TrimSpace(getenv(strings.ToLower(name)))
	}
	// Ba chế độ lưu trữ đặt tệp cấu hình trong gốc của store, và CPA xét chúng
	// TRƯỚC cờ -config: Postgres, rồi object, rồi git.
	for _, store := range []struct{ trigger, local, dir string }{
		{"PGSTORE_DSN", "PGSTORE_LOCAL_PATH", "pgstore"},
		{"OBJECTSTORE_ENDPOINT", "OBJECTSTORE_LOCAL_PATH", "objectstore"},
		{"GITSTORE_GIT_URL", "GITSTORE_LOCAL_PATH", "gitstore"},
	} {
		if env(store.trigger) == "" {
			continue
		}
		base := env(store.local)
		if base == "" {
			base = env("WRITABLE_PATH")
		}
		if base == "" {
			base = wd
		}
		if base == "" {
			return nil
		}
		return []Candidate{{Path: absolute(filepath.Join(base, store.dir, "config", "config.yaml"), wd), Source: SourceStore}}
	}
	if flagged := configFlag(args); flagged != "" {
		return []Candidate{{Path: absolute(flagged, wd), Source: SourceFlag}}
	}
	if wd == "" {
		return nil
	}
	return []Candidate{{Path: filepath.Join(wd, "config.yaml"), Source: SourceWorkdir}}
}

// configFlag đọc cờ -config theo đúng bốn dạng CPA nhận.
func configFlag(args []string) string {
	for i := 1; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-config" || arg == "--config":
			if i+1 < len(args) {
				return strings.TrimSpace(args[i+1])
			}
			return ""
		case strings.HasPrefix(arg, "-config="):
			return strings.TrimSpace(strings.TrimPrefix(arg, "-config="))
		case strings.HasPrefix(arg, "--config="):
			return strings.TrimSpace(strings.TrimPrefix(arg, "--config="))
		}
	}
	return ""
}

func absolute(path, wd string) string {
	if path == "" || filepath.IsAbs(path) || wd == "" {
		return filepath.Clean(path)
	}
	return filepath.Join(wd, path)
}

// Resolve chọn tệp theo thứ tự nhập tay, cấu hình plugin, rồi tự tìm, và ghi
// mọi chỗ đã thử kèm lý do để trang quản trị nói được vì sao.
func Resolve(manual, plugin string, auto []Candidate) Result {
	var tried []Candidate
	order := make([]Candidate, 0, 2+len(auto))
	if manual = strings.TrimSpace(manual); manual != "" {
		order = append(order, Candidate{Path: manual, Source: SourceManual})
	}
	if plugin = strings.TrimSpace(plugin); plugin != "" {
		order = append(order, Candidate{Path: plugin, Source: SourcePlugin})
	}
	order = append(order, auto...)
	for _, c := range order {
		port, errCheck := Check(c.Path)
		if errCheck != nil {
			c.Reason = errCheck.Error()
			tried = append(tried, c)
			continue
		}
		c.Port = port
		tried = append(tried, c)
		return Result{Path: c.Path, Source: c.Source, Port: port, Tried: tried}
	}
	return Result{Tried: tried}
}

// Refresh tìm lại tệp và đặt câu trả lời mới. db rỗng thì bỏ qua đường dẫn
// nhập tay, dùng được trước khi cơ sở dữ liệu mở.
func Refresh(db *sql.DB) Result {
	manual := ""
	if db != nil {
		var value sql.NullString
		if errRow := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, SettingKey).
			Scan(&value); errRow == nil && value.Valid {
			manual = value.String
		}
	}
	r := Resolve(manual, pluginConfigured(), Auto())
	current.Store(&r)
	return r
}
