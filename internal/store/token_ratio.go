package store

import (
	"fmt"
	"log"
	"strconv"
	"strings"
)

// TỈ LỆ BYTE/TOKEN ĐO TỪ CHÍNH DỮ LIỆU CỦA NHÀ CUNG CẤP ĐÓ, không phải hằng số.
//
// Bản trước dùng 4 ký tự một token cho MỌI nhà cung cấp, lấy từ 9Router
// (estimateInputTokens: JSON.stringify(body).length / 4). Con số đó là trung bình
// thô qua các tokenizer, và nó SAI đo được: trên hàng usage_source='host' có cả
// request_bytes lẫn số host tự đo, tỉ lệ thật là kiro 3,67 byte/token và
// openai-compatible-pix4k 2,58 — dùng 4 là đếm thiếu 8% ở nhóm đầu và 35% ở nhóm
// sau.
//
// Tập hiệu chuẩn có sẵn và tự lớn lên: mỗi hàng host khai token VÀ có request_bytes
// là một cặp (byte, token) đo thật của đúng nhà cung cấp đó. Không phải đoán, không
// phải tra bảng ngoài.
//
// Dùng TRUNG VỊ, không phải trung bình: một prompt bất thường (ảnh base64, một khối
// JSON lặp) làm trung bình lệch hẳn, còn trung vị thì không.

// bytesPerTokenDefault là tỉ lệ dùng khi một nhà cung cấp chưa đủ mẫu.
//
// Giữ đúng 4 của 9Router: khi không có gì đo được thì con số thô đã kiểm chứng ở
// một hệ thật khác vẫn tốt hơn một con số tự nghĩ ra.
const bytesPerTokenDefault = 4.0

// bytesPerTokenMinSamples là số cặp (byte, token) tối thiểu trước khi tin trung vị
// của một nhà cung cấp. Dưới ngưỡng này thì một lượt gọi lạ đủ để dịch trung vị.
const bytesPerTokenMinSamples = 20

// bytesPerTokenFloor/Ceil chặn kết quả vào khoảng có nghĩa.
//
// Không phải để "làm đẹp" con số: một tỉ lệ ngoài khoảng này nghĩa là tập mẫu bị
// nhiễm (usage gán sai chủ, request_bytes của một request khác), và tin nó là ghi
// một con số sai vào cột token. Khoảng lấy rộng quanh mọi tokenizer thật đã đo:
// tiếng Anh dày ~3,5-4,5; JSON lặp nhiều hoặc tiếng Việt nhiều dấu xuống ~2,3.
const bytesPerTokenFloor = 1.5
const bytesPerTokenCeil = 8.0

// settingBytesPerTokenPrefix là tiền tố khoá cache theo NHÀ CUNG CẤP.
const settingBytesPerTokenPrefix = "q61_bytes_per_token:"

// settingBytesPerModelPrefix là tiền tố khoá cache theo MODEL.
//
// VÌ SAO CẦN BẬC THỨ HAI. Bậc theo nhà cung cấp chỉ đo được cho nhà cung cấp NÀO
// CÓ khai token; nhà cung cấp không bao giờ khai — đúng nhóm cần tự đếm nhất — thì
// vĩnh viễn không có mẫu và rơi về hằng số 4. Đo trên hệ thật 2026-09-02:
// openai-compatible-hermesgate có 503 hàng tự đếm và 0 mẫu hiệu chuẩn, nên cả 503
// hàng chia cho 4.
//
// Tỉ lệ byte/token là thuộc tính của TOKENIZER, và tokenizer thuộc MODEL, không
// thuộc cổng trung chuyển. Cùng claude-opus-5 đi qua kiro, qua claude, qua pix4k
// đều cho tỉ lệ trong một dải hẹp — 253 mẫu, trung vị 2,642, và toàn bộ nằm
// 0,86–4,67. Nên model là bậc dự phòng ĐO ĐƯỢC, không phải một phỏng đoán.
//
// Sai số của việc rơi về 4 là sai số MỘT CHIỀU và nó là thất thu: 4 / 2,642 = 1,51,
// tức mỗi request qua hermesgate chỉ được đếm 66% lượng token thật. Đây chính là
// chỗ "bộ đếm hụt" anh Hà bắt.
const settingBytesPerModelPrefix = "q64_bytes_per_token_model:"

