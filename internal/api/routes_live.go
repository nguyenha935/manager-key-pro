package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/live"
)

func liveRoutes(app *App) []Route {
	return []Route{
		{"GET", "/live", bind(app, liveOverview), ""},
		{"POST", "/live/scan", bind(app, liveScan), ""},
		{"POST", "/live/enabled", bind(app, liveEnabled), "live.enabled"},
		{"POST", "/live/mark", bind(app, liveMark), "live.mark"},
		{"POST", "/live/probe", bind(app, liveProbe), "live.probe"},
		{"POST", "/live/providers", bind(app, liveProviderSave), "live.provider"},
		{"POST", "/live/providers/delete", bind(app, liveProviderDelete), "live.provider.delete"},
		{"POST", "/live/sources", bind(app, liveProviderSave), "live.provider"},
		{"POST", "/live/sources/delete", bind(app, liveProviderDelete), "live.provider.delete"},
		{"POST", "/live/models/fetch", bind(app, liveModelsFetch), ""},
		{"POST", "/live/sources/check", bind(app, liveKeysCheck), ""},
	}
}

func liveService(a *App) error {
	if a.Live == nil {
		return fmt.Errorf("%w: đường Gemini Live chưa chạy", errUnavailable)
	}
	return nil
}

func liveOverview(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	return a.Live.Overview()
}

func liveSyncLater(a *App) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		a.Live.SyncNow(ctx)
	}()
}

func liveScan(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	a.Live.SyncNow(context.Background())
	return a.Live.Overview()
}

func liveEnabled(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	cred, errCred := c.Require("credential_id")
	if errCred != nil {
		return nil, errCred
	}
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	on := c.Bool("enabled")
	// member: chỉ khoá này, không phải cả model. Khoá đầu của một nguồn mang cùng mã với
	// nguồn, nên riêng mã không nói được.
	set, what := a.Live.SetEnabled, "%s trên %s: %v"
	if c.Bool("member") {
		set, what = a.Live.SetMemberEnabled, "%s, riêng khoá %s: %v"
	}
	if err := set(cred, model, on); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = fmt.Sprintf(what, model, cred, on)
	return a.Live.Overview()
}

func liveMark(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	on := c.Bool("marked")
	if err := a.Live.Mark(model, on); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = fmt.Sprintf("%s: %v", model, on)
	a.Live.SyncNow(context.Background())
	return a.Live.Overview()
}

func liveProbe(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	cred, errCred := c.Require("credential_id")
	if errCred != nil {
		return nil, errCred
	}
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tv, err := a.Live.Probe(ctx, cred, model)
	if err != nil {
		if errors.Is(err, live.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	c.auditDetail = fmt.Sprintf("%s trên %s: %s", model, cred, tv.State)
	return tv, nil
}

func liveProviderSave(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	var in live.ProviderInput
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := a.Live.SaveProvider(in)
	if err != nil {
		if errors.Is(err, live.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	how := "sửa"
	if in.ID == "" {
		how = "thêm"
	}
	c.auditDetail = how + " " + p.Name + " (" + p.ID + ")"
	liveSyncLater(a)
	return p, nil
}

func liveProviderDelete(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if err := a.Live.DeleteProvider(id); err != nil {
		if errors.Is(err, live.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	c.auditDetail = id
	liveSyncLater(a)
	return map[string]any{"deleted": id}, nil
}

func liveModelsFetch(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	var req extraprov.FetchModelsRequest
	if err := c.Bind(&req); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.Live.FetchModels(ctx, req)
}
