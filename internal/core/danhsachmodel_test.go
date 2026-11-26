package core

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const khoáThử = "sk-phep-kiem-danh-sach-model"

// dựngApp dựng một App có đúng một key, kèm danh sách model cho phép.
//
// Key bật trừ ví để có ĐƯỜNG TRẢ TIỀN: danh sách model chỉ hiện model key chạy
// được, và một key không gói, không ví thì không chạy được gì (xem
// bộLọcKhảDụng). Các phép kiểm dưới đây canh lọc theo danh sách model của key
// và hình dạng thân, không canh đường trả tiền.
func dựngApp(t *testing.T, choPhép []string) *App {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	now := store.Now()
	if _, err := db.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES (?,?,?,?)`,
		"u1", "nguoi-dung", "ref-u1", now); err != nil {
		t.Fatalf("thêm người dùng: %v", err)
	}
	raw, errJSON := json.Marshal(choPhép)
	if errJSON != nil {
		t.Fatalf("mã hoá danh sách: %v", errJSON)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce,
		                  allowed_models, overflow_to_wallet, created_at, updated_at)
		VALUES (?,?,?,?,?,?,1,?,?)`,
		"k1", "u1", crypto.HashKey(khoáThử), []byte{1}, []byte{2},
		string(raw), now, now); err != nil {
		t.Fatalf("thêm key: %v", err)
	}
	return &App{DB: db}
}

// thân dựng payload của hook response.intercept_after.
func thân(t *testing.T, model string, tiêuĐề map[string][]string, body string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"RequestID":      "khong-co-trong-bo-nho",
		"SourceFormat":   "openai",
		"Model":          model,
		"RequestedModel": "",
		"RequestHeaders": tiêuĐề,
		"Body":           []byte(body),
		"StatusCode":     200,
	})
	if err != nil {
		t.Fatalf("dựng payload: %v", err)
	}
	return raw
}

func bearer() map[string][]string {
	return map[string][]string{"Authorization": {"Bearer " + khoáThử}}
}

// đọcThân giải câu trả lời của hook ra thân đã lọc.
func đọcThân(t *testing.T, ra []byte) string {
	t.Helper()
	var out danhSáchModelOut
	if err := json.Unmarshal(ra, &out); err != nil {
		t.Fatalf("giải câu trả lời: %v", err)
	}
	return string(out.Body)
}

// ------------------------------------------------------- lọc đúng

// Cổng openai và anthropic đặt mảng ở "data", tên ở "id".
func TestLọcHìnhDạngData(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-terra"})
	body := `{"object":"list","data":[` +
		`{"id":"gpt-5.6-terra","object":"model","owned_by":"openai"},` +
		`{"id":"claude-opus-5","object":"model","owned_by":"anthropic"}]}`
	ra, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body))
	if !đãXử {
		t.Fatal("không lọc gì: key khai đúng 1 model mà thân có 2")
	}
	got := đọcThân(t, ra)
	if !strings.Contains(got, "gpt-5.6-terra") {
		t.Errorf("mất model được phép: %s", got)
	}
	if strings.Contains(got, "claude-opus-5") {
		t.Errorf("còn model không được phép: %s", got)
	}
	// Trường riêng của cổng phải còn nguyên.
	if !strings.Contains(got, `"object":"list"`) {
		t.Errorf("đánh rơi trường cấp cao của thân: %s", got)
	}
	if !strings.Contains(got, `"owned_by":"openai"`) {
		t.Errorf("đánh rơi trường riêng của phần tử: %s", got)
	}
}

// Cổng gemini đặt mảng ở "models", tên ở "name" dưới dạng "models/<tên>".
func TestLọcHìnhDạngModelsVàTiềnTố(t *testing.T) {
	a := dựngApp(t, []string{"gemini-2.5-pro"})
	body := `{"models":[` +
		`{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro"},` +
		`{"name":"models/kimi-k3","displayName":"Kimi K3"}]}`
	ra, đãXử := a.lọcDanhSáchModel(thân(t, "", map[string][]string{
		"X-Goog-Api-Key": {khoáThử}}, body))
	if !đãXử {
		t.Fatal("không lọc gì: tiền tố models/ phải được cắt trước khi đối chiếu")
	}
	got := đọcThân(t, ra)
	if !strings.Contains(got, "gemini-2.5-pro") || strings.Contains(got, "kimi-k3") {
		t.Errorf("lọc sai: %s", got)
	}
}

