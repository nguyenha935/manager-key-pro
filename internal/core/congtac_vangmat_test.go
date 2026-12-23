package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
)

// hàngTrang là một hàng model trên trang quản trị, chung cho ba API.
type hàngTrang struct {
	id, model, trạngThái string
	bật                  bool
	khoá                 []extraprov.TargetMemberView
}

// đườngCôngTắc là một API bổ sung chạy trên config.yaml thật: quét, gạt công tắc, đọc trang
// quản trị và hỏi xem có phục vụ khách không.
type đườngCôngTắc struct {
	model string
	// panel: khối theo từng khoá (gemini-api-key), tắt bằng cách loại trừ mọi model. Không thì
	// là khối openai-compatibility, tắt bằng disabled cho cả khối.
	panel  bool
	quét   func() error
	gạt    func(id, model string, bật bool) error
	trang  func() ([]hàngTrang, error)
	phụcVụ func() bool
}

type giànCôngTắc struct {
	t    *testing.T
	path string
	base string
	đườngCôngTắc
}

// cácĐườngCôngTắc chạy f trên từng API, mỗi API một cơ sở dữ liệu riêng.
func cácĐườngCôngTắc(t *testing.T, f func(t *testing.T, g *giànCôngTắc)) {
	google := &nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		switch {
		case strings.Contains(c.Path, "batchEmbedContents"):
			return 200, googleTrảVector(c)
		case strings.HasSuffix(c.Path, "/embeddings"):
			return 200, openaiTrảVector(c, true)
		case strings.HasSuffix(c.Path, "/rerank"):
			return 200, `{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":3}}`
		}
		return 404, `{}`
	}}
	gọi := func(h *harness, svc http.Handler, nơi, thân string) bool {
		req := httptest.NewRequest(http.MethodPost, nơi, strings.NewReader(thân))
		req.Header.Set("Authorization", "Bearer "+h.plaintext)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		_, _ = io.Copy(io.Discard, rec.Body)
		return rec.Code == http.StatusOK
	}
	choEmbed := func(h *harness, path, model string, panel bool) đườngCôngTắc {
		svc := embed.New(h.db, h.engine, func() string { return path })
		return đườngCôngTắc{model: model, panel: panel,
			quét: func() error { _, err := svc.Scan(); return err },
			gạt:  svc.SetEnabled,
			trang: func() (out []hàngTrang, err error) {
				ov, err := svc.Overview()
				for _, v := range ov.Targets {
					out = append(out, hàngTrang{v.CredentialID, v.Model, v.State, v.Enabled, v.Members})
				}
				return out, err
			},
			phụcVụ: func() bool { return gọi(h, svc, "/v1/embeddings", `{"model":"`+model+`","input":"a"}`) },
		}
	}
	for tên, dựng := range map[string]func(h *harness, path string) đườngCôngTắc{
		"embeddings": func(h *harness, path string) đườngCôngTắc { return choEmbed(h, path, "bge-m3", false) },
		"embeddings từng khoá": func(h *harness, path string) đườngCôngTắc {
			return choEmbed(h, path, "gemini-embedding-2", true)
		},
		"rerank": func(h *harness, path string) đườngCôngTắc {
			svc := rerank.New(h.db, h.engine, func() string { return path })
			return đườngCôngTắc{model: "rerank-v3.5",
				quét: func() error { _, err := svc.Scan(); return err },
				gạt:  svc.SetEnabled,
				trang: func() (out []hàngTrang, err error) {
					ov, err := svc.Overview()
					for _, v := range ov.Targets {
						out = append(out, hàngTrang{v.CredentialID, v.Model, v.State, v.Enabled, v.Members})
					}
					return out, err
				},
				phụcVụ: func() bool {
					return gọi(h, svc, "/v1/rerank", `{"model":"rerank-v3.5","query":"q","documents":["a"]}`)
				},
			}
		},
		"live": func(h *harness, path string) đườngCôngTắc {
			svc := live.New(h.db, h.engine, func() string { return path })
			return đườngCôngTắc{model: "gemini-3.8-live", panel: true,
				quét: func() error { _, err := svc.Scan(); return err },
				gạt:  svc.SetEnabled,
				trang: func() (out []hàngTrang, err error) {
					ov, err := svc.Overview()
					for _, v := range ov.Targets {
						out = append(out, hàngTrang{v.CredentialID, v.Model, v.State, v.Enabled, v.Members})
					}
					return out, err
				},
				phụcVụ: func() bool { có, biết := svc.Serves("gemini-3.8-live"); return có && biết },
			}
		},
	} {
		t.Run(tên, func(t *testing.T) {
			h := newHarness(t)
			h.attachCredit(1_000_000_000)
			srv := httptest.NewServer(google)
			t.Cleanup(srv.Close)
			path := filepath.Join(t.TempDir(), "config.yaml")
			f(t, &giànCôngTắc{t: t, path: path, base: srv.URL, đườngCôngTắc: dựng(h, path)})
		})
	}
}

