package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
)

type setupReply struct {
	CPAConfig hostpath.Result   `json:"cpa_config"`
	DB        map[string]string `json:"db"`
}

func setupTệp(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func đọcĐườngTay(t *testing.T, app *App) (string, bool) {
	t.Helper()
	var v string
	err := app.DB.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, hostpath.SettingKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return v, true
}

// TestSetupCPAConfigLưuKiểmVàVềTựTìm đi trọn đường của trang Đường dẫn: kiểm
// không lưu, từ chối tệp không phải config của CPA, lưu tệp đúng thành nguồn
// nhập tay, rồi về tự tìm thì hàng cài đặt biến mất.
func TestSetupCPAConfigLưuKiểmVàVềTựTìm(t *testing.T) {
	hostpath.SetPluginPath("")
	app := newTestApp(t)
	app.DBPath, app.DBSource = "/x/mkp.db", "cpa_dir"
	good := setupTệp(t, "config.yaml", "server:\n  port: 8317\n")
	notCPA := setupTệp(t, "other.yaml", "debug: true\n")

	status, body := call(t, app, "POST", "/setup/cpa-config/check", []byte(`{"path":`+strconv.Quote(notCPA)+`}`))
	var chk struct {
		OK     bool   `json:"ok"`
		Port   int    `json:"port"`
		Reason string `json:"reason"`
	}
	if errJSON := json.Unmarshal(body, &chk); status != 200 || errJSON != nil || chk.OK || chk.Reason == "" {
		t.Fatalf("check tệp không phải config CPA: %d %s", status, body)
	}
	status, body = call(t, app, "POST", "/setup/cpa-config/check", []byte(`{"path":`+strconv.Quote(good)+`}`))
	if errJSON := json.Unmarshal(body, &chk); status != 200 || errJSON != nil || !chk.OK || chk.Port != 8317 {
		t.Fatalf("check tệp đúng: %d %s", status, body)
	}
	if _, có := đọcĐườngTay(t, app); có {
		t.Fatal("check không được lưu gì")
	}

	if status, body = call(t, app, "POST", "/setup/cpa-config", []byte(`{"path":`+strconv.Quote(notCPA)+`}`)); status != 400 {
		t.Fatalf("lưu tệp hỏng phải bị từ chối 400, được %d %s", status, body)
	}
	if _, có := đọcĐườngTay(t, app); có {
		t.Fatal("đường dẫn hỏng không được nằm lại trong bảng cài đặt")
	}

	status, body = call(t, app, "POST", "/setup/cpa-config", []byte(`{"path":`+strconv.Quote(good)+`}`))
	var r setupReply
	if errJSON := json.Unmarshal(body, &r); status != 200 || errJSON != nil {
		t.Fatalf("lưu tệp đúng: %d %s", status, body)
	}
	if r.CPAConfig.Path != good || r.CPAConfig.Source != hostpath.SourceManual || r.CPAConfig.Port != 8317 {
		t.Fatalf("sau khi lưu: %+v", r.CPAConfig)
	}
	if r.DB["path"] != "/x/mkp.db" || r.DB["source"] != "cpa_dir" {
		t.Fatalf("trạng thái tệp dữ liệu: %+v", r.DB)
	}
	if v, có := đọcĐườngTay(t, app); !có || v != good {
		t.Fatalf("hàng cài đặt = %q %v", v, có)
	}
	if hostpath.Path() != good {
		t.Fatalf("hostpath.Path() = %q, phải có hiệu lực ngay", hostpath.Path())
	}

	status, body = call(t, app, "GET", "/setup/paths", nil)
	if errJSON := json.Unmarshal(body, &r); status != 200 || errJSON != nil || r.CPAConfig.Path != good {
		t.Fatalf("đọc lại: %d %s", status, body)
	}

	status, body = call(t, app, "POST", "/setup/cpa-config", []byte(`{"path":""}`))
	if errJSON := json.Unmarshal(body, &r); status != 200 || errJSON != nil || r.CPAConfig.Source == hostpath.SourceManual {
		t.Fatalf("về tự tìm: %d %s", status, body)
	}
	if _, có := đọcĐườngTay(t, app); có {
		t.Fatal("về tự tìm phải xoá đường dẫn nhập tay")
	}
}
