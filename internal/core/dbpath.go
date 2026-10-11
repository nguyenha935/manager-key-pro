package core

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Nguồn của tệp dữ liệu.
const (
	dbSourcePlugin   = "plugin"   // db_path khai trong cấu hình plugin của CPA
	dbSourceCPADir   = "cpa_dir"  // cạnh config.yaml của CPA
	dbSourceWorkdir  = "workdir"  // thư mục làm việc của CPA, khi chưa tìm thấy config
	dbSourceFallback = "fallback" // thư mục cấu hình của người dùng hệ thống
)

// dbFileName là tên tệp dữ liệu mặc định, giữ đúng tên bản đang chạy dùng.
const dbFileName = "mkp.db"

// DBLocation là tệp dữ liệu đang dùng và vì sao nó nằm đó.
type DBLocation struct {
	Path    string `json:"path"`
	Source  string `json:"source"`
	Warning string `json:"warning,omitempty"`
}

// resolveDBPath chọn tệp dữ liệu, và KHÔNG BAO GIỜ được làm plugin không
// khởi động được khi người vận hành chưa khai gì: mất khởi động là mất luôn
// trang quản trị, tức mất chỗ duy nhất để sửa cấu hình.
//
// Khai db_path thì dùng đúng đường đó, tự tạo thư mục cha, và hỏng thì báo
// lỗi. Không bao giờ lặng lẽ chuyển sang một tệp khác người vận hành đã khai:
// đó là cách dữ liệu bị tách làm hai mà không ai biết.
//
// Không khai thì đặt cạnh config.yaml của CPA. Tệp đã có ở đó thì luôn dùng nó,
// kể cả khi thư mục chỉ đọc: chuyển đi chỗ khác là mở một tệp RỖNG thay cho
// tệp đang có dữ liệu. Chỉ khi chưa có tệp và thư mục không ghi được mới lùi về
// thư mục cấu hình của người dùng hệ thống.
func resolveDBPath(explicit, cpaConfig, wd, userConfigDir string) (DBLocation, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		if errDir := os.MkdirAll(filepath.Dir(explicit), 0o700); errDir != nil {
			return DBLocation{}, fmt.Errorf("tạo thư mục cho db_path %s: %w", explicit, errDir)
		}
		return DBLocation{Path: explicit, Source: dbSourcePlugin}, nil
	}
	base, source := filepath.Dir(cpaConfig), dbSourceCPADir
	if strings.TrimSpace(cpaConfig) == "" {
		base, source = wd, dbSourceWorkdir
	}
	if base != "" {
		candidate := filepath.Join(base, dbFileName)
		if _, errStat := os.Stat(candidate); errStat == nil || dirWritable(base) {
			return DBLocation{Path: candidate, Source: source}, nil
		}
	}
	if userConfigDir == "" {
		return DBLocation{}, errors.New("không tìm được thư mục nào ghi được cho tệp dữ liệu; hãy khai db_path")
	}
	dir := filepath.Join(userConfigDir, "manager-key-pro")
	if errDir := os.MkdirAll(dir, 0o700); errDir != nil {
		return DBLocation{}, fmt.Errorf("tạo thư mục dự phòng %s: %w", dir, errDir)
	}
	return DBLocation{
		Path:    filepath.Join(dir, dbFileName),
		Source:  dbSourceFallback,
		Warning: fmt.Sprintf("Thư mục %s không ghi được nên tệp dữ liệu đang nằm ở thư mục dự phòng. Khai db_path để đặt nó ở chỗ cố định.", base),
	}, nil
}

// dirWritable thử tạo một tệp trong thư mục. Quyền trên giấy không nói được
// thư mục có ghi được không: hệ tệp chỉ đọc hay vùng gắn read-only đều qua
// được phép xem quyền.
func dirWritable(dir string) bool {
	f, errCreate := os.CreateTemp(dir, ".mkp-write-test-*")
	if errCreate != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// volumeWarning cảnh báo khi plugin chạy trong container mà tệp dữ liệu không
// nằm trên một vùng gắn: dựng lại container là mất sạch dữ liệu.
func volumeWarning(dbPath string, inContainer bool, mountPoints []string) string {
	if !inContainer || dbPath == "" {
		return ""
	}
	if mountPointOf(filepath.Dir(dbPath), mountPoints) != "/" {
		return ""
	}
	return "CPA đang chạy trong container và tệp dữ liệu " + dbPath +
		" không nằm trên volume nào, nên dựng lại container là mất dữ liệu. Đặt db_path vào một thư mục đã gắn volume, ví dụ thư mục plugins."
}

// mountPointOf trả điểm gắn dài nhất chứa đường dẫn.
func mountPointOf(path string, mountPoints []string) string {
	best := "/"
	for _, mp := range mountPoints {
		if mp == "/" || len(mp) <= len(best) {
			continue
		}
		if path == mp || strings.HasPrefix(path, mp+"/") {
			best = mp
		}
	}
	return best
}

// inContainer đọc hai dấu hiệu mà Docker và Podman để lại.
func inContainer() bool {
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// mountPoints đọc điểm gắn từ /proc/self/mountinfo (trường thứ năm, có mã
// thoát \040 cho dấu cách). Không đọc được thì trả rỗng, và khi đó mọi đường
// dẫn tính là nằm trên gốc.
func mountPoints() []string {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	return parseMountInfo(bufio.NewScanner(f))
}

func parseMountInfo(sc *bufio.Scanner) []string {
	var out []string
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		out = append(out, strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(fields[4]))
	}
	return out
}