// khai viết config.yaml: mỗi chữ một khoá, chữ hoa là khoá người vận hành đã tắt ở CPA.
// Chuỗi rỗng là gỡ hẳn khối.
func (g *giànCôngTắc) khai(khoá string) {
	g.t.Helper()
	var b strings.Builder
	b.WriteString("port: 8317\n")
	switch {
	case khoá == "":
	case g.panel:
		b.WriteString("gemini-api-key:\n")
		for _, k := range khoá {
			fmt.Fprintf(&b, "  - api-key: khoa-%s\n    base-url: %s\n    models:\n      - name: %s\n", strings.ToLower(string(k)), g.base, g.model)
			if k < 'a' {
				b.WriteString("    excluded-models: [\"*\"]\n")
			}
		}
	default:
		// Khối này không tắt được từng khoá, nên khoá đã tắt là khoá bị gỡ khỏi khối.
		cònKhoá := strings.Map(func(k rune) rune {
			if k < 'a' {
				return -1
			}
			return k
		}, khoá)
		tắtCả := cònKhoá == ""
		if tắtCả {
			cònKhoá = strings.ToLower(khoá)
		}
		fmt.Fprintf(&b, "openai-compatibility:\n  - name: thu\n    disabled: %v\n    base-url: %s/v1\n    models:\n      - name: %s\n    api-key-entries:\n", tắtCả, g.base, g.model)
		for _, k := range cònKhoá {
			fmt.Fprintf(&b, "      - api-key: khoa-%c\n", k)
		}
	}
	if err := writeFile(g.path, b.String()); err != nil {
		g.t.Fatal(err)
	}
}

// chạy quét rồi trả các khoá đang bật trên trang, viết liền nhau. Trang phải vẽ đúng những
// khoá đang khai, không hơn.
func (g *giànCôngTắc) chạy() string {
	g.t.Helper()
	if err := g.quét(); err != nil {
		g.t.Fatal(err)
	}
	host, err := catalog.ReadHostCredentials(g.path)
	if err != nil {
		g.t.Fatal(err)
	}
	khoáCủa, đangKhai := map[string]string{}, 0
	for _, c := range host.Credentials {
		khoáCủa[c.ID] = strings.TrimPrefix(c.APIKey, "khoa-")
		if !c.Disabled && len(c.Excluded) == 0 {
			đangKhai++
		}
	}
	hàng, err := g.trang()
	if err != nil {
		g.t.Fatal(err)
	}
	var bật []string
	vẽ := 0
	for _, r := range hàng {
		vẽ += len(r.khoá)
		if len(r.khoá) == 0 {
			g.t.Errorf("trang còn hàng của đơn vị vắng mặt: %+v", r)
		}
		for _, m := range r.khoá {
			if r.bật && m.Enabled {
				bật = append(bật, khoáCủa[m.CredentialID])
			}
		}
	}
	if vẽ != đangKhai {
		g.t.Errorf("trang vẽ %d khoá, config đang khai %d", vẽ, đangKhai)
	}
	slices.Sort(bật)
	return strings.Join(bật, "")
}

