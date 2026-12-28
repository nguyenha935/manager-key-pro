package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
	"github.com/nguyenha935/manager-key-pro/internal/plugin"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// Combo do chính plugin chạy: mỗi phép kiểm đi trọn đường thật của một lượt gọi — cổng nhận,
// model.route, executor, lượt gọi đích có chọn credential và bản ghi mức dùng, rồi các hook của
// lượt gọi ngoài — với CPA giả đứng ở đúng chỗ CPA thật gọi vào plugin.

// đíchThử là cách một model trả lời. Mã 0 là phục vụ được.
type đíchThử struct {
	cred, provider string
	mã             int
	// rỗng là luồng CPA báo thành công mà không có dữ liệu; đứt là hỏng sau khi đã trả chữ;
	// ngắt là khách bỏ sau khi đã nhận chữ; bỏ là khách bỏ khi đích chưa trả gì.
	rỗng, đứt, ngắt, bỏ bool
}

type cpaThử struct {
	*harness
	id     string
	đích   map[string]đíchThử
	bảnGhi string // "trước" lúc chốt, "sau" lúc chốt, hay "không" có
	// ghim là CPA bật session-affinity: plugin để nó tự chọn credential. vàoRồi chạy ngay sau khi
	// cổng nhận cho request đi.
	ghim   bool
	vàoRồi func()

	mu      sync.Mutex
	khung   []string
	muộn    []map[string]any
	khách   bool
	đóng    chan string
	sốKhung int
	gọi     []string
}

func (c *cpaThử) lỗi(mã int, chữ string) error {
	return &plugin.HostError{Method: "host.model", Code: "host_call_failed", Message: chữ, HTTPStatus: mã}
}

// mứcDùng gửi bản ghi của một lượt gọi đích, ngay hoặc sau khi lượt ngoài đã chốt.
func (c *cpaThử) mứcDùng(model string, hỏng bool, vào, ra int64) {
	d := c.đích[model]
	rec := map[string]any{
		"Provider": d.provider, "Model": "gửi/" + model, "Alias": model, "APIKey": c.keyID, "AuthID": d.cred,
		"ExecutorType": "E", "TraceID": "trace-" + c.id, "Failed": hỏng, "Latency": int64(5_000_000),
		"RequestedAt": time.Now().Add(time.Duration(mốcGọi.Add(1)) * time.Millisecond).UTC().Format(time.RFC3339Nano),
		"Detail":      map[string]any{"InputTokens": vào, "OutputTokens": ra, "TotalTokens": vào + ra},
	}
	if hỏng {
		rec["Failure"] = map[string]any{"StatusCode": max(d.mã, 500), "Body": "hỏng"}
	}
	switch c.bảnGhi {
	case "trước":
		c.gửiBảnGhi(rec)
	case "sau":
		c.muộn = append(c.muộn, rec)
	}
}

func (c *cpaThử) gửiBảnGhi(rec map[string]any) {
	if _, err := c.engine.Usage(mustJSON(c.t, rec)); err != nil {
		c.t.Errorf("bản ghi mức dùng: %v", err)
	}
}

