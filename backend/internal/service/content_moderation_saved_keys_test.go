//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"

	"github.com/stretchr/testify/require"
)

func TestContentModerationTestSendsSavedKeysOnlyToTheSavedAddress(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path == "/v1/systemone" {
			answers := map[string]any{}
			for _, category := range ContentModerationCategories() {
				answers[category] = map[string]any{"type": "noul", "noul": 0.1}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"model": "test", "answers": answers})
			return
		}
		_ = json.NewEncoder(w).Encode(moderationAPIResponse{Results: []moderationAPIResult{{}}})
	}))
	defer server.Close()

	for _, engine := range []string{ContentModerationEngineOpenAI, ContentModerationEngineTypeSafe} {
		for _, tt := range []struct {
			name      string
			savedURL  string
			input     TestContentModerationAPIKeysInput
			wantKeys  []string
			wantError bool
		}{
			{name: "another address", savedURL: "https://moderation.example.com", input: TestContentModerationAPIKeysInput{BaseURL: server.URL}, wantError: true},
			{name: "another address with a prompt", savedURL: "https://moderation.example.com", input: TestContentModerationAPIKeysInput{BaseURL: server.URL, Prompt: "hello"}, wantError: true},
			{name: "another path on the saved host", savedURL: server.URL + "/tenant-a", input: TestContentModerationAPIKeysInput{BaseURL: server.URL}, wantError: true},
			{name: "another address with its own key", savedURL: "https://moderation.example.com", input: TestContentModerationAPIKeysInput{BaseURL: server.URL, APIKeys: []string{"typed"}}, wantKeys: []string{"Bearer typed"}},
			{name: "the saved address", savedURL: server.URL, input: TestContentModerationAPIKeysInput{BaseURL: " " + server.URL + "/ "}, wantKeys: []string{"Bearer saved"}},
			{name: "no address", savedURL: server.URL, input: TestContentModerationAPIKeysInput{Prompt: "hello"}, wantKeys: []string{"Bearer saved"}},
		} {
			t.Run(engine+"/"+tt.name, func(t *testing.T) {
				seen = nil
				cfg := defaultContentModerationConfig()
				profile := moderationEngineDefaults(engine)
				profile.BaseURL, profile.APIKeys = tt.savedURL, []string{"saved"}
				if engine == ContentModerationEngineTypeSafe {
					cfg.TypeSafe = profile
				} else {
					cfg.applyEngineProfile(profile)
				}
				raw, err := json.Marshal(cfg)
				require.NoError(t, err)
				svc := &ContentModerationService{
					settingRepo: &contentModerationTestSettingRepo{values: map[string]string{SettingKeyContentModerationConfig: string(raw)}},
					httpClient:  server.Client(),
				}

				tt.input.Engine = engine
				result, err := svc.TestAPIKeys(context.Background(), tt.input)

				require.Equal(t, tt.wantKeys, seen)
				if tt.wantError {
					require.Equal(t, "CONTENT_MODERATION_API_KEY_REQUIRED", infraerrors.Reason(err))
					return
				}
				require.NoError(t, err)
				require.Len(t, result.Items, 1)
				require.Equal(t, "ok", result.Items[0].Status)
			})
		}
	}
}
