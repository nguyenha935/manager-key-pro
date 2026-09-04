package logging

import "testing"

// Chuẩn: KẾT QUẢ CỦA REQUEST NÓI THEO LƯỢT FALLBACK CUỐI.
//
// Mỗi ca dưới đây là một hình dạng ĐO ĐƯỢC trên DB thật, kèm số hàng, nên khi
// một ca nào đổi hành vi thì biết ngay nó ảnh hưởng bao nhiêu dữ liệu.
func TestClassifyFinalFollowsLastFallback(t *testing.T) {
	cases := []struct {
		name        string
		ev          FinalEvidence
		wantOutcome string
		wantCode    string
		wantType    string
		wantStatus  int
	}{
		{
			// 8.350 hàng: thành công thẳng. KHÔNG mã lỗi, KHÔNG mã HTTP — thành công
			// thì HTTP luôn 200, in nó ra cạnh badge xanh là một ô thừa.
			name: "thành công thẳng: không mã, không HTTP",
			ev: FinalEvidence{
				HostOutcome: "succeeded", HostStatus: 200,
				HasLastAttempt: true, LastOutcome: "succeeded", LastStatus: 200,
				AnyTokensServed: true,
			},
			wantOutcome: "succeeded", wantCode: "", wantType: "", wantStatus: 0,
		},
		{
			// 3 hàng: log cũ ghi 'failed' dù lượt cuối THÀNH CÔNG. Có token là đã
			// phục vụ — tiền đã thu thì không được gọi là thất bại.
			name: "lượt đầu lỗi, lượt cuối phục vụ được",
			ev: FinalEvidence{
				HostOutcome: "failed", HostStatus: 500,
				HostError:      "upstream error: do request failed",
				HasLastAttempt: true, LastOutcome: "succeeded",
				AnyTokensServed: true,
				// Bằng chứng CHUỖI là điều kiện duy nhất cho nhãn này. Trước đây chỉ
				// cần HostOutcome='failed' và nó sai 23/24 hàng trên DB thật.
				HadFailedAttemptBeforeServe: true,
			},
			wantOutcome: "succeeded", wantCode: CodeRetrySucceeded, wantType: "retry",
		},
		{
			// Đây là hàng anh Hà bắt được HAI LẦN: host báo 'failed' (vì
			// request.complete chạy trước khi usage record về) nhưng chuỗi attempt
			// chỉ có ĐÚNG MỘT lượt và nó THÀNH CÔNG. Không có lần thử lại nào, nên
			// mở modal ra không có log lỗi nào để hiện. Đo được hàng 39146 sinh
			// 22:09:54 ngày 29-08 đúng dạng này.
			name: "host báo failed nhưng chuỗi chỉ có một lượt thành công: KHÔNG phải thử lại",
			ev: FinalEvidence{
				HostOutcome: "failed", HostStatus: 500,
				HostError:      "upstream error: do request failed",
				HasLastAttempt: true, LastOutcome: "succeeded",
				AnyTokensServed:             true,
				HadFailedAttemptBeforeServe: false,
			},
			wantOutcome: "succeeded", wantCode: "", wantType: "",
		},
		{
			// Client ngắt SAU khi đã nhận kết quả: token đã sinh, tiền đã thu. Nhãn
			// phải nói "đã phục vụ", không phải "mất trắng".
			name: "client ngắt sau khi đã phục vụ",
			ev: FinalEvidence{
				HostOutcome:    "canceled",
				HasLastAttempt: true, LastOutcome: "succeeded",
				AnyTokensServed: true,
			},
			wantOutcome: "canceled", wantCode: CodeClientCanceledAfterServe, wantType: "client",
		},
		{
			// 556 hàng: lượt cuối lỗi có mã hẳn hoi. Mã và HTTP phải đến từ CÙNG
			// lượt đó — bản cũ lấy mã ở một lượt, status ở lượt khác.
			name: "lượt cuối lỗi: mã và HTTP cùng một nguồn",
			ev: FinalEvidence{
				HostOutcome: "failed", HostStatus: 500,
				HasLastAttempt: true, LastOutcome: "failed", LastStatus: 502,
				LastCode: CodeUpstreamGatewayError, LastMessage: "502 Bad Gateway",
			},
			wantOutcome: "failed", wantCode: CodeUpstreamGatewayError,
			wantType: "upstream", wantStatus: 502,
		},
		{
			// 147 hàng: lượt cuối 'abandoned' nên KHÔNG có mã, KHÔNG có HTTP — bản
			// cũ rơi thẳng xuống 'no_tokens'. Nguyên nhân thật nằm trong thân lỗi
			// host gửi kèm; đây là bậc bản cũ THIẾU.
			name: "lượt cuối bỏ giữa đường, nguyên nhân ở thân lỗi host",
			ev: FinalEvidence{
				HostOutcome:    "failed",
				HostError:      "The upstream provider is failing right now. Please retry the request.",
				HasLastAttempt: true, LastOutcome: "abandoned",
			},
			wantOutcome: "failed", wantCode: CodeUpstreamFailing, wantType: "upstream",
		},
		{
			// 29 hàng: cùng cơ chế, câu lỗi khác — upstream từ chối model.
			name: "lượt cuối bỏ giữa đường, upstream từ chối model",
			ev: FinalEvidence{
				HostOutcome:    "failed",
				HostError:      "model is disabled: claude-fable-5",
				HasLastAttempt: true, LastOutcome: "abandoned",
			},
			wantOutcome: "failed", wantCode: CodeModelDisabled, wantType: "upstream",
		},
		{
			// 103 hàng: "context canceled" — client tự ngắt khi chưa nhận được gì.
			// Bản cũ gọi nó là 'no_tokens'.
			name: "client ngắt sớm, câu lỗi nói rõ",
			ev: FinalEvidence{
				HostOutcome:    "canceled",
				HostError:      "context canceled",
				HasLastAttempt: true, LastOutcome: "abandoned",
			},
			wantOutcome: "canceled", wantCode: CodeClientCanceled, wantType: "client",
		},
		{
			// Thân phản hồi CÓ content mà không token nào được ghi.
			//
			// Trước đây ra mã 'usage_missing' ("mất số liệu ở đường usage"). Mã đó đã
			// BỎ: nó ra đời khi mkp chỉ có duy nhất đường usage của host, còn bây giờ
			// hàng nào có nội dung thì bậc tự đếm luôn đếm được từ request_bytes. Giữ
			// nó là để một mã nói "mất số liệu" đứng cạnh cột đã có số — hàng 82951
			// trên hệ thật mang đúng mã đó với request_bytes = 1.023.264.
			//
			// Nó rơi xuống bậc cuối, nơi nó thuộc về: "không nguồn nào biết nguyên nhân".
			name: "có content mà không token: rơi xuống bậc cuối",
			ev: FinalEvidence{
				HostOutcome:    "failed",
				HasLastAttempt: true, LastOutcome: "abandoned",
				ResponseHasContent: true,
			},
			wantOutcome: "failed", wantCode: CodeUpstreamNoReply, wantType: "empty",
		},
		{
			// Lượt cuối chưa bao giờ được claim và không nguồn nào có câu lỗi.
			name: "lượt cuối treo, không nguồn nào biết gì",
			ev: FinalEvidence{
				HostOutcome:    "succeeded",
				HasLastAttempt: true, LastOutcome: "in_flight",
			},
			wantOutcome: "failed", wantCode: CodeUpstreamNoReply, wantType: "empty",
		},
		{
			// Bậc cuối: thật sự không bằng chứng nào và KHÔNG lượt nào được đăng ký
			// (21 hàng đo được không có attempt nào). 'no_tokens' nghĩa là "không
			// rõ", không phải một chẩn đoán.
			//
			// Lưu ý: lượt cuối 'abandoned'/'in_flight' KHÔNG rơi vào đây — bản thân
			// việc lượt đó không bao giờ được claim đã là một câu trả lời
			// (upstream_no_reply), cụ thể hơn "không rõ".
			name: "không lượt nào, không bằng chứng: no_tokens là bậc cuối",
			ev: FinalEvidence{
				HostOutcome: "failed",
			},
			wantOutcome: "failed", wantCode: CodeNoTokens, wantType: "empty",
		},
		{
			// 'rejected' do plugin tự chặn: quyết định đã đưa ra ở admission.
			name: "plugin tự chặn: giữ nguyên rejected",
			ev: FinalEvidence{
				HostOutcome: "rejected", HostStatus: 402,
				HostError: "all quota packages exhausted",
			},
			wantOutcome: "rejected", wantCode: CodeQuotaExhausted,
			wantType: "policy", wantStatus: 402,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyFinal(tc.ev)
			if got.Outcome != tc.wantOutcome {
				t.Errorf("outcome = %q, muốn %q", got.Outcome, tc.wantOutcome)
			}
			if got.Code != tc.wantCode {
				t.Errorf("code = %q, muốn %q", got.Code, tc.wantCode)
			}
			if tc.wantType != "" && got.Type != tc.wantType {
				t.Errorf("type = %q, muốn %q", got.Type, tc.wantType)
			}
			if got.HTTPStatus != tc.wantStatus {
				t.Errorf("http status = %d, muốn %d", got.HTTPStatus, tc.wantStatus)
			}
		})
	}
}