// chạyĐích là một lượt host.model.execute*: chọn credential bằng ĐÚNG cổng chọn của plugin, rồi gọi.
func (c *cpaThử) chạyĐích(raw []byte) (đíchThử, string, error) {
	var call struct {
		combo.Call
		HostCallbackID string `json:"host_callback_id"`
	}
	if err := json.Unmarshal(raw, &call); err != nil {
		c.t.Errorf("thân gọi đích: %v", err)
	}
	c.gọi = append(c.gọi, call.Model)
	if call.HostCallbackID != "cb-"+c.id {
		c.t.Errorf("lượt gọi đích thiếu host_callback_id: %q", call.HostCallbackID)
	}
	if strings.Contains(string(raw), "forced_provider") || strings.Contains(string(raw), "auth_id") {
		c.t.Errorf("lượt gọi đích khoá nguồn: %s", raw)
	}
	d, có := c.đích[call.Model]
	if !có {
		return d, call.Model, c.lỗi(400, `{"error":{"code":"model_not_found","message":"unknown provider for model `+call.Model+`"}}`)
	}
	chọn := func(ứngViên ...map[string]any) (string, bool, error) {
		resp, từChối, err := c.app.Pick(mustJSON(c.t, map[string]any{
			"Provider": d.provider, "Model": call.Model, "Candidates": ứngViên,
			"Options": map[string]any{"Headers": call.Headers},
		}))
		if err != nil {
			c.t.Errorf("chọn credential: %v", err)
		}
		if từChối != nil {
			return "", false, c.lỗi(từChối.HTTPStatus, từChối.Message)
		}
		return resp.AuthID, resp.Handled, nil
	}
	thừa := map[string]any{"ID": d.cred + "-thua", "Provider": d.provider, "Priority": -1}
	cred, tựChọn, từChối := chọn(map[string]any{"ID": d.cred, "Provider": d.provider}, thừa)
	if từChối != nil {
		// CPA hỏi lại một lần nữa trước khi chịu thua.
		_, _, _ = chọn(thừa)
		return d, call.Model, từChối
	}
	if tựChọn && cred != d.cred || !tựChọn && !c.ghim {
		c.t.Errorf("plugin phải tự chọn %s cho đích của combo, nhận %q", d.cred, cred)
	}
	if d.mã != 0 {
		c.mứcDùng(call.Model, true, 0, 0)
		// CPA thử lại bằng credential còn lại; bị từ chối thì nó vẫn trả lỗi của lần đầu.
		_, _, _ = chọn(thừa)
		return d, call.Model, c.lỗi(d.mã, fmt.Sprintf("đích trả %d", d.mã))
	}
	if d.bỏ {
		c.mứcDùng(call.Model, true, 0, 0)
		c.mu.Lock()
		c.khách = true
		c.mu.Unlock()
		return d, call.Model, c.lỗi(499, "context canceled")
	}
	return d, call.Model, nil
}

func thânJSON(model string) string {
	return `{"type":"message","model":"` + model + `","content":[{"type":"text","text":"chào bạn"}],"usage":{"input_tokens":1000,"output_tokens":200}}`
}

func (c *cpaThử) hostCall(method string, request any) ([]byte, error) {
	raw := mustJSON(c.t, request)
	switch method {
	case "host.context.done":
		c.mu.Lock()
		defer c.mu.Unlock()
		return mustJSON(c.t, map[string]any{"done": c.khách}), nil
	case "host.model.execute":
		_, model, err := c.chạyĐích(raw)
		if err != nil {
			return nil, err
		}
		c.mứcDùng(model, false, 1000, 200)
		return mustJSON(c.t, combo.Reply{StatusCode: 200, Body: []byte(thânJSON(model))}), nil
	case "host.model.execute_stream":
		d, model, err := c.chạyĐích(raw)
		if err != nil {
			return nil, err
		}
		c.khung = nil
		switch {
		case d.rỗng:
			c.mứcDùng(model, false, 1000, 0)
		case d.đứt || d.ngắt:
			c.khung = []string{frameStart(1000, 0), frameText("chào bạn"), frameText("nhé"), "ĐỨT"}
		default:
			c.khung = []string{frameStart(1000, 0), frameText("chào bạn"), frameCuốiDịch, frameStop}
		}
		return mustJSON(c.t, combo.Stream{StatusCode: 200, StreamID: model}), nil
	case "host.model.stream_read":
		var in map[string]string
		_ = json.Unmarshal(raw, &in)
		model := in["stream_id"]
		if len(c.khung) == 0 {
			if c.sốKhung > 0 {
				c.mứcDùng(model, false, 1000, 200)
			}
			return mustJSON(c.t, combo.Chunk{Done: true}), nil
		}
		k := c.khung[0]
		c.khung = c.khung[1:]
		if k == "ĐỨT" {
			c.mứcDùng(model, true, 1000, 50)
			if c.đích[model].ngắt {
				c.mu.Lock()
				c.khách = true
				c.mu.Unlock()
				return mustJSON(c.t, combo.Chunk{Done: true}), nil
			}
			return mustJSON(c.t, combo.Chunk{Error: "status 502: đứt", Done: true}), nil
		}
		return mustJSON(c.t, combo.Chunk{Payload: []byte(k)}), nil
	case "host.stream.emit":
		var in struct{ Payload []byte }
		_ = json.Unmarshal(raw, &in)
		c.chunk(c.id, c.sốKhung, string(in.Payload))
		c.sốKhung++
		return []byte(`{}`), nil
	case "host.stream.close":
		var in map[string]string
		_ = json.Unmarshal(raw, &in)
		c.đóng <- in["error"]
		return []byte(`{}`), nil
	case "host.model.stream_close":
		return []byte(`{}`), nil
	}
	c.t.Errorf("plugin gọi %s, thứ CPA giả không có", method)
	return nil, fmt.Errorf("không có %s", method)
}

