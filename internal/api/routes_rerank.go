package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
)

func rerankRoutes(app *App) []Route {
	return []Route{
		{"GET", "/rerank", bind(app, rerankOverview), ""},
		{"POST", "/rerank/scan", bind(app, rerankScan), ""},
		{"POST", "/rerank/enabled", bind(app, rerankEnabled), "rerank.enabled"},
		{"POST", "/rerank/mark", bind(app, rerankMark), "rerank.mark"},
		{"POST", "/rerank/probe", bind(app, rerankProbe), "rerank.probe"},
		{"POST", "/rerank/providers", bind(app, rerankProviderSave), "rerank.provider"},
		{"POST", "/rerank/providers/delete", bind(app, rerankProviderDelete), "rerank.provider.delete"},
		{"POST", "/rerank/sources", bind(app, rerankProviderSave), "rerank.provider"},
		{"POST", "/rerank/sources/delete", bind(app, rerankProviderDelete), "rerank.provider.delete"},
		{"POST", "/rerank/models/fetch", bind(app, rerankModelsFetch), ""},
		{"POST", "/rerank/sources/check", bind(app, rerankKeysCheck), ""},
	}
}

func rerankService(a *App) error {
	if a.Rerank == nil {
		return fmt.Errorf("%w: đường rerank chưa chạy", errUnavailable)
	}
	return nil
}

func rerankSyncLater(a *App) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		a.Rerank.SyncNow(ctx)
	}()
}

func rerankOverview(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	return a.Rerank.Overview()
}

func rerankScan(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	rerankSyncLater(a)
	return map[string]any{"started": true}, nil
}

func rerankEnabled(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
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
	set, what := a.Rerank.SetEnabled, "%s trên %s: %v"
	if c.Bool("member") {
		set, what = a.Rerank.SetMemberEnabled, "%s, riêng khoá %s: %v"
	}
	if err := set(cred, model, on); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = fmt.Sprintf(what, model, cred, on)
	return a.Rerank.Overview()
}

func rerankMark(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	on := c.Bool("rerank")
	if err := a.Rerank.Mark(model, on); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = fmt.Sprintf("%s: %v", model, on)
	rerankSyncLater(a)
	return map[string]any{"started": true}, nil
}

func rerankProbe(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	cred := c.Str("credential_id")
	if err := a.Rerank.Reprobe(cred, model); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = model + " " + cred
	rerankSyncLater(a)
	return map[string]any{"started": true}, nil
}

func rerankProviderSave(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	var in rerank.ProviderInput
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := a.Rerank.SaveProvider(in)
	if err != nil {
		if errors.Is(err, rerank.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	how := "sửa"
	if in.ID == "" {
		how = "thêm"
	}
	c.auditDetail = how + " " + p.Name + " (" + p.ID + ")"
	rerankSyncLater(a)
	return p, nil
}

func rerankProviderDelete(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if err := a.Rerank.DeleteProvider(id); err != nil {
		if errors.Is(err, rerank.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	c.auditDetail = id
	rerankSyncLater(a)
	return map[string]any{"deleted": id}, nil
}

func rerankModelsFetch(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	var req extraprov.FetchModelsRequest
	if err := c.Bind(&req); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.Rerank.FetchModels(ctx, req)
}