// BytesPerTokenFor trả tỉ lệ byte/token cho một (nhà cung cấp, model).
//
// BA BẬC, dừng ở bậc đầu tiên có SỐ ĐO:
//
//  1. nhà cung cấp — sát nhất, vì nó gồm cả cách cổng đó viết lại prompt;
//  2. model — tokenizer thuộc model, nên tỉ lệ đi theo model qua mọi cổng. Đây là
//     bậc DUY NHẤT phục vụ được nhóm cần tự đếm nhất: nhà cung cấp không bao giờ
//     khai token thì không bao giờ có mẫu của chính nó;
//  3. hằng số 4 của 9Router — chỉ khi không đo được gì.
//
// Đọc cache trong settings; cache do CalibrateBytesPerToken làm mới ở janitor.
// Không tự đo tại đây: hàm này được gọi một lần cho MỖI hàng trong lô cứu, còn phép
// đo là một câu quét có GROUP BY — đặt nó ở đây là chạy câu đó 200 lần một lô.
func (d *DB) BytesPerTokenFor(provider, model string) float64 {
	if ratio, ok := d.cachedRatio(settingBytesPerTokenPrefix, provider); ok {
		return ratio
	}
	if ratio, ok := d.cachedRatio(settingBytesPerModelPrefix, model); ok {
		return ratio
	}
	return bytesPerTokenDefault
}

// cachedRatio đọc một khoá tỉ lệ và chỉ nhận giá trị trong khoảng có nghĩa. Giá trị
// ngoài khoảng bị BỎ QUA (rơi xuống bậc sau) chứ không kẹp về biên: kẹp là đưa một
// con số bịa vào cột token.
func (d *DB) cachedRatio(prefix, name string) (float64, bool) {
	if name == "" {
		return 0, false
	}
	raw := d.Settings().Get(prefix + name)
	if raw == "" {
		return 0, false
	}
	ratio, errParse := strconv.ParseFloat(raw, 64)
	if errParse != nil || ratio < bytesPerTokenFloor || ratio > bytesPerTokenCeil {
		return 0, false
	}
	return ratio, true
}