type vỏ struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  struct {
		Code       string `json:"code"`
		Message    string `json:"message"`
		HTTPStatus int    `json:"http_status"`
	} `json:"error"`
}

func mởVỏ(t *testing.T, raw []byte, err error) (v vỏ) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("vỏ %s: %v", raw, err)
	}
	return v
}

// chạy đưa một lượt gọi qua đủ các hook như CPA thật, và trả vỏ của executor.
func (c *cpaThử) chạy(tên string, stream bool) vỏ {
	c.t.Helper()
	c.app.HostCall = c.hostCall
	c.đóng = make(chan string, 1)
	h := &Handlers{App: c.app}
	route := mởVỏ(c.t, must(h.ModelRoute(mustJSON(c.t, map[string]any{"RequestedModel": tên, "Body": []byte("{}")}))), nil)
	if !strings.Contains(string(route.Result), `"Handled":true`) {
		c.t.Fatalf("model.route không nhận %s: %s", tên, route.Result)
	}
	headers := map[string][]string{"X-Api-Key": {c.plaintext}}
	raw, err := c.engine.Admit(mustJSON(c.t, map[string]any{
		"RequestID": c.id, "TraceID": "trace-" + c.id, "SourceFormat": "claude", "Model": tên, "RequestedModel": tên,
		"Stream": stream, "Headers": headers, "Body": []byte(`{"messages":[]}`),
		"Metadata": map[string]any{"request_path": "/v1/messages"},
	}))
	if err != nil || đãChặn(raw) {
		c.t.Fatalf("cổng nhận chặn combo: %s %v", raw, err)
	}
	var vé struct{ Headers map[string][]string }
	if err := json.Unmarshal(raw, &vé); err != nil || len(vé.Headers) == 0 {
		c.t.Fatalf("cổng nhận không gửi vé: %s", raw)
	}
	for k, v := range vé.Headers {
		headers[k] = v
	}
	c.picked(c.id, "")
	if c.vàoRồi != nil {
		c.vàoRồi()
	}
	thân := mustJSON(c.t, map[string]any{
		"Model": tên, "SourceFormat": "claude", "Format": "claude", "Stream": stream, "Headers": headers,
		"OriginalRequest": []byte(`{"model":"` + tên + `","messages":[]}`),
		"Metadata":        map[string]any{"request_id": c.id, "requested_model": tên},
		"stream_id":       "ra-" + c.id, "host_callback_id": "cb-" + c.id,
	})
	var v vỏ
	if stream {
		v = mởVỏ(c.t, must(h.ExecutorExecuteStream(thân)), nil)
		select {
		case chữ := <-c.đóng:
			switch {
			case !v.OK:
			case c.khách:
				c.complete(c.id, "canceled", 499, "context canceled")
			case chữ != "":
				c.complete(c.id, "failed", 502, chữ)
			default:
				c.complete(c.id, "succeeded", 200, "")
			}
		case <-time.After(5 * time.Second):
			c.t.Fatal("luồng của khách không được đóng")
		}
	} else {
		v = mởVỏ(c.t, must(h.ExecutorExecute(thân)), nil)
		if v.OK {
			var ra struct{ Payload []byte }
			if err := json.Unmarshal(v.Result, &ra); err != nil || !strings.Contains(string(ra.Payload), `"model":"`+tên+`"`) {
				c.t.Fatalf("khách nhận %s (%v)", ra.Payload, err)
			}
			c.body(c.id, 200, string(ra.Payload))
			c.complete(c.id, "succeeded", 200, "")
		}
	}
	if !v.OK {
		kết := "failed"
		if c.khách {
			kết = "canceled"
		}
		c.complete(c.id, kết, v.Error.HTTPStatus, v.Error.Message)
	}
	for _, rec := range c.muộn {
		c.gửiBảnGhi(rec)
	}
	return v
}