// Thành công KHÔNG bao giờ mang mã HTTP hay mã lỗi. Đây là lỗi Cậu bắt trực tiếp:
// badge xanh "Thành công" mà bên cạnh vẫn in "HTTP 200".
func TestSuccessCarriesNoHTTPAndNoCode(t *testing.T) {
	for _, status := range []int{0, 200, 201} {
		got := ClassifyFinal(FinalEvidence{
			HostOutcome: "succeeded", HostStatus: status,
			HasLastAttempt: true, LastOutcome: "succeeded", LastStatus: status,
			AnyTokensServed: true,
		})
		if got.Code != "" {
			t.Errorf("status %d: thành công mà vẫn có mã lỗi %q", status, got.Code)
		}
		if got.HTTPStatus != 0 {
			t.Errorf("status %d: thành công mà vẫn mang HTTP %d", status, got.HTTPStatus)
		}
		if got.Message != "" {
			t.Errorf("status %d: thành công mà vẫn có câu lỗi %q", status, got.Message)
		}
	}
}

// no_tokens phải là bậc CUỐI: chỉ khi mọi nguồn khác đều im. Nếu bất kỳ nguồn nào
// nói được nguyên nhân thì nhãn phải là nguyên nhân đó.
func TestNoTokensIsLastResortOnly(t *testing.T) {
	sources := []struct {
		name string
		ev   FinalEvidence
	}{
		{"mã của lượt cuối", FinalEvidence{
			HasLastAttempt: true, LastOutcome: "failed", LastCode: CodeRateLimited}},
		{"HTTP của lượt cuối", FinalEvidence{
			HasLastAttempt: true, LastOutcome: "failed", LastStatus: 429}},
		{"câu lỗi của lượt cuối", FinalEvidence{
			HasLastAttempt: true, LastOutcome: "failed",
			LastMessage: "rate limit exceeded"}},
		{"thân lỗi của host", FinalEvidence{
			HasLastAttempt: true, LastOutcome: "abandoned",
			HostError: "The service is busy right now (rate limited upstream)."}},
		{"HTTP của host", FinalEvidence{
			HasLastAttempt: true, LastOutcome: "abandoned", HostStatus: 429}},
	}
	for _, src := range sources {
		t.Run(src.name, func(t *testing.T) {
			src.ev.HostOutcome = "failed"
			got := ClassifyFinal(src.ev)
			if got.Code == CodeNoTokens {
				t.Errorf("%s nói được nguyên nhân mà nhãn vẫn là no_tokens", src.name)
			}
		})
	}
}

