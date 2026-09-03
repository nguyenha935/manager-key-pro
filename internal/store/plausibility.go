package store

import "strconv"

// PHÉP KIỂM TÍNH HỢP LÝ CỦA MỘT CON SỐ TOKEN VÀO — MỘT ĐỊNH NGHĨA DUY NHẤT.
//
// Luật: một con số token vào chỉ đáng tin khi nó tương xứng với ĐỘ DÀI THẬT của
// thân request. request_bytes đo ở intercept_before, trước mọi phép cắt và trước
// khi upstream trả byte đầu tiên, nên nó là thước ĐỘC LẬP với mọi nguồn khai
// token: đường usage của host, khung usage trong thân phản hồi, và bộ đếm của
// chính plugin. Ba nguồn kể ba chuyện thì cái LỆCH THƯỚC bị loại — không phải cái
// nào tới trước.
//
// VÌ SAO CẦN, đo trên hệ thật 2026-09-02: 107 hàng qua
// openai-compatible-hermesgate khai ĐÚNG MỘT khung usage cố định
// {"completion_tokens":5,"prompt_tokens":20,"total_tokens":25} cho những request
// dài 457.000–506.312 byte — 25.315 byte một token, lệch thước 4.700 lần. Đó
// không phải số đo, đó là câu trả lời soạn sẵn, và nó leo lên CẢ HAI đường: host
// gấp nó vào input_tokens, còn thân phản hồi mang đúng khung đó nên đường đọc
// thân cũng lấy nó. Không có phép so với request_bytes thì không đường nào tự
// phát hiện được, và cả 107 hàng thu 136.982 micro cho 2.140 token trong khi
// prompt thật là 45.720.591 byte.
//
// NGƯỠNG CHỌN BẰNG ĐO, KHÔNG BẰNG SUY LUẬN. Trên toàn bảng, tỉ lệ byte/token của
// hàng host hợp lệ:
//
//	codex 0,33–0,48 · openai-compatible-tabitoken tới 2,49 · gorouter tới 2,61 ·
//	kiro tới 3,84 · claude tới 4,40 · openai-compatible-pix4k tới 5,31
//
// kể cả 88 hàng mang ảnh base64 cũng chỉ 2,17–4,40 (token ảnh tỉ lệ với số điểm
// ảnh, tức tỉ lệ với byte — ảnh không phá thước). Nhóm giả nằm 87,2–25.315,6.
// Giữa 5,31 và 87,2 là một KHOẢNG TRỐNG không một hàng nào của bảng thật rơi vào.
// Ngưỡng 40 nằm giữa khoảng trống đó: cách nhóm thật 7,5 lần và cách nhóm giả 2,2
// lần. Không chọn được ngưỡng an toàn hơn bằng dữ liệu này.
//
// HÀM NÀY KHÔNG ĐOÁN LẠI CON SỐ ĐÚNG. Nó chỉ trả lời "nguồn này có nói dối
// không". Con số thay thế thuộc bậc tự đếm (logging.EstimateUsage), nơi tỉ lệ đã
// hiệu chuẩn cho đúng nhà cung cấp/model.
const implausibleBytesPerToken = 40.0

// InputTokensPlausible là BẢN GỐC của luật, chạy trong Go.
//
// requestBytes <= 0 nghĩa là KHÔNG CÓ THƯỚC (hàng cũ sinh trước cột request_bytes,
// hoặc hook không đọc được thân): không có bằng chứng nào phủ nhận con số khai,
// nên tin nó. Phép kiểm này loại con số BỊ BẰNG CHỨNG PHỦ NHẬN, không loại con số
// chưa kiểm được.
//
// inputTokens <= 0 cũng trả true: 0 không phải một lời khai để thẩm tra, và
// "cột còn trống" đã là điều kiện riêng của các cửa gác khác.
func InputTokensPlausible(requestBytes, inputTokens int64) bool {
	if requestBytes <= 0 || inputTokens <= 0 {
		return true
	}
	return float64(requestBytes)/float64(inputTokens) <= implausibleBytesPerToken
}

// ratioSQL là KHUÔN DUY NHẤT của phép so, để mọi biểu thức SQL dưới đây và bản Go
// ở trên nói cùng một chuyện. bytesExpr và inExpr do CHÍNH mã nguồn cấp.
func ratioSQL(bytesExpr, inExpr string) string {
	ratio := strconv.FormatFloat(implausibleBytesPerToken, 'f', 1, 64)
	return `(` + bytesExpr + ` > 0 AND ` + inExpr + ` > 0
	        AND ` + bytesExpr + ` * 1.0 / (` + inExpr + `) > ` + ratio + `)`
}

