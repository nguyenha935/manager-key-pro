// mkpdev: máy chủ tạm để soi giao diện bằng trình duyệt, trên BẢN SAO dữ liệu.
//
// Vì sao cần: `internal/web/admin.html` và `internal/portal/portal.html` là mã
// nguồn thật, được nhúng vào thư viện. Không có cách nào xem chúng vẽ ra gì mà
// không dựng một máy chủ. Trước đây harness này sống trong `/tmp` và mất theo
// một lần mất điện, nên nay nó nằm trong kho mã.
//
// Bốn luật an toàn, giống tinh thần của scripts/shadow:
//   - Từ chối mọi đường dẫn dưới /root/cliproxyapi, tức bản thật.
//   - Chỉ nghe 127.0.0.1, không bao giờ nghe ra ngoài.
//   - Bỏ qua khoá quản trị, nên CHỈ được nghe loopback.
//   - Không có vòng đồng bộ giá, không gọi ra mạng, không đụng credential.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// mkpdevSecret chỉ ký phiên của chính mkpdev trên loopback: nó KHÔNG phải khoá
// của bản thật, nên không giải mã được chuỗi key nào trong bản sao. Đó cũng là
// lý do phép soi phải đặt lại chuỗi thay vì đọc chuỗi cũ ra.
var mkpdevSecret = []byte("mkpdev-secret-0123456789abcdef01")

// hostResponse là khuôn máy chủ CPA trả về cho lời gọi HTTP của plugin. Ở đây
// mkpdev đóng vai máy chủ, nên nó tự mở gói ấy ra rồi viết lại thành phản hồi
// HTTP thật cho trình duyệt.
type hostResponse struct {
	StatusCode int                 `json:"StatusCode"`
	Headers    map[string][]string `json:"Headers"`
	Body       []byte              `json:"Body"`
}

const (
	adminAddr  = "127.0.0.1:18317"
	portalAddr = "127.0.0.1:18788"
)

