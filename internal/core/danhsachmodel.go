package core

import (
	"bytes"
	"encoding/json"
	"log"
	"slices"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Lọc và hợp nhất danh sách model BẰNG HOOK SẴN CÓ CỦA MÁY CHỦ, không cần bản vá nào.
//
// VÌ SAO BẢN NÀY THAY CHO HOOK model.visible. Bản trước vá thẳng vào mã nguồn
// máy chủ để thêm hook `model.visible`. Bản vá ấy đúng về kỹ thuật nhưng sai về
// lựa chọn: yêu cầu là hạn chế tối đa động chạm vào mã nguồn CPA, và
// `response.intercept_after` mà máy chủ ĐÃ CÓ làm được đúng việc này — kể cả
// hợp nhất model nguồn riêng MKP vào chuẩn OpenAI `GET /v1/models` và
// `GET /v1/models/{model}` vì CPA chạy hook trước bước trích chi tiết một model.
//
// Lý lẽ duy nhất từng dùng để biện hộ cho bản vá là cổng gemini nhận khoá ở
// dạng `?key=` trong chuỗi truy vấn, chỗ không có header nào để đọc. Số đo
// trên một tháng nhật ký thật: dạng ấy xuất hiện ĐÚNG 0 LẦN, trong khi
// `/v1/models` có 6.942 lần và `/v1beta/models` có 10 lần, tất cả bằng header.
// Bỏ một bản vá phải rebase sau mỗi bản mới của upstream, để đổi lấy việc
// không lọc một lối chưa ai đi, là đổi đúng chiều.
//
// Cổng chặn lúc GỌI không hề mất: `request.Admit` vẫn canh danh sách cho phép,
// nên một key gọi model ngoài danh sách vẫn bị chặn. Phần này lo việc key chỉ
// nhìn thấy đúng những model CPA + nguồn riêng MKP mà nó đủ quyền và có nguồn
// sống để gọi.
//
// BỐN ĐIỀU ĐÃ ĐO TRÊN BẢN CHẠY THẬT ngày 2026-09-18, vì cả bốn đều là giả định
// nếu không đo:
//
//  1. Hook nhận đủ thân danh sách model ở cả ba định dạng: `openai`, `claude`
//     và `gemini`, cộng thân riêng của trình khách Codex (1,96 MB).
//  2. Máy chủ đặt hai TÊN KHÁC NHAU cho cùng một thứ: hook request dùng
//     `Headers`, hook response dùng `RequestHeaders`. Bản đầu đọc trượt nên
//     bản đồ tiêu đề luôn rỗng.
//  3. `RequestHeaders` là header GỐC của client, không phải header đã viết lại
//     để gửi lên nhà cung cấp, nên chuỗi key của người gọi còn nguyên trong đó.
//     Ba dạng thấy được: `Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, đúng
//     ba dạng `request.ExtractKey` đã xử lý.
//  4. Hook này KHÔNG chạy `request.intercept_before`, và `Engine.Body` trả
//     `noChange` khi mã request không có trong bộ nhớ, nên một lượt liệt kê
//     model không sinh ra hàng request rỗng nào trong sổ.

// danhSáchModelOut là câu trả lời của hook, khớp pluginapi.ResponseInterceptResponse.
//
// Trường Body là []byte nên json gói nó thành base64, đúng thứ bên kia mong
// đợi. Đừng tự dựng chuỗi JSON cho nó.
type danhSáchModelOut struct {
	Body []byte `json:"Body"`
}

// openAIModelEntry là hình dạng một mục model chuẩn OpenAI khi hợp nhất model
// nguồn riêng của MKP vào GET /v1/models và GET /v1/models/{model}.
type openAIModelEntry struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

// lọcDanhSáchModel trả về (thân trả lời, đã xử lý).
//
// đã xử lý = false ở MỌI đường không chắc chắn, và nơi gọi khi đó đi tiếp
// đường cũ. Danh sách đầy đủ những đường nhường:
//
//   - Không phải lượt liệt kê model (Kind khác "model_list" hoặc có Model).
//   - Lượt đồng bộ nội bộ của chính plugin (X-MKP-Internal-Sync) để bảo vệ host_models.
//   - Không đọc được chuỗi key của người gọi từ header.
//   - Không tra ra key MKP, hoặc lỗi đọc cơ sở dữ liệu.
//   - Thân không phải hình dạng danh sách model nào đã biết.
//   - Sau khi lọc và hợp nhất không bỏ bớt và cũng không thêm mục nào.
//
// Cửa quan trọng nhất là cửa nhận diện người gọi: KHÔNG NHẬN RA KEY MKP THÌ
// KHÔNG LỌC VÀ KHÔNG CHÈN. Lọc sạch khi không biết người gọi là chặn oan mọi
// trình khách, còn nhường là trả về đúng cái máy chủ vẫn trả về từ trước tới giờ.
func (a *App) lọcDanhSáchModel(payload []byte) ([]byte, bool) {
	if a.DB == nil {
		return nil, false
	}
	var in request.InterceptPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil, false
	}
	if in.Kind != "" && in.Kind != "model_list" {
		return nil, false
	}
	// Một lượt thực thi thật LUÔN có model. Cửa này là thứ giữ cho phần dưới
	// không bao giờ đụng vào thân phản hồi của một request thường.
	if in.Model != "" || in.RequestedModel != "" {
		return nil, false
	}
	// Lượt đồng bộ nội bộ catalog.RefreshModels phải thấy nguyên bản danh mục CPA
	// để host_models không bị ô nhiễm bởi model nguồn riêng MKP.
	if headerValue(in.RequestHeaders, catalog.InternalSyncHeader) != "" {
		return nil, false
	}
	plaintext := request.ExtractKey(in.RequestHeaders)
	if plaintext == "" {
		return nil, false
	}
	key, errKey := keys.ByHash(a.DB, crypto.HashKey(plaintext))
	if errKey != nil {
		if !isNotFound(errKey) {
			log.Printf("[mkp] lọc danh sách model: %v", errKey)
		}
		return nil, false
	}

	now := store.Now()
	ownList, errOwn := extraprov.ListServedOwnModels(a.DB, a.readHostCredentials())
	if errOwn != nil {
		log.Printf("[mkp] lọc danh sách model, đọc nguồn riêng: %v", errOwn)
		ownList = nil
	}
	ownByLower := make(map[string]extraprov.ServedOwnModel, len(ownList))
	for _, om := range ownList {
		ownByLower[strings.ToLower(om.Model)] = om
	}

	for _, c := range a.Combo.Book().All() {
		if c.Enabled {
			ownList = append(ownList, extraprov.ServedOwnModel{Model: c.Alias, OwnedBy: pluginOwner, SeenAt: c.UpdatedAt})
		}
	}

	giữ, keyHợpLệ, errLọc := a.bộLọcKhảDụng(key, now, ownByLower)
	if errLọc != nil {
		log.Printf("[mkp] lọc danh sách model, dựng bộ lọc: %v", errLọc)
		return nil, false
	}

	thân, đổi := lọcThânDanhSách(in, giữ, keyHợpLệ, ownList, now)
	if !đổi {
		return nil, false
	}
	ra, errMarshal := json.Marshal(danhSáchModelOut{Body: thân})
	if errMarshal != nil {
		log.Printf("[mkp] lọc danh sách model, gói lại thân: %v", errMarshal)
		return nil, false
	}
	return ra, true
}

