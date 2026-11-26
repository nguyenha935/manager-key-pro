package api

import (
	"fmt"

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
	var in plans.SourceCap
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := plans.ValidateSourceCap(in); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	if err := a.canhNguồnCònSống([]string{in.Ref}); err != nil {
		return nil, err
	}
	if err := plans.SetSourceCap(a.DB, in); err != nil {
		return nil, err
	}
	return sourceCapsList(a, c)
}

func sourceCapsDelete(a *App, c *Ctx) (any, error) {
	var in struct {
		Ref string `json:"ref"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := plans.DeleteSourceCap(a.DB, in.Ref); err != nil {
		return nil, err
	}
	return sourceCapsList(a, c)
}
