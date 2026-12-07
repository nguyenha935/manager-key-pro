package extraprov

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func openTestDB(t *testing.T) (*store.DB, []byte) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "extraprov.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := crypto.ParseSecret(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	return db, sec
}

func TestSaveSourceDaKhoaGiuKhoaCuVaBorrowRefs(t *testing.T) {
	db, sec := openTestDB(t)

	src1, err := SaveSource(db, sec, KindEmbed, SourceInput{
		Name:    "Voyage AI",
		Dialect: "openai",
		BaseURL: "https://api.voyageai.com/v1/",
		Headers: map[string]string{"X-Good": "ok", "X-Env": "${SECRET_ENV}"},
		Models:  []catalog.ConfigModel{{Name: "voyage-4"}},
		Keys: []KeyInput{
			{Label: "K1", APIKey: "pa-key-one-1111"},
			{Label: "K2", APIKey: "pa-key-two-2222"},
		},
	}, SaveOptions{RequireBaseURL: true})
	if err != nil {
		t.Fatalf("SaveSource embed: %v", err)
	}
	if len(src1.Keys) != 2 || src1.Keys[0].ID != src1.ID || !strings.HasPrefix(src1.Keys[1].ID, src1.ID+":") {
		t.Fatalf("ID khoá sai: %+v", src1.Keys)
	}
	if _, leaked := src1.Headers["X-Env"]; leaked || src1.Headers["X-Good"] != "ok" {
		t.Fatalf("CleanHeaders không lọc giá trị bắt đầu bằng đô-la: %+v", src1.Headers)
	}

	src1Upd, err := SaveSource(db, sec, KindEmbed, SourceInput{
		ID:      src1.ID,
		Name:    "Voyage AI Updated",
		Dialect: "openai",
		BaseURL: "https://api.voyageai.com/v1",
		Models:  []catalog.ConfigModel{{Name: "voyage-4"}},
		Keys: []KeyInput{
			{ID: src1.Keys[0].ID, Label: "K1-kept", APIKey: ""},
			{ID: src1.Keys[1].ID, Label: "K2-new", APIKey: "pa-key-two-9999"},
		},
	}, SaveOptions{RequireBaseURL: true})
	if err != nil {
		t.Fatalf("SaveSource update: %v", err)
	}
	mems, errMsg := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, src1Upd)
	if errMsg != "" || len(mems) != 2 || mems[0].APIKey != "pa-key-one-1111" || mems[1].APIKey != "pa-key-two-9999" {
		t.Fatalf("ResolveSourceMembers sau sửa sai: err=%q mems=%d k0=%q k1=%q", errMsg, len(mems), mems[0].APIKey, mems[1].APIKey)
	}

	rerankSrc, err := SaveSource(db, sec, KindRerank, SourceInput{
		Name:       "Voyage Rerank",
		Dialect:    "voyage",
		BaseURL:    "https://api.voyageai.com/v1",
		BorrowRefs: []string{src1.Provider},
		Models:     []catalog.ConfigModel{{Name: "rerank-2.5"}},
	}, SaveOptions{RequireBaseURL: true, RequireKey: true})
	if err != nil {
		t.Fatalf("SaveSource rerank mượn đa khoá: %v", err)
	}
	rMems, rErr := ResolveSourceMembers(db, sec, catalog.HostCredentials{}, rerankSrc)
	if rErr != "" || len(rMems) != 2 {
		t.Fatalf("ResolveSourceMembers rerank = %d (%q), muốn 2", len(rMems), rErr)
	}
	if !strings.HasPrefix(rMems[0].ID, rerankSrc.ID+":bm-") || !strings.HasPrefix(rMems[1].ID, rerankSrc.ID+":bm-") || rMems[0].ID == rMems[1].ID {
		t.Fatalf("ID ảo cho đa khoá mượn sai: %q vs %q", rMems[0].ID, rMems[1].ID)
	}
	if rMems[0].Provider != rerankSrc.Provider || rMems[1].Provider != rerankSrc.Provider {
		t.Fatalf("Provider của khoá mượn phải là %s", rerankSrc.Provider)
	}

	if _, err := SaveSource(db, sec, KindRerank, SourceInput{
		ID:         rerankSrc.ID,
		Name:       "Self",
		Dialect:    "voyage",
		BaseURL:    "https://api.voyageai.com/v1",
		BorrowRefs: []string{rerankSrc.Provider},
	}, SaveOptions{RequireBaseURL: true}); err == nil {
		t.Fatal("tự mượn chính mình phải bị từ chối")
	}
}