// khoáMảngModel là những khoá cấp cao mà máy chủ đặt mảng model vào.
//
// Đo trên bản chạy thật: cổng openai và cổng anthropic dùng "data"; cổng gemini
// và thân riêng của trình khách Codex dùng "models". Không có dạng thứ ba.
var khoáMảngModel = []string{"data", "models"}

// làThânOpenAIChuẩn xác định thân phản hồi là danh sách chuẩn OpenAI
// (GET /v1/models & GET /v1/models/*model), loại trừ Codex CLI, Grok Shell,
// Anthropic và Gemini kể cả khi mảng data rỗng.
func làThânOpenAIChuẩn(in request.InterceptPayload, gốc map[string]json.RawMessage, mục []json.RawMessage) bool {
	if in.SourceFormat != "" && !strings.EqualFold(in.SourceFormat, "openai") {
		return false
	}
	if _, cóModels := gốc["models"]; cóModels {
		return false
	}
	if _, cóFirst := gốc["first_id"]; cóFirst {
		return false
	}
	if _, cóLast := gốc["last_id"]; cóLast {
		return false
	}
	if strings.Contains(strings.ToLower(headerValue(in.RequestHeaders, "User-Agent")), "grok-shell") {
		return false
	}
	if len(mục) > 0 {
		var probe struct {
			APIBackend string `json:"api_backend"`
		}
		if json.Unmarshal(mục[0], &probe) == nil && probe.APIBackend != "" {
			return false
		}
	}
	return true
}

