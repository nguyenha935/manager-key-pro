package systemone

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	errscrub "github.com/nguyenha935/manager-key-pro/internal/scrub"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TỰ DÒ ĐƯỜNG. Model quyết định là một hệ có vài kiểu gọi và vài kiểu liệt kê
// đã biết (tra tài liệu chính chủ ngày 2026-11-24), nên người vận hành chỉ
// điền địa chỉ gốc như TYPESAFE_BASE_URL của SDK, còn plugin thử lần lượt các
// đường đã biết và LƯU đường nào chạy được cho nguồn ấy. Một đường là ba thứ đi
// cùng nhau: địa chỉ, khuôn thân (dialects.go) và kiểu gửi khoá.
//
//	gọi   <gốc>/v1/systemone   System One   TypeSafe, OpenRouter, Vercel, Venice,
//	                                        DigitalOcean, Baseten, Databricks,
//	                                        eu/jev, Microsoft Foundry
//	                                        (<resource>/providers/microsoft)
//	      <gốc>/systemone      System One   gốc đã kèm /v1, OpenCode kiểu cũ
//	      <gốc>/v1/decisions   System One   AI/ML API
//	                           OpenAI       OpenAI Decisions
//	      <gốc>/decisions      cả hai, và Google khi gốc đã kèm /v1beta
//	      <gốc>/v1/scaledown   System One   ScaleDown
//	      <gốc>/v1beta/decisions  Google    Gemini Decisions
//	      <gốc>/run            Cloudflare   Workers AI, model bên thứ ba
//	                                        (typesafe/jev): thân bọc
//	                                        {"model","input"}
//	      <gốc>/run/{model}    System One   Workers AI, model của Cloudflare
//	                                        (@cf/cloudflare/clef)
//	khoá  Authorization: Bearer, api-key (Microsoft Foundry), x-api-key
//	      (ScaleDown), x-goog-api-key (Google)
//	liệt kê <gốc>/v1/models    TypeSafe ({"models":[{name}]}), Vercel
//	      ...?output_modalities=decisions   OpenRouter
//	      ...?type=decision                 Venice
//	      <gốc>/models                      AI/ML API
//	      và các gốc bỏ /v1 ở cuối hoặc bỏ đoạn systemone (OpenCode liệt kê ở
//	      /inference/v1/models)
//
// Luật dò (dial trong serve.go): 404, 405, 400 và 422 là "không phải đường
// này hoặc không phải khuôn này", thử ứng viên kế; 401 và 403 là "không phải
// kiểu gửi khoá này", thử kiểu kế trên cùng địa chỉ, và mọi kiểu đều bị từ
// chối thì dừng (khoá sai); câu trả lời có answers chốt đường; 402, 429, 5xx
// hay không kết nối được là lỗi của nguồn, dừng và lưu đường tạm.

// Trạng thái của đường gọi đã lưu.
const (
	// RouteOK: đường đã trả answers.
	RouteOK = "ok"
	// RouteTentative: đường có thật (không 404/405) nhưng chưa trả answers,
	// thường vì khoá hoặc credit. Lượt gọi thật dùng nó; trả answers thì nâng
	// thành RouteOK.
	RouteTentative = "tentative"
)

// Route là các đường đã dò của một nguồn. Chỉ đúng với BaseURL lúc dò: đổi
// địa chỉ gốc là dò lại.
type Route struct {
	BaseURL string `json:"base_url"`
	CallURL string `json:"call_url"`
	// CallKind là khuôn thân của đường gọi, CallAuth là kiểu gửi khoá.
	CallKind   string `json:"call_kind"`
	CallAuth   string `json:"call_auth"`
	CallState  string `json:"call_state"`
	ListURL    string `json:"list_url"`
	ListKind   string `json:"list_kind"`
	ListAuth   string `json:"list_auth"`
	DetectedAt int64  `json:"detected_at"`
}

// Attempt là một lần thử một đường.
type Attempt struct {
	URL string `json:"url"`
	// Kind và Auth là khuôn thân và kiểu gửi khoá của lần thử gọi; rỗng ở lần
	// thử danh sách.
	Kind   string `json:"kind,omitempty"`
	Auth   string `json:"auth,omitempty"`
	Status int    `json:"status"`
	Note   string `json:"note"`
}

// showURL là địa chỉ để trang quản trị hiện: nguyên văn, trừ phần mật khẩu
// nếu địa chỉ có user:pass. Khác scrub, vốn gỡ hẳn mọi link khỏi câu trả khách.
func showURL(raw string) string {
	return errscrub.ShowAdminURL(raw)
}

func normBase(base string) string {
	return strings.TrimRight(strings.TrimSpace(base), "/")
}

// callCandidate là một ứng viên dò: địa chỉ và khuôn thân.
type callCandidate struct {
	URL  string
	Kind string
}