func TestGomCum5BKeThuaDisabledMembersVaProbeMembers(t *testing.T) {
	db, _ := openTestDB(t)
	host := catalog.HostCredentials{
		Credentials: []catalog.ConfigCredential{
			{ID: "gemini:apikey:aaa", Provider: "gemini", Kind: "gemini:apikey", APIKey: "AIza-key-1111", Models: []catalog.ConfigModel{{Name: "gemini-embedding-2"}}},
			{ID: "gemini:apikey:bbb", Provider: "gemini", Kind: "gemini:apikey", APIKey: "AIza-key-2222", Models: []catalog.ConfigModel{{Name: "gemini-embedding-2"}}},
			{ID: "gemini:apikey:ccc", Provider: "gemini", Kind: "gemini:apikey", APIKey: "AIza-key-3333", Models: []catalog.ConfigModel{{Name: "gemini-embedding-2"}}},
			{ID: "gemini:apikey:ddd", Provider: "gemini", Kind: "gemini:apikey", APIKey: "AIza-key-4444", Models: []catalog.ConfigModel{{Name: "gemini-embedding-2"}}},
		},
	}
	units := BuildCPAScanUnits(host)
	if len(units) != 1 || !units[0].IsCluster || !strings.HasPrefix(units[0].UnitID, "cluster:gemini:") || len(units[0].Members) != 4 {
		t.Fatalf("BuildCPAScanUnits sai: %+v", units)
	}
	u := units[0]

	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, state, state_at, http_status, detail, dims, usage_reported, enabled, disabled_members, seen_at)
		VALUES ('embed', 'gemini:apikey:aaa', 'gemini-embedding-2', 'gemini-embedding-2', 'gemini', 'gemini', 'name', 'ok', ?, 200, 'ok', 3072, 1, 1, '[]', ?),
		       ('embed', 'gemini:apikey:bbb', 'gemini-embedding-2', 'gemini-embedding-2', 'gemini', 'gemini', 'name', 'ok', ?, 200, 'ok', 3072, 1, 0, '[]', ?)`,
		now, now-100, now-10, now-100); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_protocols (kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
		VALUES ('embed', 'gemini:apikey:aaa', 'gemini-embedding-2', 'gemini', 'ok', 200, 'ok', 3072, ?)`, now); err != nil {
		t.Fatal(err)
	}

	unitsByID := map[string]ScanUnit{u.UnitID: u}
	_, err := SyncTargets(db, KindEmbed, []DesiredTarget{{
		UnitID: u.UnitID, Model: "gemini-embedding-2", Upstream: "gemini-embedding-2",
		Provider: "gemini", Dialect: "gemini", DetectedBy: DetectedByName,
	}}, unitsByID, now+1000)
	if err != nil {
		t.Fatalf("SyncTargets: %v", err)
	}
	targets, err := ListTargets(db, KindEmbed)
	if err != nil || len(targets) != 1 {
		t.Fatalf("ListTargets = %+v (%v)", targets, err)
	}
	if targets[0].State != StateOK || targets[0].Dims != 3072 || !targets[0].Enabled {
		t.Fatalf("kế thừa state/dims/enabled sai: %+v", targets[0])
	}
	if len(targets[0].DisabledMembers) != 1 || targets[0].DisabledMembers[0] != "gemini:apikey:bbb" {
		t.Fatalf("kế thừa disabled_members sai: %+v", targets[0].DisabledMembers)
	}
	var orphan int
	_ = db.SQL().QueryRow(`
		SELECT COUNT(*) FROM extra_protocols p
		 WHERE NOT EXISTS (SELECT 1 FROM extra_targets t WHERE t.kind=p.kind AND t.unit_id=p.unit_id AND t.model=p.model)`).Scan(&orphan)
	if orphan != 0 {
		t.Fatalf("có %d hàng extra_protocols mồ côi", orphan)
	}

	if err := SetEnabled(db, KindEmbed, units, "gemini:apikey:ccc", "gemini-embedding-2", false); err != nil {
		t.Fatalf("SetEnabled(member ccc false): %v", err)
	}
	targets, _ = ListTargets(db, KindEmbed)
	active := ActiveMembers(u, targets[0].DisabledMembers)
	if len(active) != 2 || active[0].ID != "gemini:apikey:aaa" || active[1].ID != "gemini:apikey:ddd" {
		t.Fatalf("ActiveMembers sau tắt bbb+ccc = %+v", active)
	}

	tried400, st400, ok400 := ProbeMembers(u, nil, func(m ResolvedMember) (int, bool) { return 400, false })
	if tried400 != 1 || st400 != 400 || ok400 {
		t.Fatalf("ProbeMembers(400) = (%d, %d, %v), muốn dừng ngay ở 1", tried400, st400, ok400)
	}
	statuses := []int{401, 429, 503, 200}
	i := 0
	triedCap, stCap, okCap := ProbeMembers(u, nil, func(m ResolvedMember) (int, bool) {
		st := statuses[i]
		i++
		return st, st == 200
	})
	if triedCap != MaxProbeMembers || stCap != 503 || okCap {
		t.Fatalf("ProbeMembers(401,429,503,200) phải dừng ở trần %d, nhận (%d,%d,%v)", MaxProbeMembers, triedCap, stCap, okCap)
	}
}

