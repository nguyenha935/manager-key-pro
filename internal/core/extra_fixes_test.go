package core

import (
	"bytes"
	"context"
	"database/sql"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

func TestEmbedKhongPhanBietHoaThuong(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.thêmNguồnRiêng(h.openaiURL())
	h.svc.SyncNow(context.Background())

	rec, out := h.post(`{"model":"EMB-JINA","input":["xin chào"]}`)
	if rec.Code != http.StatusOK || out["model"] != "emb-jina" {
		t.Fatalf("gọi EMB-JINA: mã %d, thân %v", rec.Code, out)
	}
}

func TestServedByKindTachBietVaChongRaceLucBoot(t *testing.T) {
	h := newSystemOneHarness(t)
	if _, err := h.db.SQL().Exec(`INSERT INTO host_models (model, owned_by, provider_hint, seen_at)
		VALUES ('gpt-chat-x', 'openai', 'codex', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	emb := embed.New(h.db, h.engine, func() string { return "" })
	emb.Secret = h.app.Secret
	app := &App{DB: h.db, Embed: emb, SystemOne: h.svc}

	if ok, known := app.servedByKind(request.KindEmbed, "anything"); !ok || known {
		t.Fatalf("KindEmbed rỗng phải trả (true, false), được (%v, %v)", ok, known)
	}

	if _, err := emb.SaveProvider(embed.ProviderInput{
		Name: "Voyage", Dialect: embed.DialectOpenAI, BaseURL: "https://api.voyageai.com/v1",
		APIKey: "k", Models: []catalog.ConfigModel{{Name: "voyage-4"}},
	}); err != nil {
		t.Fatal(err)
	}
	h.addSource(systemone.SourceInput{
		Name: "Jev", KeyFrom: h.cpaCred, Models: []catalog.ConfigModel{{Name: "jev-latest"}},
	})

	if ok, known := app.servedByKind(request.KindChat, "gpt-chat-x"); !ok || !known {
		t.Fatalf("KindChat(gpt-chat-x) = (%v, %v), muốn (true, true)", ok, known)
	}
	for _, ownModel := range []string{"voyage-4", "jev-latest"} {
		if ok, known := app.servedByKind(request.KindChat, ownModel); ok || !known {
			t.Errorf("KindChat(%s) = (%v, %v), muốn (false, true)", ownModel, ok, known)
		}
	}
	if ok, _ := app.servedByKind(request.KindEmbed, "VOYAGE-4"); !ok {
		t.Errorf("KindEmbed(VOYAGE-4) phải được nhận")
	}
	if ok, known := app.servedByKind(request.KindEmbed, "gpt-chat-x"); ok || !known {
		t.Errorf("KindEmbed(gpt-chat-x) = (%v, %v), muốn (false, true)", ok, known)
	}
	if ok, _ := app.servedByKind(request.KindDecide, "jev-latest"); !ok {
		t.Errorf("KindDecide(jev-latest) phải được nhận")
	}
	if ok, known := app.servedByKind(request.KindDecide, "gpt-chat-x"); ok || !known {
		t.Errorf("KindDecide(gpt-chat-x) = (%v, %v), muốn (false, true)", ok, known)
	}
}

func TestSystemOneMultipartExcerptSachVaGiuImageTokens(t *testing.T) {
	h := newSystemOneHarness(t)
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		if c.Path != "/inference/systemone/v1/systemone" {
			return 404, `{}`
		}
		return 200, `{"model":"jev-1.13-free","answers":{"urgent":{"type":"noul","noul":0.96}},"usage":{"input_tokens":290,"output_tokens":23}}`
	}
	h.nguồnOpenCode()
	if _, err := h.db.SQL().Exec(`INSERT OR REPLACE INTO settings (key, value) VALUES ('log_mode_global', 'full')`); err != nil {
		t.Fatal(err)
	}
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 100, 0, 0, 0, 100, 8, 2, 0, 0, 0}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	partReq, _ := mw.CreateFormField("request")
	_, _ = partReq.Write([]byte(thânJev))
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Type", "image/png")
	hdr.Set("Content-Disposition", `form-data; name="asset0"`)
	partImg, _ := mw.CreatePart(hdr)
	_, _ = partImg.Write(png)
	_ = mw.Close()

	rec := h.postRaw(buf.Bytes(), map[string]string{"Content-Type": mw.FormDataContentType()})
	if rec.Code != http.StatusOK {
		t.Fatalf("multipart trả %d: %s", rec.Code, rec.Body.String())
	}
	id, _, outcome, _, _, _ := h.lastRequest()
	if outcome != "ok" {
		t.Fatalf("outcome = %q, muốn ok", outcome)
	}
	var excerpt string
	if err := h.db.SQL().QueryRow(`SELECT request_excerpt FROM request_bodies WHERE request_id = ?`, id).Scan(&excerpt); err != nil {
		t.Fatalf("đọc request_excerpt: %v", err)
	}
	if strings.Contains(excerpt, "IHDR") || !strings.HasPrefix(strings.TrimSpace(excerpt), "{") {
		t.Fatalf("request_excerpt bị lẫn nhị phân hoặc không phải JSON: %q", excerpt)
	}
	var imgs, imgTok int64
	if err := h.db.SQL().QueryRow(`SELECT images, image_tokens FROM request_attachments WHERE request_id = ?`, id).Scan(&imgs, &imgTok); err != nil {
		t.Fatalf("đọc request_attachments: %v", err)
	}
	if imgs != 1 || imgTok <= 0 {
		t.Fatalf("request_attachments: images=%d image_tokens=%d, muốn 1 và >0", imgs, imgTok)
	}
}

func TestMoneySettleSearchUnitsTruLuotVaTienChuan(t *testing.T) {
	h := newHarness(t)
	now := store.Now()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode, dimension, total_amount, used_amount,
			window_hours, cycle_start, cycle_end, status, created_at, updated_at)
		VALUES ('kp-req', ?, ?, 'grp-req', 1, 'lifetime', 'request', 10, 0, 0, ?, 0, 'active', ?, ?)`,
		h.keyID, h.userID, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, model_requested, model_resolved, started_at)
		VALUES ('req-su-1', ?, ?, 'rerank', 'rerank-v3.5', 'rerank-v3.5', ?)`,
		h.keyID, h.userID, now); err != nil {
		t.Fatal(err)
	}
	l := money.Ledger{Quota: quotaAdapter{db: h.db}, Wallet: walletAdapter{}}
	price := pricing.Resolved{
		Rate:   pricing.Rate{PerCallCredit: 2000, HoldMultiplier: 1.5},
		Model:  "rerank-v3.5",
		Origin: "admin",
	}
	var out money.Result
	err := h.db.Tx(func(tx *sql.Tx) error {
		if _, err := money.PlaceHold(tx, l, money.HoldInput{
			RequestID: "req-su-1", KeyID: h.keyID, UserID: h.userID,
			Model: "rerank-v3.5", Requested: "rerank-v3.5",
			Price: price, Multiplier: 1,
		}); err != nil {
			return err
		}
		var errSettle error
		out, errSettle = money.Settle(tx, l, money.SettleInput{
			RequestID: "req-su-1", AttemptKey: money.AttemptKeyServed, Kind: money.KindServed,
			KeyID: h.keyID, UserID: h.userID, Model: "rerank-v3.5",
			Shape:       tokens.Shape{SearchUnits: 3},
			TokenSource: string(tokens.SourceUpstream),
			Price:       price, Multiplier: 1, At: now,
		})
		return errSettle
	})
	if err != nil {
		t.Fatalf("Settle search_units: %v", err)
	}
	if out.CostMicro != 6000 || out.BilledRequests != 1 {
		t.Fatalf("Settle = %+v, muốn CostMicro=6000 BilledRequests=1", out)
	}
	var used int64
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE id = 'kp-req'`).Scan(&used); err != nil || used != 1 {
		t.Fatalf("gói request used_amount = %d (%v), muốn 1", used, err)
	}
}