// ResponseHasRealContent phải phân biệt hai hình dạng đo được trên DB thật:
// stream mở rồi chết ngay (0 token là ĐÚNG) và stream đã sinh chữ (0 token là
// MẤT SỐ LIỆU).
func TestResponseHasRealContent(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"rỗng", "", false},
		{
			// Hình dạng của 19/24 hàng: mở stream, gán role, rồi lỗi. Chưa sinh chữ.
			name: "mở stream rồi lỗi ngay",
			body: `{"choices":[{"delta":{"role":"assistant"},"index":0}]}` + "\n" +
				`{"error":{"message":"The upstream provider is failing right now."}}`,
			want: false,
		},
		{
			// Hình dạng của hàng 32268 trên DB thật: có content thật mà log ghi 0 token.
			name: "đã sinh chữ thật",
			body: `{"choices":[{"delta":{"content":"Xin chào"},"index":0}]}`,
			want: true,
		},
		{
			// Hàng 35864/35854/35844 trên DB thật, thân 593 byte: upstream mở stream
			// rồi IM LẶNG. message_start của Claude luôn mang mảng content RỖNG, nên
			// kiểm chuỗi con `"content":` sẽ nhận sai — đó là lỗi làm 30 hàng bị gán
			// usage_missing thay vì upstream_no_reply.
			name: "message_start với content rỗng: KHÔNG phải nội dung",
			body: ": heartbeat\n\n\nevent: message_start\n" +
				`data: {"message":{"content":[],"id":"msg_01Brf6","usage":{"input_tokens":270012}}}`,
			want: false,
		},
		{
			// Hàng 39806/39776: có chữ thật, nhưng frame KẾT THÚC mang `"text":""`.
			// Bản trước dùng `!strings.Contains(body, "text\":\"\"")` nên một frame
			// rỗng phủ định cả thân — log báo "upstream không trả lời" trên lượt gọi
			// có out 222-279 token và attempt succeeded.
			name: "có chữ thật nhưng frame cuối text rỗng: VẪN là nội dung",
			body: `event: content_block_start` + "\n" +
				`data: {"type":"content_block_start","content_block":{"type":"text","text":""}}` + "\n" +
				`event: content_block_delta` + "\n" +
				`data: {"delta":{"type":"text_delta","text":"Chào anh"}}` + "\n" +
				`data: {"delta":{"text":""}}`,
			want: true,
		},
		{
			// Hàng 39797: phản hồi TOOL_USE — không có `"text":` nào cả, nội dung nằm
			// trong partial_json. Bản trước bỏ sót hẳn nhánh này.
			name: "phản hồi tool_use (không có text): VẪN là nội dung",
			body: `event: message_start` + "\n" +
				`data: {"message":{"content":[],"usage":{"input_tokens":192725}}}` + "\n" +
				`event: content_block_start` + "\n" +
				`data: {"content_block":{"type":"tool_use","name":"Bash","input":{}}}` + "\n" +
				`data: {"delta":{"type":"input_json_delta","partial_json":"{\"command\": \"ls\"}"}}`,
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResponseHasRealContent(tc.body); got != tc.want {
				t.Errorf("ResponseHasRealContent = %v, muốn %v", got, tc.want)
			}
		})
	}
}

