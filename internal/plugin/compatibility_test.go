package plugin

import (
	"encoding/json"
	"testing"
)

func TestRegistrationMatchesCPAPluginSchemaFive(t *testing.T) {
	payload, errRegister := handleRegister([]byte(`{"schema_version":5}`))
	if errRegister != nil {
		t.Fatalf("handleRegister: %v", errRegister)
	}
	var response struct {
		OK     bool `json:"ok"`
		Result struct {
			SchemaVersion int `json:"schema_version"`
		} `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(payload, &response); errUnmarshal != nil {
		t.Fatalf("unmarshal registration: %v", errUnmarshal)
	}
	if !response.OK {
		t.Fatalf("registration không OK: %s", payload)
	}
	if response.Result.SchemaVersion != 5 {
		t.Fatalf("schema_version = %d, muốn 5 để khớp CPA 7.2.151", response.Result.SchemaVersion)
	}
}