// côngTắc gạt một khoá ("a") hay cả hàng đầu trên trang ("*").
func (g *giànCôngTắc) côngTắc(ai string, bật bool) {
	g.t.Helper()
	id := ""
	if ai == "*" {
		hàng, err := g.trang()
		if err != nil || len(hàng) == 0 {
			g.t.Fatalf("trang không có hàng nào để gạt: %v", err)
		}
		id = hàng[0].id
	} else {
		host, err := catalog.ReadHostCredentials(g.path)
		if err != nil {
			g.t.Fatal(err)
		}
		for _, c := range host.Credentials {
			if c.APIKey == "khoa-"+ai {
				id = c.ID
			}
		}
	}
	if err := g.gạt(id, g.model, bật); err != nil {
		g.t.Fatal(err)
	}
}

// TestCongTacQuaLucNhaCungCapTat: tắt nhà cung cấp ở CPA rồi bật lại, tắt cả khối hay lần
// lượt từng khoá, thì model hay khoá người vận hành đã tắt trong MKP vẫn tắt, ở cả ba API.
func TestCongTacQuaLucNhaCungCapTat(t *testing.T) {
	type bước struct{ khai, gạt, muốn string }
	kịchBản := map[string][]bước{
		"khoá đơn":                        {{"a", "-a", ""}, {"A", "", ""}, {"A", "", ""}, {"a", "", ""}},
		"khoá đơn, gỡ hẳn khối":           {{"a", "-a", ""}, {"", "", ""}, {"a", "", ""}},
		"cả cụm":                          {{"ab", "-*", ""}, {"AB", "", ""}, {"AB", "", ""}, {"ab", "", ""}, {"ab", "+*", "ab"}},
		"một khoá trong cụm":              {{"ab", "-a", "b"}, {"AB", "", ""}, {"AB", "", ""}, {"ab", "", "b"}},
		"chỉ khoá đã tắt đi rồi về":       {{"ab", "-a", "b"}, {"Ab", "", "b"}, {"Ab", "", "b"}, {"ab", "", "b"}},
		"cụm ba khoá, khoá đã tắt đi về":  {{"abc", "-a", "bc"}, {"Abc", "", "bc"}, {"abc", "", "bc"}},
		"tắt và bật từng khoá một":        {{"ab", "-a", "b"}, {"Ab", "", "b"}, {"AB", "", ""}, {"aB", "", ""}, {"ab", "", "b"}},
		"cụm tắt hẳn, từng khoá một":      {{"ab", "-*", ""}, {"Ab", "", ""}, {"AB", "", ""}, {"aB", "", ""}, {"ab", "", ""}, {"ab", "+*", "ab"}},
		"đơn thành cụm rồi về lại":        {{"a", "-a", ""}, {"ab", "", ""}, {"ab", "+*", "ab"}, {"a", "", "a"}},
		"thêm khoá khi khoá đã tắt vắng":  {{"a", "-a", ""}, {"A", "", ""}, {"Ab", "", "b"}, {"ab", "", "b"}},
		"thêm khoá cùng lúc tắt khoá kia": {{"abc", "-a", "bc"}, {"Abcd", "", "bcd"}, {"abcd", "", "bcd"}},
		"bật lại thì không tắt nữa":       {{"ab", "-a", "b"}, {"AB", "", ""}, {"ab", "+a", "ab"}, {"AB", "", ""}, {"ab", "", "ab"}},
	}
	for tên, các := range kịchBản {
		t.Run(tên, func(t *testing.T) {
			cácĐườngCôngTắc(t, func(t *testing.T, g *giànCôngTắc) {
				for i, b := range các {
					g.khai(b.khai)
					g.chạy()
					if b.gạt != "" {
						g.côngTắc(b.gạt[1:], b.gạt[0] == '+')
					}
					if chạy := g.chạy(); chạy != b.muốn {
						t.Errorf("bước %d (khai %q, gạt %q): khoá chạy %q, muốn %q", i+1, b.khai, b.gạt, chạy, b.muốn)
					}
				}
			})
		})
	}
}

