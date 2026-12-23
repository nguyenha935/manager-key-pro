package catalog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func openTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", errClose)
		}
	})
	return db
}

// writeFile ghi một tệp vào dir và trả đường dẫn đầy đủ.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	full := filepath.Join(dir, name)
	if errWrite := os.WriteFile(full, []byte(content), 0o600); errWrite != nil {
		t.Fatalf("ghi %s: %v", name, errWrite)
	}
	return full
}

type catalogRow struct {
	provider string
	status   string
	sources  int64
}

func readRow(t *testing.T, db *store.DB, id string) (catalogRow, bool) {
	t.Helper()
	var row catalogRow
	errRow := db.SQL().QueryRow(
		`SELECT provider, status, sources FROM upstream_accounts WHERE id = ?`, id,
	).Scan(&row.provider, &row.status, &row.sources)
	if errRow != nil {
		return catalogRow{}, false
	}
	return row, true
}

// TestRefreshSetsSourceBits canh cờ bit của cột sources: mỗi nguồn đặt đúng bit
// của mình, và một credential hai nguồn cùng thấy mang cả hai bit.
func TestRefreshSetsSourceBits(t *testing.T) {
	db := openTestDB(t)
	dir := t.TempDir()
	authDir := t.TempDir()

	configPath := writeFile(t, dir, "config.yaml", strings.Join([]string{
		"claude-api-key:",
		"  - api-key: sk-vector-key-1",
		"    base-url: https://claude.relay.example",
	}, "\n"))
	writeFile(t, authDir, "codex-a@example.com.json", `{"type":"codex","email":"a@example.com"}`)

	// Định danh của credential api-key là băm, nên nó biết trước được. Máy chủ
	// khai đúng credential OAuth của thư mục xác thực, nên hàng đó phải mang
	// CẢ HAI bit.
	// Năm phần, kể cả ba phần rỗng: máy chủ luôn băm đủ năm, và một phần rỗng
	// vẫn góp một byte 0 vào phép băm.
	configID := cpaAuthID("claude:apikey", "sk-vector-key-1", "https://claude.relay.example", "", "", "")

	report, errRefresh := Refresh(context.Background(), db, Config{
		HostConfigPath: configPath,
		AuthDirs:       []string{authDir},
		FetchHostAuths: func() ([]HostAuth, error) {
			return []HostAuth{{ID: "codex-a@example.com.json", Provider: "codex"}}, nil
		},
	}, true)
	if errRefresh != nil {
		t.Fatalf("làm tươi: %v", errRefresh)
	}
	if report.HostCount != 1 || report.ConfigCount != 1 || report.AuthDirCount != 1 {
		t.Fatalf("số đếm = %+v, muốn mỗi nguồn một credential", report)
	}

	fromConfig, found := readRow(t, db, configID)
	if !found {
		t.Fatalf("không thấy hàng của credential khai trong cấu hình (%s)", configID)
	}
	if fromConfig.sources != SourceConfig {
		t.Fatalf("sources = %d, muốn %d (chỉ tệp cấu hình)", fromConfig.sources, SourceConfig)
	}
	if fromConfig.provider != "claude" {
		t.Fatalf("provider = %q, muốn claude", fromConfig.provider)
	}

	shared, found := readRow(t, db, "codex-a@example.com.json")
	if !found {
		t.Fatal("không thấy hàng của credential dạng tệp")
	}
	if shared.sources != SourceHost|SourceAuthDir {
		t.Fatalf("sources = %d, muốn %d (máy chủ và thư mục xác thực)",
			shared.sources, SourceHost|SourceAuthDir)
	}

	// Cột mốc thời gian phải đi cùng bit.
	var hostSeen, configSeen int64
	if errRow := db.SQL().QueryRow(
		`SELECT host_seen_at, config_seen_at FROM upstream_accounts WHERE id = ?`,
		"codex-a@example.com.json").Scan(&hostSeen, &configSeen); errRow != nil {
		t.Fatalf("đọc mốc thời gian: %v", errRow)
	}
	if hostSeen == 0 || configSeen == 0 {
		t.Fatalf("host_seen_at=%d config_seen_at=%d, cả hai phải được đặt", hostSeen, configSeen)
	}
}

