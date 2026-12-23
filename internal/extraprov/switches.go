package extraprov

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// CÔNG TẮC CỦA NGƯỜI VẬN HÀNH QUA CÁC LẦN QUÉT.
//
// Một hàng extra_targets mang hai thứ. Kết quả quét dựng lại được từ cấu hình bất cứ lúc
// nào. Công tắc (enabled của cả đơn vị, disabled_members của từng khoá) thì không: mất nó là
// lưu lượng lặng lẽ quay về credential người vận hành đã loại. Nên mỗi lần quét, công tắc
// của mọi hàng được tính riêng ở đây, theo hai luật:
//
//   - công tắc của một KHOÁ đi theo khoá, dù khoá đứng một mình, vào cụm, đổi cụm hay vắng
//     mặt một thời gian;
//   - công tắc của cả đơn vị đi theo khối cấu hình, kể cả khi khối được sửa, vì mã của một cụm
//     CPA băm từ chính khối ấy: thêm một model hay một header là thành cụm khác.
//
// Khi không tách được thì tắt thắng: một model tắt nhầm nhìn thấy được trên trang và bật lại
// được, còn tiền đã tiêu trên credential đã loại thì không lấy lại được.
//
// Hàng lần quét không thấy mà còn công tắc chưa giao cho hàng nào thì ở lại với seen_at = 0,
// dấu "đang vắng mặt": không hiện trên trang, không vào hàng đợi gọi thử.

// switchRow là công tắc của một hàng extra_targets.
type switchRow struct {
	unitID, model, provider string
	off                     bool
	disabled                []string
	absent                  bool
}

func (r switchRow) key() [2]string { return [2]string{r.unitID, r.model} }

// offByKey nói hàng của một khoá đứng một mình đang tắt vì chính khoá ấy bị tắt trong một
// cụm, chứ không phải vì người vận hành tắt cả model.
func (r switchRow) offByKey() bool { return r.off && slices.Contains(r.disabled, r.unitID) }

func (r *switchRow) disable(ids ...string) { r.disabled = NormalizeStrings(append(r.disabled, ids...)) }