// Wildcard hậu tố của danh sách cho phép phải chạy.
func TestLọcTheoWildcard(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-*"})
	body := `{"data":[{"id":"gpt-5.6-terra"},{"id":"gpt-5.6-luna"},{"id":"claude-opus-5"}]}`
	ra, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body))
	if !đãXử {
		t.Fatal("không lọc gì")
	}
	got := đọcThân(t, ra)
	for _, phải := range []string{"gpt-5.6-terra", "gpt-5.6-luna"} {
		if !strings.Contains(got, phải) {
			t.Errorf("mất %s: %s", phải, got)
		}
	}
	if strings.Contains(got, "claude-opus-5") {
		t.Errorf("còn model ngoài wildcard: %s", got)
	}
}

// Khoá đọc từ x-api-key, dạng của cổng anthropic.
func TestĐọcKhoáTừXApiKey(t *testing.T) {
	a := dựngApp(t, []string{"claude-haiku-4-5"})
	body := `{"data":[{"id":"claude-haiku-4-5"},{"id":"claude-opus-5"}]}`
	_, đãXử := a.lọcDanhSáchModel(thân(t, "", map[string][]string{
		"X-Api-Key": {khoáThử}}, body))
	if !đãXử {
		t.Fatal("không đọc được khoá từ X-Api-Key")
	}
}

// ------------------------------------------------- những cửa PHẢI NHƯỜNG

// CỬA QUAN TRỌNG NHẤT: không nhận ra người gọi thì KHÔNG lọc.
//
// Lọc sạch khi không biết người gọi là chặn oan mọi trình khách. Nhường là trả
// về đúng cái máy chủ vẫn trả từ trước tới giờ.
func TestKhôngCóKhoáThìKhôngLọc(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-terra"})
	body := `{"data":[{"id":"gpt-5.6-terra"},{"id":"claude-opus-5"}]}`
	for tên, đầu := range map[string]map[string][]string{
		"không có tiêu đề nào": nil,
		"tiêu đề rỗng":         {},
		"chỉ có User-Agent":    {"User-Agent": {"curl/8"}},
	} {
		if _, đãXử := a.lọcDanhSáchModel(thân(t, "", đầu, body)); đãXử {
			t.Errorf("%s: vẫn lọc, trong khi không nhận ra người gọi", tên)
		}
	}
}

// Khoá không tra ra key nào thì nhường: có thể là khoá của hệ khác.
func TestKhoáLạThìKhôngLọc(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-terra"})
	body := `{"data":[{"id":"gpt-5.6-terra"},{"id":"claude-opus-5"}]}`
	đầu := map[string][]string{"Authorization": {"Bearer sk-khong-phai-cua-he-nay"}}
	if _, đãXử := a.lọcDanhSáchModel(thân(t, "", đầu, body)); đãXử {
		t.Error("khoá không tra ra key mà vẫn lọc")
	}
}

// Key không khai danh sách model là được dùng tất cả.
func TestKeyKhôngGiớiHạnThìKhôngLọc(t *testing.T) {
	a := dựngApp(t, nil)
	body := `{"data":[{"id":"gpt-5.6-terra"},{"id":"claude-opus-5"}]}`
	if _, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body)); đãXử {
		t.Error("key không giới hạn mà vẫn lọc")
	}
}

// MỘT LƯỢT THỰC THI THẬT KHÔNG ĐƯỢC ĐỤNG TỚI.
//
// Đây là cửa giữ cho phần lọc không bao giờ viết lại thân phản hồi của một
// request thường. Lượt thực thi thật luôn có model; lượt liệt kê model không.
func TestThânCủaRequestThườngKhôngBịĐụng(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-terra"})
	// Thân này CÓ hình dạng danh sách, cố ý: chỉ trường Model phân biệt.
	body := `{"data":[{"id":"gpt-5.6-terra"},{"id":"claude-opus-5"}]}`
	if _, đãXử := a.lọcDanhSáchModel(thân(t, "claude-opus-5", bearer(), body)); đãXử {
		t.Error("đụng vào thân của một lượt thực thi thật")
	}
}

// Thân không phải hình dạng danh sách model nào đã biết thì nhường.
func TestThânLạThìKhôngLọc(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-terra"})
	for tên, body := range map[string]string{
		"không phải JSON":   `khong phai json`,
		"không có mảng nào": `{"error":{"message":"hong"}}`,
		"mảng rỗng":         `{"data":[]}`,
		"mảng sai kiểu":     `{"data":"khong phai mang"}`,
	} {
		if _, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body)); đãXử {
			t.Errorf("%s: vẫn lọc", tên)
		}
	}
}