func must(raw []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return raw
}

func (h *harness) đặtCombo(c combo.Combo) *combo.Combo {
	h.t.Helper()
	c.CooldownSeconds, c.Enabled = 60, true
	out, err := h.app.Combo.Save(c)
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

const comboThử = "combo-thu"

// harnessChạyCombo dựng combo hai đích: testModel giá 1/10 qua claude hệ số 1, rồi modelĐích giá 2/20
// qua nguồn trung gian hệ số 7,5. Lẫn đích hay lẫn credential là lệch tiền ngay.
func harnessChạyCombo(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.chuẩnBịRelay()
	h.giá(modelĐích, 2_000_000, 20_000_000)
	h.putAuth("claude:oauth:A", "a", "claude", "")
	h.đặtCombo(combo.Combo{Alias: comboThử, Strategy: combo.Priority, Targets: []combo.Target{{Model: testModel}, {Model: modelĐích}}})
	h.engine.HostWait = 150 * time.Millisecond
	t.Cleanup(h.engine.Flush)
	return h
}

// TestLuatTienCuaCombo: dù đích nào hỏng kiểu gì và bản ghi của CPA tới lúc nào, một lượt gọi combo
// có đúng MỘT dòng chốt, theo tên, giá, credential và hệ số của đích đã trả lời khách.
func TestLuatTienCuaCombo(t *testing.T) { luậtTiềnCombo(t, false) }

// TestLuatTienCuaComboDoiGiuaChung: vẫn đúng như vậy khi CPA tự chọn credential (session-affinity)
// và combo bị tắt ngay sau khi request vào.
func TestLuatTienCuaComboDoiGiuaChung(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("port: 8317\nrouting:\n  session-affinity: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hostpath.SetPluginPath(path)
	hostpath.Refresh(nil)
	t.Cleanup(func() { hostpath.SetPluginPath(""); hostpath.Refresh(nil) })
	luậtTiềnCombo(t, true)
}

func luậtTiềnCombo(t *testing.T, đổi bool) {
	const credA = "claude:oauth:A"
	a, b := đíchThử{cred: credA, provider: "claude"}, đíchThử{cred: credRelay, provider: providerRelay}
	với := func(d đíchThử, f func(*đíchThử)) đíchThử { f(&d); return d }
	hỏng := func(mã int) func(*đíchThử) { return func(d *đíchThử) { d.mã = mã } }
	ca := []struct {
		tên       string
		a, b      đíchThử
		chỉLuồng  bool
		chỉCho    string // danh sách nguồn key được dùng
		phụcVụ    string
		cred      string
		loại      string
		tiền      int64
		mãTrảRa   int
		mãLỗi     string
		sốĐíchGọi int
	}{
		{tên: "đích đầu phục vụ", a: a, b: b, phụcVụ: testModel, cred: credA, loại: "served", tiền: 3000, sốĐíchGọi: 1},
		{tên: "đích đầu hết lượt", a: với(a, hỏng(429)), b: b, phụcVụ: modelĐích, cred: credRelay, loại: "served", tiền: 45_000, sốĐíchGọi: 2},
		{tên: "đích đầu trả luồng rỗng", a: với(a, func(d *đíchThử) { d.rỗng = true }), b: b, chỉLuồng: true,
			phụcVụ: modelĐích, cred: credRelay, loại: "served", tiền: 45_000, sốĐíchGọi: 2},
		{tên: "key không được dùng nguồn của đích đầu", a: a, b: b, chỉCho: `["` + providerRelay + `"]`, phụcVụ: modelĐích, cred: credRelay, loại: "served", tiền: 45_000, sốĐíchGọi: 2},
		{tên: "đứt giữa luồng", a: với(a, hỏng(503)), b: với(b, func(d *đíchThử) { d.đứt = true }), chỉLuồng: true,
			phụcVụ: modelĐích, cred: credRelay, loại: "interrupted", tiền: -1, sốĐíchGọi: 2},
		{tên: "khách ngắt giữa luồng", a: với(a, hỏng(503)), b: với(b, func(d *đíchThử) { d.ngắt = true }), chỉLuồng: true,
			phụcVụ: modelĐích, cred: credRelay, loại: "interrupted", tiền: -1, sốĐíchGọi: 2},
		{tên: "mọi đích hỏng", a: với(a, hỏng(500)), b: với(b, hỏng(429)), phụcVụ: comboThử, loại: "released", mãTrảRa: 503, sốĐíchGọi: 2},
		{tên: "yêu cầu sai", a: với(a, hỏng(422)), b: b, phụcVụ: comboThử, loại: "released", mãTrảRa: 422, sốĐíchGọi: 1},
		{tên: "key bị chặn ở mọi đích", a: a, b: với(b, func(d *đíchThử) { d.provider = "claude"; d.cred = "claude:oauth:C" }), chỉCho: `["` + providerRelay + `"]`,
			phụcVụ: comboThử, loại: "released", mãTrảRa: 403, mãLỗi: "provider_not_allowed", sốĐíchGọi: 2},
		{tên: "key chỉ được dùng credential vừa hỏng", a: với(a, hỏng(500)), b: với(b, hỏng(500)),
			chỉCho: `["claude:` + credA + `","` + providerRelay + ":" + credRelay + `"]`,
			phụcVụ: comboThử, loại: "released", mãTrảRa: 503, mãLỗi: "upstream_overloaded", sốĐíchGọi: 2},
		{tên: "luồng rỗng rồi mọi đích hỏng", a: với(a, func(d *đíchThử) { d.rỗng = true }), b: với(b, hỏng(500)), chỉLuồng: true,
			phụcVụ: comboThử, loại: "released", mãTrảRa: 503, sốĐíchGọi: 2},
		{tên: "luồng rỗng rồi đứt", a: với(a, func(d *đíchThử) { d.rỗng = true }), b: với(b, func(d *đíchThử) { d.đứt = true }), chỉLuồng: true,
			phụcVụ: modelĐích, cred: credRelay, loại: "interrupted", tiền: -1, sốĐíchGọi: 2},
		{tên: "khách bỏ khi đích chưa trả gì", a: với(a, hỏng(500)), b: với(b, func(d *đíchThử) { d.bỏ = true }),
			phụcVụ: modelĐích, cred: credRelay, loại: "released", mãTrảRa: 499, sốĐíchGọi: 2},
	}
	for _, c := range ca {
		for _, stream := range []bool{false, true} {
			if c.chỉLuồng && !stream {
				continue
			}
			for _, bảnGhi := range []string{"trước", "sau", "không"} {
				t.Run(fmt.Sprintf("%s/luong=%v/ban-ghi-%s", c.tên, stream, bảnGhi), func(t *testing.T) {
					t.Parallel()
					h := harnessChạyCombo(t)
					if c.chỉCho != "" {
						if _, err := h.db.SQL().Exec(`UPDATE keys SET allowed_providers = ?`, c.chỉCho); err != nil {
							t.Fatal(err)
						}
					}
					cpa := &cpaThử{harness: h, id: "r1", bảnGhi: bảnGhi, đích: map[string]đíchThử{testModel: c.a, modelĐích: c.b}}
					gốc, _ := h.app.Combo.Book().Find(comboThử)
					if đổi {
						cpa.ghim, cpa.vàoRồi = true, func() {
							if _, err := h.app.Combo.SetEnabled(gốc.ID, false); err != nil {
								t.Fatal(err)
							}
						}
					}
					// CPA tự chọn credential thì chỉ bản ghi của nó nói được là credential nào.
					biếtCred := !đổi || bảnGhi == "trước" || bảnGhi == "sau" && c.loại == "served"
					// Một lượt gọi thẳng cùng key, cùng model đang chạy bên cạnh.
					h.admit("r0", true, `{"messages":[]}`)
					v := cpa.chạy(comboThử, stream)
					if v.OK != (c.mãTrảRa == 0) || v.Error.HTTPStatus != c.mãTrảRa {
						t.Fatalf("khách nhận ok=%v mã %d %s", v.OK, v.Error.HTTPStatus, v.Error.Message)
					}
					if len(cpa.gọi) != c.sốĐíchGọi {
						t.Fatalf("đã gọi %v", cpa.gọi)
					}
					d, ok := h.chờDòng("r1", 2*time.Second)
					if !ok {
						t.Fatal("không có dòng chốt")
					}
					s, _ := h.settlement("r1", "served")
					if d.settled != c.phụcVụ || d.requested != comboThử || s.Kind != c.loại || biếtCred && c.cred != "" && s.AuthID != c.cred {
						t.Fatalf("chốt %+v bằng %+v", d, s)
					}
					if biếtCred && c.tiền >= 0 && s.CostMicro != c.tiền || c.tiền < 0 && s.CostMicro <= 0 {
						t.Fatalf("thu %d, muốn %d", s.CostMicro, c.tiền)
					}
					if biếtCred && c.phụcVụ == modelĐích && h.settledMultiplier("r1") != 7.5 {
						t.Fatalf("hệ số %v", h.settledMultiplier("r1"))
					}
					if n := h.countSettlements("r1"); n != 1 {
						t.Fatalf("có %d dòng chốt", n)
					}
					if d.note != "" && strings.Contains(d.note, "đích dùng để giữ chỗ") {
						t.Fatalf("biết đích đã phục vụ mà vẫn ghi %q", d.note)
					}
					if st := h.holdStatus("r1"); st == "open" || st == "" {
						t.Fatalf("phần giữ chỗ còn %q", st)
					}
					if dùng := h.usedAmount(); dùng != s.CostMicro {
						t.Fatalf("gói trừ %d, dòng chốt %d", dùng, s.CostMicro)
					}
					if r := h.requestRow("r1"); c.mãLỗi != "" && r.ErrorCode != c.mãLỗi {
						t.Fatalf("mã lỗi trên log %q", r.ErrorCode)
					}
					var lượt int
					if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM attempts WHERE request_id = 'r1' AND match_method = 'trace_id'`).Scan(&lượt); err != nil {
						t.Fatal(err)
					}
					if muốn := c.sốĐíchGọi; bảnGhi != "không" && c.loại != "" && c.mãTrảRa != 403 && c.tên != "key không được dùng nguồn của đích đầu" && lượt != muốn {
						t.Fatalf("log có %d lượt gọi, muốn %d", lượt, muốn)
					}
					// Log chỉ vào đúng lượt gọi của đích đã phục vụ.
					at, err := request.Attribute(h.db, "r1")
					if err != nil {
						t.Fatal(err)
					}
					var đứngTên string
					if id := at.Lines["served"]; id != 0 {
						if err := h.db.SQL().QueryRow(`SELECT alias FROM attempts WHERE id = ?`, id).Scan(&đứngTên); err != nil {
							t.Fatal(err)
						}
					}
					if muốn := c.phụcVụ; bảnGhi != "không" && c.loại != "released" && đứngTên != muốn || c.loại == "released" && đứngTên != "" {
						t.Fatalf("log chỉ vào lượt gọi %q, muốn %q", đứngTên, muốn)
					}
					// Đích hỏng ở nhà cung cấp thì bị ghi lỗi, dù key bị giới hạn nguồn ra sao.
					đếm := map[string]int64{}
					combos, err := h.app.Combo.Views(0)
					if err != nil {
						t.Fatal(err)
					}
					for _, v := range combos {
						for _, đ := range v.Targets {
							đếm[đ.Model] = đ.Failed
						}
					}
					if c.a.mã >= 500 && đếm[testModel] != 1 || c.b.mã >= 500 && đếm[modelĐích] != 1 {
						t.Fatalf("số lượt hỏng trên trang Combo: %v", đếm)
					}
					h.complete("r0", "canceled", 499, "context canceled")
					if r := h.requestRow("r0"); r.ErrorCode != "client_canceled" {
						t.Fatalf("lượt gọi thẳng bên cạnh mang mã %q", r.ErrorCode)
					}
				})
			}
		}
	}
}

// TestLuatHetDichDangCooldown: CPA báo một "lượt gọi" mang tên chính plugin khi không đích nào được
// gọi. Nó không phải một lượt gọi nhà cung cấp.
func TestLuatHetDichDangCooldown(t *testing.T) {
	h := harnessChạyCombo(t)
	hỏng := map[string]đíchThử{testModel: {cred: "claude:oauth:A", provider: "claude", mã: 500}, modelĐích: {cred: credRelay, provider: providerRelay, mã: 500}}
	(&cpaThử{harness: h, id: "r1", bảnGhi: "trước", đích: hỏng}).chạy(comboThử, false)
	cpa := &cpaThử{harness: h, id: "r2", bảnGhi: "trước", đích: hỏng}
	if v := cpa.chạy(comboThử, true); v.Error.HTTPStatus != http.StatusTooManyRequests || v.Error.Code != "model_route_cooldown" || len(cpa.gọi) != 0 {
		t.Fatalf("%+v, đã gọi %v", v.Error, cpa.gọi)
	}
	cpa.gửiBảnGhi(map[string]any{"Provider": "manager-key-pro", "Model": comboThử, "Alias": comboThử, "APIKey": h.keyID,
		"ExecutorType": "plugin:manager-key-pro", "TraceID": "trace-r2", "Failed": true})
	var n int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM attempts WHERE request_id = 'r2'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d lượt gọi không có thật trên log (%v)", n, err)
	}
}

// TestLuatGiaCuaCombo: combo không có giá của riêng nó, kể cả khi bảng giá tình cờ có tên ấy; nó
// không bao giờ nằm trong danh sách chưa có giá, còn đích chưa có giá thì có.
func TestLuatGiaCuaCombo(t *testing.T) {
	h := harnessChạyCombo(t)
	h.giá(comboThử, 999_000_000, 999_000_000)
	h.đặtCombo(combo.Combo{Alias: "combo-la", Strategy: combo.Priority, Targets: []combo.Target{{Model: "model-chua-gia"}}})
	if _, err := h.db.SQL().Exec(`INSERT INTO host_models (model, owned_by, seen_at) VALUES ('combo-la','manager-key-pro',1),('model-chua-gia','x',1);
		INSERT INTO pricing_alias (alias, target, origin, updated_at) VALUES ('combo-la', ?, 'auto', 1)`, testModel); err != nil {
		t.Fatal(err)
	}
	cpa := &cpaThử{harness: h, id: "r1", bảnGhi: "trước", đích: map[string]đíchThử{testModel: {cred: "claude:oauth:A", provider: "claude"}}}
	cpa.chạy(comboThử, false)
	if d, _ := h.chờDòng("r1", time.Second); d.cost != 3000 {
		t.Fatalf("thu %d theo giá đặt cho tên combo", d.cost)
	}
	(&cpaThử{harness: h, id: "r2", bảnGhi: "trước", đích: map[string]đíchThử{"model-chua-gia": {cred: "claude:oauth:A", provider: "claude"}}}).chạy("combo-la", false)
	if _, err := pricing.SweepAutoAlias(h.db); err != nil {
		t.Fatal(err)
	}
	var alias int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM pricing_alias WHERE alias = 'combo-la'`).Scan(&alias)
	thiếu, err := pricing.Unpriced(h.db)
	if err != nil {
		t.Fatal(err)
	}
	var tên []string
	for _, u := range thiếu {
		tên = append(tên, u.Model)
	}
	if alias != 0 || !slices.Equal(tên, []string{"model-chua-gia"}) {
		t.Fatalf("tên gọi khác tự gán còn %d; chưa có giá: %v", alias, tên)
	}
}

// TestLuatTenComboTrenCong: combo đang bật gọi được ngay dù CPA chưa kể tên nó; combo đã tắt mà CPA
// còn kể tên thì bị từ chối, trừ khi model-router đang khai cùng tên.
func TestLuatTenComboTrenCong(t *testing.T) {
	h := harnessChạyCombo(t)
	c, _ := h.app.Combo.Book().Find(comboThử)
	hỏi := func() (bool, bool) { return h.app.servedByKind("chat", "Combo-Thu(high)") }
	if _, err := h.db.SQL().Exec(`INSERT INTO host_models (model, owned_by, seen_at) VALUES ('khac','x',1)`); err != nil {
		t.Fatal(err)
	}
	if có, biết := hỏi(); !có || !biết {
		t.Fatal("combo đang bật bị cổng nhận từ chối vì CPA chưa kể tên")
	}
	if _, err := h.app.Combo.SetEnabled(c.ID, false); err != nil {
		t.Fatal(err)
	}
	if có, _ := hỏi(); có {
		t.Fatal("combo đã tắt mà vẫn nhận")
	}
	if _, err := h.db.SQL().Exec(`INSERT INTO host_models (model, owned_by, seen_at) VALUES (?, 'manager-key-pro', 1)`, comboThử); err != nil {
		t.Fatal(err)
	}
	if có, _ := hỏi(); có {
		t.Fatal("CPA còn kể tên combo đã tắt thì phải từ chối")
	}
	if _, err := h.db.SQL().Exec(`UPDATE host_models SET owned_by = 'model-router' WHERE model = ?`, comboThử); err != nil {
		t.Fatal(err)
	}
	if có, _ := hỏi(); !có {
		t.Fatal("model-router đang phục vụ tên này mà bị từ chối")
	}
	if h.app.Combo.Owns(comboThử) {
		t.Fatal("combo tắt mà model.route vẫn nhận")
	}
	// CPA còn ghi tên ấy là của MKP trong khi model-router đã khai lại: vẫn nhận, kể cả kèm mức suy luận.
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("port: 8317\nplugins:\n  enabled: true\n  configs:\n    model-router:\n      enabled: true\n      routes:\n        - alias: "+comboThử+
		"\n          strategy: priority\n          targets:\n            - model: "+testModel+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.comboRouter = combo.NewRouter(func() string { return path })
	if _, err := h.db.SQL().Exec(`UPDATE host_models SET owned_by = 'manager-key-pro' WHERE model = ?`, comboThử); err != nil {
		t.Fatal(err)
	}
	if có, _ := hỏi(); !có {
		t.Fatal("model-router đã nhận lại tên này mà bị từ chối")
	}
}