// lọcThânDanhSách giữ lại những phần tử mà key được phép thấy, hợp nhất model
// nguồn riêng MKP trên thân OpenAI chuẩn, và cập nhật first_id/last_id khi lọc
// thân Anthropic.
//
// Giải và gói lại theo json.RawMessage chứ không theo một khuôn cứng: thân của
// máy chủ mang rất nhiều trường riêng của từng cổng, và một khuôn cứng sẽ đánh
// rơi hết những trường nó không khai. Phần tử nào KHÔNG đọc ra được tên thì
// GIỮ LẠI, vì không đọc ra tên là chuyện của hình dạng thân, không phải bằng
// chứng rằng key không được thấy nó.
func lọcThânDanhSách(in request.InterceptPayload, giữMục func(tên string) bool, keyHợpLệ bool, ownList []extraprov.ServedOwnModel, now int64) ([]byte, bool) {
	var gốc map[string]json.RawMessage
	if err := json.Unmarshal(in.Body, &gốc); err != nil {
		return nil, false
	}
	for _, khoá := range khoáMảngModel {
		thô, có := gốc[khoá]
		if !có {
			continue
		}
		trimmed := bytes.TrimSpace(thô)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var mục []json.RawMessage
		if err := json.Unmarshal(trimmed, &mục); err != nil {
			continue
		}
		chènOpenAI := khoá == "data" && keyHợpLệ && len(ownList) > 0 && làThânOpenAIChuẩn(in, gốc, mục)
		if len(mục) == 0 && !chènOpenAI {
			continue
		}

		giữ := make([]json.RawMessage, 0, len(mục)+len(ownList))
		đãCó := map[string]bool{}
		giữCPA := 0
		for _, m := range mục {
			tên := tênModel(m)
			chuẩn := matchName(tên)
			if tên == "" || giữMục(chuẩn) {
				giữ = append(giữ, m)
				giữCPA++
				if chuẩn != "" {
					đãCó[strings.ToLower(chuẩn)] = true
				}
				if tên != "" {
					đãCó[strings.ToLower(tên)] = true
				}
			}
		}

		sốThêm := 0
		if chènOpenAI {
			for _, om := range ownList {
				k := strings.ToLower(om.Model)
				if đãCó[k] {
					continue
				}
				if !giữMục(matchName(om.Model)) {
					continue
				}
				đãCó[k] = true
				created := om.SeenAt / 1000
				if created <= 0 {
					created = now / 1000
				}
				entry, errEntry := json.Marshal(openAIModelEntry{
					ID:      om.Model,
					Object:  "model",
					Created: created,
					OwnedBy: om.OwnedBy,
				})
				if errEntry != nil {
					continue
				}
				giữ = append(giữ, entry)
				sốThêm++
			}
		}

		if giữCPA == len(mục) && sốThêm == 0 {
			return nil, false
		}
		mớiThô, errMảng := json.Marshal(giữ)
		if errMảng != nil {
			return nil, false
		}
		gốc[khoá] = mớiThô

		// Anthropic trả thêm first_id và last_id cạnh data; khi cắt bớt data
		// phải cập nhật lại để khách phân trang không nhận ID đã bị lọc mất.
		if khoá == "data" {
			_, cóFirst := gốc["first_id"]
			_, cóLast := gốc["last_id"]
			if cóFirst || cóLast || strings.EqualFold(in.SourceFormat, "claude") {
				firstID, lastID := "", ""
				if len(giữ) > 0 {
					firstID = tênModel(giữ[0])
					lastID = tênModel(giữ[len(giữ)-1])
				}
				if cóFirst {
					if v, err := json.Marshal(firstID); err == nil {
						gốc["first_id"] = v
					}
				}
				if cóLast {
					if v, err := json.Marshal(lastID); err == nil {
						gốc["last_id"] = v
					}
				}
			}
		}

		ra, errRa := json.Marshal(gốc)
		if errRa != nil {
			return nil, false
		}
		return ra, true
	}
	return nil, false
}

