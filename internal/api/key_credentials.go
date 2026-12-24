package api

import (
	"net/http"
	"strconv"
	"time"

	"cpa-usage-keeper/internal/entities"
	"cpa-usage-keeper/internal/helper"
	"cpa-usage-keeper/internal/quota"
	"cpa-usage-keeper/internal/repository"
	"cpa-usage-keeper/internal/service"
	"github.com/gin-gonic/gin"
)

// 仅发布页面所需的展示字段。详情使用本地 ID，auth_index 和文件路径留在服务端。
type keyCredential struct {
	ID                   string                         `json:"id"`
	Name                 string                         `json:"name"`
	Alias                *string                        `json:"alias,omitempty"`
	DisplayName          string                         `json:"displayName"`
	FileName             *string                        `json:"file_name,omitempty"`
	Type                 string                         `json:"type"`
	Priority             *int                           `json:"priority,omitempty"`
	ActiveUntil          *time.Time                     `json:"active_until,omitempty"`
	Disabled             bool                           `json:"disabled"`
	CooldownUntil        *time.Time                     `json:"cooldown_until,omitempty"`
	Cooldowns            []entities.CredentialCooldown  `json:"cooldowns,omitempty"`
	PluginQuotaSupported *bool                          `json:"plugin_quota_supported,omitempty"`
	Subscription         *quota.SubscriptionInfo        `json:"subscription,omitempty"`
	StatsResetAt         *time.Time                     `json:"stats_reset_at,omitempty"`
	LastUsedAt           *time.Time                     `json:"last_used_at,omitempty"`
	StatsUpdatedAt       *time.Time                     `json:"stats_updated_at,omitempty"`
	PeriodStats          usageIdentityPeriodStats       `json:"period_stats"`
	CredentialHealth     *usageCredentialHealthResponse `json:"credential_health,omitempty"`
	Quota                []quota.QuotaRow               `json:"quota,omitempty"`
	QuotaRefreshedAt     *time.Time                     `json:"quota_refreshed_at,omitempty"`
}

func registerKeyCredentialsRoutes(router gin.IRouter, identities service.UsageIdentityProvider, quotas QuotaProvider, errorEvents service.ErrorEventProvider) {
	router.Use(func(c *gin.Context) {
		setNoStoreHeaders(c)
		if _, _, ok := activeAPIKeyViewerContext(c); !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		c.Next()
	})
	router.GET("", func(c *gin.Context) {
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
		case "", repository.UsageIdentityPageSortPriority, repository.UsageIdentityPageSortTotalRequests, repository.UsageIdentityPageSortTotalTokens, repository.UsageIdentityPageSortLastUsedAt:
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
			// CPA 缺少账号和文件名时可能用 auth_index 填充 Name。
			if item.Name == item.Identity {
				item.Name = ""
			}
			row := keyCredential{
				ID: strconv.FormatInt(item.ID, 10), Type: item.Type,
				Name: item.Name, Alias: item.Alias, DisplayName: helper.UsageIdentityDisplayName(item), FileName: item.FileName,
				Priority: item.Priority, ActiveUntil: item.ActiveUntil,
				Disabled:             item.Disabled != nil && *item.Disabled,
				CooldownUntil:        item.CooldownUntil,
				Cooldowns:            item.Cooldowns,
				PluginQuotaSupported: quota.PluginQuotaSupported(item),
				Subscription:         quota.ResolveIdentitySubscription(item),
				PeriodStats:          identityPeriodStats(item), StatsResetAt: item.StatsResetAt,
				LastUsedAt: item.LastUsedAt, StatsUpdatedAt: item.StatsUpdatedAt,
			}
			if row.DisplayName == item.Identity {
				row.DisplayName = item.Type
			}
			if i < len(result.CredentialHealth) {
				row.CredentialHealth = mapUsageCredentialHealthResponse(&result.CredentialHealth[i])
			}
			if supported := row.PluginQuotaSupported; item.Identity != "" && (supported == nil || *supported) {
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

	// 详情与列表范围一致，允许已禁用的认证文件，排除已删除记录和 AI Provider。
	detail := func(write func(*gin.Context, entities.UsageIdentity)) gin.HandlerFunc {
		return func(c *gin.Context) {
			result, ok := readUsageIdentityDetail(c, identities)
			if !ok {
				return
			}
			item := result.Identity
			if item.AuthType != entities.UsageIdentityAuthTypeCredential || item.IsDeleted {
				c.JSON(http.StatusNotFound, gin.H{"error": "usage identity not found"})
				return
			}
			write(c, item)
		}
	}
	router.GET("/:id/models", detail(func(c *gin.Context, item entities.UsageIdentity) {
		writeUsageIdentityModels(c, identities, item.ID)
	}))
	router.GET("/:id/quota-history", detail(func(c *gin.Context, item entities.UsageIdentity) {
		writeQuotaHistory(c, quotas, item.Identity)
	}))
	router.GET("/:id/errors", detail(func(c *gin.Context, item entities.UsageIdentity) {
		writeErrorEvents(c, errorEvents, item.ID)
	}))
}
