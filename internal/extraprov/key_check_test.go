package extraprov

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
)

// TestKhoaCloudflareLaAccountIDBiTuChoi: 2026-12-08 một khoá Cloudflare giữ
// chính Account ID ở ô API key qua nhiều lần lưu, vì ô để trống là giữ khoá
// cũ và lần lưu nào cũng "thành công". Giờ lưu bị từ chối, nói đúng khoá nào,
// cả khi khoá ấy là khoá cũ được giữ lại.
func TestKhoaCloudflareLaAccountIDBiTuChoi(t *testing.T) {
	db, sec := openTestDB(t)
	opts := SaveOptions{RequireBaseURL: true, DefaultDialect: "openai", AllowedDialects: []string{"openai"}}
	models := []catalog.ConfigModel{{Name: "@cf/baai/bge-m3"}}
	tpl := CloudflareAccountTemplate + "/v1"

	_, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf", BaseURL: tpl, Models: models,
		Keys: []KeyInput{{APIKey: "tok-a", BaseURL: cfRoot(acctA)}, {APIKey: strings.ToUpper(acctB), BaseURL: cfRoot(acctB)}}}, opts)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "khoá thứ 2: ô API key đang là Account ID") {
		t.Fatalf("khoá mới là Account ID phải bị từ chối, nhận %v", err)
	}
	// Nguồn để địa chỉ chung (không theo khoá) cũng vậy.
	_, err = SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf1", BaseURL: cfRoot(acctA) + "/v1", Models: models,
		Keys: []KeyInput{{APIKey: acctA}}}, opts)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "khoá thứ 1: ô API key đang là Account ID") {
		t.Fatalf("khoá là Account ID của địa chỉ chung phải bị từ chối, nhận %v", err)
	}
	// Account ID của tài khoản KHÁC thì không phải lỗi này (nhà cung cấp sẽ nói).
	if _, err = SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf2", BaseURL: tpl, Models: models,
		Keys: []KeyInput{{APIKey: acctB, BaseURL: cfRoot(acctA)}}}, opts); err != nil {
		t.Fatalf("chỉ chặn khoá trùng Account ID của chính nó, nhận %v", err)
	}

	src, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf", BaseURL: tpl, Models: models,
		Keys: []KeyInput{{APIKey: "tok-a", BaseURL: cfRoot(acctA)}, {APIKey: "tok-b", BaseURL: cfRoot(acctB)}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	// Dựng lại đúng trạng thái 08/12: khoá 2 trong kho là Account ID của nó.
	c, n, _ := crypto.EncryptKey(acctB, sec)
	if _, err := db.SQL().Exec(`UPDATE extra_source_keys SET key_cipher = ?, key_nonce = ? WHERE id = ?`, c, n, src.Keys[1].ID); err != nil {
		t.Fatal(err)
	}
	giu := func(tat bool) error {
		_, err := SaveSource(db, sec, KindEmbed, SourceInput{ID: src.ID, Name: "cf", BaseURL: tpl, Models: models,
			Keys: []KeyInput{{ID: src.Keys[0].ID, BaseURL: cfRoot(acctA)}, {ID: src.Keys[1].ID, BaseURL: cfRoot(acctB), Disabled: tat}}}, opts)
		return err
	}
	if err := giu(false); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "khoá thứ 2 đang lưu Account ID") {
		t.Fatalf("lưu lại mà giữ khoá cũ là Account ID phải bị từ chối, nhận %v", err)
	}
	// Tắt khoá ấy thì lưu được: không gọi nó nữa.
	if err := giu(true); err != nil {
		t.Fatalf("khoá đang tắt không chặn việc lưu, nhận %v", err)
	}
}

