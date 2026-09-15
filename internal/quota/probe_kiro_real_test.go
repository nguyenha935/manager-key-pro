package quota

import "testing"

// kiroPhảnHồiThật là phản hồi getUsageLimits ĐO ĐƯỢC trên credential thật ngày
// 2026-09-15, đã bỏ khối userInfo vì nó mang email và mã người dùng.
//
// VÌ SAO GIỮ NGUYÊN VĂN. Bộ đọc của gói này được viết từ tên trường chép lại
// của kiro-plugin, tức từ một bản ghi chứ không từ một phản hồi. Ba chỗ trong
// phản hồi thật khác với điều em đoán, và cả ba chỉ lộ ra khi gọi thật:
//
//   - resourceType là "CREDIT", không phải "AGENTIC_REQUEST" như tham số truy
//     vấn gợi ý. Scope vì thế là CREDIT.
//   - unit là "INVOCATIONS", nên đại lượng là lượt gọi, không phải token.
//   - nextDateReset về dạng SỐ THỰC ký hiệu khoa học (1.7908128E9), tức số giây
//     từ 1970, không phải chuỗi mốc.
//
// Ba khoá limits, totalUsage và usageBreakdown có mặt nhưng rỗng hoặc null,
// nên bộ đọc không dùng chúng là đúng chứ không phải bỏ sót.
const kiroPhảnHồiThật = `{
  "daysUntilReset": 0,
  "limits": [],
  "nextDateReset": 1.7908128E+9,
  "overageConfiguration": {"overageLimit": null, "overageStatus": "DISABLED"},
  "subscriptionInfo": {
    "overageCapability": "OVERAGE_INCAPABLE",
    "subscriptionManagementTarget": "PURCHASE",
    "subscriptionTitle": "KIRO FREE",
    "type": "Q_DEVELOPER_STANDALONE_FREE",
    "upgradeCapability": "UPGRADE_CAPABLE"
  },
  "totalUsage": null,
  "usageBreakdown": null,
  "usageBreakdownList": [
    {
      "currentUsage": 1,
      "usageLimit": 50,
      "resourceType": "CREDIT",
      "unit": "INVOCATIONS",
      "nextDateReset": 1.7908128E+9
    }
  ]
}`

func TestKiroĐọcĐúngPhảnHồiThật(t *testing.T) {
	obs := chayKiro(t, kiroCred{Region: "us-east-1", AccessTokenCamel: "tok"},
		200, kiroPhảnHồiThật)
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	o := obs[0]
	if o.Scope != "CREDIT" {
		t.Errorf("scope = %q, muốn CREDIT đúng như phản hồi thật khai", o.Scope)
	}
	if o.Dimension != DimRequest {
		t.Errorf("đại lượng = %q, muốn request — đơn vị INVOCATIONS là lượt gọi", o.Dimension)
	}
	if o.Used != 1 || o.Total != 50 {
		t.Errorf("mức dùng = %v trên %v, muốn 1 trên 50", o.Used, o.Total)
	}
	got, ok := o.PercentUsed()
	if !ok || got != 2 {
		t.Errorf("1 trên 50 ra (%v, %v), muốn (2, true)", got, ok)
	}
	// 1.7908128E9 giây, tức mốc phải ra milli giây chứ không phải giây.
	if want := int64(1_790_812_800_000); o.ResetAt != want {
		t.Errorf("mốc reset = %d, muốn %d — số thực ký hiệu khoa học là SỐ GIÂY",
			o.ResetAt, want)
	}
}