// KẾT QUẢ và MÃ phải nói CÙNG một chuyện.
//
// Đo được 416 hàng ghi outcome='failed' kèm code='client_canceled' và câu lỗi
// "context canceled", lượt cuối 'abandoned' — tức không lượt nào lỗi upstream.
// Hai ô cạnh nhau kể hai chuyện: badge đỏ "Thất bại" trong khi mã nói client tự
// ngắt. Nhãn 'failed' của host không phải bằng chứng: chính nó đang bị xét lại.
func TestOutcomeAgreesWithClientCanceledCode(t *testing.T) {
	got := ClassifyFinal(FinalEvidence{
		HostOutcome:    "failed",
		HostError:      "context canceled",
		HasLastAttempt: true, LastOutcome: "abandoned",
	})
	if got.Outcome != "canceled" {
		t.Errorf("outcome = %q, muốn canceled (mã nói client tự ngắt)", got.Outcome)
	}
	if got.Code != CodeClientCanceled {
		t.Errorf("code = %q, muốn %q", got.Code, CodeClientCanceled)
	}

	// Nhưng khi lượt cuối CÓ lỗi upstream thì "client ngắt" không được che nó: đó
	// là thất bại thật, và mã phải nói lỗi upstream.
	withFault := ClassifyFinal(FinalEvidence{
		HostOutcome:    "failed",
		HostError:      "context canceled",
		HasLastAttempt: true, LastOutcome: "failed",
		LastStatus: 502, LastCode: CodeUpstreamGatewayError,
	})
	if withFault.Outcome != "failed" {
		t.Errorf("có lỗi upstream mà outcome = %q, muốn failed", withFault.Outcome)
	}
	if withFault.Code != CodeUpstreamGatewayError {
		t.Errorf("code = %q, muốn %q — lỗi upstream không được che bằng client ngắt",
			withFault.Code, CodeUpstreamGatewayError)
	}
}

