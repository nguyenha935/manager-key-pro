package extraprov

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func normBaseURL(raw string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(raw)), "/")
}

func clusterSig(c catalog.ConfigCredential) string {
	h := sha256.New()
	write := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	write(strings.ToLower(strings.TrimSpace(c.Provider)))
	write(strings.ToLower(strings.TrimSpace(c.Kind)))
	write(normBaseURL(c.BaseURL))
	write(strings.Trim(strings.TrimSpace(c.Prefix), "/"))

	hdrs := CleanHeaders(c.Headers)
	hKeys := make([]string, 0, len(hdrs))
	for k := range hdrs {
		hKeys = append(hKeys, k)
	}
	sort.Strings(hKeys)
	for _, k := range hKeys {
		write("H:" + strings.ToLower(k) + "=" + hdrs[k])
	}

	models := make([]string, 0, len(c.Models))
	for _, m := range c.Models {
		n := strings.TrimSpace(m.Name)
		a := strings.TrimSpace(m.Alias)
		if n != "" {
			models = append(models, n+"=>"+a)
		}
	}
	sort.Strings(models)
	for _, m := range models {
		write("M:" + m)
	}

	excl := make([]string, 0, len(c.Excluded))
	for _, e := range c.Excluded {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			excl = append(excl, e)
		}
	}
	sort.Strings(excl)
	for _, e := range excl {
		write("X:" + e)
	}

	return hex.EncodeToString(h.Sum(nil)[:6])
}

// clusterPrefix mở đầu mã của một cụm CPA.
const clusterPrefix = "cluster:"

// BuildCPAScanUnits gom các credential CPA đang bật có cùng chữ ký cấu hình
// (>=2 khoá) thành một ScanUnit cụm "cluster:<provider>:<sig12>" (Phương án 5B).
// Nhóm chỉ có 1 khoá giữ nguyên UnitID = cred.ID để tương thích ngược tuyệt đối.
func BuildCPAScanUnits(host catalog.HostCredentials) []ScanUnit {
	type bucket struct {
		sig   string
		creds []catalog.ConfigCredential
	}
	index := map[string]int{}
	var buckets []bucket
	for _, c := range host.Credentials {
		if c.Disabled {
			continue
		}
		sig := clusterSig(c)
		if i, ok := index[sig]; ok {
			buckets[i].creds = append(buckets[i].creds, c)
		} else {
			index[sig] = len(buckets)
			buckets = append(buckets, bucket{sig: sig, creds: []catalog.ConfigCredential{c}})
		}
	}

	out := make([]ScanUnit, 0, len(buckets))
	for _, b := range buckets {
		first := b.creds[0]
		unitID := first.ID
		isCluster := len(b.creds) >= 2
		if isCluster {
			unitID = clusterPrefix + first.Provider + ":" + b.sig
		}
		pri := first.Priority
		members := make([]ResolvedMember, 0, len(b.creds))
		for _, c := range b.creds {
			if c.Priority > pri {
				pri = c.Priority
			}
			lbl := MaskKey(c.APIKey)
			if lbl == "" {
				lbl = c.ID
			}
			members = append(members, ResolvedMember{
				ID:       c.ID,
				Provider: c.Provider,
				Label:    lbl,
				APIKey:   c.APIKey,
				ProxyURL: firstNonEmpty(c.ProxyURL, host.ProxyURL),
				Headers:  CleanHeaders(c.Headers),
			})
		}
		out = append(out, ScanUnit{
			UnitID:    unitID,
			IsCluster: isCluster,
			IsOwn:     false,
			Provider:  first.Provider,
			Kind:      first.Kind,
			BaseURL:   strings.TrimRight(strings.TrimSpace(first.BaseURL), "/"),
			ProxyURL:  firstNonEmpty(first.ProxyURL, host.ProxyURL),
			Prefix:    strings.Trim(strings.TrimSpace(first.Prefix), "/"),
			Headers:   CleanHeaders(first.Headers),
			Models:    first.Models,
			Excluded:  first.Excluded,
			Priority:  pri,
			Members:   members,
		})
	}
	return out
}