// mãNhưCPA mã hoá HTML mọi giá trị chuỗi của một thân JSON, đúng như
// htmlsanitize.JSONBody của CPA làm với câu trả lời của plugin (đo trên 8.1.2). Tên
// trường không bị mã. Thân không phải JSON thì đi nguyên.
//
// Thiếu bước này thì trang chạy trên mkpdev khác trang chạy thật: mọi chỗ trang quên
// gỡ mã, hay gỡ hai lần, đều trông đúng ở đây và chỉ sai trên máy thật.
func mãNhưCPA(body []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return body
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(mãGiáTrị(v)); err != nil {
		return body
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}

func mãGiáTrị(v any) any {
	switch t := v.(type) {
	case string:
		return html.EscapeString(t)
	case []any:
		for i := range t {
			t[i] = mãGiáTrị(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = mãGiáTrị(t[k])
		}
	}
	return v
}

// tenTelegramThu là @username của danh tính Telegram thử trong bản sao.
const tenTelegramThu = "nguoi_thu_mkp"

// ipThu là địa chỉ của phiên thử: IPv6 dạng đủ dài nhất, trong dải tài liệu.
const ipThu = "2001:0db8:85a3:0000:0000:8a2e:0370:7334"

// chuanBiUserThu mở bản sao cho phép soi: một chuỗi key mới và một mật khẩu
// mới cho cùng một user, in ra hai dòng có nhãn.
//
// Chọn key theo số dòng chốt vì phép soi cần một trang có số thật: thẻ key, dải
// tách token và bảng log đều rỗng trên một key chưa dùng bao giờ.
//
// Ba cột chuỗi phải đi cùng nhau: băm để tra lúc request tới, bản mã cộng nonce
// để lộ lại cho chủ key. Viết thiếu một cột là một key tra được mà không lộ lại
// được, hoặc ngược lại.
func chuanBiUserThu(db *store.DB, userID string) error {
	var keyID string
	err := db.SQL().QueryRow(`
		SELECT k.id FROM keys k
		LEFT JOIN settlements s ON s.key_id = k.id
		WHERE k.user_id = ?
		GROUP BY k.id ORDER BY COUNT(s.rowid) DESC LIMIT 1`, userID).Scan(&keyID)
	if err != nil {
		return fmt.Errorf("tìm key của %s: %w", userID, err)
	}
	plaintext, err := crypto.GenerateKey()
	if err != nil {
		return fmt.Errorf("sinh chuỗi: %w", err)
	}
	cipher, nonce, err := crypto.EncryptKey(plaintext, mkpdevSecret)
	if err != nil {
		return fmt.Errorf("mã hoá chuỗi: %w", err)
	}
	if _, err = db.SQL().Exec(`
		UPDATE keys SET key_hash = ?, key_cipher = ?, key_nonce = ?, prefix = ?,
			last4 = ?, updated_at = ? WHERE id = ?`,
		crypto.HashKey(plaintext), cipher, nonce, crypto.Prefix(plaintext),
		crypto.Last4(plaintext), store.Now(), keyID); err != nil {
		return fmt.Errorf("đặt lại chuỗi cho %s: %w", keyID, err)
	}
	// GẮN MỘT GÓI CÓ TRẦN. Thiếu nó thì thẻ Hạn mức không được vẽ, và phép kiểm
	// thanh đo ở màn hẹp đo một thứ không tồn tại rồi vẫn báo xanh.
	tran := func(v int64) *int64 { return &v }
	if _, err = plans.Attach(db, plans.AttachInput{
		KeyID: keyID, UserID: userID, QuotaMode: plans.ModeLifetime,
		Lines: []plans.Line{
			{Dimension: "token", TotalAmount: tran(2_000_000)},
			{Dimension: "credit", TotalAmount: tran(20_000_000)},
		},
		CreatedBy: "mkpdev",
	}); err != nil {
		return fmt.Errorf("gắn gói cho key thử: %w", err)
	}
	// MẬT KHẨU MỚI mở sáu view chỉ hiện sau khi đăng nhập. Không có nó thì phép
	// soi chỉ chạm được 2 trong 8 view của cổng người dùng.
	matKhau, err := crypto.GenerateKey()
	if err != nil {
		return fmt.Errorf("sinh mật khẩu: %w", err)
	}
	băm, err := account.HashPassword(matKhau)
	if err != nil {
		return fmt.Errorf("băm mật khẩu: %w", err)
	}
	if err = account.UpdateFields(db, userID, map[string]any{
		"password_hash": băm, "status": account.StatusActive,
		"failed_logins": 0, "locked_until": 0,
	}); err != nil {
		return fmt.Errorf("đặt mật khẩu: %w", err)
	}
	người, err := account.ByID(db, userID)
	if err != nil {
		return fmt.Errorf("đọc user %s: %w", userID, err)
	}
	// DANH TÍNH TELEGRAM THỬ. Phép soi phải thấy @username ở danh sách người
	// dùng, trang chi tiết, cột chủ key và trang Tài khoản, nên user thử mang
	// một danh tính đặt sẵn trong BẢN SAO. Đã gắn Telegram thì giữ mã ấy, chỉ đè
	// tên hiện; chưa gắn thì gắn một mã không người thật nào có.
	tgID := int64(777000001)
	if người.TelegramID != nil {
		tgID = *người.TelegramID
	} else if err = account.UpdateFields(db, userID, map[string]any{"telegram_id": tgID}); err != nil {
		return fmt.Errorf("gắn Telegram thử: %w", err)
	}
	if err = account.SaveTelegramProfile(db, account.TelegramProfile{
		TelegramID: tgID, Username: tenTelegramThu, FirstName: "Người", LastName: "Thử",
	}); err != nil {
		return fmt.Errorf("ghi danh tính Telegram thử: %w", err)
	}
	// PHIÊN THỬ mang địa chỉ IPv6 dài (dải tài liệu 2001:db8::/32, không phải IP
	// thật) và chuỗi User-Agent dài thật: đúng dạng dữ liệu đã làm bảng phiên tràn
	// khung (2026-10-05). Có nó thì phép soi bảng phiên không phụ thuộc vào việc
	// bản thật lúc ấy có phiên IPv6 nào chưa hết hạn.
	if _, err = account.CreateSession(db, userID, ipThu,
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36 Edg/141.0.0.0",
		30); err != nil {
		return fmt.Errorf("tạo phiên thử: %w", err)
	}
	fmt.Println("key=" + plaintext)
	fmt.Println("user=" + người.Username)
	fmt.Println("pass=" + matKhau)
	fmt.Println("telegram=" + tenTelegramThu)
	return nil
}

func main() {
	dbPath := flag.String("db", "", "bản sao cơ sở dữ liệu, KHÔNG phải bản thật")
	// -test-key ĐẶT LẠI CHUỖI cho một key đã có trong BẢN SAO rồi in chuỗi ấy.
	//
	// Phép soi giao diện cần nó: trạng thái đã có dữ liệu của trang kiểm tra key
	// chỉ mở ra khi dán một chuỗi key vào, mà chuỗi key thật thì không đọc lại
	// được nếu không có khoá giải mã của bản thật, và cũng không được phép đọc.
	//
	// KHÔNG tạo key mới rồi kéo dữ liệu sang. Bản trước làm thế, và nó phải viết
	// lại cột key_id của bảng chốt tiền, tức một chỗ thứ hai ngoài internal/money
	// đụng vào bảng ấy, đúng thứ TestChiMotChoDuocGhiBangChotTien cấm. Đặt lại
	// chuỗi cho key sẵn có thì lịch sử vốn đã gắn vào key ấy, không một hàng
	// chốt nào bị đụng tới.
	testUser := flag.String("test-user", "", "trong bản sao: đặt lại chuỗi key và"+
		" mật khẩu cho user này rồi in cả hai")
	flag.Parse()
	if *dbPath == "" || strings.HasPrefix(*dbPath, "/root/cliproxyapi") {
		fmt.Fprintln(os.Stderr, "từ chối chạy: -db phải là một BẢN SAO, không phải"+
			" đường dẫn dưới /root/cliproxyapi")
		os.Exit(1)
	}
	db, err := store.Open(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	// ĐẶT LẠI CHUỖI KEY RỒI THOÁT. Đứng sau phép chặn đường dẫn ở trên, nên cờ
	// này không bao giờ chạm được vào bản thật. In ra đúng một dòng là chuỗi
	// key, để người gọi hứng vào biến mà không phải lọc.
	if *testUser != "" {
		if err := chuanBiUserThu(db, *testUser); err != nil {
			log.Fatal(err)
		}
		if errClose := db.Close(); errClose != nil {
			log.Fatal(errClose)
		}
		return
	}
	if st, errRatio := request.MeasureRatios(db); errRatio != nil {
		log.Printf("đo tỷ lệ: %v", errRatio)
	} else {
		fmt.Printf("tỷ lệ: vào %.3f, ra %.3f, %d model riêng, %d định dạng riêng\n",
			st.Global.Input, st.Global.Output, len(st.ByModel), len(st.ByFormat))
	}
	// Cùng phép di trú mà core.Boot chạy lúc khởi động: bản sao mang cấu hình
	// hoa hồng dưới tên khoá của bản trước, và trang Giới thiệu phải thấy đúng
	// thứ bản thật sẽ thấy.
	if note, errRef := api.MigrateReferralLegacy(db); errRef != nil {
		log.Printf("%v", errRef)
	} else if note != "" {
		fmt.Println(note)
	}
	if errNgữ := api.ÁpNgônNgữ(db); errNgữ != nil {
		log.Printf("%v", errNgữ)
	}
	// Đường embeddings chỉ để tab Embeddings đọc và quét: KHÔNG gắn vào cổng
	// người dùng, nên mkpdev không bao giờ phục vụ /v1/embeddings. Lượt gọi
	// thử thì có chạy, và nó gọi đúng base-url của config.yaml đang chọn; tệp
	// mẫu của uicheck trỏ mọi base-url về 127.0.0.1.
	emb := embed.New(db, nil, hostpath.Path)
	emb.Secret = mkpdevSecret
	// Đường Live cũng chỉ để trang đọc: không gắn vào cổng người dùng, không
	// có Engine, nên mkpdev không bao giờ nối tới Google.
	lv := live.New(db, nil, hostpath.Path)
	lv.Secret = mkpdevSecret
	// Đường System One cũng chỉ để trang đọc và sửa nguồn: không gắn vào cổng
	// người dùng. Nút gọi thử thì gọi đúng base_url của nguồn trong bản sao.
	so := systemone.New(db, nil, hostpath.Path)
	so.Secret = mkpdevSecret
	rr := rerank.New(db, nil, hostpath.Path)
	rr.Secret = mkpdevSecret
	// Kho combo chỉ để trang Combo đọc và sửa: mkpdev không chạy model nào.
	khoCombo, err := combo.Open(db)
	if err != nil {
		log.Fatal(err)
	}
	app := &api.App{DB: db, Secret: mkpdevSecret, StartedAt: store.Now(), Embed: emb, Live: lv, SystemOne: so, Rerank: rr,
		Combo: khoCombo, Router: combo.NewRouter(hostpath.Path)}
	// Bot giả: bản sao mang token thật, và mkpdev không gọi ra mạng. Nút
	// Telegram vẫn hiện để soi được giao diện của nó.
	if _, err := portal.StartWith(db, portal.Config{Listen: portalAddr, Secret: mkpdevSecret,
		BotTelegram: portal.BotGiả}); err != nil {
		log.Fatal(err)
	}
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/plugins/manager-key-pro") {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		raw, err := app.Dispatch(r.Method, r.URL.RequestURI(), body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var env api.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !env.OK {
			http.Error(w, env.Error.Message, http.StatusInternalServerError)
			return
		}
		var hr hostResponse
		if err := json.Unmarshal(env.Result, &hr); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for k, vs := range hr.Headers {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(hr.StatusCode)
		_, _ = w.Write(mãNhưCPA(hr.Body))
	})
	fmt.Printf("mkpdev: quản trị %s, cổng người dùng %s\n", adminAddr, portalAddr)
	log.Fatal(http.ListenAndServe(adminAddr, nil))
}