// tênModel đọc tên của một phần tử, thử "id", rồi "name", rồi "slug".
//
// Ba trường vì ba hình dạng đã ĐO trên bản chạy thật:
//
//   - "id": cổng openai và cổng anthropic.
//   - "name": cổng gemini, dạng "models/<tên>", và matchName cắt tiền tố ấy.
//   - "slug": thân riêng của trình khách Codex, tức đường
//     /v1/models?client_version=. Phần tử của nó KHÔNG có "id" cũng không có
//     "name"; nó có "slug" ("gpt-6-astra") kèm "display_name" ("GPT 6.0
//     Astra"). Thiếu trường này thì riêng trình khách Codex thấy đủ 42 model,
//     và đó là 276 lượt trong một tháng nhật ký, không phải một lối vắng.
func tênModel(mục json.RawMessage) string {
	var m struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(mục, &m); err != nil {
		return ""
	}
	for _, v := range []string{m.ID, m.Name, m.Slug} {
		if tên := strings.TrimSpace(v); tên != "" {
			return tên
		}
	}
	return ""
}

// matchName đưa một mã model của máy chủ về đúng dạng danh sách cho phép được
// viết ra.
//
// Hai phép chuẩn hoá, cả hai đều bắt buộc:
//
// Giải nguỵ trang, vì cùng lý do đã ghi ở request.Uncloak: danh sách cho phép
// khớp wildcard hậu tố trên tên thô, nên một key khai ["claude-*"] sẽ thấy MỌI
// model qua tên nguỵ trang của chúng.
//
// Bỏ tiền tố "models/", vì cổng Gemini đặt mã dưới dạng "models/gemini-2.5-pro"
// trong khi người vận hành gõ "gemini-*". Thiếu phép này thì mọi key có danh
// sách cho phép nhìn thấy danh mục Gemini rỗng.
func matchName(model string) string {
	plain, _ := request.Uncloak(strings.TrimPrefix(model, "models/"))
	return plain
}

