package test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	. "cpa-usage-keeper/internal/api"
	"cpa-usage-keeper/internal/auth"
	"cpa-usage-keeper/internal/cpa"
	"cpa-usage-keeper/internal/entities"
	"cpa-usage-keeper/internal/quota"
	"cpa-usage-keeper/internal/service"
)

func TestCredentialCooldownInAdminAndKeyPages(t *testing.T) {
	db := openAPITestDatabase(t)
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	model := map[string]any{"scope": "model", "model_key": "gpt-demo", "reason": "transient_rate_limit",
		"retry_at": until, "remaining_seconds": 1, "http_status": 429, "backoff_level": 0}
	files := []map[string]any{
		{"auth_index": "private-cooling", "unavailable": true, "next_retry_after": until, "status_message": "private message"},
		{"auth_index": "private-both", "cooldowns": []any{
			map[string]any{"scope": "credential", "reason": "credential_quota", "retry_at": until, "model_key": "private-stray"},
			model,
			map[string]any{"scope": "model", "reason": "quota", "model_key": "private-ended", "retry_at": until.Add(-2 * time.Hour)},
		}},
		{"auth_index": "private-model-only", "unavailable": true, "next_retry_after": until, "cooldowns": []any{model}},
		{"auth_index": "private-active", "unavailable": false, "cooldowns": []any{
			map[string]any{"scope": "model", "model_key": "another-model", "retry_at": until, "reason": "private-reason"},
		}},
		{"auth_index": "private-empty", "unavailable": true, "next_retry_after": until, "cooldowns": []any{}},
		{"auth_index": "private-expired", "unavailable": true, "next_retry_after": until.Add(-2 * time.Hour)},
		{"auth_index": "private-disabled", "unavailable": true, "next_retry_after": until, "disabled": true},
		{"auth_index": "private-invalid", "unavailable": true},
		{"auth_index": "private-model", "unavailable": false, "model_quotas": map[string]any{"model": map[string]any{"next_retry_after": until}}},
	}
	for _, file := range files {
		item := entities.UsageIdentity{AuthType: entities.UsageIdentityAuthTypeCredential, Type: "codex", Name: "Account", Identity: file["auth_index"].(string)}
		if err := db.Create(&item).Error; err != nil {
			t.Fatal(err)
		}
	}
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v8/management/routing/cooldown/reset" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v8/management/credentials" {
			t.Errorf("unexpected CPA request %s %s", r.Method, r.URL.Path)
		}
		calls++
		if calls > 2 {
			files = nil
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": files})
	}))
	defer upstream.Close()
	client := cpa.NewClient(upstream.URL, "test", time.Second, false)
	identities := service.NewUsageIdentityServiceWithOptions(db, nil, service.UsageIdentityServiceOptions{CredentialCooldowns: client.CredentialCooldowns})
	sessions := auth.NewSessionManager(time.Hour)
	admin, _, err := sessions.Create()
	if err != nil {
		t.Fatal(err)
	}
	viewer, _, err := sessions.CreateAPIKeyViewer(42)
	if err != nil {
		t.Fatal(err)
	}
	cfg := AuthConfig{Enabled: true, LoginPassword: "secret", SessionTTL: time.Hour}
	router := NewRouter(nil, nil, nil, nil, cfg, NewAuthHandler(cfg, sessions), "", OptionalProviders{
		CPAAPIKeys: &authCPAAPIKeyStub{row: entities.CPAAPIKey{ID: 42, APIKey: "private-key"}}, UsageIdentity: identities,
	})
	for path, token := range map[string]string{"/usage/identities/page?auth_type=1": admin, "/key-credentials": viewer} {
		resp := serveAPIGet(router, "/api/v1"+path, &http.Cookie{Name: standardSessionCookieName, Value: token})
		body := resp.Body.String()
		if resp.Code != http.StatusOK || strings.Count(body, `"cooldown_until"`) != 2 ||
			!strings.Contains(body, `"cooldown_until":"`+until.Format(time.RFC3339)+`"`) || strings.Contains(body, "private message") ||
			(token == viewer && strings.Contains(body, "private-")) {
			t.Fatalf("unexpected %s cooldown response %d %s", path, resp.Code, body)
		}
		var page struct {
			Items []struct {
				Until     *time.Time                    `json:"cooldown_until"`
				Cooldowns []entities.CredentialCooldown `json:"cooldowns"`
			} `json:"identities"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		var credentialCount, modelCount int
		for _, row := range page.Items {
			for _, cd := range row.Cooldowns {
				if !cd.RetryAt.Equal(until) || cd.RemainingSeconds < 3500 || cd.RemainingSeconds > 3600 {
					t.Fatalf("invalid retry time: %+v", cd)
				}
				switch cd.Scope {
				case "credential":
					credentialCount++
					if row.Until == nil || cd.ModelKey != "" || (len(row.Cooldowns) == 2 && cd.Reason != "credential_quota") {
						t.Fatalf("invalid credential cooldown: %+v", row)
					}
				case "model":
					modelCount++
					if len(row.Cooldowns) == 1 && row.Until != nil {
						t.Fatal("model cooldown became a credential restriction")
					}
					if cd.ModelKey == "gpt-demo" {
						if cd.Reason != "transient_rate_limit" || cd.HTTPStatus != 429 || cd.BackoffLevel == nil || *cd.BackoffLevel != 0 {
							t.Fatalf("missing model details: %+v", cd)
						}
					} else if cd.ModelKey != "another-model" || cd.Reason != "unknown" {
						t.Fatalf("unexpected model cooldown: %+v", cd)
					}
				}
			}
		}
		if credentialCount != 2 || modelCount != 3 {
			t.Fatalf("unexpected cooldown counts %d %d", credentialCount, modelCount)
		}
	}
	if err := client.ResetQuota(t.Context(), "private-both"); err != nil || len(client.CredentialCooldowns(t.Context())["private-both"]) != 0 {
		t.Fatalf("cooldown still present after reset: %v", err)
	}
	if _, err := client.FetchCredentials(t.Context()); err != nil || len(client.CredentialCooldowns(t.Context())["private-both"]) != 2 {
		t.Fatalf("expected a new cooldown from the next CPA snapshot: %v", err)
	}
	if _, err := client.FetchCredentials(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(client.CredentialCooldowns(t.Context())) != 0 {
		t.Fatal("CPA recovery did not clear the cached cooldown")
	}
}

func TestAPIKeyViewerCredentialsReadOnly(t *testing.T) {
	sessions := auth.NewSessionManager(time.Hour)
	token, _, err := sessions.CreateAPIKeyViewer(42)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: standardSessionCookieName, Value: token}
	config := AuthConfig{Enabled: true, LoginPassword: "secret", SessionTTL: time.Hour}
	keys := &authCPAAPIKeyStub{row: entities.CPAAPIKey{ID: 42, APIKey: "private-key"}}
	expires := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	var filter service.ListUsageIdentitiesRequest
	identities := identityMetadataStub{
		pagedActiveReq: &filter, pagedActiveTotal: 2,
		pagedActiveItems: []entities.UsageIdentity{
			{ID: 7, AuthType: entities.UsageIdentityAuthTypeCredential, Type: "codex", Identity: "private-index", Name: "account@example.com",
				Alias: new("Team A"), FileName: new("account.json"), FilePath: new("/private/path"), Note: new("private-note"),
				Priority: new(3), ActiveUntil: &expires, TotalRequests: 45, ResetTotalRequests: 3},
			{ID: 8, AuthType: entities.UsageIdentityAuthTypeCredential, Type: "claude", Disabled: new(true), Identity: "private-disabled"},
		},
		pagedHealth: []service.UsageCredentialHealthSnapshot{{TotalSuccess: 9}},
	}
	now := time.Now()
	quotas := &quotaProviderStub{cacheResponse: quota.CacheResponse{Items: []quota.CachedQuotaItem{
		{AuthIndex: "private-index", Status: quota.RefreshTaskStatusCompleted, RefreshedAt: &now,
			Quota: &quota.CheckResponse{ID: "private-id", Quota: []quota.QuotaRow{{Key: "five_hour", UsedPercent: new(25.0), ResetAt: "2026-05-12T10:00:00Z"}}}},
		{AuthIndex: "private-disabled", Status: quota.RefreshTaskStatusFailed, Error: "private-error"},
	}}}
	router := NewRouter(nil, nil, nil, nil, config, NewAuthHandler(config, sessions), "", OptionalProviders{
		CPAAPIKeys: keys, UsageIdentity: identities, Quota: quotas,
	})
	const path = "/api/v1/key-credentials"
	response := serveAPIGet(router, path+"?page_size=10&sort=priority", cookie)
	body := response.Body.String()
	if response.Code != http.StatusOK || filter.AuthType == nil || *filter.AuthType != entities.UsageIdentityAuthTypeCredential || filter.ActiveOnly != nil {
		t.Fatalf("unexpected credentials response %d %s, filter %+v", response.Code, body, filter)
	}
	for _, want := range []string{
		`"name":"account@example.com"`, `"displayName":"Team A"`, `"alias":"Team A"`, `"file_name":"account.json"`,
		`"priority":3`, `"active_until":"2027-01-02T08:00:00Z"`, `"total_requests":42`, `"total_success":9`,
		`"disabled":true`, `"usedPercent":25`, `"resetAt":"2026-05-12T10:00:00Z"`, `"quota_refreshed_at"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
	for _, field := range []string{"private", "auth_index", "file_path", "subscription_billing", "upstream_responses"} {
		if strings.Contains(body, field) {
			t.Fatalf("unexpected %s in %s", field, body)
		}
	}
	if response := serveAPIGet(router, path); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", response.Code)
	}
	for _, query := range []string{"?auth_type=2", "?sort=subscription_period_end"} {
		if response := serveAPIGet(router, path+query, cookie); response.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d", query, response.Code)
		}
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/usage/identities/page"}, {http.MethodPatch, "/credentials/status"},
		{http.MethodPatch, "/credentials/7/priority"}, {http.MethodPatch, "/usage/identities/7"},
		{http.MethodPost, "/usage/identities/7/stats/reset"}, {http.MethodGet, "/usage/events"},
		{http.MethodDelete, "/quota/history/7/cycles/1"}, {http.MethodPut, "/quota/history/7/cycles/1/subscription-plan"},
		{http.MethodDelete, "/credentials"}, {http.MethodPost, "/quota/refresh"}, {http.MethodPost, "/quota/cache"},
	} {
		if response := serveCostReadGateRequest(router, route.method, "/api/v1"+route.path, cookie); response.Code != http.StatusForbidden {
			t.Fatalf("%s %s status = %d", route.method, route.path, response.Code)
		}
	}
}