// loadSwitches đọc công tắc của mọi hàng thuộc kind.
func loadSwitches(tx *sql.Tx, kind string) ([]switchRow, error) {
	rows, err := tx.Query(`SELECT unit_id, model, provider, enabled = 0, disabled_members, seen_at = 0
		  FROM extra_targets WHERE kind = ?`, kind)
	if err != nil {
		return nil, fmt.Errorf("đọc công tắc model: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []switchRow
	for rows.Next() {
		var r switchRow
		var raw string
		if err = rows.Scan(&r.unitID, &r.model, &r.provider, &r.off, &raw, &r.absent); err != nil {
			return nil, fmt.Errorf("đọc công tắc model: %w", err)
		}
		r.disabled = parseDisabledMembers(raw)
		out = append(out, r)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt công tắc model: %w", err)
	}
	return out, nil
}

// switchPlan là công tắc sau một lần quét: now cho từng cặp (đơn vị, model) lần quét thấy,
// unseen là các hàng lần quét không thấy, đã bỏ phần công tắc giao cho hàng khác.
type switchPlan struct {
	now    map[[2]string]switchRow
	unseen []switchRow
}

// planSwitches tính công tắc cho lần quét này từ các hàng cũ.
func planSwitches(rows []switchRow, desired []DesiredTarget, unitsByID map[string]ScanUnit) switchPlan {
	plan := switchPlan{now: map[[2]string]switchRow{}}
	home := map[[2]string]string{} // (khoá CPA, model) -> đơn vị đang chứa khoá ấy
	for _, d := range desired {
		if u := unitsByID[d.UnitID]; !u.IsOwn {
			for _, m := range u.Members {
				home[[2]string{m.ID, d.Model}] = d.UnitID
			}
		}
	}
	// Khoá chỉ có công tắc ở một chỗ: hàng cũ còn nhắc tới nó thì tắt lại khoá người vận hành
	// vừa bật ở chỗ mới.
	elsewhere := func(id string, r switchRow) bool {
		at := home[[2]string{id, r.model}]
		return at != "" && at != r.unitID
	}
	byModel := map[string][]switchRow{}
	for _, r := range rows {
		byModel[r.model] = append(byModel[r.model], r)
	}

	taken := map[[2]string]bool{}
	for _, d := range desired {
		u := unitsByID[d.UnitID]
		now := switchRow{unitID: d.UnitID, model: d.Model, provider: d.Provider}
		existed := false
		if i := slices.IndexFunc(byModel[d.Model], func(r switchRow) bool { return r.unitID == d.UnitID }); i >= 0 {
			now, existed = byModel[d.Model][i], true
		}
		if !u.IsOwn {
			var from []switchRow
			now, from = cpaSwitch(now, existed, u, byModel[d.Model], unitsByID)
			for _, r := range from {
				taken[r.key()] = true
			}
			now.disabled = slices.DeleteFunc(slices.Clone(now.disabled), func(id string) bool { return elsewhere(id, now) })
			if len(now.disabled) > 0 && len(ActiveMembers(u, now.disabled)) == 0 {
				now.off = true
			}
		}
		plan.now[now.key()] = now
	}

	for _, r := range rows {
		if _, seen := plan.now[r.key()]; seen {
			continue
		}
		r.off = r.off && !taken[r.key()] && !elsewhere(r.unitID, r)
		r.disabled = slices.DeleteFunc(slices.Clone(r.disabled), func(id string) bool {
			return elsewhere(id, r) || id == r.unitID && !r.off
		})
		plan.unseen = append(plan.unseen, r)
	}
	return plan
}

// cpaSwitch tính công tắc của đơn vị CPA u cho model của now, từ mọi hàng cũ của model ấy.
// taken là các hàng đã giao hẳn công tắc cả đơn vị cho u.
func cpaSwitch(now switchRow, existed bool, u ScanUnit, rows []switchRow, unitsByID map[string]ScanUnit) (out switchRow, taken []switchRow) {
	// onAlone và offAlone là các khoá của u mà lần quét trước còn đứng một mình, offBefore là
	// các khoá đã tắt rồi vắng mặt từ trước nữa.
	var onAlone, offAlone, offBefore []string
	for _, r := range rows {
		if r.unitID == u.UnitID {
			continue
		}
		for _, id := range r.disabled {
			if u.ContainsMember(id) {
				now.disable(id)
			}
		}
		switch {
		case !u.ContainsMember(r.unitID) || r.offByKey():
		case r.off && r.absent:
			offBefore = append(offBefore, r.unitID)
		case r.off:
			offAlone = append(offAlone, r.unitID)
		case !r.absent:
			onAlone = append(onAlone, r.unitID)
		}
	}
	switch {
	case existed && now.off && now.absent && len(onAlone) > 0:
		// Cụm tắt rồi vắng mặt, khoá về trước được bật lại: chỉ khoá ấy chạy, như khi bật
		// một khoá của đơn vị đang tắt hẳn.
		now.off = false
		for _, m := range u.Members {
			if !slices.Contains(onAlone, m.ID) {
				now.disable(m.ID)
			}
		}
	case existed && (now.off || !now.absent):
		// Hàng của chính cụm này. Hàng vắng mặt đang BẬT thì không nói được gì: từ lúc nó vắng,
		// model có thể đã bị tắt ở cụm thay chỗ nó.
	case len(offAlone) > 0 && len(onAlone) == 0:
		// Cả cụm tắt thay cho từng khoá: bật cụm lại là các khoá ấy chạy.
		now.off = true
	case len(offAlone) == 0:
		taken = predecessorsOff(now, u, rows, unitsByID)
		now.off = len(taken) > 0
		// Công tắc của một khoá đứng một mình vẫn là của khoá ấy, và cụm chỉ bớt khoá thì công
		// tắc của nó ở lại cho các khoá kia: chúng về lại là vẫn tắt.
		taken = slices.DeleteFunc(taken, func(r switchRow) bool {
			return !strings.HasPrefix(r.unitID, clusterPrefix) || r.unitID == u.ClusterID
		})
	}
	if !now.off {
		now.disable(offAlone...)
	}
	if !now.off || !existed {
		now.disable(offBefore...)
	}
	return now, taken
}

// predecessorsOff trả các hàng đang tắt mà đơn vị CPA mới u thay thế.
//
// Hàng bị thay là hàng cùng nhà cung cấp, cùng model, lần quét trước còn thấy mà nay đơn vị
// của nó không còn. Hàng vắng mặt từ lâu không tắt được khoá vừa thêm, trừ hàng của chính cụm
// mà u thuộc về. Cụm mới đã có hàng tiền thân (một cụm, hay chính khoá của nó) thì hàng của
// một khoá LẺ ngoài cụm không kéo cụm tắt theo.
func predecessorsOff(now switchRow, u ScanUnit, rows []switchRow, unitsByID map[string]ScanUnit) []switchRow {
	var off []switchRow
	explained := false
	for _, r := range rows {
		_, present := unitsByID[r.unitID]
		switch {
		case r.provider != now.provider || present || r.absent && r.unitID != u.ClusterID:
		case u.ContainsMember(r.unitID):
			explained = true
		default:
			explained = explained || u.IsCluster && strings.HasPrefix(r.unitID, clusterPrefix)
			if r.off {
				off = append(off, r)
			}
		}
	}
	return slices.DeleteFunc(off, func(r switchRow) bool {
		return explained && !strings.HasPrefix(r.unitID, clusterPrefix)
	})
}

// dropUnseen dọn các hàng lần quét này không thấy, và trả số hàng đã xoá. Hàng còn công tắc
// thì ở lại.
//
// Nguồn riêng khác một điểm: model gỡ khỏi một nguồn đang chạy là người vận hành tự gỡ trong
// MKP, nên công tắc của nó không giữ lại.
func dropUnseen(tx *sql.Tx, kind string, unseen []switchRow, unitsByID map[string]ScanUnit) (removed int, err error) {
	for _, r := range unseen {
		keep := r.off || len(r.disabled) > 0
		if keep && strings.HasPrefix(r.unitID, "mkp-") {
			if _, present := unitsByID[r.unitID]; present {
				keep = false
			} else {
				var declared int
				err = tx.QueryRow(`SELECT 1 FROM extra_sources WHERE kind = ? AND id = ?`, kind, r.unitID).Scan(&declared)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return 0, fmt.Errorf("đọc nguồn %s: %w", r.unitID, err)
				}
				keep = err == nil
			}
		}
		if keep {
			_, err = tx.Exec(`UPDATE extra_targets SET seen_at = 0, enabled = ?, disabled_members = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				boolToInt(!r.off), encodeDisabledMembers(r.disabled), kind, r.unitID, r.model)
		} else {
			_, err = tx.Exec(`DELETE FROM extra_targets WHERE kind = ? AND unit_id = ? AND model = ?`, kind, r.unitID, r.model)
			removed++
		}
		if err != nil {
			return 0, fmt.Errorf("dọn hàng %s của %s: %w", r.model, r.unitID, err)
		}
	}
	return removed, nil
}