// callCandidates trả các ứng viên gọi thử, theo thứ tự. Địa chỉ chính chủ của
// nhà đã biết đường thì đường ấy đứng đầu; sau đó đường của nhiều nhà trước,
// cùng một địa chỉ thì khuôn System One trước.
func callCandidates(base string) []callCandidate {
	b := normBase(base)
	// Địa chỉ chính chủ của một nhà đã biết đường: thử đường ấy trước, các đường
	// chung vẫn giữ phía sau phòng khi nhà đổi.
	var first []callCandidate
	if p, ok := extraprov.ProfileForBase(b); ok {
		switch p.ID {
		case extraprov.ProfileGemini:
			first = []callCandidate{{b + "/v1beta/decisions", KindGoogle}}
		case extraprov.ProfileCloudflare:
			first = []callCandidate{{b + "/run/" + modelSlot, KindSystemOne}, {b + "/run", KindCloudflare}}
		case extraprov.ProfileScaleDown:
			first = []callCandidate{{b + "/v1/scaledown", KindSystemOne}}
		}
	}
	list := append(first, []callCandidate{
		{b + "/v1/systemone", KindSystemOne},
		{b + "/systemone", KindSystemOne},
		{b + "/v1/decisions", KindSystemOne},
		{b + "/v1/decisions", KindOpenAI},
		{b + "/decisions", KindSystemOne},
		{b + "/decisions", KindOpenAI},
		{b + "/decisions", KindGoogle},
		{b + "/v1/scaledown", KindSystemOne},
		{b + "/v1beta/decisions", KindGoogle},
		{b + "/run", KindCloudflare},
		{b + "/run/" + modelSlot, KindSystemOne},
	}...)
	seen := map[callCandidate]bool{}
	out := list[:0]
	for _, c := range list {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// modelSlot trong địa chỉ gọi được thay bằng tên model gửi đi, cho các nhà đặt
// model trên đường dẫn (Cloudflare /ai/run/@cf/cloudflare/clef).
const modelSlot = "{model}"

// listRoots trả các gốc để tìm danh sách: chính địa chỉ gốc, bản bỏ /v1 ở
// cuối, và bản bỏ đoạn systemone.
func listRoots(base string) []string {
	b := normBase(base)
	out := []string{b}
	if strings.HasSuffix(b, "/v1") {
		out = append(out, strings.TrimSuffix(b, "/v1"))
	}
	if u, err := url.Parse(b); err == nil && u.Host != "" {
		segs := strings.Split(strings.Trim(u.Path, "/"), "/")
		var kept []string
		for _, s := range segs {
			if s != "" && !strings.EqualFold(s, "systemone") {
				kept = append(kept, s)
			}
		}
		if len(kept) != len(segs) {
			if len(kept) > 0 && kept[len(kept)-1] == "v1" {
				kept = kept[:len(kept)-1]
			}
			u.Path = "/" + strings.Join(kept, "/")
			u.RawQuery, u.Fragment = "", ""
			out = append(out, strings.TrimRight(u.String(), "/"))
		}
	}
	return dedupe(out)
}

// listCandidates trả các địa chỉ danh sách thử, theo thứ tự. Với địa chỉ của
// Google, danh sách Gemini (/v1beta/models, cỡ trang lớn nhất) đứng đầu:
// /v1/models của Google không có model quyết định (28 model, 0 model quyết
// định — đo 2026-12-07). Địa chỉ khác giữ đúng bốn đường như trước.
func listCandidates(base string) []string {
	var out, gemini []string
	for _, r := range listRoots(base) {
		out = append(out,
			r+"/v1/models",
			r+"/v1/models?output_modalities=decisions",
			r+"/v1/models?type=decision",
			r+"/models",
		)
		gemini = append(gemini, r+"/v1beta/models?pageSize=1000")
	}
	if p, ok := extraprov.ProfileForBase(base); ok && p.ID == extraprov.ProfileGemini {
		return dedupe(append(gemini, out...))
	}
	return dedupe(out)
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Cách một danh sách được hiểu.
const (
	// ListTypeSafe: {"models":[{"name":...}]}, khuôn của TypeSafe (và đường
	// /typesafe/v1/models của Vercel). Mọi mục đều là model quyết định.
	ListTypeSafe = "typesafe"
	// ListMarked: danh sách có trường đánh dấu loại model; chỉ giữ mục được
	// đánh dấu là model quyết định.
	ListMarked = "marked"
	// ListUnmarked: danh sách không nói model nào là model quyết định, nên
	// hiện hết. Chỉ dùng khi không đường nào cho danh sách có đánh dấu.
	ListUnmarked = "unmarked"
)

// parsedList là một danh sách đã đọc.
type parsedList struct {
	kind    string
	total   int
	entries []map[string]json.RawMessage
}

// parseList đọc mọi khuôn danh sách đã tra: {"models":[...]}, {"data":[...]}
// và mảng trần. ok=false khi thân không phải danh sách model.
func parseList(data []byte) (parsedList, bool) {
	var obj map[string]json.RawMessage
	var entries []map[string]json.RawMessage
	typesafe := false
	if json.Unmarshal(data, &obj) == nil && obj != nil {
		switch {
		case json.Unmarshal(obj["models"], &entries) == nil && entries != nil:
			typesafe = true
			for _, e := range entries {
				if _, hasName := e["name"]; !hasName {
					typesafe = false
					break
				}
				if _, hasID := e["id"]; hasID {
					typesafe = false
					break
				}
				// Gemini cũng là {"models":[{"name"}]}, nhưng có phương thức.
				if _, gemini := e["supportedGenerationMethods"]; gemini {
					typesafe = false
					break
				}
			}
		case json.Unmarshal(obj["data"], &entries) == nil && entries != nil:
		default:
			return parsedList{}, false
		}
	} else if json.Unmarshal(data, &entries) != nil || entries == nil {
		return parsedList{}, false
	}
	out := parsedList{total: len(entries)}
	if typesafe {
		out.kind, out.entries = ListTypeSafe, entries
		return out, true
	}
	marked := false
	for _, e := range entries {
		if hasMarkerField(e) {
			marked = true
			break
		}
	}
	if !marked {
		out.kind, out.entries = ListUnmarked, entries
		return out, true
	}
	out.kind = ListMarked
	for _, e := range entries {
		if isDecision(e) {
			out.entries = append(out.entries, e)
		}
	}
	return out, true
}

// hasMarkerField nói một mục có trường nào cho biết loại model không.
func hasMarkerField(e map[string]json.RawMessage) bool {
	for _, k := range []string{"api", "type", "architecture", "output_modalities", "modalities", "supportedGenerationMethods"} {
		if _, ok := e[k]; ok {
			return true
		}
	}
	return strings.HasPrefix(entryID(e), "decision-models/")
}

// isDecision nhận ra model quyết định theo mọi dấu hiệu đã đo:
//
//	OpenCode       api.systemone, type "decision", modalities.output ["decision"]
//	OpenRouter     architecture.output_modalities ["decisions"]
//	Vercel         type "evaluation"
//	Venice         type "decision"
//	AI/ML API      type "internal/decisions"
//	Baseten        id bắt đầu bằng decision-models/
//	Google Gemini  supportedGenerationMethods có createDecision
func isDecision(e map[string]json.RawMessage) bool {
	var methods []string
	if json.Unmarshal(e["supportedGenerationMethods"], &methods) == nil {
		for _, m := range methods {
			if m == "createDecision" {
				return true
			}
		}
	}
	var api map[string]json.RawMessage
	if json.Unmarshal(e["api"], &api) == nil {
		if _, ok := api["systemone"]; ok {
			return true
		}
	}
	var t string
	if json.Unmarshal(e["type"], &t) == nil {
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "decision", "decisions", "evaluation", "internal/decisions":
			return true
		}
	}
	var arch struct {
		Output []string `json:"output_modalities"`
	}
	if json.Unmarshal(e["architecture"], &arch) == nil && hasDecision(arch.Output) {
		return true
	}
	var outs []string
	if json.Unmarshal(e["output_modalities"], &outs) == nil && hasDecision(outs) {
		return true
	}
	var mods struct {
		Output []string `json:"output"`
	}
	if json.Unmarshal(e["modalities"], &mods) == nil && hasDecision(mods.Output) {
		return true
	}
	return strings.HasPrefix(entryID(e), "decision-models/")
}

func hasDecision(list []string) bool {
	for _, v := range list {
		if v = strings.ToLower(v); v == "decision" || v == "decisions" {
			return true
		}
	}
	return false
}

// entryID là tên gọi model của một mục: id, hoặc name với khuôn TypeSafe.
func entryID(e map[string]json.RawMessage) string {
	var id string
	if json.Unmarshal(e["id"], &id) == nil && strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id)
	}
	if json.Unmarshal(e["name"], &id) == nil {
		// Gemini gọi tên là models/<tên>; tên gửi đi là phần sau.
		return strings.TrimPrefix(strings.TrimSpace(id), "models/")
	}
	return ""
}

