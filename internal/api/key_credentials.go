package api

import (
	"net/http"
	"strconv"
	"time"

	"cpa-usage-keeper/internal/entities"
	"cpa-usage-keeper/internal/quota"
	"cpa-usage-keeper/internal/repository"
	"cpa-usage-keeper/internal/service"
	"github.com/gin-gonic/gin"
)

// 只发布展示需要的全局统计和标准化额度。名称由前端按类型和本地 ID 生成，
// 不透传管理员身份、文件名、auth_index、计费设置或上游原始响应。
type keyCredential struct {
	ID               string                         `json:"id"`
	Type             string                         `json:"type"`
	Disabled         bool                           `json:"disabled"`
	Subscription     *quota.SubscriptionInfo        `json:"subscription,omitempty"`
	StatsResetAt     *time.Time                     `json:"stats_reset_at,omitempty"`
	LastUsedAt       *time.Time                     `json:"last_used_at,omitempty"`
	StatsUpdatedAt   *time.Time                     `json:"stats_updated_at,omitempty"`
	PeriodStats      usageIdentityPeriodStats       `json:"period_stats"`
	CredentialHealth *usageCredentialHealthResponse `json:"credential_health,omitempty"`
	Quota            []quota.QuotaRow               `json:"quota,omitempty"`
	QuotaRefreshedAt *time.Time                     `json:"quota_refreshed_at,omitempty"`
}

func registerKeyCredentialsRoute(router gin.IRoutes, identities service.UsageIdentityProvider, quotas QuotaProvider) {
	router.GET("/key-credentials", func(c *gin.Context) {
		setNoStoreHeaders(c)
		if _, _, ok := activeAPIKeyViewerContext(c); !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		request, ok := parseUsageIdentitiesPageRequest(c)
		if !ok {
			return
		}
		if request.AuthType != nil && *request.AuthType != entities.UsageIdentityAuthTypeCredential {
			c.JSON(http.StatusBadRequest, gin.H{"error": "only credentials are supported"})
			return
		}
		// 按订阅到期时间排序会顺延自动续订记录，不能进入只读路径。
		switch request.Sort {
		case "", repository.UsageIdentityPageSortTotalRequests, repository.UsageIdentityPageSortTotalTokens, repository.UsageIdentityPageSortLastUsedAt:
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported credential sort"})
			return
		}
		authType := entities.UsageIdentityAuthTypeCredential
		request.AuthType = &authType
		request.PageSize = min(request.PageSize, 50)
		if identities == nil {
			c.JSON(http.StatusNotImplemented, gin.H{"error": "credentials are not configured"})
			return
		}
		result, err := identities.ListActiveUsageIdentitiesPage(c.Request.Context(), request)
		if err != nil {
			writeInternalError(c, "list key credentials failed", err)
			return
		}
		rows := make([]keyCredential, 0, len(result.Items))
		indexes := make([]string, 0, len(result.Items))
		positions := make(map[string]int, len(result.Items))
		for i, item := range result.Items {
			if item.AuthType != authType || item.IsDeleted {
				continue
			}
			row := keyCredential{
				ID: strconv.FormatInt(item.ID, 10), Type: item.Type,
				Disabled:     item.Disabled != nil && *item.Disabled,
				Subscription: quota.ResolveIdentitySubscription(item),
				PeriodStats:  identityPeriodStats(item), StatsResetAt: item.StatsResetAt,
				LastUsedAt: item.LastUsedAt, StatsUpdatedAt: item.StatsUpdatedAt,
			}
			if i < len(result.CredentialHealth) {
				row.CredentialHealth = mapUsageCredentialHealthResponse(&result.CredentialHealth[i])
			}
			if supported := quota.PluginQuotaSupported(item); item.Identity != "" && (supported == nil || *supported) {
				positions[item.Identity] = len(rows)
				indexes = append(indexes, item.Identity)
			}
			rows = append(rows, row)
		}
		if quotas != nil && len(indexes) > 0 {
			cache, err := quotas.GetCachedQuota(c.Request.Context(), quota.CacheRequest{AuthIndexes: indexes})
			if err != nil {
				writeInternalError(c, "read key credential quota cache failed", err)
				return
			}
			for _, cached := range cache.Items {
				i, found := positions[cached.AuthIndex]
				if !found || cached.Status != quota.RefreshTaskStatusCompleted || cached.Quota == nil {
					continue
				}
				rows[i].Quota = cached.Quota.Quota
				rows[i].QuotaRefreshedAt = cached.RefreshedAt
				if cached.Quota.Subscription != nil {
					rows[i].Subscription = cached.Quota.Subscription
				}
			}
		}
		counts := make([]usageIdentityTypeCount, 0, len(result.TypeCounts))
		for _, count := range result.TypeCounts {
			counts = append(counts, usageIdentityTypeCount{Type: count.Type, Count: count.Count})
		}
		c.JSON(http.StatusOK, gin.H{
			"identities": rows, "type_counts": counts, "timezone": time.Local.String(),
			"page": request.Page, "page_size": request.PageSize, "total_count": result.Total,
			"total_pages": totalPages(result.Total, request.PageSize),
		})
	})
}
