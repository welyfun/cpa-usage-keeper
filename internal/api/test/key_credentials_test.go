package test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	. "cpa-usage-keeper/internal/api"
	"cpa-usage-keeper/internal/auth"
	"cpa-usage-keeper/internal/entities"
	"cpa-usage-keeper/internal/quota"
	"cpa-usage-keeper/internal/service"
)

func TestAPIKeyViewerCredentialsReadOnly(t *testing.T) {
	sessions := auth.NewSessionManager(time.Hour)
	token, _, err := sessions.CreateAPIKeyViewer(42)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: standardSessionCookieName, Value: token}
	config := AuthConfig{Enabled: true, LoginPassword: "secret", SessionTTL: time.Hour}
	keys := &authCPAAPIKeyStub{row: entities.CPAAPIKey{ID: 42, APIKey: "private-key"}}
	var filter service.ListUsageIdentitiesRequest
	identities := identityMetadataStub{
		pagedActiveReq: &filter, pagedActiveTotal: 2,
		pagedActiveItems: []entities.UsageIdentity{
			{ID: 7, AuthType: entities.UsageIdentityAuthTypeCredential, Type: "codex", Identity: "private-index", Name: "private@example.com",
				Alias: new("private-alias"), FileName: new("private-file.json"), Note: new("private-note"), TotalRequests: 45, ResetTotalRequests: 3},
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
	response := serveAPIGet(router, path+"?page_size=10&sort=total_requests", cookie)
	body := response.Body.String()
	if response.Code != http.StatusOK || filter.AuthType == nil || *filter.AuthType != entities.UsageIdentityAuthTypeCredential || filter.ActiveOnly != nil {
		t.Fatalf("unexpected credentials response %d %s, filter %+v", response.Code, body, filter)
	}
	for _, want := range []string{`"total_requests":42`, `"total_success":9`, `"disabled":true`, `"usedPercent":25`, `"resetAt":"2026-05-12T10:00:00Z"`, `"quota_refreshed_at"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
	for _, field := range []string{"private", "auth_index", "file_name", "subscription_billing", "upstream_responses"} {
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
		{http.MethodDelete, "/credentials"}, {http.MethodPost, "/quota/refresh"}, {http.MethodPost, "/quota/cache"},
	} {
		if response := serveCostReadGateRequest(router, route.method, "/api/v1"+route.path, cookie); response.Code != http.StatusForbidden {
			t.Fatalf("%s %s status = %d", route.method, route.path, response.Code)
		}
	}
}
