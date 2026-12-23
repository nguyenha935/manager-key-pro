package api

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TRẦN TRÊN NGUỒN: sức chứa của chính một credential hoặc cả một nhà cung cấp,
// tính chung cho mọi key. Xem plans.SourceCap.

type trầnNguồnView struct {
	plans.SourceCap
	// Used là phần đã dùng trong cửa sổ trượt đang chạy, đo lúc đọc.
	Used int64 `json:"used"`
}

func sourceCapsList(a *App, _ *Ctx) (any, error) {
	caps, err := plans.ListSourceCaps(a.DB)
	if err != nil {
		return nil, err
	}
	now := store.Now()
	out := make([]trầnNguồnView, 0, len(caps))
	for _, c := range caps {
		used, err := plans.SourceCapUsed(a.DB, c, now)
		if err != nil {
			return nil, err
		}
		out = append(out, trầnNguồnView{SourceCap: c, Used: used})
	}
	return map[string]any{"caps": out}, nil
}

func sourceCapsSet(a *App, c *Ctx) (any, error) {
	// Replace nói rõ đây là lượt SỬA. Thiếu nó thì là thêm, và thêm trên một nguồn
	// đã có trần bị từ chối.
	var in struct {
		plans.SourceCap
		Replace bool `json:"replace"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := plans.ValidateSourceCap(in.SourceCap); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	if err := a.canhNguồnCònSống([]string{in.Ref}); err != nil {
		return nil, err
	}
	ghi := plans.AddSourceCap
	if in.Replace {
		ghi = plans.SetSourceCap
	}
	cũ, err := trầnCũ(a, in.Ref)
	if err != nil {
		return nil, err
	}
	if err := ghi(a.DB, in.SourceCap); err != nil {
		if errors.Is(err, plans.ErrSourceCapExists) {
			return nil, fmt.Errorf("%w; bấm Sửa ở dòng của nó thay vì thêm trần mới", err)
		}
		return nil, err
	}
	var đổi sổĐổi
	đổi.ô("trần", cũ, chữTrần(in.SourceCap))
	c.auditDetail = in.Ref + ": " + đổi.String()
	return sourceCapsList(a, c)
}

func sourceCapsDelete(a *App, c *Ctx) (any, error) {
	var in struct {
		Ref string `json:"ref"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	cũ, err := trầnCũ(a, in.Ref)
	if err != nil {
		return nil, err
	}
	if err := plans.DeleteSourceCap(a.DB, in.Ref); err != nil {
		return nil, err
	}
	var đổi sổĐổi
	đổi.ô("trần", cũ, "")
	c.auditDetail = in.Ref + ": " + đổi.String()
	return sourceCapsList(a, c)
}

func chữTrần(c plans.SourceCap) string {
	return lượngSổ(c.Amount, c.Dimension) + " mỗi " + sốSổ(float64(c.WindowHours)) + " giờ"
}

// trầnCũ đọc trần đang đặt trên một nguồn, rỗng khi chưa có.
func trầnCũ(a *App, ref string) (string, error) {
	caps, err := plans.ListSourceCaps(a.DB)
	if err != nil {
		return "", err
	}
	for _, c := range caps {
		if c.Ref == strings.TrimSpace(ref) {
			return chữTrần(c), nil
		}
	}
	return "", nil
}
