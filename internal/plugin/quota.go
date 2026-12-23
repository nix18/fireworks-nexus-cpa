package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/config"
)

var userResourceRe = regexp.MustCompile(`^accounts/[^/\s]+/users/[^/\s]+$`)

const userCacheTTL = time.Hour

type cachedUserIdentity struct {
	accountID    string
	userResource string
	expiresAt    time.Time
}

type quotaWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	StartTime   string   `json:"startTime"`
	EndTime     string   `json:"endTime"`
}

type nexusPlanUsageResponse struct {
	RollingWindow *quotaWindow `json:"rollingWindow"`
	Monthly       *quotaWindow `json:"monthly"`
}

type nexusPlanEntry struct {
	State string `json:"state"`
	Tier  string `json:"tier"`
	Level string `json:"level"`
}

type nexusPlansResponse struct {
	NexusPlans []nexusPlanEntry `json:"nexusPlans"`
}

// FetchQuota queries the selected credential's Fireworks Nexus subscription
// plan and 5-hour rolling + monthly usage windows.
func (m *Manager) FetchQuota(ctx context.Context, req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	empty := pluginapi.QuotaFetchResponse{}
	if req.Provider != ProviderID {
		return empty, fmt.Errorf("unsupported quota provider")
	}
	key := strings.TrimSpace(req.Attributes["api_key"])
	if key == "" {
		return empty, fmt.Errorf("quota credential has no API key")
	}
	m.mu.RLock()
	baseURL, timeout := m.cfg.BaseURL, m.cfg.RequestTimeout
	m.mu.RUnlock()
	if baseURL == "" {
		baseURL = config.DefaultBaseURL
	}
	if m.bridge == nil {
		return empty, fmt.Errorf("quota bridge unavailable")
	}
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	accountID, userResource, err := m.resolveUserIdentity(ctx, baseURL, key)
	if err != nil {
		return empty, err
	}

	var (
		usageResp pluginapi.HTTPResponse
		usageErr  error
		planLabel string
		wg        sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		usageResp, usageErr = m.bridge.Do(ctx, pluginapi.HTTPRequest{
			Method:  http.MethodGet,
			URL:     config.NexusPlanUsageURL(baseURL, userResource),
			Headers: bearerJSONHeaders(key),
		})
	}()
	go func() {
		defer wg.Done()
		planLabel = m.fetchPlanLabel(ctx, baseURL, accountID, key)
	}()
	wg.Wait()

	if usageErr != nil {
		return empty, fmt.Errorf("quota upstream request failed")
	}
	if usageResp.StatusCode == http.StatusUnauthorized || usageResp.StatusCode == http.StatusForbidden || usageResp.StatusCode == http.StatusNotFound {
		m.invalidateUserIdentity(baseURL, key)
		return empty, fmt.Errorf("quota upstream rejected request (http %d)", usageResp.StatusCode)
	}
	if usageResp.StatusCode != http.StatusOK {
		return empty, fmt.Errorf("quota upstream request failed (http %d)", usageResp.StatusCode)
	}
	return normalizeNexusQuota(usageResp.Body, planLabel)
}