// CalibrateBytesPerToken đo lại tỉ lệ cho MỌI nhà cung cấp VÀ mọi model có đủ mẫu,
// rồi ghi vào settings. Trả về số khoá đã cập nhật.
//
// Chỉ đọc hàng usage_source='host': đó là hàng mà CHÍNH nhà cung cấp đã đo token,
// nên cặp (request_bytes, token) là số thật. Đọc hàng 'estimated' là hiệu chuẩn
// bằng chính đầu ra của mình — một vòng tự khẳng định.
//
// Mẫu số là TỔNG token vào theo đúng quy ước của hàng đó (input đã gồm cache với
// họ OpenAI, tách rời với họ Anthropic) — dùng total_tokens trừ output_tokens thay
// vì tự cộng ba cột, để không tái tạo quy ước cache ở một chỗ thứ hai.
//
// HAI CHIỀU TRONG MỘT LẦN QUÉT: một hàng góp mẫu cho cả nhà cung cấp của nó và cho
// model của nó. Không phải hai câu SQL — một câu, hai bản đồ — nên hai bậc không thể
// đọc hai tập hàng khác nhau.
//
// Khoảng [floor, ceil] loại luôn nhóm khai giả khỏi tập mẫu: 107 hàng hermesgate có
// tỉ lệ 87–25.315, tức nằm ngoài trần 8,0. Đó là lý do tập hiệu chuẩn vẫn sạch dù
// bảng có dữ liệu giả — và cũng là lý do bậc theo model đo được cho claude-opus-5
// từ những cổng KHÁC hermesgate.
func (d *DB) CalibrateBytesPerToken() (int, error) {
	rows, errQuery := d.sql.Query(`
		SELECT provider, model, request_bytes * 1.0 / in_tokens AS ratio
		  FROM (SELECT COALESCE(provider,'') AS provider,
		               COALESCE(NULLIF(model_served,''), NULLIF(model_requested,''), '') AS model,
		               COALESCE(request_bytes,0) AS request_bytes,
		               COALESCE(total_tokens,0) - COALESCE(output_tokens,0) AS in_tokens
		          FROM request_logs
		         WHERE COALESCE(usage_source,'') = 'host'
		           AND COALESCE(request_bytes,0) > 0
		           AND COALESCE(total_tokens,0) - COALESCE(output_tokens,0) > 1000)
		 ORDER BY ratio`)
	if errQuery != nil {
		return 0, fmt.Errorf("query bytes-per-token samples: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	byProvider := map[string][]float64{}
	byModel := map[string][]float64{}
	for rows.Next() {
		var provider, model string
		var ratio float64
		if errScan := rows.Scan(&provider, &model, &ratio); errScan != nil {
			return 0, fmt.Errorf("scan bytes-per-token sample: %w", errScan)
		}
		if ratio < bytesPerTokenFloor || ratio > bytesPerTokenCeil {
			// Ngoài khoảng có nghĩa: cặp này bị nhiễm (usage gán sai chủ, hoặc nhà cung
			// cấp khai một con số soạn sẵn), bỏ khỏi tập mẫu chứ không kẹp về biên —
			// kẹp là đưa một số bịa vào trung vị.
			continue
		}
		if provider != "" {
			byProvider[provider] = append(byProvider[provider], ratio)
		}
		if model != "" {
			byModel[model] = append(byModel[model], ratio)
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return 0, fmt.Errorf("iterate bytes-per-token samples: %w", errRows)
	}
	updated := 0
	nProvider, errProvider := d.saveRatios(settingBytesPerTokenPrefix, "nha cung cap", byProvider)
	updated += nProvider
	if errProvider != nil {
		return updated, errProvider
	}
	nModel, errModel := d.saveRatios(settingBytesPerModelPrefix, "model", byModel)
	updated += nModel
	if errModel != nil {
		return updated, errModel
	}
	return updated, nil
}

// saveRatios ghi trung vị của từng nhóm đủ mẫu. Danh sách đã sắp tăng dần theo
// ORDER BY của câu quét, nên trung vị lấy trực tiếp không phải sắp lại.
func (d *DB) saveRatios(prefix, what string, groups map[string][]float64) (int, error) {
	updated := 0
	for name, list := range groups {
		if len(list) < bytesPerTokenMinSamples {
			continue
		}
		median := list[len(list)/2]
		if len(list)%2 == 0 {
			median = (list[len(list)/2-1] + list[len(list)/2]) / 2
		}
		key := prefix + name
		formatted := strconv.FormatFloat(median, 'f', 3, 64)
		if d.Settings().Get(key) == formatted {
			continue
		}
		if errSet := d.Settings().Set(key, formatted); errSet != nil {
			return updated, fmt.Errorf("save bytes-per-token %s: %w", name, errSet)
		}
		log.Printf("[mkp] q64 hieu chuan ty le byte/token theo %s: %s = %s (%d mau)",
			what, name, formatted, len(list))
		updated++
	}
	return updated, nil
}

// BytesPerTokenSummary liệt kê tỉ lệ đang dùng, cho trang chẩn đoán. Khoá theo model
// giữ tiền tố "model:" để hai bậc phân biệt được trên trang.
func (d *DB) BytesPerTokenSummary() map[string]float64 {
	rows, errQuery := d.sql.Query(
		`SELECT key, value FROM settings WHERE key LIKE ? OR key LIKE ?`,
		settingBytesPerTokenPrefix+"%", settingBytesPerModelPrefix+"%")
	if errQuery != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	out := map[string]float64{}
	for rows.Next() {
		var key, value string
		if errScan := rows.Scan(&key, &value); errScan != nil {
			return out
		}
		ratio, errParse := strconv.ParseFloat(value, 64)
		if errParse != nil {
			continue
		}
		if strings.HasPrefix(key, settingBytesPerModelPrefix) {
			out["model:"+strings.TrimPrefix(key, settingBytesPerModelPrefix)] = ratio
			continue
		}
		out[strings.TrimPrefix(key, settingBytesPerTokenPrefix)] = ratio
	}
	return out
}