// route đọc đường đã dò của một nguồn; ok=false khi chưa dò hoặc đã đổi địa
// chỉ gốc từ lần dò ấy.
func (s *Service) route(id, base string) (Route, bool) {
	r, ok := s.storedRoute(id)
	if !ok || normBase(r.BaseURL) != normBase(base) {
		return Route{}, false
	}
	return r, true
}

// routeAt là đường đã dò của nguồn, dời sang gốc base của một khoá có địa chỉ
// riêng. Các khoá của một nguồn cùng một nhà, cùng cấu trúc đường; chỉ gốc khác
// (Account ID của Cloudflare, tài nguyên Foundry), nên đường dò bằng khoá này
// dùng được cho khoá kia sau khi thay gốc.
func (s *Service) routeAt(id, base string) (Route, bool) {
	r, ok := s.storedRoute(id)
	if !ok {
		return Route{}, false
	}
	from, to := normBase(r.BaseURL), normBase(base)
	if from == to {
		return r, true
	}
	move := func(u string) (string, bool) {
		if u == "" {
			return "", true
		}
		if !strings.HasPrefix(u, from+"/") && u != from {
			return "", false
		}
		return to + strings.TrimPrefix(u, from), true
	}
	call, okC := move(r.CallURL)
	list, okL := move(r.ListURL)
	if !okC || !okL {
		return Route{}, false
	}
	r.BaseURL, r.CallURL, r.ListURL = to, call, list
	return r, true
}