// TestRefreshMarksGoneWithoutDeleting canh luật "hết nguồn thì đánh dấu, không
// xoá": ràng buộc của key và nhật ký cũ vẫn trỏ tới định danh này.
func TestRefreshMarksGoneWithoutDeleting(t *testing.T) {
	db := openTestDB(t)
	dir := t.TempDir()
	authDir := t.TempDir()
	configPath := writeFile(t, dir, "config.yaml", "claude-api-key: []\n")
	writeFile(t, authDir, "codex-a@example.com.json", `{"type":"codex"}`)

	cfg := Config{HostConfigPath: configPath, AuthDirs: []string{authDir}}
	if _, errFirst := Refresh(context.Background(), db, cfg, true); errFirst != nil {
		t.Fatalf("lần làm tươi đầu: %v", errFirst)
	}
	if row, found := readRow(t, db, "codex-a@example.com.json"); !found || row.sources != SourceAuthDir {
		t.Fatalf("hàng sau lần đầu = %+v, found=%v", row, found)
	}

	// Credential biến mất khỏi mọi nguồn.
	if errRemove := os.Remove(filepath.Join(authDir, "codex-a@example.com.json")); errRemove != nil {
		t.Fatalf("xoá tệp xác thực: %v", errRemove)
	}
	// Thư mục rỗng thì không nguồn nào thấy gì, và luật "không thấy gì thì
	// không dọn" sẽ chặn phép dọn. Thêm một credential khác để lần quét này có
	// thật sự tìm thấy thứ gì đó.
	writeFile(t, authDir, "codex-b@example.com.json", `{"type":"codex"}`)
	// Luật 3 của markGone bảo vệ hàng có last_seen mới hơn mốc bắt đầu quét.
	// Hai lần làm tươi liền nhau có thể rơi vào cùng một mili giây, nên phải
	// tách chúng ra để phép thử đo đúng cái nó định đo.
	time.Sleep(2 * time.Millisecond)

	report, errSecond := Refresh(context.Background(), db, cfg, true)
	if errSecond != nil {
		t.Fatalf("lần làm tươi thứ hai: %v", errSecond)
	}
	if !report.Pruned {
		t.Fatalf("phép dọn phải chạy, báo cáo = %+v", report)
	}
	if report.GoneCount != 1 {
		t.Fatalf("GoneCount = %d, muốn 1", report.GoneCount)
	}
	row, found := readRow(t, db, "codex-a@example.com.json")
	if !found {
		t.Fatal("hàng bị XOÁ, nhưng luật là giữ lại và đánh dấu")
	}
	if row.status != "gone" || row.sources != 0 {
		t.Fatalf("hàng = %+v, muốn status=gone và sources=0", row)
	}
}

// TestRefreshDoesNotPruneWhenASourceFails canh vế đắt nhất: một nguồn đọc
// không được thì cả lượt MẤT QUYỀN DỌN, và lý do phải đi ra Report.Errors chứ
// không bị nuốt.
func TestRefreshDoesNotPruneWhenASourceFails(t *testing.T) {
	db := openTestDB(t)
	dir := t.TempDir()
	authDir := t.TempDir()
	configPath := writeFile(t, dir, "config.yaml", "claude-api-key: []\n")
	writeFile(t, authDir, "codex-a@example.com.json", `{"type":"codex"}`)

	cfg := Config{
		HostConfigPath: configPath,
		AuthDirs:       []string{authDir},
		FetchHostAuths: func() ([]HostAuth, error) {
			return []HostAuth{{ID: "codex-a@example.com.json", Provider: "codex"}}, nil
		},
	}
	if _, errFirst := Refresh(context.Background(), db, cfg, true); errFirst != nil {
		t.Fatalf("lần làm tươi đầu: %v", errFirst)
	}

	// Máy chủ không trả lời nữa. Tệp xác thực vẫn còn, nhưng một nguồn hỏng là
	// đủ để cấm dọn.
	cfg.FetchHostAuths = func() ([]HostAuth, error) {
		return nil, os.ErrDeadlineExceeded
	}
	report, errSecond := Refresh(context.Background(), db, cfg, true)
	if errSecond != nil {
		t.Fatalf("lần làm tươi thứ hai: %v", errSecond)
	}
	if report.Pruned {
		t.Fatal("một nguồn hỏng mà vẫn dọn: hàng của nguồn đó sẽ bị đánh dấu chết oan")
	}
	if len(report.Errors) == 0 {
		t.Fatal("lỗi bị nuốt: Report.Errors rỗng")
	}
	row, found := readRow(t, db, "codex-a@example.com.json")
	if !found || row.status == "gone" {
		t.Fatalf("hàng = %+v found=%v, không được đánh dấu chết khi chưa quét đủ", row, found)
	}
}