func (m *Manager) resolveUserIdentity(ctx context.Context, baseURL, key string) (string, string, error) {
	cacheKey := userIdentityCacheKey(baseURL, key)
	if id, ok := m.getCachedUserIdentity(cacheKey); ok {
		return id.accountID, id.userResource, nil
	}

	verifyResp, err := m.bridge.Do(ctx, pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     config.VerifyAPIKeyURL(baseURL),
		Headers: bearerJSONHeaders(key),
	})
	if err != nil {
		return "", "", fmt.Errorf("verifyApiKey request failed")
	}
	if verifyResp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("verifyApiKey rejected key (http %d)", verifyResp.StatusCode)
	}
	accountID := strings.TrimPrefix(strings.TrimSpace(verifyResp.Headers.Get("x-fireworks-account-id")), "accounts/")
	email := strings.TrimSpace(verifyResp.Headers.Get("x-fireworks-developer-email"))
	if accountID == "" || email == "" {
		return "", "", fmt.Errorf("verifyApiKey did not return account identity")
	}

	usersResp, err := m.bridge.Do(ctx, pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     config.AccountUsersURL(baseURL, accountID, email),
		Headers: bearerJSONHeaders(key),
	})
	if err != nil || usersResp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("failed to resolve Nexus user resource")
	}
	var decoded struct {
		Users []struct {
			Name string `json:"name"`
		} `json:"users"`
	}
	if json.Unmarshal(usersResp.Body, &decoded) != nil || len(decoded.Users) != 1 {
		return "", "", fmt.Errorf("could not uniquely resolve Nexus user resource")
	}
	resource := strings.TrimSpace(decoded.Users[0].Name)
	if !userResourceRe.MatchString(resource) {
		return "", "", fmt.Errorf("invalid Nexus user resource")
	}

	m.putCachedUserIdentity(cacheKey, cachedUserIdentity{
		accountID:    accountID,
		userResource: resource,
		expiresAt:    time.Now().Add(userCacheTTL),
	})
	return accountID, resource, nil
}

// fetchPlanLabel is best-effort: plan name is metadata and must not fail quota metering.
func (m *Manager) fetchPlanLabel(ctx context.Context, baseURL, accountID, key string) string {
	resp, err := m.bridge.Do(ctx, pluginapi.HTTPRequest{
		Method:  http.MethodGet,
		URL:     config.NexusPlansURL(baseURL, accountID),
		Headers: bearerJSONHeaders(key),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		return "Nexus"
	}
	return parsePlanLabel(resp.Body)
}

func parsePlanLabel(body []byte) string {
	var decoded nexusPlansResponse
	if json.Unmarshal(body, &decoded) != nil || len(decoded.NexusPlans) == 0 {
		return "Nexus"
	}
	var picked *nexusPlanEntry
	for i := range decoded.NexusPlans {
		st := strings.ToUpper(strings.TrimSpace(decoded.NexusPlans[i].State))
		if st == "ACTIVE" || st == "CANCELING" {
			picked = &decoded.NexusPlans[i]
			break
		}
	}
	if picked == nil {
		for i := range decoded.NexusPlans {
			if strings.ToUpper(strings.TrimSpace(decoded.NexusPlans[i].State)) != "ENDED" {
				picked = &decoded.NexusPlans[i]
				break
			}
		}
	}
	if picked == nil {
		picked = &decoded.NexusPlans[0]
	}
	return resolvePlanDisplay(picked.Tier, picked.Level)
}

func resolvePlanDisplay(tier, level string) string {
	t := normalizePlanEnum(tier, "NEXUS_PLAN_TIER_", "TIER_")
	l := normalizePlanEnum(level, "NEXUS_PLAN_LEVEL_", "LEVEL_")

	// level="STANDARD" (or unspecified/default) is the baseline sub-level of tier
	// (e.g. Pro has tier="PRO", level="STANDARD"); only distinct upgraded levels
	// such as "ULTRA" / "MAX" should refine or override the tier display name.
	baselineLevel := l == "" || l == "STANDARD" || l == "DEFAULT" || l == "UNSPECIFIED"
	if baselineLevel {
		if t != "" {
			return formatPlanTier(t)
		}
		if l == "STANDARD" {
			return "Standard"
		}
		return "Nexus"
	}
	if t == "" || t == "PRO" || t == l {
		return formatPlanTier(l)
	}
	return formatPlanTier(t) + " " + formatPlanTier(l)
}

func normalizePlanEnum(raw string, prefixes ...string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	for _, p := range prefixes {
		s = strings.TrimPrefix(s, p)
	}
	if s == "UNSPECIFIED" {
		return ""
	}
	return s
}

func formatPlanTier(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "":
		return "Nexus"
	case "PRO":
		return "Pro"
	case "TEAM", "TEAMS":
		return "Team"
	case "ULTRA":
		return "Ultra"
	case "MAX":
		return "Max"
	case "ENTERPRISE":
		return "Enterprise"
	default:
		s := strings.ToLower(strings.TrimSpace(raw))
		return strings.ToUpper(s[:1]) + s[1:]
	}
}