// MatchModel kiểm tên model khách gọi có khớp model exposed của một đơn vị hay
// không theo đúng luật ForceModelPrefix của CPA 8.1.2 (commit 85225381).
func MatchModel(prefix string, forcePrefix bool, exposed, requested string) bool {
	exposed = strings.TrimSpace(exposed)
	requested = strings.TrimSpace(requested)
	if exposed == "" || requested == "" {
		return false
	}
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return strings.EqualFold(exposed, requested)
	}
	if strings.EqualFold(prefix+"/"+exposed, requested) {
		return true
	}
	if !forcePrefix && strings.EqualFold(exposed, requested) {
		return true
	}
	return false
}

// ExposedNames trả các tên model khách có thể gọi cho một model khai trên đơn vị.
func ExposedNames(prefix string, forcePrefix bool, exposed string) []string {
	exposed = strings.TrimSpace(exposed)
	if exposed == "" {
		return nil
	}
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return []string{exposed}
	}
	if forcePrefix {
		return []string{prefix + "/" + exposed}
	}
	return []string{exposed, prefix + "/" + exposed}
}

// IsExcluded kiểm một tên model có nằm trong danh sách excluded-models không.
func IsExcluded(excluded []string, model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" || len(excluded) == 0 {
		return false
	}
	for _, pat := range excluded {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == "" {
			continue
		}
		if p == m {
			return true
		}
		if strings.ContainsAny(p, "*?[") {
			if ok, err := path.Match(p, m); err == nil && ok {
				return true
			}
		}
	}
	return false
}

// ActiveMembers lọc ra các khoá thành viên đang bật (không nằm trong disabledMembers).
func ActiveMembers(u ScanUnit, disabledMembers []string) []ResolvedMember {
	if len(u.Members) == 0 {
		return nil
	}
	if len(disabledMembers) == 0 {
		out := make([]ResolvedMember, len(u.Members))
		copy(out, u.Members)
		return out
	}
	blocked := make(map[string]bool, len(disabledMembers))
	for _, id := range disabledMembers {
		blocked[id] = true
	}
	out := make([]ResolvedMember, 0, len(u.Members))
	for _, m := range u.Members {
		if !blocked[m.SwitchID()] {
			out = append(out, m)
		}
	}
	return out
}

// MemberStatus trả mã nói ĐÚNG bên có lỗi. Google báo khoá sai, khoá hết hạn bằng 400
// "API key not valid", và Cloudflare trả 400 "Authentication failed". Đọc nguyên mã
// 400 là đổ cho thân request của khách: khách nhận lỗi trong khi khoá tốt nằm không,
// và lần gọi thử dừng ở khoá chết.
//
// So PHẦN ĐẦU của câu, không tìm khắp câu: nhà cung cấp hay chép giá trị khách gửi
// vào câu lỗi, nên khách viết cụm từ ấy vào một trường là cho nghỉ được khoá.
func MemberStatus(status int, message string) int {
	if status != http.StatusBadRequest {
		return status
	}
	msg := strings.ToLower(strings.TrimSpace(message))
	for _, đầu := range [...]string{"api key not valid", "api key expired", "invalid api key", "authentication failed", "authentication error"} {
		if strings.HasPrefix(msg, đầu) {
			return http.StatusUnauthorized
		}
	}
	return status
}

// IsRetryableMemberFailure xác định mã lỗi thuộc về KHOÁ cụ thể hay lỗi tạm thời.
func IsRetryableMemberFailure(status int) bool {
	return status == 0 || status == 401 || status == 402 || status == 403 || status == 429 || status >= 500
}

// ProbeMembers chạy hàm dò fn lần lượt trên các khoá thành viên đang bật của
// đơn vị (tối đa MaxProbeMembers = 3 khoá), dừng ngay khi thành công hoặc gặp
// mã lỗi không phụ thuộc khoá (400/404/405/422).
func ProbeMembers(u ScanUnit, disabledMembers []string, fn func(m ResolvedMember) (status int, ok bool)) (tried int, lastStatus int, ok bool) {
	active := ActiveMembers(u, disabledMembers)
	limit := len(active)
	if limit > MaxProbeMembers {
		limit = MaxProbeMembers
	}
	for i := 0; i < limit; i++ {
		tried++
		st, good := fn(active[i])
		lastStatus = st
		if good {
			return tried, st, true
		}
		if !IsRetryableMemberFailure(st) {
			return tried, st, false
		}
	}
	return tried, lastStatus, false
}