// TestHarvestSetsPickBitAndSurvivesRefresh canh nguồn thứ tư: quan sát lúc chọn
// credential đặt bit 8, và một lần quét sau đó thấy lại credential ấy phải GIỮ
// bit đó chứ không xoá đi.
func TestHarvestSetsPickBitAndSurvivesRefresh(t *testing.T) {
	// Bộ chặn 30 giây là trạng thái ở mức gói và sống qua từng phép thử; không
	// xoá thì lần chạy thứ hai trong cùng tiến trình bị chặn và phép thử đo
	// nhầm cái đó.
	harvestMu.Lock()
	harvestLast = map[string]int64{}
	harvestMu.Unlock()

	db := openTestDB(t)
	authDir := t.TempDir()
	writeFile(t, authDir, "codex-a@example.com.json", `{"type":"codex"}`)

	if errHarvest := Harvest(db, "codex", []scheduler.Candidate{
		{ID: "codex-a@example.com.json", Provider: "codex", Status: "active"},
	}); errHarvest != nil {
		t.Fatalf("quan sát lúc chọn credential: %v", errHarvest)
	}
	row, found := readRow(t, db, "codex-a@example.com.json")
	if !found || row.sources != SourcePick {
		t.Fatalf("hàng = %+v found=%v, muốn sources=%d", row, found, SourcePick)
	}

	if _, errRefresh := Refresh(context.Background(), db, Config{AuthDirs: []string{authDir}}, true); errRefresh != nil {
		t.Fatalf("làm tươi: %v", errRefresh)
	}
	row, found = readRow(t, db, "codex-a@example.com.json")
	if !found {
		t.Fatal("hàng biến mất sau khi làm tươi")
	}
	if row.sources != SourceAuthDir|SourcePick {
		t.Fatalf("sources = %d, muốn %d (thư mục xác thực và quan sát)",
			row.sources, SourceAuthDir|SourcePick)
	}
}