// Lọc xong không bỏ được gì thì nhường, để máy chủ khỏi ghi lại thân y nguyên.
func TestKhôngBỏĐượcGìThìNhường(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-terra", "claude-opus-5"})
	body := `{"data":[{"id":"gpt-5.6-terra"},{"id":"claude-opus-5"}]}`
	if _, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body)); đãXử {
		t.Error("cả hai model đều được phép mà vẫn ghi lại thân")
	}
}

// Phần tử KHÔNG đọc ra tên thì GIỮ LẠI: không đọc ra tên là chuyện của hình
// dạng thân, không phải bằng chứng rằng key không được thấy nó.
func TestPhầnTửKhôngCóTênThìGiữLại(t *testing.T) {
	a := dựngApp(t, []string{"gpt-5.6-terra"})
	body := `{"data":[{"id":"gpt-5.6-terra"},{"object":"model"},{"id":"claude-opus-5"}]}`
	ra, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body))
	if !đãXử {
		t.Fatal("không lọc gì")
	}
	got := đọcThân(t, ra)
	if !strings.Contains(got, `{"object":"model"}`) {
		t.Errorf("bỏ mất phần tử không đọc ra tên: %s", got)
	}
	if strings.Contains(got, "claude-opus-5") {
		t.Errorf("còn model không được phép: %s", got)
	}
}

// ------------------------------------------- tên nguỵ trang, hai vế

// CANH ĐÚNG LỖ HỔNG mà request.Uncloak sinh ra để bịt: một key khai
// ["claude-*"] không được nhìn thấy MỌI model chỉ vì máy chủ nguỵ trang tên
// chúng thành "claude-fable-5-dd-...".
//
// Phép kiểm này chuyển từ visibility_test.go của hook model.visible sang, vì
// hook ấy đã bỏ cùng với bản vá. Cái bẫy thì không đổi.
func TestTênNguỵTrangKhôngLọtQuaDanhSách(t *testing.T) {
	a := dựngApp(t, []string{"claude-*"})
	// "claude-fable-5-dd-5.5-tpg" là tên nguỵ trang của "gpt-5.5".
	body := `{"data":[{"id":"claude-opus-5"},{"id":"claude-fable-5-dd-5.5-tpg"}]}`
	ra, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body))
	if !đãXử {
		t.Fatal("không lọc gì: tên nguỵ trang phải bị bỏ")
	}
	got := đọcThân(t, ra)
	if !strings.Contains(got, "claude-opus-5") {
		t.Errorf("mất model thật được phép: %s", got)
	}
	if strings.Contains(got, "claude-fable-5-dd-5.5-tpg") {
		t.Errorf("tên nguỵ trang lọt qua danh sách cho phép: %s", got)
	}
}

// Vế ngược lại, và là cái bẫy đã ghi ở cloak.go: "claude-fable-5-1" là model
// THẬT, hơn tiền tố nguỵ trang đúng một gạch nối cộng "dd-". Giải nguỵ trang
// quá tay là lọc mất model thật.
func TestModelThậtCóTiềnTốGiốngNguỵTrangVẫnQua(t *testing.T) {
	a := dựngApp(t, []string{"claude-*"})
	body := `{"data":[{"id":"claude-fable-5"},{"id":"claude-fable-5-1"}]}`
	if _, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body)); đãXử {
		t.Error("hai model thật bị lọc mất")
	}
}

// Thân riêng của trình khách Codex: mảng ở "models", tên ở "slug", không có
// "id" cũng không có "name". Đo được 276 lượt trong một tháng, nên đây không
// phải một lối vắng có thể bỏ qua.
func TestLọcHìnhDạngSlugCủaCodex(t *testing.T) {
	a := dựngApp(t, []string{"gpt-6-astra"})
	body := `{"models":[` +
		`{"slug":"gpt-6-astra","display_name":"GPT 6.0 Astra","context_window":272000},` +
		`{"slug":"gpt-5.6-terra","display_name":"GPT 5.6 Terra","context_window":272000}]}`
	ra, đãXử := a.lọcDanhSáchModel(thân(t, "", bearer(), body))
	if !đãXử {
		t.Fatal("không lọc gì: thân Codex đặt tên ở slug")
	}
	got := đọcThân(t, ra)
	if !strings.Contains(got, "gpt-6-astra") {
		t.Errorf("mất model được phép: %s", got)
	}
	if strings.Contains(got, "gpt-5.6-terra") {
		t.Errorf("còn model không được phép: %s", got)
	}
	// Trường riêng của phần tử phải còn nguyên.
	if !strings.Contains(got, `"context_window":272000`) {
		t.Errorf("đánh rơi trường riêng của phần tử: %s", got)
	}
}