// TestClientClosedIsNotAnUpstreamFault khoá lại lỗi đo được trên DB thật: lượt
// gọi bị client cắt mang http_status=499 VÀ error_code=client_canceled, nên
// hasUpstreamFault bản trước trả true ở cả hai vế và cái chốt "mã nói client
// ngắt thì kết quả là canceled" không bao giờ chạy. 62 hàng ghi
// failed + client_canceled, 25 trong đó sinh sau bản Q57.
func TestClientClosedIsNotAnUpstreamFault(t *testing.T) {
	got := ClassifyFinal(FinalEvidence{
		HostOutcome:    "canceled",
		HasLastAttempt: true, LastOutcome: "failed",
		LastStatus: 499, LastCode: CodeClientCanceled,
		LastMessage: `Post "https://gorouter.app/v1/chat/completions": context canceled`,
	})
	if got.Outcome != "canceled" {
		t.Errorf("outcome = %q, muốn canceled — 499 là client đóng kết nối, không phải lỗi upstream",
			got.Outcome)
	}
	if got.Code != CodeClientCanceled {
		t.Errorf("code = %q, muốn %q", got.Code, CodeClientCanceled)
	}

	// Chỉ mã client thôi, status 0: cùng kết luận. Riêng LastCode đã đủ làm bản
	// trước báo có lỗi upstream.
	noStatus := ClassifyFinal(FinalEvidence{
		HostOutcome:    "canceled",
		HasLastAttempt: true, LastOutcome: "failed",
		LastCode: CodeClientCanceled, LastMessage: "context canceled",
	})
	if noStatus.Outcome != "canceled" {
		t.Errorf("status=0 mà outcome = %q, muốn canceled", noStatus.Outcome)
	}

	// Chỉ status 499 thôi, không mã: classifyStatus phải trả client_canceled chứ
	// không để nó rơi xuống nhánh >= 400 thành upstream_other.
	if code := classifyStatus(499); code != CodeClientCanceled {
		t.Errorf("classifyStatus(499) = %q, muốn %q", code, CodeClientCanceled)
	}

	// Lỗi upstream THẬT vẫn phải thắng: 502 không nằm trong nhóm client.
	withFault := ClassifyFinal(FinalEvidence{
		HostOutcome:    "canceled",
		HasLastAttempt: true, LastOutcome: "failed",
		LastStatus: 502, LastCode: CodeUpstreamGatewayError,
	})
	if withFault.Outcome != "failed" || withFault.Code != CodeUpstreamGatewayError {
		t.Errorf("lỗi upstream thật: outcome=%q code=%q, muốn failed/%q",
			withFault.Outcome, withFault.Code, CodeUpstreamGatewayError)
	}
}

// TestNoTokensRungDoesNotInventAnUpstreamFault khoá lại lỗi đo được: bậc 3 đọc
// câu lỗi của lượt cuối bằng ClassifyError, nên một câu KHÔNG do upstream viết bị
// dịch thành upstream_other — bịa ra một lỗi upstream chưa từng có, đo được 43
// hàng 'succeeded' sẽ bị hạ ở lần quét lại (36808/40149/40391/40479 là bốn hàng
// mẫu, lượt cuối của chúng outcome='succeeded', http_status=0).
//
// Bản trước chữa bằng một DANH SÁCH CÂU cần lọc (isPluginPhrase) ở tầng phân
// loại. Bản này chữa ở GỐC nên danh sách đó đã bỏ, và cái giữ cho lỗi không quay
// lại là hai tính chất được khoá ở nơi chúng thật sự nằm:
//   - billing.Charge không còn viết câu nào cho lượt 0 token (mã no_tokens đã nói
//     đủ) — khoá ở billing.TestZeroTokenAttemptCarriesNoInventedPhrase;
//   - HostError đọc từ cột BẤT BIẾN host_error_message, và vòng điền cột đó không
//     bao giờ copy câu do plugin viết — khoá ở
//     store.TestBackfillHostErrorNeverCopiesPluginPhrase.
//
// Ở đây chỉ còn khoá phần thuộc bộ phân loại: mã no_tokens KHÔNG được leo thành
// một lỗi upstream, và câu THẬT của upstream vẫn phải được đọc.
func TestNoTokensRungDoesNotInventAnUpstreamFault(t *testing.T) {
	got := ClassifyFinal(FinalEvidence{
		HostOutcome:    "succeeded",
		HasLastAttempt: true, LastOutcome: "succeeded",
		LastCode: CodeNoTokens,
	})
	if got.Code == CodeUpstreamOther {
		t.Fatalf("code = %q — mã no_tokens bị đọc thành lỗi upstream", got.Code)
	}
	if got.Code != CodeNoTokens {
		t.Errorf("code = %q, muốn %q", got.Code, CodeNoTokens)
	}

	// Lượt cuối 'abandoned' KHÔNG câu lỗi nào: host im lặng thì kết luận phải là
	// "upstream không trả phản hồi", không phải một lỗi upstream cụ thể.
	silent := ClassifyFinal(FinalEvidence{
		HostOutcome:    "succeeded",
		HasLastAttempt: true, LastOutcome: "abandoned",
	})
	if silent.Code == CodeUpstreamOther {
		t.Errorf("host im lặng mà code = %q", silent.Code)
	}
	if silent.Code != CodeUpstreamNoReply {
		t.Errorf("code = %q, muốn %q", silent.Code, CodeUpstreamNoReply)
	}

	// Câu THẬT của upstream vẫn phải được đọc bình thường.
	real := ClassifyFinal(FinalEvidence{
		HostOutcome:    "failed",
		HasLastAttempt: true, LastOutcome: "failed",
		LastMessage: "connection reset by peer",
	})
	if real.Code == CodeNoTokens || real.Code == CodeNone {
		t.Errorf("câu upstream thật bị bỏ: code = %q", real.Code)
	}
}