func normalizeNexusQuota(body []byte, plan string) (pluginapi.QuotaFetchResponse, error) {
	var decoded nexusPlanUsageResponse
	if json.Unmarshal(body, &decoded) != nil {
		return pluginapi.QuotaFetchResponse{}, fmt.Errorf("quota response invalid")
	}
	if strings.TrimSpace(plan) == "" {
		plan = "Nexus"
	}
	buckets := make([]pluginapi.QuotaBucket, 0, 2)
	hasRolling := false
	for _, spec := range []struct {
		name string
		win  *quotaWindow
	}{
		{"rolling", decoded.RollingWindow},
		{"monthly", decoded.Monthly},
	} {
		if spec.win == nil || spec.win.UsedPercent == nil {
			continue
		}
		percent := *spec.win.UsedPercent
		if math.IsNaN(percent) || math.IsInf(percent, 0) || percent < 0 || percent > 100 {
			return pluginapi.QuotaFetchResponse{}, fmt.Errorf("quota percentage invalid")
		}
		reset := ""
		if end := strings.TrimSpace(spec.win.EndTime); end != "" {
			parsed, err := time.Parse(time.RFC3339Nano, end)
			if err != nil {
				return pluginapi.QuotaFetchResponse{}, fmt.Errorf("quota reset time invalid")
			}
			reset = parsed.UTC().Format(time.RFC3339Nano)
		}
		rem := 1 - percent/100
		if rem < 0 {
			rem = 0
		}
		if rem > 1 {
			rem = 1
		}
		if spec.name == "rolling" {
			hasRolling = true
		}
		buckets = append(buckets, pluginapi.QuotaBucket{
			Window:            spec.name,
			RemainingFraction: rem,
			ResetTime:         reset,
		})
	}
	if len(buckets) == 0 {
		return pluginapi.QuotaFetchResponse{}, fmt.Errorf("quota response has no readings")
	}
	if !hasRolling {
		buckets = append([]pluginapi.QuotaBucket{{
			Window:            "rolling",
			RemainingFraction: 1,
		}}, buckets...)
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: plan},
		Groups: []pluginapi.QuotaGroup{{
			DisplayName: "Fireworks Nexus",
			Buckets:     buckets,
		}},
	}, nil
}

func bearerJSONHeaders(key string) http.Header {
	return http.Header{
		"Authorization": {"Bearer " + key},
		"Accept":        {"application/json"},
	}
}

func userIdentityCacheKey(baseURL, key string) string {
	sum := sha256.Sum256([]byte(config.GatewayBase(baseURL) + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

func (m *Manager) getCachedUserIdentity(cacheKey string) (cachedUserIdentity, bool) {
	m.userCacheMu.Lock()
	defer m.userCacheMu.Unlock()
	if m.userCache == nil {
		return cachedUserIdentity{}, false
	}
	entry, ok := m.userCache[cacheKey]
	if !ok || time.Now().After(entry.expiresAt) {
		delete(m.userCache, cacheKey)
		return cachedUserIdentity{}, false
	}
	return entry, true
}

func (m *Manager) putCachedUserIdentity(cacheKey string, entry cachedUserIdentity) {
	m.userCacheMu.Lock()
	defer m.userCacheMu.Unlock()
	if m.userCache == nil {
		m.userCache = make(map[string]cachedUserIdentity)
	}
	m.userCache[cacheKey] = entry
}

func (m *Manager) invalidateUserIdentity(baseURL, key string) {
	cacheKey := userIdentityCacheKey(baseURL, key)
	m.userCacheMu.Lock()
	defer m.userCacheMu.Unlock()
	delete(m.userCache, cacheKey)
}