// BuildMemberViews dựng danh sách TargetMemberView cho giao diện kiểm soát khoá lẻ (5B).
func BuildMemberViews(u ScanUnit, targetEnabled bool, disabledMembers []string, isCooling func(credID string) bool) []TargetMemberView {
	if len(u.Members) == 0 {
		return nil
	}
	blocked := make(map[string]bool, len(disabledMembers))
	for _, id := range disabledMembers {
		blocked[id] = true
	}
	out := make([]TargetMemberView, 0, len(u.Members))
	for _, m := range u.Members {
		cool := false
		if isCooling != nil {
			cool = isCooling(m.ID)
		}
		out = append(out, TargetMemberView{
			CredentialID: m.ID,
			Label:        m.Label,
			Enabled:      targetEnabled && !blocked[m.SwitchID()],
			Cooling:      cool,
		})
	}
	return out
}

// UnitCooling trả mốc (ms) sớm nhất một đơn vị (cụm hoặc nguồn) hết nghỉ khi
// TẤT CẢ thành viên đang bật (ActiveMembers) đều đang cooling; nếu còn ít nhất
// một thành viên active không cooling hoặc không có thành viên active nào thì
// trả 0. Dùng chung cho embed, rerank và live để không báo "đang nghỉ" giả ở
// cấp cụm khi chỉ 1/N khoá bị cooling.
func UnitCooling(u ScanUnit, disabledMembers []string, coolingFn func(id string) (bool, int64)) int64 {
	if coolingFn == nil {
		return 0
	}
	active := ActiveMembers(u, disabledMembers)
	if len(active) == 0 {
		return 0
	}
	var soonest int64
	for _, m := range active {
		busy, until := coolingFn(m.ID)
		if !busy {
			return 0
		}
		if until > 0 && (soonest == 0 || until < soonest) {
			soonest = until
		}
	}
	return soonest
}

func parseDisabledMembers(raw string) []string {
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	return NormalizeStrings(list)
}

