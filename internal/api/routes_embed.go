package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
)

func embedRoutes(app *App) []Route {
	return []Route{
		{"GET", "/embeddings", bind(app, embedOverview), ""},
		{"POST", "/embeddings/scan", bind(app, embedScan), ""},
		{"POST", "/embeddings/enabled", bind(app, embedEnabled), "embeddings.enabled"},
		{"POST", "/embeddings/mark", bind(app, embedMark), "embeddings.mark"},
		{"POST", "/embeddings/probe", bind(app, embedProbe), "embeddings.probe"},
		{"POST", "/embeddings/providers", bind(app, embedProviderSave), "embeddings.provider"},
		{"POST", "/embeddings/providers/delete", bind(app, embedProviderDelete), "embeddings.provider.delete"},
		{"POST", "/embeddings/sources", bind(app, embedProviderSave), "embeddings.provider"},
		{"POST", "/embeddings/sources/delete", bind(app, embedProviderDelete), "embeddings.provider.delete"},
		{"POST", "/embeddings/models/fetch", bind(app, embedModelsFetch), ""},
		{"POST", "/embeddings/sources/check", bind(app, embedKeysCheck), ""},
	}
}

func embedProviderSave(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	var in embed.ProviderInput
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := a.Embed.SaveProvider(in)
	if err != nil {
		if errors.Is(err, embed.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	how := "sửa"
	if in.ID == "" {
		how = "thêm"
	}
	c.auditDetail = how + " " + p.Name + " (" + p.ID + ")"
	embedSyncLater(a)
	return p, nil
}

func embedProviderDelete(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if err := a.Embed.DeleteProvider(id); err != nil {
		if errors.Is(err, embed.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		return nil, err
	}
	c.auditDetail = id
	embedSyncLater(a)
	return map[string]any{"deleted": id}, nil
}

func embedModelsFetch(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	var req extraprov.FetchModelsRequest
	if err := c.Bind(&req); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.Embed.FetchModels(ctx, req)
}

func embedService(a *App) error {
	if a.Embed == nil {
		return fmt.Errorf("%w: đường embeddings chưa chạy", errUnavailable)
	}
	return nil
}

func embedOverview(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	return a.Embed.Overview()
}

func embedSyncLater(a *App) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		a.Embed.SyncNow(ctx)
	}()
}

func embedScan(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	embedSyncLater(a)
	return map[string]any{"started": true}, nil
}

func embedEnabled(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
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
	set, what := a.Embed.SetEnabled, "%s trên %s: %v"
	if c.Bool("member") {
		set, what = a.Embed.SetMemberEnabled, "%s, riêng khoá %s: %v"
	}
	if err := set(cred, model, on); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = fmt.Sprintf(what, model, cred, on)
	return a.Embed.Overview()
}

func embedMark(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	on := c.Bool("embedding")
	if err := a.Embed.Mark(model, on); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = fmt.Sprintf("%s: %v", model, on)
	embedSyncLater(a)
	return map[string]any{"started": true}, nil
}

func embedProbe(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	model, errModel := c.Require("model")
	if errModel != nil {
		return nil, errModel
	}
	cred := c.Str("credential_id")
	if err := a.Embed.Reprobe(cred, model); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = model + " " + cred
	embedSyncLater(a)
	return map[string]any{"started": true}, nil
}