// TestKiemTungKhoaRieng: sau khi lưu, trang hỏi nhà cung cấp bằng từng khoá
// riêng đang bật, mỗi khoá ở đúng tài khoản của nó.
func TestKiemTungKhoaRieng(t *testing.T) {
	db, sec := openTestDB(t)
	opts := SaveOptions{RequireBaseURL: true, DefaultDialect: "openai", AllowedDialects: []string{"openai"}}

	// Cloudflare: token đúng chỉ được nhận ở tài khoản của nó; sai thì 400
	// "Authentication error" (khuôn lỗi {errors:[{message}]}).
	var hoi []string
	var mu sync.Mutex
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hoi = append(hoi, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/ai/models/search") || r.Header.Get("Authorization") != "Bearer tok-a" ||
			!strings.Contains(r.URL.Path, acctA) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []map[string]any{
			{"name": "@cf/baai/bge-m3", "task": map[string]string{"name": "Text Embeddings"}}}})
	}))
	defer cf.Close()
	u, _ := url.Parse(cf.URL)
	cli := func(string) *http.Client { return &http.Client{Transport: toServer{u}} }

	tpl := CloudflareAccountTemplate + "/v1"
	src, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "cf", BaseURL: tpl, Models: []catalog.ConfigModel{{Name: "@cf/baai/bge-m3"}},
		Keys: []KeyInput{
			{APIKey: "tok-a", BaseURL: cfRoot(acctA), Label: "a"},
			{APIKey: "tok-tat", BaseURL: cfRoot(acctA), Disabled: true},
			{APIKey: "tok-sai", BaseURL: cfRoot(acctB), Label: "b"},
		}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	res, err := CheckOwnKeys(context.Background(), db, sec, catalog.HostCredentials{}, cli, KindEmbed, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Keys) != 2 || res.Keys[0].Seq != 1 || res.Keys[0].State != KeyOK ||
		res.Keys[1].Seq != 3 || res.Keys[1].State != KeyRefused || !strings.Contains(res.Keys[1].Detail, "Authentication error") {
		t.Fatalf("khoá 1 được nhận, khoá 3 bị từ chối, khoá tắt không hỏi: %+v (đã hỏi %v)", res.Keys, hoi)
	}
	for _, h := range hoi {
		if strings.Contains(h, "tok-tat") || (strings.Contains(h, "tok-sai") && !strings.Contains(h, acctB)) {
			t.Fatalf("khoá tắt không được hỏi, khoá b phải hỏi tài khoản của nó: %v", hoi)
		}
	}
	if _, err := CheckOwnKeys(context.Background(), db, sec, catalog.HostCredentials{}, cli, KindRerank, src.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hỏi sai loại API phải bị từ chối, nhận %v", err)
	}

	// Nhà dạng OpenAI: 401 là bị từ chối, 500 là không hỏi được, 200 không
	// có model của loại này vẫn là khoá được nhận, 404 (không có đường liệt kê,
	// như Voyage) là không kiểm được.
	oa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer tot":
			_, _ = w.Write([]byte(`{"data":[{"id":"text-embedding-x"}]}`))
		case "Bearer rong":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "Bearer sap":
			w.WriteHeader(http.StatusInternalServerError)
		case "Bearer khong":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key"}}`))
		}
	}))
	defer oa.Close()
	src2, err := SaveSource(db, sec, KindEmbed, SourceInput{Name: "oa", BaseURL: oa.URL + "/v1", Models: []catalog.ConfigModel{{Name: "m"}},
		Keys: []KeyInput{{APIKey: "tot"}, {APIKey: "sai"}, {APIKey: "sap"}, {APIKey: "rong"}, {APIKey: "khong"}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	res, err = CheckOwnKeys(context.Background(), db, sec, catalog.HostCredentials{}, nil, KindEmbed, src2.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, k := range res.Keys {
		got = append(got, k.State)
	}
	if strings.Join(got, ",") != "ok,refused,error,ok,skipped" {
		t.Fatalf("trạng thái theo thứ tự khoá: nhận %v (%+v)", got, res.Keys)
	}
}