func encodeDisabledMembers(list []string) string {
	norm := NormalizeStrings(list)
	sort.Strings(norm)
	b, err := json.Marshal(norm)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// SyncTargets đồng bộ danh sách (unit_id, model) vừa quét vào extra_targets
// trong một giao dịch duy nhất theo Phương án 5B và QA-73-1.
func SyncTargets(db *store.DB, kind string, desired []DesiredTarget, unitsByID map[string]ScanUnit, at int64) (SyncResult, error) {
	if db == nil {
		return SyncResult{}, fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	var res SyncResult
	staying := make(map[[2]string]bool, len(desired))
	for _, d := range desired {
		staying[[2]string{d.UnitID, d.Model}] = true
	}
	errTx := db.Tx(func(tx *sql.Tx) error {
		for _, d := range desired {
			var oldUpstream, oldDialect, oldRawDisabled string
			errExist := tx.QueryRow(`
				SELECT upstream, dialect, disabled_members
				  FROM extra_targets
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				kind, d.UnitID, d.Model).Scan(&oldUpstream, &oldDialect, &oldRawDisabled)

			if errors.Is(errExist, sql.ErrNoRows) {
				state := StatePending
				if d.Dialect == "" {
					state = StateUnsupported
				}
				var stateAt int64
				var httpStatus, dims, usageRep int
				var detail string
				enabled := 1
				var disabledMembers []string
				var okLegacyUnitID string

				if u, hasU := unitsByID[d.UnitID]; hasU && u.IsCluster && !u.IsOwn {
					type leg struct {
						unitID, upstream, dialect, state, detail string
						stateAt                                  int64
						httpStatus, dims, usageRep, enabled      int
					}
					var legs []leg
					for _, m := range u.Members {
						var l leg
						errL := tx.QueryRow(`
							SELECT unit_id, upstream, dialect, state, state_at, http_status, detail, dims, usage_reported, enabled
							  FROM extra_targets
							 WHERE kind = ? AND unit_id = ? AND model = ?`,
							kind, m.ID, d.Model).Scan(
							&l.unitID, &l.upstream, &l.dialect, &l.state, &l.stateAt,
							&l.httpStatus, &l.detail, &l.dims, &l.usageRep, &l.enabled)
						if errL == nil {
							legs = append(legs, l)
						}
					}
					if len(legs) > 0 {
						enabled = 0
						for _, l := range legs {
							if l.enabled == 1 {
								enabled = 1
							}
						}
						if enabled == 1 {
							for _, l := range legs {
								if l.enabled == 0 {
									disabledMembers = append(disabledMembers, l.unitID)
								}
							}
						}
						for _, l := range legs {
							if l.state == StateOK && l.upstream == d.Upstream && l.dialect == d.Dialect && l.stateAt >= stateAt {
								state = StateOK
								stateAt = l.stateAt
								httpStatus = l.httpStatus
								detail = l.detail
								dims = l.dims
								usageRep = l.usageRep
								okLegacyUnitID = l.unitID
							}
						}
					}
				}
				if u, hasU := unitsByID[d.UnitID]; hasU && !u.IsOwn && enabled == 1 && len(disabledMembers) == 0 {
					off, members, errOff := inheritedSwitch(tx, kind, d, u, at, staying)
					if errOff != nil {
						return errOff
					}
					disabledMembers = members
					if off {
						enabled = 0
					}
				}

				if _, err := tx.Exec(`
					INSERT INTO extra_targets
						(kind, unit_id, model, upstream, provider, dialect, detected_by,
						 state, state_at, http_status, detail, dims, usage_reported, enabled, disabled_members, seen_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					kind, d.UnitID, d.Model, d.Upstream, d.Provider, d.Dialect, d.DetectedBy,
					state, stateAt, httpStatus, detail, dims, usageRep, enabled, encodeDisabledMembers(disabledMembers), at); err != nil {
					return fmt.Errorf("chèn extra_targets (%s,%s,%s): %w", kind, d.UnitID, d.Model, err)
				}
				if okLegacyUnitID != "" {
					if _, err := tx.Exec(`
						INSERT OR IGNORE INTO extra_protocols
							(kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
						SELECT kind, ?, model, protocol, state, http_status, detail, dims, state_at
						  FROM extra_protocols
						 WHERE kind = ? AND unit_id = ? AND model = ?`,
						d.UnitID, kind, okLegacyUnitID, d.Model); err != nil {
						return fmt.Errorf("kế thừa extra_protocols cho cụm %s: %w", d.UnitID, err)
					}
				}
				res.Added++
				continue
			}
			if errExist != nil {
				return fmt.Errorf("đọc extra_targets: %w", errExist)
			}

			curDisabled := parseDisabledMembers(oldRawDisabled)
			var prunedDisabled []string
			if u, hasU := unitsByID[d.UnitID]; hasU {
				for _, mid := range curDisabled {
					// Khoá mượn của nguồn riêng biến mất khi nguồn cho mượn tắt, rồi về
					// lại với đúng mã ấy: bỏ mã nó ở đây là bật lại khoá đã tắt.
					if u.IsOwn || u.ContainsMember(mid) {
						prunedDisabled = append(prunedDisabled, mid)
					}
				}
			}
			if oldUpstream != d.Upstream || oldDialect != d.Dialect {
				state := StatePending
				if d.Dialect == "" {
					state = StateUnsupported
				}
				if _, err := tx.Exec(`
					UPDATE extra_targets
					   SET upstream = ?, provider = ?, dialect = ?, detected_by = ?,
					       state = ?, state_at = 0, http_status = 0, detail = '', dims = 0, usage_reported = 0,
					       disabled_members = ?, seen_at = ?
					 WHERE kind = ? AND unit_id = ? AND model = ?`,
					d.Upstream, d.Provider, d.Dialect, d.DetectedBy,
					state, encodeDisabledMembers(prunedDisabled), at,
					kind, d.UnitID, d.Model); err != nil {
					return err
				}
				if _, err := tx.Exec(`DELETE FROM extra_protocols WHERE kind = ? AND unit_id = ? AND model = ?`,
					kind, d.UnitID, d.Model); err != nil {
					return err
				}
			} else {
				if _, err := tx.Exec(`
					UPDATE extra_targets
					   SET provider = ?, detected_by = ?, disabled_members = ?, seen_at = ?
					 WHERE kind = ? AND unit_id = ? AND model = ?`,
					d.Provider, d.DetectedBy, encodeDisabledMembers(prunedDisabled), at,
					kind, d.UnitID, d.Model); err != nil {
					return err
				}
			}
			res.Updated++
		}

		if errKeep := keepOwnSwitches(tx, kind, unitsByID, at); errKeep != nil {
			return errKeep
		}
		delRes, errDel := tx.Exec(`DELETE FROM extra_targets WHERE kind = ? AND seen_at < ?`, kind, at)
		if errDel != nil {
			return errDel
		}
		if n, _ := delRes.RowsAffected(); n > 0 {
			res.Removed = int(n)
		}
		if _, err := tx.Exec(`
			DELETE FROM extra_protocols
			 WHERE kind = ?
			   AND NOT EXISTS (
			       SELECT 1 FROM extra_targets t
			        WHERE t.kind = extra_protocols.kind
			          AND t.unit_id = extra_protocols.unit_id
			          AND t.model = extra_protocols.model
			   )`, kind); err != nil {
			return err
		}
		return nil
	})
	if errTx != nil {
		return SyncResult{}, errTx
	}
	res.Total = len(desired)
	return res, nil
}

// inheritedSwitch đọc công tắc của người vận hành trên hàng mà đơn vị CPA mới này
// thay thế.
//
// Mã của một cụm CPA băm từ chính khối cấu hình của nó, nên thêm một model, một bí
// danh hay một header là mọi hàng của khối ấy thành hàng mới. Không thừa hưởng thì
// model đã tắt tự bật lại và lưu lượng quay về credential người vận hành đã loại.
//
// Hàng bị thay là hàng cùng nhà cung cấp, cùng model mà lần quét này không còn thấy.
// Cụm mới đã có hàng tiền thân (một cụm, hay chính khoá của nó) thì hàng của một khoá LẺ
// ngoài cụm không kéo cụm tắt theo. Còn lại không tách được hàng nào của khối nào thì tắt
// thắng, vì một model tắt nhầm nhìn thấy được trên trang và bật lại được, còn tiền đã
// tiêu trên credential đã loại thì không lấy lại được.
func inheritedSwitch(tx *sql.Tx, kind string, d DesiredTarget, u ScanUnit, at int64, staying map[[2]string]bool) (off bool, disabled []string, err error) {
	rows, err := tx.Query(`
		SELECT unit_id, enabled, disabled_members FROM extra_targets
		 WHERE kind = ? AND model = ? AND provider = ? AND seen_at < ?`, kind, d.Model, d.Provider, at)
	if err != nil {
		return false, nil, fmt.Errorf("đọc công tắc cũ của %s: %w", d.Model, err)
	}
	defer func() { _ = rows.Close() }()
	var offUnits []string
	explained := false
	for rows.Next() {
		var unitID, raw string
		var enabled int
		if err = rows.Scan(&unitID, &enabled, &raw); err != nil {
			return false, nil, fmt.Errorf("đọc công tắc cũ của %s: %w", d.Model, err)
		}
		if staying[[2]string{unitID, d.Model}] {
			continue
		}
		explained = explained || (u.IsCluster && strings.HasPrefix(unitID, clusterPrefix)) || u.ContainsMember(unitID)
		if enabled == 0 {
			offUnits = append(offUnits, unitID)
		}
		for _, id := range parseDisabledMembers(raw) {
			if u.ContainsMember(id) {
				disabled = append(disabled, id)
			}
		}
	}
	if err = rows.Err(); err != nil {
		return false, nil, fmt.Errorf("duyệt công tắc cũ của %s: %w", d.Model, err)
	}
	for _, id := range offUnits {
		loneStranger := !strings.HasPrefix(id, clusterPrefix) && !u.ContainsMember(id)
		off = off || !explained || !loneStranger
	}
	return off || (len(disabled) > 0 && len(ActiveMembers(u, disabled)) == 0), disabled, nil
}

// keepOwnSwitches giữ hàng có công tắc của nguồn riêng còn khai mà lần quét này không
// thấy: nguồn đang tắt, hay khoá mượn của nó đang tắt. Bật nguồn lại thì công tắc vẫn
// như người vận hành để.
func keepOwnSwitches(tx *sql.Tx, kind string, unitsByID map[string]ScanUnit, at int64) error {
	rows, err := tx.Query(`SELECT id FROM extra_sources WHERE kind = ?`, kind)
	if err != nil {
		return fmt.Errorf("đọc nguồn riêng: %w", err)
	}
	var hidden []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return fmt.Errorf("đọc nguồn riêng: %w", err)
		}
		if _, seen := unitsByID[id]; !seen {
			hidden = append(hidden, id)
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("duyệt nguồn riêng: %w", err)
	}
	for _, id := range hidden {
		if _, err = tx.Exec(`
			UPDATE extra_targets SET seen_at = ?
			 WHERE kind = ? AND unit_id = ? AND (enabled = 0 OR disabled_members NOT IN ('', '[]'))`, at, kind, id); err != nil {
			return fmt.Errorf("giữ công tắc của nguồn %s: %w", id, err)
		}
	}
	return nil
}

// SetMemberEnabled bật hoặc tắt đúng MỘT khoá của đơn vị cho một model.
//
// Tách khỏi SetEnabled vì khoá riêng đầu tiên của một nguồn mang cùng mã với nguồn: chỉ có
// mã thì không biết người vận hành gạt công tắc của khoá ấy hay của cả model, và SetEnabled
// hiểu là cả model.
func SetMemberEnabled(db *store.DB, kind string, units []ScanUnit, id, model string, enabled bool) error {
	if db == nil {
		return fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	id, model = strings.TrimSpace(id), strings.TrimSpace(model)
	if id == "" || model == "" {
		return fmt.Errorf("%w: thiếu credential_id hoặc model", ErrInvalid)
	}
	return db.Tx(func(tx *sql.Tx) error { return setMemberTx(tx, kind, units, id, model, enabled) })
}

// SetEnabled bật hoặc tắt cả một đơn vị (unit_id). Mã không phải của đơn vị nào mà là của
// một khoá thì bật tắt đúng khoá ấy, như SetMemberEnabled.
func SetEnabled(db *store.DB, kind string, units []ScanUnit, id, model string, enabled bool) error {
	if db == nil {
		return fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	id = strings.TrimSpace(id)
	model = strings.TrimSpace(model)
	if id == "" || model == "" {
		return fmt.Errorf("%w: thiếu credential_id hoặc model", ErrInvalid)
	}
	return db.Tx(func(tx *sql.Tx) error {
		var rawDisabled string
		errRow := tx.QueryRow(`
			SELECT disabled_members FROM extra_targets
			 WHERE kind = ? AND unit_id = ? AND model = ?`, kind, id, model).Scan(&rawDisabled)
		if errRow == nil {
			nextDisabled := rawDisabled
			if enabled {
				curDis := parseDisabledMembers(rawDisabled)
				for _, u := range units {
					if u.UnitID == id && len(u.Members) > 0 && len(ActiveMembers(u, curDis)) == 0 {
						nextDisabled = "[]"
						break
					}
				}
			}
			_, err := tx.Exec(`
				UPDATE extra_targets SET enabled = ?, disabled_members = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				boolToInt(enabled), nextDisabled, kind, id, model)
			return err
		}
		if !errors.Is(errRow, sql.ErrNoRows) {
			return errRow
		}
		return setMemberTx(tx, kind, units, id, model, enabled)
	})
}

func setMemberTx(tx *sql.Tx, kind string, units []ScanUnit, id, model string, enabled bool) error {
	for _, u := range units {
		i := slices.IndexFunc(u.Members, func(m ResolvedMember) bool { return m.ID == id })
		if i < 0 {
			continue
		}
		switchID := u.Members[i].SwitchID()
		var curEn int
		var rawDis string
		errU := tx.QueryRow(`
				SELECT enabled, disabled_members FROM extra_targets
				 WHERE kind = ? AND unit_id = ? AND model = ?`, kind, u.UnitID, model).Scan(&curEn, &rawDis)
		if errors.Is(errU, sql.ErrNoRows) {
			continue
		}
		if errU != nil {
			return errU
		}
		dis := parseDisabledMembers(rawDis)
		var nextEn int
		if enabled {
			if curEn == 0 {
				// Đơn vị đang tắt hẳn: trang hiện mọi khoá đều tắt, nên bật
				// một khoá là CHỈ khoá ấy chạy.
				for _, m := range u.Members {
					dis = append(dis, m.SwitchID())
				}
			}
			dis = slices.DeleteFunc(dis, func(x string) bool { return x == switchID })
			nextEn = 1
		} else {
			if !slices.Contains(dis, switchID) {
				dis = append(dis, switchID)
			}
			nextEn = curEn
			if len(ActiveMembers(u, dis)) == 0 {
				nextEn = 0
			}
		}
		_, err := tx.Exec(`
				UPDATE extra_targets SET enabled = ?, disabled_members = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
			nextEn, encodeDisabledMembers(dis), kind, u.UnitID, model)
		return err
	}
	return store.ErrNotFound
}

// forgetSwitchTx bỏ công tắc của một khoá trên mọi model của nguồn.
func forgetSwitchTx(tx *sql.Tx, kind, unitID, switchID string) error {
	rows, err := tx.Query(`SELECT model, disabled_members FROM extra_targets WHERE kind = ? AND unit_id = ?`, kind, unitID)
	if err != nil {
		return fmt.Errorf("đọc công tắc khoá của nguồn %s: %w", unitID, err)
	}
	next := map[string]string{}
	for rows.Next() {
		var model, raw string
		if err = rows.Scan(&model, &raw); err != nil {
			_ = rows.Close()
			return fmt.Errorf("đọc công tắc khoá của nguồn %s: %w", unitID, err)
		}
		if dis := parseDisabledMembers(raw); slices.Contains(dis, switchID) {
			next[model] = encodeDisabledMembers(slices.DeleteFunc(dis, func(x string) bool { return x == switchID }))
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("duyệt công tắc khoá của nguồn %s: %w", unitID, err)
	}
	for model, dis := range next {
		if _, err = tx.Exec(`UPDATE extra_targets SET disabled_members = ? WHERE kind = ? AND unit_id = ? AND model = ?`,
			dis, kind, unitID, model); err != nil {
			return fmt.Errorf("bỏ công tắc khoá của nguồn %s: %w", unitID, err)
		}
	}
	return nil
}

// TargetExistsTx kiểm hàng (kind, unit_id, model) còn tồn tại trong extra_targets.
func TargetExistsTx(tx *sql.Tx, kind, unitID, model string) (bool, error) {
	var one int
	err := tx.QueryRow(`
		SELECT 1 FROM extra_targets WHERE kind = ? AND unit_id = ? AND model = ?`,
		kind, unitID, model).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ReplaceProtocols thay trọn bộ extra_protocols cho (kind, unit_id, model) khi target còn tồn tại.
func ReplaceProtocols(db *store.DB, kind, unitID, model string, protos []ProtocolRow) (bool, error) {
	wrote := false
	err := db.Tx(func(tx *sql.Tx) error {
		ok, errEx := TargetExistsTx(tx, kind, unitID, model)
		if errEx != nil || !ok {
			return errEx
		}
		if _, err := tx.Exec(`DELETE FROM extra_protocols WHERE kind = ? AND unit_id = ? AND model = ?`,
			kind, unitID, model); err != nil {
			return err
		}
		for _, p := range protos {
			if _, err := tx.Exec(`
				INSERT INTO extra_protocols
					(kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				kind, unitID, model, p.Protocol, p.State, p.HTTPStatus, p.Detail, p.Dims, p.StateAt); err != nil {
				return err
			}
		}
		wrote = true
		return nil
	})
	return wrote, err
}

// UpdateTargetOutcome cập nhật trạng thái dò của một target cùng bộ giao thức trong 1 giao dịch.
func UpdateTargetOutcome(db *store.DB, kind, unitID, model, state string, httpStatus int, detail string, dims int, usageReported bool, stateAt int64, protos []ProtocolRow) error {
	return db.Tx(func(tx *sql.Tx) error {
		ok, errEx := TargetExistsTx(tx, kind, unitID, model)
		if errEx != nil || !ok {
			return errEx
		}
		if _, err := tx.Exec(`
			UPDATE extra_targets
			   SET state = ?, state_at = ?, http_status = ?, detail = ?, dims = ?, usage_reported = ?
			 WHERE kind = ? AND unit_id = ? AND model = ?`,
			state, stateAt, httpStatus, detail, dims, boolToInt(usageReported), kind, unitID, model); err != nil {
			return err
		}
		if protos != nil {
			if _, err := tx.Exec(`DELETE FROM extra_protocols WHERE kind = ? AND unit_id = ? AND model = ?`,
				kind, unitID, model); err != nil {
				return err
			}
			for _, p := range protos {
				if _, err := tx.Exec(`
					INSERT INTO extra_protocols
						(kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					kind, unitID, model, p.Protocol, p.State, p.HTTPStatus, p.Detail, p.Dims, p.StateAt); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ListTargets đọc mọi hàng extra_targets thuộc kind, trừ hàng của nguồn riêng đang
// tắt: hàng ấy chỉ ở lại để giữ công tắc, xem keepOwnSwitches.
func ListTargets(db *store.DB, kind string) ([]TargetRow, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.SQL().Query(`
		SELECT kind, unit_id, model, upstream, provider, dialect, detected_by,
		       state, state_at, http_status, detail, dims, usage_reported, enabled, disabled_members, seen_at
		  FROM extra_targets
		 WHERE kind = ?
		   AND NOT EXISTS (SELECT 1 FROM extra_sources s WHERE s.id = unit_id AND s.disabled = 1)
		 ORDER BY model ASC, provider ASC, unit_id ASC`, kind)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]TargetRow, 0, 16)
	for rows.Next() {
		var r TargetRow
		var ur, en int
		var rawDis string
		if err := rows.Scan(
			&r.Kind, &r.UnitID, &r.Model, &r.Upstream, &r.Provider, &r.Dialect, &r.DetectedBy,
			&r.State, &r.StateAt, &r.HTTPStatus, &r.Detail, &r.Dims, &ur, &en, &rawDis, &r.SeenAt,
		); err != nil {
			return nil, err
		}
		r.UsageReported = ur != 0
		r.Enabled = en != 0
		r.DisabledMembers = parseDisabledMembers(rawDis)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListProtocols đọc toàn bộ extra_protocols của kind, nhóm theo (unit_id, model).
func ListProtocols(db *store.DB, kind string) (map[[2]string][]ProtocolRow, error) {
	out := map[[2]string][]ProtocolRow{}
	if db == nil {
		return out, nil
	}
	rows, err := db.SQL().Query(`
		SELECT unit_id, model, protocol, state, http_status, detail, dims, state_at
		  FROM extra_protocols
		 WHERE kind = ?
		 ORDER BY unit_id, model, protocol`, kind)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p ProtocolRow
		p.Kind = kind
		if err := rows.Scan(&p.UnitID, &p.Model, &p.Protocol, &p.State, &p.HTTPStatus, &p.Detail, &p.Dims, &p.StateAt); err != nil {
			return nil, err
		}
		k := [2]string{p.UnitID, p.Model}
		out[k] = append(out[k], p)
	}
	return out, rows.Err()
}

// ListMarks đọc các model người vận hành đánh dấu tay trong extra_marks.
func ListMarks(db *store.DB, kind string) ([]string, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.SQL().Query(`SELECT model FROM extra_marks WHERE kind = ? ORDER BY model`, kind)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]string, 0, 4)
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetMark thêm hoặc gỡ một model trong extra_marks (chuẩn hoá bằng pricing.Canonical).
func SetMark(db *store.DB, kind, model string, marked bool) error {
	if db == nil {
		return fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	canon := pricing.Canonical(model)
	if canon == "" {
		return fmt.Errorf("%w: thiếu tên model", ErrInvalid)
	}
	if marked {
		_, err := db.SQL().Exec(`
			INSERT INTO extra_marks (kind, model, marked_at) VALUES (?, ?, ?)
			ON CONFLICT(kind, model) DO UPDATE SET marked_at = excluded.marked_at`,
			kind, canon, store.Now())
		return err
	}
	_, err := db.SQL().Exec(`DELETE FROM extra_marks WHERE kind = ? AND model = ?`, kind, canon)
	return err
}