// ĐÃ PHỤC VỤ mà lượt CUỐI vẫn lỗi: nhãn là 'succeeded' nhưng MÃ phải nói ra.
//
// Hình dạng: CPA phục vụ xong ở lượt 1 rồi vẫn thử tiếp một credential nữa và lượt
// đó lỗi. Nên HadFailedAttemptBeforeServe là FALSE (lỗi nằm SAU thành công, không
// phải trước) và bản trước rơi thẳng xuống nhánh "thành công thẳng", trả về
// FinalVerdict{Outcome:"succeeded"} trần — xoá sạch 502/504/400 thật.
//
// Đo trên DB thật 2026-08-31: 11 hàng đã có token/tiền mà lượt cuối mang
// 400/502/504. Hàng 136 là ví dụ đầy đủ nhất: 122.615 token, 621.455 micro đã thu,
// lượt 1 succeeded, lượt 2 lỗi 502 — bảng log nói "thành công" trơn.
// MÃ LỖI CỦA MỘT LƯỢT KHÔNG ĐEO LÊN HÀNG REQUEST ĐÃ PHỤC VỤ XONG.
//
// Test này THAY bản trước (TestServedRequestKeepsALastAttemptFailureCode), bản đó
// khoá đúng hành vi vừa bị bỏ. Lý do bỏ, đo trên hệ thật 2026-09-01: hàng
// succeeded/model_cooldown, succeeded/upstream_other, succeeded/rate_limited — một
// request đã phục vụ xong không "đang nguội" và không "quá tần suất"; cái nguội là
// một CREDENTIAL trong chuỗi. Nặng hơn: cột error_type đó bị đường tự đếm đọc làm
// cửa gác, nên 10/12 hàng chết token vì chính nó.
//
// Mã của từng lượt vẫn nguyên ở request_attempts, và modal "lượt gọi" hiện cả chuỗi.
func TestServedRequestCarriesNoAttemptErrorCode(t *testing.T) {
	// Lượt cuối 502: hàng vẫn succeeded, và KHÔNG mã, KHÔNG http status.
	row136 := ClassifyFinal(FinalEvidence{
		HostOutcome: "succeeded", AnyTokensServed: true,
		HasLastAttempt: true, LastOutcome: "failed", LastStatus: 502,
		LastMessage: "<!DOCTYPE html>",
	})
	if row136.Outcome != "failed" {
		t.Errorf("outcome = %q — tiền đã thu thì không được gọi là thất bại", row136.Outcome)
	}
	if row136.Code != CodeUpstreamGatewayError || row136.HTTPStatus != 502 {
		t.Errorf("→ mã %q / HTTP %d: mã lỗi của LƯỢT bị đeo lên HÀNG, đúng lớp hàng"+
			" succeeded/model_cooldown đo được trên hệ thật", row136.Code, row136.HTTPStatus)
	}
	if row136.Type != "upstream" {
		t.Errorf("error_type = %q — cột này bị đường tự đếm đọc làm cửa gác, và"+
			" 'upstream' trên một hàng đã phục vụ làm nó bị loại khỏi việc đếm", row136.Type)
	}

	// Lượt cuối 400 CÓ mã sẵn: cũng không đeo lên hàng.
	row42654 := ClassifyFinal(FinalEvidence{
		HostOutcome: "succeeded", AnyTokensServed: true,
		HasLastAttempt: true, LastOutcome: "failed", LastStatus: 400,
		LastCode: CodeUpstreamOther, LastMessage: "GLM-5.3 does not support disabling thinking",
	})
	if row42654.Outcome != "failed" || row42654.Code != CodeUpstreamOther {
		t.Errorf("→ %q/%q, muốn succeeded/(rỗng)", row42654.Outcome, row42654.Code)
	}

	// Thành công thẳng: vẫn không mã.
	clean := ClassifyFinal(FinalEvidence{
		HostOutcome: "succeeded", AnyTokensServed: true,
		HasLastAttempt: true, LastOutcome: "succeeded", LastStatus: 200,
	})
	if clean.Code != CodeNone || clean.HTTPStatus != 0 {
		t.Errorf("thành công thẳng → %q/HTTP %d, phải trống cả hai", clean.Code, clean.HTTPStatus)
	}

	// NGOẠI LỆ DUY NHẤT: client ngắt sau khi đã phục vụ. Đó là kết luận về chính
	// REQUEST này (client đóng kết nối), không phải lỗi của một credential.
	canceled := ClassifyFinal(FinalEvidence{
		HostOutcome: "canceled", AnyTokensServed: true,
		HasLastAttempt: true, LastOutcome: "failed", LastStatus: 502,
	})
	if canceled.Outcome != "failed" || canceled.Code != CodeUpstreamGatewayError {
		t.Errorf("client ngắt sau phục vụ → %q, muốn %s", canceled.Code, CodeClientCanceledAfterServe)
	}

	// Thử lại THẬT vẫn mang nhãn của nó: đó là khẳng định về CHUỖI của request này,
	// không phải mã lỗi của một lượt.
	retry := ClassifyFinal(FinalEvidence{
		HostOutcome: "failed", AnyTokensServed: true,
		HasLastAttempt: true, LastOutcome: "succeeded",
		HadFailedAttemptBeforeServe: true,
	})
	if retry.Code != CodeRetrySucceeded {
		t.Errorf("thử lại thật → %q, muốn %s", retry.Code, CodeRetrySucceeded)
	}
}