func TestLiveTurnCompleteKhongUsageChotOK(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)

	noUsageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		_, _, err = c.Read(ctx) // setup
		if err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"setupComplete":{}}`))
		_, _, err = c.Read(ctx) // clientContent
		if err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":"audio/pcm","data":"AAAA"}}]}}}`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"serverContent":{"turnComplete":true}}`))
		_, _, _ = c.Read(ctx)
	}))
	defer noUsageSrv.Close()

	cfg := viếtConfigLive(t, liveKhối{key: "gkey-live-1", base: noUsageSrv.URL, priority: 1})
	_, wsBase := cổngLive(t, h, cfg)

	c := nối(t, wsBase+"?key="+h.plaintext)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"setup":{"model":"models/gemini-3.8-live"}}`))
	_, _, _ = c.Read(ctx) // setupComplete
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"clientContent":{"turns":[{"role":"user","parts":[{"text":"chào"}]}],"turnComplete":true}}`))
	_, _, _ = c.Read(ctx) // modelTurn
	_, _, _ = c.Read(ctx) // turnComplete không usageMetadata
	_ = c.Close(websocket.StatusNormalClosure, "xong")

	var outcome, errCode string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var fin *int64
		if err := h.db.SQL().QueryRow(`SELECT outcome, error_code, finalized_at FROM requests WHERE kind = 'live' ORDER BY started_at DESC, rowid DESC LIMIT 1`).Scan(&outcome, &errCode, &fin); err == nil && fin != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if outcome != "ok" || errCode != "" {
		t.Fatalf("lượt đã turnComplete thiếu usage bị chốt thành outcome=%q error_code=%q, muốn ok / rỗng", outcome, errCode)
	}
	var note string
	_ = h.db.SQL().QueryRow(`SELECT token_note FROM settlements ORDER BY settled_at DESC, rowid DESC LIMIT 1`).Scan(&note)
	if !strings.Contains(note, "không gửi usageMetadata") {
		t.Errorf("token_note = %q, muốn chứa giải thích thiếu usageMetadata", note)
	}
}

func TestLiveLuotHaiKiemTraLaiPhamViNguon(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	g := dựngGoogleGiả(t, "gkey-live-a")
	cfg := viếtConfigLive(t, liveKhối{key: "gkey-live-a", base: g.url(), priority: 1})
	creds, err := catalog.ReadHostCredentials(cfg)
	if err != nil || len(creds.Credentials) == 0 {
		t.Fatalf("đọc config live: %v", err)
	}
	credID := creds.Credentials[0].ID
	now := store.Now()
	// Đăng ký credential vào upstream_accounts để xétNguồn nhận diện.
	if _, err := h.db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled,
			status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		VALUES (?, '', 'gemini', 'gemini:apikey', 'G1', ?, 'active', 0, '', 0, 0, 1, ?, ?, ?, ?),
		       ('gemini:apikey:khac', '', 'gemini', 'gemini:apikey', 'G2', ?, 'active', 0, '', 0, 0, 1, ?, ?, ?, ?)`,
		credID, g.url(), now, now, now, now, g.url(), now, now, now, now); err != nil {
		t.Fatal(err)
	}
	// Gói 1 (ưu tiên 1): chỉ 1 lượt, mọi nguồn.
	// Gói 2 (ưu tiên 2): 10 lượt, NHƯNG chỉ cho phép nguồn 'gemini:apikey:khac' (cấm credID đang nối!).
	if _, err := h.db.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode, dimension, total_amount, used_amount,
			window_hours, cycle_start, cycle_end, status, pkg_refs, created_at, updated_at)
		VALUES ('kp-g1', ?, ?, 'grp-g1', 1, 'lifetime', 'request', 1, 0, 0, ?, 0, 'active', '', ?, ?),
		       ('kp-g2', ?, ?, 'grp-g2', 2, 'lifetime', 'request', 10, 0, 0, ?, 0, 'active', '["gemini:gemini:apikey:khac"]', ?, ?)`,
		h.keyID, h.userID, now, now, now, h.keyID, h.userID, now, now, now); err != nil {
		t.Fatal(err)
	}

	_, wsBase := cổngLive(t, h, cfg)
	c := nối(t, wsBase+"?key="+h.plaintext)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"setup":{"model":"models/gemini-3.8-live"}}`))
	_, _, _ = c.Read(ctx) // setupComplete

	// Lượt 1: chạy trên gói 1 thành công và tiêu hết 1/1 lượt của gói 1.
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"clientContent":{"turns":[{"role":"user","parts":[{"text":"lượt 1"}]}],"turnComplete":true}}`))
	for i := 0; i < 4; i++ {
		_, _, _ = c.Read(ctx)
	}
	// Chờ lượt 1 chốt xong (gói 1 cạn).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var used int64
		if h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE id = 'kp-g1'`).Scan(&used) == nil && used >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Lượt 2: gói 1 đã hết → rơi sang gói 2 (cấm credID đang nối) → phải đóng phiên với 1008!
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"clientContent":{"turns":[{"role":"user","parts":[{"text":"lượt 2"}]}],"turnComplete":true}}`))
	_, _, errRead := c.Read(ctx)
	if errRead == nil {
		t.Fatalf("lượt 2 vẫn nhận khung thay vì đóng phiên khi gói mới cấm credential đang nối")
	}
	if code := websocket.CloseStatus(errRead); code != websocket.StatusPolicyViolation {
		t.Fatalf("mã đóng phiên = %v, muốn %v (1008)", code, websocket.StatusPolicyViolation)
	}
	// Kiểm không còn hold mở nào bị treo sau khi từ chối lượt 2.
	var openHolds int
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if h.db.SQL().QueryRow(`SELECT COUNT(*) FROM holds WHERE status = 'open'`).Scan(&openHolds) == nil && openHolds == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if openHolds != 0 {
		t.Fatalf("còn %d hold mở sau khi từ chối lượt 2", openHolds)
	}
}

func TestEmbedQA2TatModelChanTaiGateVaDuPhongTienQuet(t *testing.T) {
	h := newEmbedHarness(t)
	h.svc.Secret = h.app.Secret
	h.app.Embed = h.svc
	h.engine.Gate = gateAdapter{db: h.db, servedByKind: h.app.servedByKind}
	h.attachCredit(1_000_000_000)
	now := store.Now()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('emb-on', 1000000, 0, 'admin', ?),
		       ('emb-off', 1000000, 0, 'admin', ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	p, err := h.svc.SaveProvider(embed.ProviderInput{
		Name: "Voyage", Dialect: embed.DialectOpenAI, BaseURL: h.openaiURL(),
		APIKey: "k", Models: []catalog.ConfigModel{{Name: "emb-on"}, {Name: "emb-off"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 1. Vừa SaveProvider chưa chạy Scan -> vẫn gọi được ngay nhờ dự phòng tiền-quét!
	recPre, _ := h.post(`{"model":"emb-on","input":["xin chào"]}`)
	if recPre.Code != http.StatusOK {
		t.Fatalf("dự phòng tiền-quét embed thất bại: mã %d, thân %s", recPre.Code, recPre.Body.String())
	}

	// 2. Sau khi Scan và gạt tắt emb-off -> chặn ngay tại Gate (policy/model_not_served), không mở hold mới!
	if _, err := h.svc.Scan(); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.SetEnabled(p.ID, "emb-off", false); err != nil {
		t.Fatal(err)
	}
	own, err := store.OwnServedModels(h.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range own {
		if m.Model == "emb-off" {
			t.Fatalf("emb-off đã tắt vẫn lọt vào OwnServedModels: %+v", own)
		}
	}
	var holdsBefore, settlesBefore int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM holds`).Scan(&holdsBefore)
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM settlements`).Scan(&settlesBefore)

	recOff, _ := h.post(`{"model":"emb-off","input":["xin chào"]}`)
	if recOff.Code == http.StatusOK {
		t.Fatalf("emb-off đã tắt không được phục vụ")
	}
	var finBy, errCode string
	_ = h.db.SQL().QueryRow(`SELECT finalized_by, error_code FROM requests ORDER BY started_at DESC, rowid DESC LIMIT 1`).Scan(&finBy, &errCode)
	if finBy != "policy" || errCode != "model_not_served" {
		t.Fatalf("emb-off phải bị chặn ở policy/model_not_served, nhận %q/%q", finBy, errCode)
	}
	var holdsAfter, settlesAfter int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM holds`).Scan(&holdsAfter)
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM settlements`).Scan(&settlesAfter)
	if holdsAfter != holdsBefore || settlesAfter != settlesBefore {
		t.Fatalf("chặn ở Gate không được mở thêm hold/settlement: holds %d->%d, settlements %d->%d",
			holdsBefore, holdsAfter, settlesBefore, settlesAfter)
	}
}