// TestCongTacCoHieuLucTruocKhiQuet: nhà cung cấp vừa bật lại, lượt quét chưa tới. Khách gọi
// ngay lúc ấy cũng không được tới khoá đã tắt.
func TestCongTacCoHieuLucTruocKhiQuet(t *testing.T) {
	for tên, khoá := range map[string]string{"khoá đơn": "a", "cụm": "ab"} {
		t.Run(tên, func(t *testing.T) {
			cácĐườngCôngTắc(t, func(t *testing.T, g *giànCôngTắc) {
				g.khai(khoá)
				g.chạy()
				if !g.phụcVụ() {
					t.Fatal("tiền đề sai: đang bật mà không phục vụ")
				}
				g.côngTắc("*", false)
				g.khai(strings.ToUpper(khoá))
				g.chạy()
				g.khai(khoá)
				if g.phụcVụ() {
					t.Error("vừa về, chưa quét mà đã phục vụ model đã tắt")
				}
				if chạy := g.chạy(); chạy != "" || g.phụcVụ() {
					t.Errorf("về và đã quét: chạy %q", chạy)
				}
			})
		})
	}
}

// TestHangVangMatKhongChanLanGoiThu: hàng vắng mặt nhiều hơn số lần gọi thử của một lượt
// quét thì model đang có vẫn được gọi thử ngay ở lượt ấy. Live không gọi thử nền.
func TestHangVangMatKhongChanLanGoiThu(t *testing.T) {
	h := newHarness(t)
	srv := httptest.NewServer(&nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		if strings.HasSuffix(c.Path, "/rerank") {
			return 200, `{"results":[{"index":0,"relevance_score":0.9}]}`
		}
		return 200, openaiTrảVector(c, true)
	}})
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "config.yaml")
	khai := func(tắt bool) {
		var b strings.Builder
		fmt.Fprintf(&b, "openai-compatibility:\n  - name: dong\n    disabled: %v\n    base-url: %s/v1\n    api-key-entries:\n      - api-key: k1\n      - api-key: k2\n    models:\n", tắt, srv.URL)
		for i := range 60 {
			fmt.Fprintf(&b, "      - name: embedding-%d\n      - name: rerank-%d\n", i, i)
		}
		if tắt {
			fmt.Fprintf(&b, "  - name: con\n    base-url: %s/v1\n    api-key-entries:\n      - api-key: k3\n    models:\n      - name: embedding-con\n      - name: rerank-con\n", srv.URL)
		}
		if err := writeFile(path, b.String()); err != nil {
			t.Fatal(err)
		}
	}
	cấuHình := func() string { return path }
	e, r := embed.New(h.db, h.engine, cấuHình), rerank.New(h.db, h.engine, cấuHình)
	khai(false)
	if _, err := e.Scan(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Scan(); err != nil {
		t.Fatal(err)
	}
	host, err := catalog.ReadHostCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 60 {
		for đường, tắt := range map[string]func(string, string, bool) error{"embedding": e.SetEnabled, "rerank": r.SetEnabled} {
			if err := tắt(host.Credentials[0].ID, fmt.Sprintf("%s-%d", đường, i), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	khai(true)
	e.SyncNow(context.Background())
	r.SyncNow(context.Background())
	for _, model := range []string{"embedding-con", "rerank-con"} {
		var st string
		if err := h.db.SQL().QueryRow(`SELECT state FROM extra_targets WHERE model = ?`, model).Scan(&st); err != nil || st != embed.StateOK {
			t.Errorf("%s: trạng thái %q (%v) sau lượt quét, muốn đã gọi thử xong", model, st, err)
		}
	}
	var vắng int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_targets WHERE seen_at = 0`).Scan(&vắng); err != nil || vắng != 120 {
		t.Fatalf("tiền đề sai: %d hàng vắng mặt (%v), muốn 120", vắng, err)
	}
}
