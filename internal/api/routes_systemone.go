package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

func systemoneRoutes(app *App) []Route {
	return []Route{
		{"GET", "/systemone", bind(app, systemoneOverview), ""},
		{"POST", "/systemone/sources", bind(app, systemoneSourceSave), "systemone.source"},
		{"POST", "/systemone/sources/delete", bind(app, systemoneSourceDelete), "systemone.source.delete"},
		{"POST", "/systemone/providers", bind(app, systemoneSourceSave), "systemone.source"},
		{"POST", "/systemone/providers/delete", bind(app, systemoneSourceDelete), "systemone.source.delete"},
		{"POST", "/systemone/probe", bind(app, systemoneProbe), "systemone.probe"},
		{"POST", "/systemone/models", bind(app, systemoneModels), ""},
		{"POST", "/systemone/models/fetch", bind(app, systemoneModelsFetch), ""},
		{"POST", "/systemone/sources/check", bind(app, systemoneKeysCheck), ""},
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

func systemoneModelsFetch(a *App, c *Ctx) (any, error) {
	if err := systemoneService(a); err != nil {
		return nil, err
	}
	var req extraprov.FetchModelsRequest
	if err := c.Bind(&req); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.SystemOne.FetchModels(ctx, req)
}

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