// storedRoute đọc đường đã dò của nguồn, không so địa chỉ gốc.
func (s *Service) storedRoute(id string) (Route, bool) {
	if s == nil || s.DB == nil {
		return Route{}, false
	}
	var r Route
	err := s.DB.SQL().QueryRow(`
		SELECT base_url, call_url, call_kind, call_auth, call_state, list_url, list_kind, list_auth, detected_at
		  FROM systemone_paths WHERE source_id = ?`, id).
		Scan(&r.BaseURL, &r.CallURL, &r.CallKind, &r.CallAuth, &r.CallState,
			&r.ListURL, &r.ListKind, &r.ListAuth, &r.DetectedAt)
	if errors.Is(err, sql.ErrNoRows) {
		// Đường dò bởi bản #56 nằm ở bảng cũ, và bản ấy chỉ biết khuôn System
		// One với khoá Bearer.
		err = s.DB.SQL().QueryRow(`
			SELECT base_url, call_url, call_state, list_url, list_kind, detected_at
			  FROM systemone_routes WHERE source_id = ?`, id).
			Scan(&r.BaseURL, &r.CallURL, &r.CallState, &r.ListURL, &r.ListKind, &r.DetectedAt)
		if r.CallURL != "" {
			r.CallKind, r.CallAuth = KindSystemOne, AuthBearer
		}
		if r.ListURL != "" {
			r.ListAuth = AuthBearer
		}
	}
	if err != nil {
		return Route{}, false
	}
	return r, true
}

// saveCall lưu đường gọi đã dò của một nguồn. Đổi địa chỉ gốc thì đường danh
// sách cũ cũng không còn đúng.
func (s *Service) saveCall(id, base string, c callCandidate, auth, state string) {
	s.saveRoute(id, base, func(r *Route) {
		r.CallURL, r.CallKind, r.CallAuth, r.CallState = c.URL, c.Kind, auth, state
	})
}

// saveList lưu địa chỉ danh sách đã dò của một nguồn.
func (s *Service) saveList(id, base, listURL, kind, auth string) {
	s.saveRoute(id, base, func(r *Route) { r.ListURL, r.ListKind, r.ListAuth = listURL, kind, auth })
}

func (s *Service) saveRoute(id, base string, set func(*Route)) {
	if s == nil || s.DB == nil || id == "" {
		return
	}
	r, ok := s.route(id, base)
	if !ok {
		r = Route{BaseURL: normBase(base)}
	}
	set(&r)
	r.DetectedAt = store.Now()
	if _, err := s.DB.SQL().Exec(`
		INSERT INTO systemone_paths (source_id, base_url, call_url, call_kind, call_auth, call_state,
		                             list_url, list_kind, list_auth, detected_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(source_id) DO UPDATE SET
			base_url = excluded.base_url, call_url = excluded.call_url, call_kind = excluded.call_kind,
			call_auth = excluded.call_auth, call_state = excluded.call_state, list_url = excluded.list_url,
			list_kind = excluded.list_kind, list_auth = excluded.list_auth, detected_at = excluded.detected_at`,
		id, r.BaseURL, r.CallURL, r.CallKind, r.CallAuth, r.CallState,
		r.ListURL, r.ListKind, r.ListAuth, r.DetectedAt); err != nil {
		logf("lưu đường đã dò của %s: %v", id, err)
	}
}

func (s *Service) forgetRoute(id string) {
	if s == nil || s.DB == nil {
		return
	}
	for _, q := range []string{`DELETE FROM systemone_paths WHERE source_id = ?`,
		`DELETE FROM systemone_routes WHERE source_id = ?`} {
		if _, err := s.DB.SQL().Exec(q, id); err != nil {
			logf("xoá đường đã dò của %s: %v", id, err)
		}
	}
}
