package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// quotaRoutes là hai tuyến hạn mức nhà cung cấp.
func quotaRoutes(app *App) []Route {
	return []Route{
		// ĐƯỜNG DẪN KHÔNG ĐƯỢC BẮT ĐẦU BẰNG /quota.
		//
		// Máy chủ khai tuyến TĨNH của chính nó ở /plugins/:id/quota và
		// /plugins/:id/quota/reset. Tuyến tĩnh của máy chủ thắng tuyến plugin
		// khai, nên một tuyến /quota của plugin không bao giờ được gọi tới:
		// đo trên bản chạy thật, GET .../manager-key-pro/quota trả 400 kèm
		// "auth_index is required", tức câu trả lời của hàm CỦA MÁY CHỦ.
		//
		// Danh sách máy chủ giữ riêng dưới /plugins/:id/ ở mốc v7.3.7: rỗng,
		// /config, /enabled, /quota, /quota/reset. Phép canh nằm ở
		// TestKhongTuyenNaoDungVaoDuongMayChuGiuRieng.
		{"GET", "/credential-quota", bind(app, quotaList), ""},
		{"POST", "/credential-quota/probe", bind(app, quotaProbe), "quota.probe"},
	}
}

// quotaRow là một bể hạn mức đã dọn cho màn hình.
//
// RemainingPercent là con trỏ suốt cả đường lên tới JSON, vì null trên dây phải
// khác với 0 y như trong cơ sở dữ liệu. Một giao diện nhận 0 thay cho null sẽ
// vẽ thanh "đã cạn" cho credential mà nhà cung cấp chỉ đơn giản không khai.
type quotaRow struct {
	AuthID           string   `json:"auth_id"`
	Scope            string   `json:"scope"`
	Used             float64  `json:"used"`
	Total            float64  `json:"total"`
	RemainingPercent *float64 `json:"remaining_percent"`
	UsedPercent      *float64 `json:"used_percent"`
	Unlimited        bool     `json:"unlimited"`
	Dimension        string   `json:"dimension"`
	Source           string   `json:"source"`
	ResetAt          int64    `json:"reset_at"`
	ObservedAt       int64    `json:"observed_at"`
	AttemptedAt      int64    `json:"attempted_at"`
	FailCount        int64    `json:"fail_count"`
	FailNote         string   `json:"fail_note"`
	Stale            bool     `json:"stale"`
}

func quotaList(a *App, c *Ctx) (any, error) {
	rows, err := quota.LoadAll(a.DB)
	if err != nil {
		return nil, err
	}
	now := store.Now()
	out := make([]quotaRow, 0, len(rows))
	for _, r := range rows {
		row := quotaRow{
			AuthID: r.AuthID, Scope: r.Scope, Used: r.Used, Total: r.Total,
			RemainingPercent: r.RemainingPercent, Unlimited: r.Unlimited,
			Dimension: string(r.Dimension), Source: r.Source,
			ResetAt: r.ResetAt, ObservedAt: r.ObservedAt, AttemptedAt: r.AttemptedAt,
			FailCount: r.FailCount, FailNote: r.FailNote,
			Stale: r.Observation.Stale(now),
		}
		if pct, ok := r.PercentUsed(); ok {
			row.UsedPercent = &pct
		}
		out = append(out, row)
	}
	// Liệt kê luôn những nhà cung cấp đã khai probe, để màn hình nói được
	// "credential này dò được" hay "credential này chỉ đặt trần tay".
	//
	// probers_oauth là nửa còn lại của câu trả lời: những đường dò đòi access
	// token OAuth. Thiếu nó thì màn hình chỉ biết tên nhà cung cấp, và 17
	// credential claude:apikey của máy này đều hiện nút dò cho một đường không
	// bao giờ ra số.
	return map[string]any{
		"rows":          out,
		"probers":       quota.Registered(),
		"probers_oauth": quota.OAuthOnly(),
	}, nil
}

// quotaProbe dò ngay một credential.
//
// Đây là đường "cài đặt xong thì hiện quota một lần": người vận hành vừa thêm
// credential hay vừa đặt trần thì thấy con số ngay, không phải đợi vòng định kỳ.
func quotaProbe(a *App, c *Ctx) (any, error) {
	authID := strings.TrimSpace(c.Str("auth_id"))
	if authID == "" {
		return nil, fmt.Errorf("%w: thiếu auth_id", errBadRequest)
	}
	if a.ProbeQuota == nil {
		// Phần nối dây chưa tiêm hàm dò. Xảy ra khi plugin chạy ngoài máy chủ,
		// ví dụ trong mkpdev, và khi đó nói thẳng chứ không im lặng trả rỗng.
		return nil, fmt.Errorf("bản đang chạy không nói chuyện được với máy chủ" +
			" nên không dò được hạn mức")
	}
	if err := a.ProbeQuota(context.Background(), authID); err != nil {
		return nil, err
	}
	rows, err := quota.Load(a.DB, authID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"probed": authID, "buckets": len(rows)}, nil
}
