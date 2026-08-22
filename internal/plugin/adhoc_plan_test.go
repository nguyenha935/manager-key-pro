package plugin

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/keyview"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// A plan is ONE total kind with every sub-quota line declared together, and a key
// carries several plans that requests spend in order. These tests hold the two things
// the admin side could not previously express: creating a multi-line plan without going
// through the catalog, and changing the order.

func mgmtCall(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, errBody := json.Marshal(body)
	if errBody != nil {
		t.Fatalf("marshal body: %v", errBody)
	}
	out, errCall := handleManagement(mustJSON(t, managementRequest{
		Method: method, Path: path, Body: raw,
	}))
	if errCall != nil {
		t.Fatalf("handleManagement(%s %s) error = %v", method, path, errCall)
	}
	status, _, decoded := decodeRedirect(t, out)
	return status, decoded
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

// seedKey creates a user and a key through the store, returning the key id.
func seedKey(t *testing.T) string {
	t.Helper()
	user, errUser := app.db.Users().Create("owner", "x", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	if _, errExec := app.db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, last4, name, status, created_at, updated_at)
		VALUES ('k1', ?, 'hash-k1', x'00', x'00', 'mkp_ab', '1234', 'k', 'active', 1, 1)`,
		user.ID); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}
	return "k1"
}

// TestAdHocPlanTakesEveryLineAtOnce: the ad-hoc path used to make one-line plans only, so
// reaching the multi-line shape required creating a catalog plan first.
func TestAdHocPlanTakesEveryLineAtOnce(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)

	status, body := mgmtCall(t, "POST", "/keys/packages", map[string]any{
		"key_id": keyID, "mode": store.QuotaModeRolling, "group_label": "Gói A",
		"lines": []map[string]any{
			{"dimension": store.DimensionToken, "total_amount": 1_000_000, "period_hours": 5},
			{"dimension": store.DimensionRequest, "total_amount": 200, "period_hours": 24},
			{"dimension": store.DimensionCredit, "unlimited": true, "period_hours": 5},
		},
	})
	if status != 200 {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	members, _ := body["members"].([]any)
	if len(members) != 3 {
		t.Fatalf("created %d lines, want 3: %v", len(members), body)
	}

	// All three lines belong to ONE plan, which is what makes them gate each other.
	groups, errGroups := app.db.PackageGroups().ListGroups(keyID)
	if errGroups != nil {
		t.Fatalf("list groups: %v", errGroups)
	}
	if len(groups) != 1 {
		t.Fatalf("got %d plans, want 1 — the lines were split apart", len(groups))
	}
	if groups[0].Label != "Gói A" {
		t.Errorf("plan label = %q, want %q", groups[0].Label, "Gói A")
	}
	if len(groups[0].Members) != 3 {
		t.Fatalf("plan holds %d lines, want 3", len(groups[0].Members))
	}

	var unlimited int
	for _, member := range groups[0].Members {
		if member.QuotaMode != store.QuotaModeRolling {
			t.Errorf("line %s mode = %q, want the plan's mode", member.Dimension, member.QuotaMode)
		}
		if member.IsUnlimited() {
			unlimited++
		}
	}
	if unlimited != 1 {
		t.Errorf("%d unlimited lines, want exactly the credit line", unlimited)
	}
}

// TestAdHocPlanRejectsIncoherentLines: a plan that silently lost a line would look
// configured and enforce less than the admin asked for, so a bad line fails the request.
func TestAdHocPlanRejectsIncoherentLines(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)

	cases := []struct {
		name string
		body map[string]any
	}{
		{"no total kind", map[string]any{"key_id": keyID, "mode": "",
			"lines": []map[string]any{{"dimension": store.DimensionToken, "total_amount": 10, "period_hours": 5}}}},
		{"unknown unit", map[string]any{"key_id": keyID, "mode": store.QuotaModeRolling,
			"lines": []map[string]any{{"dimension": "bananas", "total_amount": 10, "period_hours": 5}}}},
		{"rolling line without a period", map[string]any{"key_id": keyID, "mode": store.QuotaModeRolling,
			"lines": []map[string]any{{"dimension": store.DimensionToken, "total_amount": 10}}}},
		{"amount neither given nor waived", map[string]any{"key_id": keyID, "mode": store.QuotaModeRolling,
			"lines": []map[string]any{{"dimension": store.DimensionToken, "period_hours": 5}}}},
		{"one good line and one bad", map[string]any{"key_id": keyID, "mode": store.QuotaModeRolling,
			"lines": []map[string]any{
				{"dimension": store.DimensionToken, "total_amount": 10, "period_hours": 5},
				{"dimension": store.DimensionRequest, "total_amount": 10},
			}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := mgmtCall(t, "POST", "/keys/packages", tc.body)
			if status != 400 {
				t.Fatalf("status = %d, want 400: %v", status, body)
			}
			if message, _ := body["error"].(string); message == "" {
				t.Error("rejected without saying why")
			}
			groups, _ := app.db.PackageGroups().ListGroups(keyID)
			if len(groups) != 0 {
				t.Errorf("a rejected request still wrote %d plans", len(groups))
			}
		})
	}
}

// TestLifetimePlanLinesCarryNoPeriod: a lifetime line with a period would read as a
// window that renews, and it never would.
func TestLifetimePlanLinesCarryNoPeriod(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)

	status, body := mgmtCall(t, "POST", "/keys/packages", map[string]any{
		"key_id": keyID, "mode": store.QuotaModeLifetime,
		"lines": []map[string]any{
			// A period is sent deliberately: the form hides the column for a lifetime
			// plan, but an API caller can still pass one.
			{"dimension": store.DimensionToken, "total_amount": 500, "period_hours": 5},
		},
	})
	if status != 200 {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	groups, _ := app.db.PackageGroups().ListGroups(keyID)
	if len(groups) != 1 || len(groups[0].Members) != 1 {
		t.Fatalf("want one plan with one line, got %+v", groups)
	}
	if hours := groups[0].Members[0].WindowHours; hours != 0 {
		t.Errorf("lifetime line kept period %d hours, want 0", hours)
	}
}

// TestGroupPriorityReordersTheChain.
func TestGroupPriorityReordersTheChain(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)

	ids := make([]string, 0, 3)
	for _, label := range []string{"Gói A", "Gói B", "Gói C"} {
		_, body := mgmtCall(t, "POST", "/keys/packages", map[string]any{
			"key_id": keyID, "mode": store.QuotaModeLifetime, "group_label": label,
			"lines": []map[string]any{{"dimension": store.DimensionToken, "total_amount": 100}},
		})
		id, _ := body["group_id"].(string)
		if id == "" {
			t.Fatalf("no group id for %s: %v", label, body)
		}
		ids = append(ids, id)
	}

	// Put the last plan first. The whole order goes in one request because moving one
	// plan changes every position after it.
	want := []string{ids[2], ids[0], ids[1]}
	status, body := mgmtCall(t, "POST", "/keys/packages/group-priority", map[string]any{
		"key_id": keyID, "order": want,
	})
	if status != 200 {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}

	groups, errGroups := app.db.PackageGroups().ListGroups(keyID)
	if errGroups != nil {
		t.Fatalf("list groups: %v", errGroups)
	}
	got := make([]string, 0, len(groups))
	for _, group := range groups {
		got = append(got, group.ID)
	}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("chain order = %v, want %v", got, want)
		}
	}

	// The response is the key detail, and its plan chain must already reflect the move —
	// a page that has to guess the new order will show a different one than the gate uses.
	plans, _ := body["plans"].([]any)
	if len(plans) != 3 {
		t.Fatalf("response carries %d plans, want 3", len(plans))
	}
	first, _ := plans[0].(map[string]any)
	if id, _ := first["group_id"].(string); id != want[0] {
		t.Errorf("response lists %q first, want %q", id, want[0])
	}
	if state, _ := first["state"].(string); state != keyview.PlanServing {
		t.Errorf("the first plan is %q, want it serving", state)
	}
}

// TestGroupPriorityValidatesBeforeWriting: a wrong id in the last position must not leave
// the earlier plans already moved.
func TestGroupPriorityValidatesBeforeWriting(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)

	ids := make([]string, 0, 2)
	for _, label := range []string{"Gói A", "Gói B"} {
		_, body := mgmtCall(t, "POST", "/keys/packages", map[string]any{
			"key_id": keyID, "mode": store.QuotaModeLifetime, "group_label": label,
			"lines": []map[string]any{{"dimension": store.DimensionToken, "total_amount": 100}},
		})
		id, _ := body["group_id"].(string)
		ids = append(ids, id)
	}
	before, _ := app.db.PackageGroups().ListGroups(keyID)

	status, body := mgmtCall(t, "POST", "/keys/packages/group-priority", map[string]any{
		"key_id": keyID, "order": []string{ids[1], "grp_belongs_to_nobody"},
	})
	if status != 400 {
		t.Fatalf("status = %d, want 400: %v", status, body)
	}
	after, _ := app.db.PackageGroups().ListGroups(keyID)
	for i := range before {
		if before[i].ID != after[i].ID || before[i].Priority != after[i].Priority {
			t.Fatalf("a rejected reorder still moved plans: %v → %v", before, after)
		}
	}
}