func TestMatchModelForcePrefixVaBuildBorrowableVaCatalogHint(t *testing.T) {
	if !MatchModel("teamA", false, "voyage-4", "voyage-4") || !MatchModel("teamA", false, "voyage-4", "teamA/voyage-4") {
		t.Fatal("forcePrefix=false phải khớp cả hai dạng")
	}
	if MatchModel("teamA", true, "voyage-4", "voyage-4") {
		t.Fatal("forcePrefix=true phải chặn gọi không prefix")
	}
	if !MatchModel("teamA", true, "voyage-4", "teamA/voyage-4") {
		t.Fatal("forcePrefix=true phải cho qua dạng có prefix")
	}
	if !MatchModel("", true, "voyage-4", "voyage-4") {
		t.Fatal("credential không có prefix vẫn khớp bình thường khi forcePrefix=true")
	}

	db, _ := openTestDB(t)
	now := store.Now()
	_, _ = db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		VALUES ('kiro-1.json', 'a1', 'kiro', 'oauth', 'k1', '', 'active', 0, '', 0, 0, 4, ?, ?, 0, 0),
		       ('kiro-2.json', 'a2', 'kiro', 'oauth', 'k2', '', 'active', 0, '', 0, 0, 4, ?, ?, 0, 0)`, now, now, now, now)
	opts, err := BuildBorrowable(db, catalog.HostCredentials{
		Credentials: []catalog.ConfigCredential{{ID: "gemini:apikey:1", Provider: "gemini", APIKey: "AIza123456"}},
	}, "", "")
	if err != nil || len(opts.Providers) != 1 || len(opts.UnsupportedOAuth) != 1 || opts.UnsupportedOAuth[0].Provider != "kiro" || opts.UnsupportedOAuth[0].Count != 2 {
		t.Fatalf("BuildBorrowable sai: %+v (%v)", opts, err)
	}

	for _, m := range []string{
		"rerank-1", "rerank-2", "rerank-2-lite", "rerank-2.5", "rerank-2.5-lite", "rerank-lite-1",
		"rerank-english-v3.0", "rerank-multilingual-v3.0", "rerank-v3.5",
	} {
		_, _ = db.SQL().Exec(`INSERT INTO model_modes (source, model, mode) VALUES ('litellm', ?, 'rerank')`, m)
	}
	hints := CatalogHint(db, KindRerank, "voyage", "https://api.voyageai.com/v1")
	if len(hints) != 6 {
		t.Fatalf("CatalogHint(voyage rerank) = %+v, muốn đúng 6 model Voyage (loại sạch Cohere)", hints)
	}
	for _, h := range hints {
		if strings.Contains(h.ID, "english") || strings.Contains(h.ID, "multilingual") || strings.Contains(h.ID, "v3.5") {
			t.Fatalf("CatalogHint Voyage dính model Cohere: %+v", h)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m-alpha"},{"id":"m-beta"}]}`))
	}))
	defer srv.Close()
	fRes, err := FetchModels(context.Background(), db, nil, catalog.HostCredentials{}, nil, FetchModelsRequest{
		Kind: KindEmbed, Dialect: "openai", BaseURL: srv.URL, APIKey: "sk-test",
	})
	if err != nil || fRes.Source != "endpoint" || len(fRes.Models) != 2 {
		t.Fatalf("FetchModels endpoint = %+v (%v)", fRes, err)
	}
	wrote, err := ReplaceProtocols(db, KindEmbed, "missing-unit", "m-alpha", []ProtocolRow{{Protocol: "openai", State: StateOK, StateAt: now}})
	if err != nil || wrote {
		t.Fatalf("ReplaceProtocols cho target không tồn tại phải trả wrote=false, nhận (%v,%v)", wrote, err)
	}
}

func TestQA742UnitCoolingChiBaoKhiTatCaActiveNghi(t *testing.T) {
	u := ScanUnit{
		UnitID:    "cluster:gemini:abc",
		IsCluster: true,
		Members: []ResolvedMember{
			{ID: "m1"},
			{ID: "m2"},
			{ID: "m3"},
		},
	}
	cool := map[string]int64{"m1": 5000}
	fn := func(id string) (bool, int64) {
		v := cool[id]
		return v > 0, v
	}

	// 1/3 active cooling -> 0.
	if got := UnitCooling(u, nil, fn); got != 0 {
		t.Fatalf("1/3 active cooling = %d, muốn 0", got)
	}
	// 3/3 active cooling -> min(until).
	cool["m2"] = 3000
	cool["m3"] = 7000
	if got := UnitCooling(u, nil, fn); got != 3000 {
		t.Fatalf("3/3 active cooling = %d, muốn 3000", got)
	}
	// m3 bị tắt (không cooling), chỉ m1 + m2 active và cả hai đều cooling -> min(5000, 4000) = 4000.
	cool["m2"] = 4000
	delete(cool, "m3")
	if got := UnitCooling(u, []string{"m3"}, fn); got != 4000 {
		t.Fatalf("1 disabled + 2/2 active cooling = %d, muốn 4000", got)
	}
	// Tắt hết cả 3 (0 active) -> 0.
	if got := UnitCooling(u, []string{"m1", "m2", "m3"}, fn); got != 0 {
		t.Fatalf("0 active = %d, muốn 0", got)
	}
}
