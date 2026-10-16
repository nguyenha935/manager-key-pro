package scheduler

import (
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// PickOwn chọn credential cho một request mà CHÍNH plugin phục vụ, tức lượt
// embeddings: máy chủ không có đường ấy nên không có bộ chọn nào phía sau.
//
// Cùng HandlePick, tức cùng phạm vi gói, cùng danh sách nhà cung cấp và cùng
// ràng buộc credential của key. Chỗ khác duy nhất là lối "máy chủ tự chọn":
// ở đây không có máy chủ, nên plugin chọn trong toàn bộ ứng viên theo đúng
// cách máy chủ sẽ chọn (chọnNhưMáyChủ). Không còn ứng viên nào thì từ chối,
// không bao giờ trả câu trả lời rỗng.
func PickOwn(db *store.DB, req PickRequest, keyHash string) (PickResponse, *Refusal, error) {
	if len(req.Candidates) == 0 {
		return PickResponse{}, refuse(outcome.CodeAllowedUnavailable, 503,
			"không credential nào đang phục vụ model này"), nil
	}
	resp, từChối, err := HandlePick(db, req, keyHash)
	if err != nil || từChối != nil || resp.Handled {
		return resp, từChối, err
	}
	keyID := ""
	if key, found, errKey := loadKey(db, keyHash); errKey == nil && found {
		keyID = key.ID
	}
	resp, từChối = chọnNhưMáyChủ(keyID, req.Model, req.Candidates, outcome.CodeAllowedUnavailable,
		"không credential nào đang phục vụ model này")
	return resp, từChối, nil
}
