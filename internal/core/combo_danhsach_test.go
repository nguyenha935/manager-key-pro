package core

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/combo"
)

// TestLuatDanhSachCombo: ở mọi dạng danh sách model, khách thấy combo đúng khi key gọi được nó: tên
// combo nằm trong danh sách cho phép của key, và ít nhất một model của nó còn nguồn key được dùng.
// Combo đã tắt thì biến mất dù CPA còn kể tên.
func TestLuatDanhSachCombo(t *testing.T) {
	const thật, combo1, đãTắt, bịChặn = "model-a", "combo-thay", "combo-tat", "combo-chan"
	dạng := map[string]struct{ format, đầu, giữa, cuối string }{
		"openai": {"openai", `{"object":"list","data":[`, `{"id":"%"}`, `]}`},
		"claude": {"claude", `{"data":[`, `{"type":"model","id":"%"}`, `],"has_more":false,"first_id":"x","last_id":"y"}`},
		"gemini": {"gemini", `{"models":[`, `{"name":"models/%"}`, `]}`},
		"codex":  {"openai", `{"models":[`, `{"slug":"%","display_name":"x"}`, `]}`},
	}
	for tên, d := range dạng {
		t.Run(tên, func(t *testing.T) {
			a := dựngApp(t, []string{thật, combo1, đãTắt, bịChặn, "model-b"})
			if err := a.mởCombo(func() string { return "" }); err != nil {
				t.Fatal(err)
			}
			a.nay = đờiMới()
			t.Cleanup(func() { a.nay.đóng(closeWait) })
			lưu := func(alias, model string, bật bool) {
				if _, err := a.Combo.Save(combo.Combo{Alias: alias, Strategy: combo.Priority, CooldownSeconds: 60, Enabled: bật,
					Targets: []combo.Target{{Model: model}}}); err != nil {
					t.Fatal(err)
				}
			}
			lưu(combo1, thật, true)
			lưu(đãTắt, thật, false)
			lưu(bịChặn, "model-b", true)
			lưu("combo-ngoai-danh-sach", thật, true)
			now := time.Now().UnixMilli()
			for _, q := range []string{
				`UPDATE keys SET allowed_providers = '["nha-a"]'`,
				`INSERT INTO upstream_accounts (id, provider, status, first_seen, last_seen) VALUES ('nha-a:1','nha-a','active',1,1), ('nha-b:1','nha-b','active',1,1)`,
			} {
				if _, err := a.DB.SQL().Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := a.DB.SQL().Exec(`INSERT INTO model_sources (model, auth_id, provider, last_seen) VALUES
				('model-a','nha-a:1','nha-a',?1), ('model-b','nha-b:1','nha-b',?1)`, now); err != nil {
				t.Fatal(err)
			}
			if _, err := a.DB.SQL().Exec(`INSERT INTO host_models (model, owned_by, seen_at) VALUES
				('model-a','x',?1), ('model-b','x',?1), ('combo-tat','manager-key-pro',?1), ('combo-chan','manager-key-pro',?1)`, now); err != nil {
				t.Fatal(err)
			}
			danhSách := func(kể ...string) []string {
				body := d.đầu
				for i, m := range kể {
					if i > 0 {
						body += ","
					}
					for _, c := range d.giữa {
						if c == '%' {
							body += m
						} else {
							body += string(c)
						}
					}
				}
				raw := thân(t, "", bearer(), body+d.cuối)
				var payload map[string]any
				if err := json.Unmarshal(raw, &payload); err != nil {
					t.Fatal(err)
				}
				payload["SourceFormat"] = d.format
				ra, đãXử := a.lọcDanhSáchModel(mustJSON(t, payload))
				if !đãXử {
					return kể
				}
				var gốc map[string]json.RawMessage
				if err := json.Unmarshal([]byte(đọcThân(t, ra)), &gốc); err != nil {
					t.Fatal(err)
				}
				var tên []string
				for _, khoá := range khoáMảngModel {
					var mục []json.RawMessage
					_ = json.Unmarshal(gốc[khoá], &mục)
					for _, m := range mục {
						tên = append(tên, matchName(tênModel(m)))
					}
				}
				slices.Sort(tên)
				return tên
			}
			// CPA kể đủ: combo gọi được thì còn, combo đã tắt và combo không còn nguồn thì mất.
			if got := danhSách(thật, combo1, đãTắt, bịChặn); !slices.Equal(got, []string{combo1, thật}) {
				t.Fatalf("CPA kể đủ mà khách thấy %v", got)
			}
			// CPA chưa kể combo vừa tạo: danh sách chuẩn OpenAI có nó ngay.
			muốn := []string{thật}
			if tên == "openai" {
				muốn = []string{combo1, thật}
			}
			if got := danhSách(thật); !slices.Equal(got, muốn) {
				t.Fatalf("CPA chưa kể combo mới mà khách thấy %v", got)
			}
		})
	}
}