// 'usage_missing' KHÔNG còn được sinh ra.
//
// Nó là mã của thời kỳ mkp chỉ có duy nhất đường usage của host. Bây giờ hàng nào có
// nội dung thì bậc tự đếm luôn đếm được từ request_bytes, nên "mất số liệu" là một
// lời khẳng định sai đứng cạnh cột đã có số — đo trên hệ thật 2026-09-01: hàng 82951
// mang succeeded/usage_missing với request_bytes = 1.023.264 (255.816 token).
func TestUsageMissingIsNoLongerProduced(t *testing.T) {
	// Thân CÓ nội dung, không token nào: trước đây ra usage_missing.
	got := ClassifyFinal(FinalEvidence{
		HostOutcome: "succeeded", HasLastAttempt: true, LastOutcome: "succeeded",
		ResponseHasContent: true,
	})
	if got.Code == CodeUsageMissing {
		t.Errorf("vẫn sinh %s — mã này nói 'mất số liệu' trong khi request_bytes nằm"+
			" sẵn để đếm", got.Code)
	}
	// Và kết quả vẫn phải là 'succeeded': thân có nội dung nghĩa là đã phục vụ.
	if got.Outcome != "succeeded" {
		t.Errorf("outcome = %q, muốn 'succeeded' — thân có nội dung là đã phục vụ",
			got.Outcome)
	}
	// Hàng thật sự không có gì: rơi xuống bậc cuối, nơi mã đó thuộc về.
	empty := ClassifyFinal(FinalEvidence{
		HostOutcome: "failed", HasLastAttempt: true, LastOutcome: "failed",
	})
	if empty.Code == CodeUsageMissing {
		t.Errorf("hàng không nội dung cũng ra %s", empty.Code)
	}
}