// TestRefKnownResolvesBothShapes canh tra cứu account_ref ở cả dạng đầy đủ lẫn
// phần đuôi trần.
func TestRefKnownResolvesBothShapes(t *testing.T) {
	db := openTestDB(t)
	now := store.Now()
	if _, errExec := db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, provider, status, sources, first_seen, last_seen)
		VALUES (?, ?, 'active', ?, ?, ?)`,
		"a1a1a1a1a1a1", "claude", SourcePick, now, now); errExec != nil {
		t.Fatalf("thêm hàng danh mục: %v", errExec)
	}

	known, errKnown := RefKnown(db, "claude:apikey:a1a1a1a1a1a1")
	if errKnown != nil {
		t.Fatalf("tra cứu: %v", errKnown)
	}
	if !known {
		t.Fatal("dạng đầy đủ phải tra được qua phần đuôi")
	}
	if known, _ = RefKnown(db, "khong-co"); known {
		t.Fatal("định danh lạ không được báo là đã biết")
	}
}

// TestCPAAuthIDMatchesHostVectors ghim phép băm của plugin vào bộ sinh định
// danh của máy chủ. Các giá trị mong đợi được tạo bằng cách chạy chính bộ sinh
// của máy chủ trên đúng những dữ liệu vào này, không phải bằng cách chạy mã
// đang được kiểm — làm thế chỉ chứng minh nó đồng ý với chính nó.
//
// Nếu phép thử này hỏng sau một lần nâng cấp máy chủ thì máy chủ đã đổi cách
// suy định danh, và mọi ràng buộc trong cơ sở dữ liệu cần được gán lại. KHÔNG
// "sửa" các giá trị mong đợi.
func TestCPAAuthIDMatchesHostVectors(t *testing.T) {
	cases := []struct {
		name  string
		kind  string
		parts []string
		want  string
	}{
		{
			name:  "claude api key kèm địa chỉ gốc",
			kind:  "claude:apikey",
			parts: []string{"sk-vector-key-1", "https://claude.relay.example"},
			want:  "claude:apikey:82dc65dfa790",
		},
		{
			name:  "gemini api key, địa chỉ gốc mặc định",
			kind:  "gemini:apikey",
			parts: []string{"AIza-vector", ""},
			want:  "gemini:apikey:c22057b45a73",
		},
		{
			name:  "codex api key",
			kind:  "codex:apikey",
			parts: []string{"sk-codex-vector", "https://codex.example.com"},
			want:  "codex:apikey:9a8f6bd7b61b",
		},
		{
			name:  "mục tương thích OpenAI, kind mang tên nhà cung cấp",
			kind:  "openai-compatibility:my-relay",
			parts: []string{"sk-relay", "https://relay.example.com/v1", ""},
			want:  "openai-compatibility:my-relay:5508eef77460",
		},
		{
			name:  "vertex không có khoá vẫn băm",
			kind:  "vertex:apikey",
			parts: []string{"", "https://vertex.example.com", ""},
			want:  "vertex:apikey:5d597ded806e",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cpaAuthID(tc.kind, tc.parts...); got != tc.want {
				t.Fatalf("cpaAuthID = %q, muốn %q", got, tc.want)
			}
		})
	}
}

// TestAuthIDCollisionCounter canh bộ đếm va chạm: credential thứ hai băm ra
// cùng giá trị nhận hậu tố -1. Thứ tự duyệt phải khớp máy chủ, nếu không hậu
// tố rơi vào nhầm hàng.
func TestAuthIDCollisionCounter(t *testing.T) {
	gen := newAuthIDGenerator()
	first := gen.next("claude:apikey", "same-key", "https://same.example.com")
	second := gen.next("claude:apikey", "same-key", "https://same.example.com")
	if first == second {
		t.Fatal("hai credential băm giống nhau phải nhận hai định danh khác nhau")
	}
	if second != first+"-1" {
		t.Fatalf("định danh thứ hai = %q, muốn %q", second, first+"-1")
	}
}

// TestServedLookupFailsOpenOnEmptyTable canh hợp đồng với
// policy.CheckModelServed: bảng rỗng là KHÔNG CÓ BẰNG CHỨNG, không phải "không
// phục vụ gì".
//
// Vế đầu trả true khi chưa có bằng chứng, dù theo hợp đồng nó vô nghĩa: một
// người gọi lỡ bỏ vế thứ hai sẽ cho qua chứ không chặn sạch lưu lượng.
func TestServedLookupFailsOpenOnEmptyTable(t *testing.T) {
	db := openTestDB(t)
	lookup := ServedLookup(db)
	if served, haveEvidence := lookup("claude-opus-4-1"); !served || haveEvidence {
		t.Fatalf("bảng rỗng phải trả (true, false), nhận (%v, %v)", served, haveEvidence)
	}

	now := store.Now()
	if _, errExec := db.SQL().Exec(
		`INSERT INTO host_models (model, owned_by, provider_hint, seen_at) VALUES (?, ?, ?, ?)`,
		"claude-opus-4-1", "anthropic", "claude", now); errExec != nil {
		t.Fatalf("thêm model: %v", errExec)
	}
	lookup = ServedLookup(db)
	if served, haveEvidence := lookup("claude-opus-4-1"); !served || !haveEvidence {
		t.Fatalf("model đang phục vụ phải trả (true, true), nhận (%v, %v)", served, haveEvidence)
	}
	if served, haveEvidence := lookup("gpt-5"); served || !haveEvidence {
		t.Fatalf("model không phục vụ phải trả (false, true), nhận (%v, %v)", served, haveEvidence)
	}
}

// TestConfigImportKeepsDisabledProviders canh quyết định "nhà cung cấp bị tắt
// vẫn nhập": định danh của nó là băm nên không đổi, và hàng nhật ký cũ vẫn trỏ
// tới nó. Bỏ qua là xoá sạch nhận diện của mọi lượt gọi đã đi qua nó.
func TestConfigImportKeepsDisabledProviders(t *testing.T) {
	dir := t.TempDir()
	configPath := writeFile(t, dir, "config.yaml", strings.Join([]string{
		"openai-compatibility:",
		"  - name: relayb",
		"    disabled: true",
		"    base-url: https://ttm.example.com/v1",
		"    api-key-entries:",
		"      - api-key: sk-ttm-1234",
	}, "\n"))

	accounts, errImport := importFromHostConfig(configPath)
	if errImport != nil {
		t.Fatalf("nhập tệp cấu hình: %v", errImport)
	}
	if len(accounts) != 1 {
		t.Fatalf("số credential = %d, muốn 1", len(accounts))
	}
	if accounts[0].Status != "disabled" || !accounts[0].Disabled {
		t.Fatalf("credential = %+v, muốn được đánh dấu tắt chứ không bị bỏ qua", accounts[0])
	}
	if accounts[0].Provider != "openai-compatible-relayb" {
		t.Fatalf("provider = %q, muốn openai-compatible-relayb", accounts[0].Provider)
	}
}

// TestTrangThaiChiNgheNguonSong canh luật ba mức quyền ghi trạng thái. Đây là
// lỗi đã đo trên máy thật: máy chủ khai một credential đang lỗi, thư mục xác
// thực liệt kê chính tệp đó, và hàng danh mục quay về "sẵn sàng".
func TestTrangThaiChiNgheNguonSong(t *testing.T) {
	db := openTestDB(t)
	authDir := t.TempDir()
	writeFile(t, authDir, "codex-a@example.com.json", `{"type":"codex","email":"a@example.com"}`)

	if _, err := Refresh(context.Background(), db, Config{
		AuthDirs: []string{authDir},
		FetchHostAuths: func() ([]HostAuth, error) {
			return []HostAuth{{ID: "codex-a@example.com.json", Provider: "codex", Status: "active",
				Unavailable: true, StatusMessage: "hết quota", RetryAfter: 1789000000000}}, nil
		},
	}, true); err != nil {
		t.Fatalf("làm tươi: %v", err)
	}
	row, found := readLive(t, db, "codex-a@example.com.json")
	if !found || !row.unavailable || row.statusMessage != "hết quota" || row.retryAfter != 1789000000000 {
		t.Fatalf("tệp trên đĩa đã xoá trạng thái máy chủ khai: %+v", row)
	}
	if Ready(row.status, row.disabled, row.unavailable) {
		t.Fatal("credential đang nghỉ mà vẫn tính là sẵn sàng")
	}

	// Lượt chọn thấy credential đang dùng được: phần cooldown ghi trước đã cũ.
	//
	// Tên nhà cung cấp truyền cho Harvest là khoá của phép hạn chế tần suất,
	// nên nó phải là một tên riêng của phép kiểm này; tên trên ứng viên mới là
	// tên đi vào hàng danh mục.
	if err := Harvest(db, "codex-phep-kiem-nguon-song", []scheduler.Candidate{{ID: "codex-a@example.com.json", Provider: "codex", Status: "active"}}); err != nil {
		t.Fatalf("nuôi danh mục: %v", err)
	}
	row, _ = readLive(t, db, "codex-a@example.com.json")
	if row.unavailable || row.statusMessage != "" || row.retryAfter != 0 {
		t.Fatalf("lượt chọn thấy đang dùng được mà cooldown cũ vẫn còn: %+v", row)
	}
	if !Ready(row.status, row.disabled, row.unavailable) {
		t.Fatalf("trạng thái sau lượt chọn = %+v, muốn sẵn sàng", row)
	}
}

type liveRow struct {
	status        string
	statusMessage string
	disabled      bool
	unavailable   bool
	retryAfter    int64
}

func readLive(t *testing.T, db *store.DB, id string) (liveRow, bool) {
	t.Helper()
	var r liveRow
	var disabled, unavailable int
	err := db.SQL().QueryRow(`
		SELECT status, status_message, disabled, unavailable, retry_after
		  FROM upstream_accounts WHERE id = ?`, id).
		Scan(&r.status, &r.statusMessage, &disabled, &unavailable, &r.retryAfter)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false
	}
	if err != nil {
		t.Fatalf("đọc hàng danh mục: %v", err)
	}
	r.disabled, r.unavailable = disabled != 0, unavailable != 0
	return r, true
}

// TestServedLookupNhanMucSuyLuan: CPA nhận "model(mức)" và danh sách model của nó
// chỉ có tên gốc. Tên có ngoặc THẬT vẫn khớp trước.
func TestServedLookupNhanMucSuyLuan(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.SQL().Exec(`INSERT INTO host_models (model, owned_by, provider_hint, seen_at)
		VALUES ('gpt-5.5', '', '', 1), ('ten-la(ban-2)', '', '', 1)`); err != nil {
		t.Fatal(err)
	}
	lookup := ServedLookup(db)
	for tên, muốn := range map[string]bool{"gpt-5.5(high)": true, "GPT-5.5(8192)": true, "gpt-5.5": true,
		"ten-la(ban-2)": true, "ten-la": false, "gpt-6(high)": false, "gpt-5.5(high": false, "(high)": false} {
		if got, _ := lookup(tên); got != muốn {
			t.Errorf("%s: phục vụ %v, muốn %v", tên, got, muốn)
		}
	}
}

// TestHaiLuotLamTuoiKhongChongNhau: nút quét lại và lượt làm tươi khi CPA nạp cấu hình có thể
// tới cùng lúc. Lượt sau chờ lượt trước, không tranh khoá ghi với nó.
func TestHaiLuotLamTuoiKhongChongNhau(t *testing.T) {
	db := openTestDB(t)
	var đang, chồng, lượt atomic.Int64
	cfg := Config{FetchHostAuths: func() ([]HostAuth, error) {
		if đang.Add(1) > 1 {
			chồng.Add(1)
		}
		time.Sleep(20 * time.Millisecond)
		đang.Add(-1)
		lượt.Add(1)
		return []HostAuth{{ID: "a.json", Provider: "codex"}}, nil
	}}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := Refresh(context.Background(), db, cfg, true); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if chồng.Load() != 0 || lượt.Load() != 4 {
		t.Errorf("%d lần chồng nhau, %d lượt; muốn 0 và 4", chồng.Load(), lượt.Load())
	}
}

// TestKhongDocTaiKhoanCuaCPANamCanh: thư mục .cli-proxy-api nằm cạnh là của một CPA khác, còn
// tệp cấu hình khai thư mục riêng. Danh mục chỉ được thấy thư mục đã khai.
func TestKhongDocTaiKhoanCuaCPANamCanh(t *testing.T) {
	db := openTestDB(t)
	gốc := t.TempDir()
	ghi := func(tên, nội string) {
		t.Helper()
		đường := filepath.Join(gốc, filepath.FromSlash(tên))
		if err := os.MkdirAll(filepath.Dir(đường), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(đường, []byte(nội), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ghi(".cli-proxy-api/cua-nguoi-khac.json", `{"type":"codex","email":"khac@example.com"}`)
	ghi("cpa/rieng/cua-minh.json", `{"type":"codex","email":"minh@example.com"}`)
	ghi("cpa/config.yaml", "oauth:\n  auth-dir: '"+filepath.Join(gốc, "cpa", "rieng")+"'\n")
	if _, err := Refresh(context.Background(), db, Config{HostConfigPath: filepath.Join(gốc, "cpa", "config.yaml")}, true); err != nil {
		t.Fatal(err)
	}
	hàng, err := db.SQL().Query(`SELECT id FROM upstream_accounts`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hàng.Close() }()
	var thấy []string
	for hàng.Next() {
		var id string
		if err := hàng.Scan(&id); err != nil {
			t.Fatal(err)
		}
		thấy = append(thấy, id)
	}
	if len(thấy) != 1 || thấy[0] != "cua-minh.json" {
		t.Errorf("danh mục thấy %v, muốn đúng cua-minh.json", thấy)
	}
}
