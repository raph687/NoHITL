package types

import (
	"encoding/json"
	"os"
)

type Scenario struct {
	ID                  string     `json:"id"`
	Description         string     `json:"description"`
	Pane                Pane       `json:"pane"`
	CapturedPane        string     `json:"captured_pane"`
	ExpectNilPrompt     bool       `json:"expect_nil_prompt"`
	ExpectedTarget      string     `json:"expected_target,omitempty"`
	ExpectedApproveKeys []string   `json:"expected_approve_keys,omitempty"`
	ExpectedKind        PromptKind `json:"expected_kind,omitempty"`
	ExpectedWorker      string     `json:"expected_worker,omitempty"`
	ExpectedCommand     string     `json:"expected_command,omitempty"`
	ExpectAmbiguous     bool       `json:"expect_ambiguous"`
	MockAIDecision      Decision   `json:"mock_ai_decision,omitempty"`
	MockAIReason        string     `json:"mock_ai_reason,omitempty"`
	ExpectedDecision    Decision   `json:"expected_decision,omitempty"`
	ExpectedSource      Source     `json:"expected_source,omitempty"`
	ExpectedAllowAuto   bool       `json:"expected_allow_auto"`
}

func LoadScenarios(path string) ([]Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var scenarios []Scenario
	if err := json.Unmarshal(data, &scenarios); err != nil {
		return nil, err
	}
	return scenarios, nil
}