func gộpỨngViên(cpaCreds []catalog.SourceCred, ownCands []extraprov.OwnCandidate) []catalog.SourceCred {
	if len(ownCands) == 0 {
		return cpaCreds
	}
	out := make([]catalog.SourceCred, 0, len(cpaCreds)+len(ownCands))
	seen := make(map[[2]string]bool, len(cpaCreds)+len(ownCands))
	for _, c := range cpaCreds {
		k := [2]string{strings.ToLower(c.Provider), c.ID}
		if !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	for _, c := range ownCands {
		k := [2]string{strings.ToLower(c.Provider), c.ID}
		if !seen[k] {
			seen[k] = true
			out = append(out, catalog.SourceCred{ID: c.ID, Provider: c.Provider})
		}
	}
	return out
}

// bộLọcKhảDụng dựng phép hỏi "key này CHẠY ĐƯỢC model ấy không" cho một lượt
// liệt kê model. Danh sách model trả cho khách chỉ gồm model khả dụng.
//
// Một model khả dụng khi đủ ba điều, khớp đúng các cổng của lượt gọi thật:
//
//  1. Trạng thái key và chủ key hợp lệ (đồng nhất với Authenticate), và danh
//     sách model của key cho phép nó.
//  2. Có đường trả tiền: một gói trên key phục vụ được nó theo cấu trúc
//     (request.GroupServesModel), hoặc key bật trừ ví.
//  3. Trên đường ấy còn ít nhất một credential CPA hoặc thành viên nguồn riêng
//     MKP đang sống phục vụ model đó mà key được dùng (danh sách nhà cung cấp,
//     credential gán cho key, nguồn của gói).
//
// KHÔNG xét gì tạm thời: hạn mức đang hết, trần trên nguồn, credential đang
// cooldown hay vừa lỗi 503. Những thứ ấy gọi lại là qua; để model biến mất vì
// chúng là sai (người vận hành chốt 2026-11-26). Rpm cũng không xét.
//
// Model CPA chưa có bằng chứng nguồn nào (chưa ai gọi, bản đồ chưa có) thì xét
// bằng nhà cung cấp ghi trong host_models; nguồn riêng MKP luôn giải trực tiếp
// từ extra_sources/extra_targets mà không bị vết model_sources của nguồn riêng
// che khuất nhánh CPA trên các model kép.
func (a *App) bộLọcKhảDụng(key keys.Key, now int64, ownByLower map[string]extraprov.ServedOwnModel) (func(tên string) bool, bool, error) {
	pk := policy.Key{ID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt, AllowedModels: key.AllowedModels}
	if !policy.CheckKeyStatus(pk, now).Allowed {
		return func(string) bool { return false }, false, nil
	}
	if user, errUser := account.ByID(a.DB, key.UserID); errUser == nil {
		if !policy.CheckUserStatus(user.Status).Allowed {
			return func(string) bool { return false }, false, nil
		}
	} else if isNotFound(errUser) {
		return func(string) bool { return false }, false, nil
	} else {
		return nil, false, errUser
	}

	rows, err := plans.List(a.DB, key.ID)
	if err != nil {
		return nil, false, err
	}
	groups := plans.GroupsFrom(key.ID, rows)
	bindings, err := scheduler.ListBindings(a.DB, key.ID)
	if err != nil {
		return nil, false, err
	}
	nguồnCPA, biếtCPA, err := catalog.CPAModelSources(a.DB, now)
	if err != nil {
		return nil, false, err
	}
	gợiÝ, chủ := map[string]string{}, map[string]string{}
	if hostModels, errHM := catalog.ServedModels(a.DB); errHM == nil {
		for _, m := range hostModels {
			chủ[strings.ToLower(m.Model)] = m.OwnedBy
			if m.ProviderHint != "" {
				gợiÝ[m.Model] = m.ProviderHint
			}
		}
	}
	theoNhàCC := map[string][]catalog.SourceCred{}

	// xétModel hỏi một model có chạy được không khi khách gọi nó bằng tênGọi: danh sách model của
	// key và của gói xét tên gọi, còn nguồn thì xét model thật.
	xétModel := func(tênGọi, tên string) bool {
		cpaCreds, đãBiếtCPA := nguồnCPA[tên], biếtCPA[tên]
		if !đãBiếtCPA {
			if p := gợiÝ[tên]; p != "" {
				ds, có := theoNhàCC[p]
				if !có {
					ds, _ = catalog.LiveCredsOfProviders(a.DB, []string{p})
					theoNhàCC[p] = ds
				}
				cpaCreds, đãBiếtCPA = ds, len(ds) > 0
			}
		}
		ownInfo, inOwn := ownByLower[strings.ToLower(tên)]
		creds := gộpỨngViên(cpaCreds, ownInfo.Candidates)
		đãBiết := đãBiếtCPA || inOwn

		chạyĐược := func(lọc func(provider, id string) bool) bool {
			if !đãBiết {
				return true
			}
			for _, c := range creds {
				if lọc != nil && !lọc(c.Provider, c.ID) {
					continue
				}
				if scheduler.UsableByKey(key.AllowedProviders, bindings,
					scheduler.Candidate{ID: c.ID, Provider: c.Provider}) {
					return true
				}
			}
			return false
		}
		for _, g := range groups {
			ok, lọc, errG := request.GroupServesModel(a.DB, g, tênGọi, now)
			if errG != nil {
				// Đọc hỏng thì không ẩn: ẩn nhầm là khách mất một model đang chạy.
				log.Printf("[mkp] lọc danh sách model, xét gói %s: %v", g.ID, errG)
				return true
			}
			if ok && chạyĐược(lọc) {
				return true
			}
		}
		return key.OverflowToWallet && chạyĐược(nil)
	}
	return func(tên string) bool {
		if len(policy.AllowedModels(pk, []string{tên})) != 1 || a.comboĐãGỡ(tên, chủ[strings.ToLower(tên)]) {
			return false
		}
		if đích := a.Combo.Targets(tên); len(đích) > 0 {
			return slices.ContainsFunc(đích, func(m string) bool { return xétModel(tên, m) })
		}
		return xétModel(tên, tên)
	}, true, nil
}
