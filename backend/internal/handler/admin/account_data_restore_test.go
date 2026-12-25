package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func postAccountData(t *testing.T, router *gin.Engine, path string, accounts []DataAccount, result any) {
	t.Helper()
	body, err := json.Marshal(DataImportRequest{Data: DataPayload{Proxies: []DataProxy{}, Accounts: accounts}})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/data"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &struct{ Data any }{result}))
}

// accountsOfEveryKind lists what the console can create. Pairs with similar identities are
// different accounts with their own limits.
func accountsOfEveryKind() []service.Account {
	vertexKey := `{"client_email":"robot@example.test","private_key":"pem","project_id":"project"}`
	accounts := []service.Account{
		{Name: "ChatGPT Team, first member", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Credentials: map[string]any{"refresh_token": "1", "chatgpt_account_id": "team", "chatgpt_user_id": "first", "email": "first@example.test"}},
		{Name: "ChatGPT Team, second member", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Credentials: map[string]any{"refresh_token": "2", "chatgpt_account_id": "team", "chatgpt_user_id": "second", "email": "second@example.test"}},
		{Name: "ChatGPT Plus of the first member", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Credentials: map[string]any{"refresh_token": "3", "chatgpt_account_id": "personal", "chatgpt_user_id": "first", "email": "first@example.test"}},
		{Name: "Codex agent identity", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
			Credentials: map[string]any{"auth_mode": service.OpenAIAuthModeAgentIdentity, "agent_runtime_id": "runtime", "agent_private_key": "pem", "chatgpt_account_id": "agent", "chatgpt_user_id": "agent"}},
		{Name: "Claude Max", Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "4"},
			Extra: map[string]any{"account_uuid": "person", "org_uuid": "personal", "email_address": "person@example.test"}},
		{Name: "Claude Team of the same person", Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "5"},
			Extra: map[string]any{"account_uuid": "person", "org_uuid": "team", "email_address": "person@example.test"}},
		{Name: "Claude setup token", Platform: service.PlatformAnthropic, Type: service.AccountTypeSetupToken, Credentials: map[string]any{"access_token": "6"}},
		{Name: "Bedrock with access keys", Platform: service.PlatformAnthropic, Type: service.AccountTypeBedrock,
			Credentials: map[string]any{"auth_mode": "sigv4", "aws_region": "us-east-1", "aws_access_key_id": "id", "aws_secret_access_key": "secret"}},
		{Name: "Bedrock with an API key", Platform: service.PlatformAnthropic, Type: service.AccountTypeBedrock,
			Credentials: map[string]any{"auth_mode": "apikey", "aws_region": "us-east-1", "api_key": "7"}},
		{Name: "Gemini OAuth", Platform: service.PlatformGemini, Type: service.AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "8", "project_id": "project"}},
		{Name: "Antigravity OAuth", Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "9", "email": "person@example.test"}},
		{Name: "Antigravity relay", Platform: service.PlatformAntigravity, Type: service.AccountTypeUpstream, Credentials: map[string]any{"api_key": "10", "base_url": "https://relay.example.test"}},
		{Name: "Grok OAuth", Platform: service.PlatformGrok, Type: service.AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "11", "email": "person@example.test"}},
	}
	for _, platform := range []string{service.PlatformAnthropic, service.PlatformGemini} {
		for name, credentials := range map[string]map[string]any{
			"Vertex in one region":     {"service_account_json": vertexKey, "project_id": "project", "location": "us-east5"},
			"Vertex in another region": {"service_account_json": vertexKey, "project_id": "project", "location": "europe-west1"},
			"Vertex, other project":    {"service_account_json": vertexKey, "project_id": "other", "location": "us-east5"},
		} {
			accounts = append(accounts, service.Account{Name: name + " " + platform, Platform: platform, Type: service.AccountTypeServiceAccount, Credentials: credentials})
		}
	}
	for _, platform := range []string{
		service.PlatformAnthropic, service.PlatformOpenAI, service.PlatformGemini, service.PlatformAntigravity, service.PlatformGrok, service.PlatformKimi,
		service.PlatformZhipu, service.PlatformDeepseek, service.PlatformMiniMax, service.PlatformOpenCodeGo, service.PlatformTypeSafe,
	} {
		accounts = append(accounts, service.Account{Name: "API key " + platform, Platform: platform, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "key"}})
	}
	return accounts
}

func TestAccountBackupRestoresEveryKindOfAccount(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()
	adminSvc.accounts = accountsOfEveryKind()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts/data", nil))
	var backup struct{ Data DataPayload }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &backup))
	require.Len(t, backup.Data.Accounts, len(adminSvc.accounts))

	adminSvc.accounts = nil // an empty new gateway
	var preview DataPreviewResult
	postAccountData(t, router, "/preview", backup.Data.Accounts, &preview)
	for _, row := range preview.Items {
		require.Equal(t, "ready", row.Status, "%s: %s", row.Name, row.Message)
	}
	var result DataImportResult
	postAccountData(t, router, "", backup.Data.Accounts, &result)
	require.Equal(t, len(backup.Data.Accounts), result.AccountCreated, "%+v", result.Items)
}

func TestAccountBackupDoesNotAddKnownAccountsAgain(t *testing.T) {
	router, adminSvc := setupAccountDataRouter()
	adminSvc.accounts = accountsOfEveryKind()
	for i := range adminSvc.accounts {
		adminSvc.accounts[i].ID = int64(i + 1)
	}
	rows := map[string]DataAccount{
		"ChatGPT Team, second member": {Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, // with a new email address
			Credentials: map[string]any{"refresh_token": "2", "chatgpt_account_id": "team", "chatgpt_user_id": "second", "email": "new@example.test"}},
		"ChatGPT Plus of the first member": {Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, // from a file without user IDs
			Credentials: map[string]any{"refresh_token": "3", "chatgpt_account_id": "personal"}},
		"Claude Team of the same person": {Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "5"},
			Extra: map[string]any{"account_uuid": "person", "org_uuid": "team"}},
		"Vertex in another region anthropic": {Platform: service.PlatformAnthropic, Type: service.AccountTypeServiceAccount,
			Credentials: map[string]any{"service_account_json": `{"client_email":"robot@example.test","private_key":"pem","project_id":"project"}`, "location": "europe-west1"}},
		"Antigravity OAuth": {Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "9", "email": "Person@example.test"}},
	}
	for existing, row := range rows {
		row.Name = "from a backup"
		var preview DataPreviewResult
		postAccountData(t, router, "/preview", []DataAccount{row}, &preview)
		require.Equal(t, "duplicate", preview.Items[0].Status, existing)
		require.Equal(t, existing, preview.Items[0].ExistingAccountName)
		var result DataImportResult
		postAccountData(t, router, "", []DataAccount{row}, &result)
		require.Equal(t, 1, result.AccountSkipped, existing)
	}
}
