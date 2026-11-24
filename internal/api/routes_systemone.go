package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// systemoneRoutes là các tuyến của phần Decision (System One) trên trang API
// bổ sung.
func systemoneRoutes(app *App) []Route {
	return []Route{
		{"GET", "/systemone", bind(app, systemoneOverview), ""},
		{"POST", "/systemone/sources", bind(app, systemoneSourceSave), "systemone.source"},
		{"POST", "/systemone/sources/delete", bind(app, systemoneSourceDelete), "systemone.source.delete"},
		{"POST", "/systemone/probe", bind(app, systemoneProbe), "systemone.probe"},
		// Chỉ đọc danh sách của nhà cung cấp, không đổi gì: không ghi sổ thao tác.
		{"POST", "/systemone/models", bind(app, systemoneModels), ""},
	}
}

func systemoneService(a *App) error {
	if a.SystemOne == nil {
		return fmt.Errorf("%w: đường System One chưa chạy", errUnavailable)
	}
	return nil
}

func systemoneOverview(a *App, c *Ctx) (any, error) {
	if err := systemoneService(a); err != nil {
		return nil, err
	}
	return a.SystemOne.Overview()
}

// systemoneSourceSave thêm hoặc sửa một nguồn. Sổ thao tác ghi tên và mã,
// KHÔNG BAO GIỜ ghi khoá: chi tiết của dòng sổ do tuyến tự đặt, không lấy từ
// thân yêu cầu.
func systemoneSourceSave(a *App, c *Ctx) (any, error) {
	if err := systemoneService(a); err != nil {
		return nil, err
	}
	var in systemone.SourceInput
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	src, err := a.SystemOne.SaveSource(in)
	if err != nil {
		if errors.Is(err, systemone.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	how := "sửa"
	if in.ID == "" {
		how = "thêm"
	}
	c.auditDetail = how + " " + src.Name + " (" + src.ID + ")"
	return src, nil
}

func systemoneSourceDelete(a *App, c *Ctx) (any, error) {
	if err := systemoneService(a); err != nil {
		return nil, err
	}
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if err := a.SystemOne.DeleteSource(id); err != nil {
		if errors.Is(err, systemone.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	c.auditDetail = id
	return map[string]any{"deleted": id}, nil
}

// systemoneModels lấy danh sách model của một nguồn, kể cả nguồn chưa lưu: form
// gửi đúng các ô đang có. POST chứ không GET vì thân có thể mang khoá vừa gõ.
func systemoneModels(a *App, c *Ctx) (any, error) {
	if err := systemoneService(a); err != nil {
		return nil, err
	}
	var in systemone.ListInput
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Không đường nào cho danh sách thì vẫn trả 200: out.Error và out.Attempts
	// nói từng đường đã thử, để trang hiện lý do ngay trong form.
	out, err := a.SystemOne.ListModels(ctx, in)
	if err != nil {
		if errors.Is(err, systemone.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	if out.Error != "" {
		log.Printf("[mkp] systemone: lấy danh sách model của %s: %s (%d đường đã thử)", in.BaseURL, out.Error, len(out.Attempts))
	}
	return out, nil
}

// systemoneProbe gọi thử một nguồn bằng một câu hỏi ngắn. Chờ ngay trong tuyến:
// một lượt chỉ là một lời gọi, nhanh hơn nhiều so với trần 20 giây.
func systemoneProbe(a *App, c *Ctx) (any, error) {
	if err := systemoneService(a); err != nil {
		return nil, err
	}
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := a.SystemOne.ProbeSource(ctx, id, c.Str("model"))
	if err != nil {
		if errors.Is(err, systemone.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	c.auditDetail = id + " " + p.Model + ": " + p.State
	return p, nil
}