// implausibleInputSQL sinh biểu thức SQL tương đương InputTokensPlausible cho một
// hàng request_logs, trả 1 khi con số khai KHÔNG hợp lý.
//
// SINH RA từ chính hằng số trên, không viết tay — cùng lý do như
// contentEvidenceSQL: một luật ở hai chỗ thì sớm muộn cũng lệch, và ở đây lệch
// nghĩa là cửa gác của vòng cứu nói "hàng này xong" trong khi bản Go nói "số này
// giả", hoặc ngược lại.
//
// SỐ KHAI ĐỌC THEO QUY ƯỚC total − output, KHÔNG cộng ba cột thành phần. Đó là
// cùng một phép mà CalibrateBytesPerToken dùng để lấy mẫu, và nó là phép duy nhất
// không phải tái tạo quy ước cache (input đã gồm cache với họ OpenAI, tách rời với
// họ Anthropic). Biểu thức chỉ đúng khi recovered_input_tokens = 0 — vế đó luôn
// đứng cùng trong mọi câu dùng hàm này, vì phần plugin tự ghi đã cộng vào total.
func implausibleInputSQL() string {
	return ratioSQL(`COALESCE(request_bytes,0)`,
		`COALESCE(total_tokens,0) - COALESCE(output_tokens,0)`)
}

// implausibleExcludedInputSQL là CÙNG phép so, áp cho con số của một usage record
// ĐANG TỚI trong câu UPSERT của AttachUsage: thước là request_bytes đã nằm trên
// hàng, số bị thẩm tra là phần VÀO của record mới.
//
// Vì sao AttachUsage cũng phải kiểm: luật "số của host thắng" xoá phần plugin đã
// đếm (recovered_input_tokens về 0) và đóng dấu usage_source='host'. Luật đó đúng
// giữa những con số ĐO ĐƯỢC; với một con số lệch thước 4.700 lần nó biến 125.000
// token đếm được thành 20 — và vì hai hook đi trên hai hàng đợi, thứ tự tới không
// bảo đảm nên không thể dựa vào "usage luôn về trước request.complete".
func implausibleExcludedInputSQL() string {
	return ratioSQL(`COALESCE(request_logs.request_bytes,0)`,
		`COALESCE(excluded.total_tokens,0) - COALESCE(excluded.output_tokens,0)`)
}

// hostInputSQL trả PHẦN VÀO của usage record đang tới SAU kiểm chéo: chính nó khi
// hợp lý, 0 khi không. Dùng cho mọi cột token VÀO trong AttachUsage, nên không có
// cột nào nhận số đã bị loại ở cột khác.
func hostInputSQL(col string) string {
	return `CASE WHEN ` + implausibleExcludedInputSQL() + `
			                THEN 0 ELSE COALESCE(excluded.` + col + `,0) END`
}

// hostTotalSQL trả TỔNG của usage record đang tới sau kiểm chéo. Số khai giả bị
// loại cả ở tổng, nếu không thì total_tokens của hàng không còn bằng các thành
// phần của chính nó.
//
// Phần còn lại là ĐÚNG output_tokens, KHÔNG cộng reasoning_tokens: token suy luận
// nằm TRONG token ra, không nằm cạnh. Đọc trên chính bảng này — 1.270/1.271 hàng có
// reasoning_tokens > 0 thoả total = input + output + recovered, và 0/1.271 hàng
// thoả phép cộng có thêm reasoning. Cộng nó vào là đếm hai lần đúng phần đắt nhất.
func hostTotalSQL() string {
	return `CASE WHEN ` + implausibleExcludedInputSQL() + `
			                THEN COALESCE(excluded.output_tokens,0)
			                ELSE COALESCE(excluded.total_tokens,0) END`
}

// implausibleAttemptInputSQL là CÙNG phép so cho con số TỔNG HỢP TỪ ATTEMPT của một
// hàng request_logs. Thước vẫn là request_bytes của hàng; inExpr do mã nguồn cấp.
//
// Vì sao cần bản này: ReaggregateRequestLogs dựng lại mọi cột token TỪ SUM trên
// request_attempts, và attempt chính là nơi con số khai của host được ghi (Claim).
// Không kiểm ở đó thì vòng tổng hợp ghi lại đúng con số giả lên hàng vừa đếm xong,
// rồi vế "SUM > 0 nên bỏ phần recovered" xoá luôn số đếm — đúng lớp lỗi "một vòng
// sửa, một vòng phá" đã đo được giữa vòng cứu và vòng tổng hợp.
//
// Đối chiếu trên bảng thật 2026-09-02: phép so này bắt 108 hàng, và 0 hàng trong đó
// có tỉ lệ của HÀNG nằm dưới ngưỡng — hai phép nói cùng một chuyện, không sinh ra
// một tập thứ hai.
func implausibleAttemptInputSQL(inExpr string) string {
	return ratioSQL(`COALESCE(request_logs.request_bytes,0)`, inExpr)
}