func TestAPIKeyViewerCredentialDetails(t *testing.T) {
	db := openAPITestDatabase(t)
	if err := db.Create(&[]entities.UsageIdentity{
		{ID: 7, AuthType: entities.UsageIdentityAuthTypeCredential, Identity: "private-index", Type: "codex", Disabled: new(true)},
		{ID: 8, AuthType: entities.UsageIdentityAuthTypeAIProvider, Identity: "private-provider"},
		{ID: 9, AuthType: entities.UsageIdentityAuthTypeCredential, Identity: "private-deleted", IsDeleted: true},
	}).Error; err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessionManager(time.Hour)
	token, _, err := sessions.CreateAPIKeyViewer(42)
	if err != nil {
		t.Fatal(err)
	}
	viewer := &http.Cookie{Name: standardSessionCookieName, Value: token}
	adminToken, _, err := sessions.Create()
	if err != nil {
		t.Fatal(err)
	}
	admin := &http.Cookie{Name: standardSessionCookieName, Value: adminToken}
	quotas := &quotaProviderStub{historyResponse: quota.CodexQuotaHistoryResponse{
		Provider: "codex", Cycles: []quota.CodexQuotaHistoryCycle{{ID: 17, Status: "current"}},
	}}
	events := &errorEventsStub{response: service.ErrorEventListResponse{
		Events:  []entities.ErrorEvent{{ID: 3, Timestamp: time.Now(), AuthIndex: "private-index", Body: "rate limited", StatusCode: 429}},
		HasMore: true,
	}}
	config := AuthConfig{Enabled: true, LoginPassword: "secret", SessionTTL: time.Hour}
	router := NewRouter(nil, nil, nil, nil, config, NewAuthHandler(config, sessions), "", OptionalProviders{
		CPAAPIKeys:    &authCPAAPIKeyStub{row: entities.CPAAPIKey{ID: 42, APIKey: "private-key"}},
		UsageIdentity: service.NewUsageIdentityService(db), Quota: quotas, ErrorEvents: events,
	})
	for _, route := range []struct{ suffix, adminPath, want string }{
		{"/models?range=30d", "/usage/identities/7/models?range=30d", `"range":"30d"`},
		{"/quota-history?window_role=secondary", "/quota/history/private-index?window_role=secondary", `"status":"current"`},
		{"/errors?page_size=10", "/usage/identities/7/errors?page_size=10", `"next_cursor"`},
	} {
		path := "/api/v1/key-credentials/7" + route.suffix
		expected := serveAPIGet(router, "/api/v1"+route.adminPath, admin)
		response := serveAPIGet(router, path, viewer)
		body := response.Body.String()
		if response.Code != http.StatusOK || body != expected.Body.String() || !strings.Contains(body, route.want) || strings.Contains(body, "private") {
			t.Fatalf("%s: got %d %s, admin response %s", path, response.Code, body, expected.Body.String())
		}
		assertNoStoreHeaders(t, response)
		if got := serveAPIGet(router, path).Code; got != http.StatusUnauthorized {
			t.Fatalf("anonymous %s status = %d", path, got)
		}
		if got := serveAPIGet(router, "/api/v1"+route.adminPath, viewer).Code; got != http.StatusForbidden {
			t.Fatalf("viewer %s status = %d", route.adminPath, got)
		}
		for _, id := range []string{"8", "9", "10"} {
			if got := serveAPIGet(router, "/api/v1/key-credentials/"+id+route.suffix, viewer).Code; got != http.StatusNotFound {
				t.Fatalf("identity %s %s status = %d", id, route.suffix, got)
			}
		}
	}
	if req := quotas.historyRequest; req.AuthIndex != "private-index" || req.WindowRole == nil || *req.WindowRole != "secondary" {
		t.Fatalf("unexpected history request: %+v", req)
	}
	if events.request.IdentityID != 7 || events.request.PageSize != 10 {
		t.Fatalf("unexpected errors request: %+v", events.request)
	}
}
