package cpa

import (
	"context"
	"maps"
	"strings"
	"sync"
	"time"

	"cpa-usage-keeper/internal/cpa/dto/credentials"
)

// 后台同步和两个认证文件页面共享运行时冷却快照。
type credentialCooldownCache struct {
	mu        sync.Mutex
	checkedAt time.Time
	byIndex   map[string][]credentials.Cooldown
}

func (s *credentialCooldownCache) update(files []credentials.Credential, started time.Time) {
	byIndex := make(map[string][]credentials.Cooldown)
	for _, file := range files {
		index := strings.TrimSpace(file.AuthIndex)
		if index == "" || (file.Disabled != nil && *file.Disabled) || file.Status == "disabled" {
			continue
		}
		// 明确的空数组及仅模型冷却都优先于可能汇总了模型状态的 next_retry_after。
		if file.Cooldowns == nil && file.Unavailable && file.NextRetryAfter != nil && file.NextRetryAfter.After(started) {
			byIndex[index] = []credentials.Cooldown{{Scope: "credential", Reason: "unknown", RetryAt: *file.NextRetryAfter}}
		}
		for _, entry := range file.Cooldowns {
			if !entry.RetryAt.After(started) {
				continue
			}
			switch entry.Scope {
			case "credential":
				entry.ModelKey = ""
			case "model":
				entry.ModelKey = strings.TrimSpace(entry.ModelKey)
				if entry.ModelKey == "" {
					continue
				}
			default:
				continue
			}
			byIndex[index] = append(byIndex[index], entry)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !started.Before(s.checkedAt) {
		s.checkedAt, s.byIndex = started, byIndex
	}
}

// CredentialCooldowns 在 CPA 仅推送配置变更通知时也按需读取运行时状态。
// 同一时间窗口内的翻页和并发访问复用快照，读取失败时仍可展示本地列表。
func (c *Client) CredentialCooldowns(ctx context.Context) map[string][]credentials.Cooldown {
	s := &c.cooldowns
	s.mu.Lock()
	if time.Since(s.checkedAt) >= 15*time.Second {
		s.checkedAt = time.Now()
		s.mu.Unlock()
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, _ = c.FetchCredentials(ctx)
		cancel()
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	return maps.Clone(s.byIndex)
}
