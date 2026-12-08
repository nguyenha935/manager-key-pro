package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
)

// Kiểm từng khoá riêng của một nguồn API bổ sung với nhà cung cấp. Trang gọi
// ngay sau khi lưu nguồn, để khoá bị từ chối hiện ra ngay thay vì chỉ một câu
// "Đã sửa nguồn".

func embedKeysCheck(a *App, c *Ctx) (any, error) {
	if err := embedService(a); err != nil {
		return nil, err
	}
	return keysCheck(c, a.Embed.CheckKeys)
}

func rerankKeysCheck(a *App, c *Ctx) (any, error) {
	if err := rerankService(a); err != nil {
		return nil, err
	}
	return keysCheck(c, a.Rerank.CheckKeys)
}

func liveKeysCheck(a *App, c *Ctx) (any, error) {
	if err := liveService(a); err != nil {
		return nil, err
	}
	return keysCheck(c, a.Live.CheckKeys)
}

func systemoneKeysCheck(a *App, c *Ctx) (any, error) {
	if err := systemoneService(a); err != nil {
		return nil, err
	}
	return keysCheck(c, a.SystemOne.CheckKeys)
}

func keysCheck(c *Ctx, check func(context.Context, string) (extraprov.KeyCheckResult, error)) (any, error) {
	id, err := c.Require("id")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := check(ctx, id)
	if errors.Is(err, extraprov.ErrInvalid) {
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return res, err
}
