// Command shadowcheck kiểm ĐẦU CUỐI những hành vi chỉ xuất hiện khi có máy chủ
// thật gọi hook thật: mã từ chối của cổng chọn credential, và danh sách model
// lọc theo key.
//
// Nó CHỈ chạy trên bản bóng do scripts/shadow/up.sh dựng, và tự từ chối chạy
// nếu đường dẫn trỏ vào bản thật. Chuỗi key không bao giờ được in ra.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const modelThu = "model-kiem-thu"

func main() {
	root := flag.String("root", "/tmp/mkp-shadow", "thư mục bản bóng")
	port := flag.Int("port", 18319, "cổng máy chủ bóng")
	flag.Parse()

	if strings.HasPrefix(*root, "/root/cliproxyapi") {
		fatal("từ chối chạy", fmt.Errorf("%s là bản thật, không phải bản bóng", *root))
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", *port)

	secret := docSecret(*root + "/config.yaml")
	db, err := store.Open(*root + "/mkp.db")
	if err != nil {
		fatal("mở cơ sở dữ liệu bóng", err)
	}
	defer func() { _ = db.Close() }()

	keyID := keyDauTien(db)
	plaintext, err := keys.Reveal(db, secret, keyID)
	if err != nil {
		fatal("lộ lại key", err)
	}
	fmt.Printf("máy chủ bóng: %s\nkey thử: %s\n", base, keyID)
	dongBoHostModels(db, base, plaintext)

	loi := 0
	loi += kiemLocModel(db, base, keyID, plaintext)
	loi += kiemMaTuChoi(db, base, keyID, plaintext)

	fmt.Println()
	if loi > 0 {
		fmt.Printf("%d phép kiểm ĐỎ\n", loi)
		os.Exit(1)
	}
	fmt.Println("mọi phép kiểm xanh")
}

// kiemLocModel canh phép lọc danh sách model, ĐẦU CUỐI.
//
// Nó không biết và không cần biết phép lọc chạy bằng cơ chế nào: nó gọi cổng
// liệt kê model thật rồi đếm. Vì vậy nó sống qua đúng lần đổi cơ chế vừa rồi,
// từ hook model.visible do bản vá thêm vào sang hook response.intercept_after
// mà máy chủ đã có. Đó là kiểu phép kiểm đáng viết: canh hành vi, không canh
// đường thực hiện.
func kiemLocModel(db *store.DB, base, keyID, plaintext string) int {
	fmt.Println("\n== lọc danh sách model theo key")
	datAllowed(db, keyID, "allowed_models", "[]")
	tatCa := models(base, plaintext)
	// Phải có nhiều hơn một model, nếu không phép kiểm dưới đây xanh kể cả khi
	// bộ lọc không làm gì.
	if len(tatCa) < 2 {
		fmt.Printf("   ĐỎ: máy chủ bóng chỉ phục vụ %d model, không đủ để kiểm bộ lọc\n", len(tatCa))
		return 1
	}
	fmt.Printf("   key không giới hạn thấy %d model\n", len(tatCa))

	datAllowed(db, keyID, "allowed_models", `["`+modelThu+`"]`)
	hep := models(base, plaintext)
	fmt.Printf("   key khai đúng %s thấy %d model: %v\n", modelThu, len(hep), hep)

	datAllowed(db, keyID, "allowed_models", "[]")
	if len(hep) != 1 || hep[0] != modelThu {
		fmt.Println("   ĐỎ: bộ lọc không thu hẹp đúng")
		return 1
	}
	return 0
}

// kiemMaTuChoi canh A3: mã plugin từ chối bằng ở cổng chọn credential phải
// sống tới lúc chốt, chứ không bị thay bằng mã suy từ máy chủ.
func kiemMaTuChoi(db *store.DB, base, keyID, plaintext string) int {
	fmt.Println("\n== mã từ chối của cổng chọn credential")
	datAllowed(db, keyID, "allowed_providers", `["mot-nha-cung-cap-khac"]`)
	defer datAllowed(db, keyID, "allowed_providers", "[]")
	time.Sleep(time.Second)

	status := goi(base, plaintext)
	time.Sleep(3 * time.Second)

	var ma, boi string
	if err := db.SQL().QueryRow(
		`SELECT error_code, finalized_by FROM requests ORDER BY started_at DESC LIMIT 1`,
	).Scan(&ma, &boi); err != nil {
		fmt.Printf("   ĐỎ: đọc hàng request: %v\n", err)
		return 1
	}
	fmt.Printf("   HTTP %d, hàng request mang mã %q, chốt bởi %q\n", status, ma, boi)
	if ma != "provider_not_allowed" {
		fmt.Println("   ĐỎ: muốn provider_not_allowed. Máy chủ chưa vá cho ra upstream_auth.")
		return 1
	}
	return 0
}

// dongBoHostModels chép danh mục máy chủ bóng ĐANG phục vụ vào bảng host_models.
//
// Plugin làm tươi bảng đó đúng một lần lúc khởi động, và nhà cung cấp tương
// thích OpenAI đăng ký model sau nhịp ấy, nên bảng giữ danh mục của bản sao
// chứ không phải của máy chủ bóng. Cổng "model máy chủ có phục vụ" đọc bảng
// này, nên không đồng bộ thì mọi lượt gọi dừng ở đó và không bao giờ tới được
// cổng chọn credential.
func dongBoHostModels(db *store.DB, base, key string) {
	// Key phải có danh sách cho phép RỖNG ở đây, nếu không danh mục đọc về đã
	// bị chính bộ lọc thu hẹp.
	danh := models(base, key)
	if len(danh) == 0 {
		fatal("đồng bộ danh mục", fmt.Errorf("máy chủ bóng không phục vụ model nào"))
	}
	if _, err := db.SQL().Exec(`DELETE FROM host_models`); err != nil {
		fatal("dọn host_models", err)
	}
	for _, m := range danh {
		if _, err := db.SQL().Exec(`
			INSERT INTO host_models (model, owned_by, provider_hint, seen_at)
			VALUES (?, 'kiem-thu', 'kiem-thu', ?)`, m, store.Now()); err != nil {
			fatal("ghi host_models", err)
		}
	}
	fmt.Printf("danh mục máy chủ bóng: %d model\n", len(danh))
}

func models(base, key string) []string {
	req, err := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	if err != nil {
		fatal("dựng lượt gọi", err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fatal("gọi danh sách model", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &parsed)
	out := make([]string, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		out = append(out, m.ID)
	}
	sort.Strings(out)
	return out
}

func goi(base, key string) int {
	body := strings.NewReader(
		`{"model":"` + modelThu + `","messages":[{"role":"user","content":"xin chao"}]}`)
	req, err := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", body)
	if err != nil {
		fatal("dựng lượt gọi", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fatal("gọi", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func datAllowed(db *store.DB, keyID, cot, giaTri string) {
	if _, err := db.SQL().Exec(
		`UPDATE keys SET `+cot+` = ? WHERE id = ?`, giaTri, keyID); err != nil {
		fatal("đặt "+cot, err)
	}
}

// keyDauTien lấy một key đang bật và còn gói hạn mức, vì key hết hạn mức bị
// chặn ở cổng vào và không bao giờ tới cổng chọn credential.
func keyDauTien(db *store.DB) string {
	var id string
	err := db.SQL().QueryRow(`
		SELECT k.id FROM keys k
		 WHERE k.status = 'active'
		   AND EXISTS (SELECT 1 FROM key_packages p
		                WHERE p.key_id = k.id AND p.status = 'active')
		 ORDER BY k.id LIMIT 1`).Scan(&id)
	if err != nil {
		fatal("tìm key thử", err)
	}
	return id
}

func docSecret(path string) []byte {
	raw, err := os.ReadFile(path)
	if err != nil {
		fatal("đọc cấu hình bóng", err)
	}
	var doc struct {
		Plugins struct {
			Configs struct {
				MKP struct {
					EncryptionKey string `yaml:"encryption_key"`
				} `yaml:"manager-key-pro"`
			} `yaml:"configs"`
		} `yaml:"plugins"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		fatal("giải cấu hình bóng", err)
	}
	secret, err := crypto.ParseSecret(doc.Plugins.Configs.MKP.EncryptionKey)
	if err != nil {
		fatal("giải khoá mã hoá", err)
	}
	return secret
}

func fatal(what string, err error) {
	fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
	os.Exit(1)
}
