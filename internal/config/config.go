// Package config loads and validates the fireworks-nexus-cpa plugin configuration.
package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	DefaultBaseURL           = "https://api.fireworks.ai"
	DefaultModelPrefix       = "fireworks-nexus"
	DefaultRefreshInterval   = 15 * time.Minute
	DefaultRequestTimeout    = 5 * time.Minute
	DefaultStreamIdleTimeout = 5 * time.Minute
	DefaultMaxStreamDuration = 30 * time.Minute
	DefaultMaxResponseBytes  = int64(67108864) // 64 MiB
)

type ModelPrefix struct {
	Enabled         bool
	Value           string
	ApplyToResponse bool
}

func (c Config) ResponseModelPrefixed() bool {
	return c.ModelPrefix.Enabled && c.ModelPrefix.ApplyToResponse
}

type APIKey struct {
	Name  string
	Value string
}

type Catalog struct {
	RefreshInterval       time.Duration
	StaleWhileUnavailable bool
	CodingOnly            bool
	PrioritySuffix        bool
}

type Protocols struct {
	ChatCompletions bool
	Messages        bool
	Responses       bool
}

type Config struct {
	BaseURL           string
	CatalogURL        string
	ModelPrefix       ModelPrefix
	APIKeys           []APIKey
	Catalog           Catalog
	Protocols         Protocols
	ModelWhitelist    []string
	AllowHTTP         bool
	RequestTimeout    time.Duration
	StreamIdleTimeout time.Duration
	MaxStreamDuration time.Duration
	MaxResponseBytes  int64
}

func (c Config) Configured() bool { return len(c.APIKeys) > 0 }

func (c Config) ProtocolEnabled(sourceFormat string) bool {
	switch sourceFormat {
	case "openai":
		return c.Protocols.ChatCompletions
	case "claude":
		return c.Protocols.Messages
	case "openai-response":
		return c.Protocols.Responses
	default:
		return false
	}
}

type rawConfig struct {
	BaseURL           *string      `yaml:"base-url"`
	CatalogURL        *string      `yaml:"catalog-url"`
	ModelPrefix       rawPrefix    `yaml:"model-prefix"`
	APIKeys           []rawKey     `yaml:"api-keys"`
	Catalog           rawCatalog   `yaml:"catalog"`
	Protocols         rawProtocols `yaml:"protocols"`
	ModelsWhitelist   []string     `yaml:"models-whitelist"`
	AllowHTTP         bool         `yaml:"allow-http"`
	RequestTimeout    *string      `yaml:"request-timeout"`
	StreamIdleTimeout *string      `yaml:"stream-idle-timeout"`
	MaxStreamDuration *string      `yaml:"max-stream-duration"`
	MaxResponseBytes  *int64       `yaml:"max-response-bytes"`
}

type rawPrefix struct {
	Enabled         *bool   `yaml:"enabled"`
	Value           *string `yaml:"value"`
	ApplyToResponse *bool   `yaml:"apply-to-response"`
}

type rawKey struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

func (k *rawKey) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		k.Value = node.Value
		return nil
	case yaml.MappingNode:
		type plain rawKey
		var p plain
		if err := node.Decode(&p); err != nil {
			return fmt.Errorf("api-keys entry must be a string or {name, value}")
		}
		*k = rawKey(p)
		return nil
	}
	return fmt.Errorf("api-keys entry must be a string or {name, value}")
}

type rawCatalog struct {
	RefreshInterval       *string `yaml:"refresh-interval"`
	StaleWhileUnavailable *bool   `yaml:"stale-while-unavailable"`
	CodingOnly            *bool   `yaml:"coding-only"`
	PrioritySuffix        *bool   `yaml:"priority-suffix"`
}

type rawProtocols struct {
	ChatCompletions *bool `yaml:"chat-completions"`
	Messages        *bool `yaml:"messages"`
	Responses       *bool `yaml:"responses"`
}

var lineNumRe = regexp.MustCompile(`line (\d+)`)

// Load decodes YAML, expands ${VAR} references in api-keys, applies defaults,
// and validates. Errors never echo secret values.
func Load(yamlBytes []byte) (Config, error) {
	var raw rawConfig
	if err := yaml.Unmarshal(yamlBytes, &raw); err != nil {
		if m := lineNumRe.FindStringSubmatch(err.Error()); m != nil {
			return Config{}, fmt.Errorf("decode config: invalid YAML structure near line %s", m[1])
		}
		return Config{}, fmt.Errorf("decode config: invalid YAML structure")
	}

	keys := make([]APIKey, 0, len(raw.APIKeys))
	for i, k := range raw.APIKeys {
		if strings.TrimSpace(k.Value) == "" && strings.TrimSpace(k.Name) == "" {
			continue
		}
		v := strings.TrimSpace(os.ExpandEnv(k.Value))
		if v == "" {
			return Config{}, fmt.Errorf("api-keys[%d].value: expanded to empty", i)
		}
		keys = append(keys, APIKey{Value: v, Name: strings.TrimSpace(k.Name)})
	}

	refreshInterval, err := parseDuration("catalog.refresh-interval", raw.Catalog.RefreshInterval, DefaultRefreshInterval)
	if err != nil {
		return Config{}, err
	}
	requestTimeout, err := parseDuration("request-timeout", raw.RequestTimeout, DefaultRequestTimeout)
	if err != nil {
		return Config{}, err
	}
	if requestTimeout <= 0 {
		return Config{}, fmt.Errorf("request-timeout: must be positive")
	}
	streamIdle, err := parseDuration("stream-idle-timeout", raw.StreamIdleTimeout, DefaultStreamIdleTimeout)
	if err != nil {
		return Config{}, err
	}
	if streamIdle <= 0 {
		return Config{}, fmt.Errorf("stream-idle-timeout: must be positive")
	}
	maxStream, err := parseDuration("max-stream-duration", raw.MaxStreamDuration, DefaultMaxStreamDuration)
	if err != nil {
		return Config{}, err
	}
	if maxStream <= 0 {
		return Config{}, fmt.Errorf("max-stream-duration: must be positive")
	}
	if raw.MaxStreamDuration == nil && streamIdle > maxStream {
		maxStream = streamIdle
	}
	if streamIdle > maxStream {
		return Config{}, fmt.Errorf("stream-idle-timeout: must not exceed max-stream-duration")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(orDefault(raw.BaseURL, DefaultBaseURL)), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	c := Config{
		BaseURL: baseURL,
		ModelPrefix: ModelPrefix{
			Enabled:         orDefault(raw.ModelPrefix.Enabled, true),
			Value:           strings.TrimSpace(orDefault(raw.ModelPrefix.Value, DefaultModelPrefix)),
			ApplyToResponse: orDefault(raw.ModelPrefix.ApplyToResponse, true),
		},
		APIKeys: keys,
		Catalog: Catalog{
			RefreshInterval:       refreshInterval,
			StaleWhileUnavailable: orDefault(raw.Catalog.StaleWhileUnavailable, true),
			CodingOnly:            orDefault(raw.Catalog.CodingOnly, true),
			PrioritySuffix:        orDefault(raw.Catalog.PrioritySuffix, true),
		},
		Protocols: Protocols{
			ChatCompletions: orDefault(raw.Protocols.ChatCompletions, true),
			Messages:        orDefault(raw.Protocols.Messages, true),
			Responses:       orDefault(raw.Protocols.Responses, true),
		},
		ModelWhitelist:    normalizeModelWhitelist(raw.ModelsWhitelist),
		AllowHTTP:         raw.AllowHTTP,
		RequestTimeout:    requestTimeout,
		StreamIdleTimeout: streamIdle,
		MaxStreamDuration: maxStream,
		MaxResponseBytes:  orDefault(raw.MaxResponseBytes, DefaultMaxResponseBytes),
	}
	if c.ModelPrefix.Value == "" {
		c.ModelPrefix.Value = DefaultModelPrefix
	}
	if raw.CatalogURL != nil && strings.TrimSpace(*raw.CatalogURL) != "" {
		c.CatalogURL = strings.TrimRight(strings.TrimSpace(*raw.CatalogURL), "/")
	} else {
		c.CatalogURL = DefaultCatalogURL(c.BaseURL)
	}
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// GatewayBase strips trailing /inference/v1, /inference, or /v1 from baseURL
// so control-plane endpoints (/verifyApiKey, /v1/serverless/models, /v1/accounts/...)
// resolve cleanly whether the operator entered the gateway root or the inference base.
func GatewayBase(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	for _, suffix := range []string{"/inference/v1", "/inference", "/v1"} {
		if strings.HasSuffix(b, suffix) {
			b = strings.TrimSuffix(b, suffix)
			break
		}
	}
	return strings.TrimRight(b, "/")
}

// InferenceBase returns the /inference/v1 root derived from baseURL.
func InferenceBase(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	switch {
	case strings.HasSuffix(b, "/inference/v1"):
		return b
	case strings.HasSuffix(b, "/inference"):
		return b + "/v1"
	default:
		return GatewayBase(b) + "/inference/v1"
	}
}

// EndpointURL returns the upstream inference endpoint for sourceFormat.
func EndpointURL(baseURL, sourceFormat string) (string, bool) {
	inf := InferenceBase(baseURL)
	switch sourceFormat {
	case "openai":
		return inf + "/chat/completions", true
	case "claude":
		return inf + "/messages", true
	case "openai-response":
		return inf + "/responses", true
	default:
		return "", false
	}
}

// DefaultCatalogURL returns the Fireworks serverless models endpoint.
func DefaultCatalogURL(baseURL string) string {
	return GatewayBase(baseURL) + "/v1/serverless/models"
}

// VerifyAPIKeyURL returns the lightweight identity-verification endpoint.
func VerifyAPIKeyURL(baseURL string) string {
	return GatewayBase(baseURL) + "/verifyApiKey"
}

// AccountUsersURL returns the filtered account-users lookup URL for email.
func AccountUsersURL(baseURL, accountID, email string) string {
	q := url.Values{}
	q.Set("filter", fmt.Sprintf(`email="%s"`, email))
	q.Set("pageSize", "2")
	return fmt.Sprintf("%s/v1/accounts/%s/users?%s", GatewayBase(baseURL), url.PathEscape(accountID), q.Encode())
}

// NexusPlanUsageURL returns the 5-hour rolling and monthly usage endpoint.
func NexusPlanUsageURL(baseURL, userResource string) string {
	return fmt.Sprintf("%s/v1/%s/nexusPlanUsage", GatewayBase(baseURL), strings.TrimPrefix(userResource, "/"))
}

// NexusPlansURL returns the account subscription plans endpoint.
func NexusPlansURL(baseURL, accountID string) string {
	return fmt.Sprintf("%s/v1/accounts/%s/nexusPlans?pageSize=10", GatewayBase(baseURL), url.PathEscape(accountID))
}

// PublicID returns the client-facing model ID for shortID.
func PublicID(c Config, shortID string) string {
	if c.ModelPrefix.Enabled {
		return c.ModelPrefix.Value + "/" + shortID
	}
	return shortID
}

// ModelAllowed reports whether a catalog model passes models-whitelist.
// Entries match shortID, prefixed PublicID, or full wireID; empty allows all.
func (c Config) ModelAllowed(shortID, wireID string) bool {
	if len(c.ModelWhitelist) == 0 {
		return true
	}
	shortID = strings.TrimSpace(shortID)
	wireID = strings.TrimSpace(wireID)
	publicID := PublicID(c, shortID)
	for _, m := range c.ModelWhitelist {
		if m == shortID || m == publicID {
			return true
		}
		if wireID != "" && !strings.HasSuffix(shortID, ":priority") && m == wireID {
			return true
		}
	}
	return false
}

func (c Config) validate() error {
	if err := validateURL("base-url", c.BaseURL, c.AllowHTTP); err != nil {
		return err
	}
	if err := validateURL("catalog-url", c.CatalogURL, c.AllowHTTP); err != nil {
		return err
	}
	seen := make(map[string]bool, len(c.APIKeys))
	for i, k := range c.APIKeys {
		if k.Value == "" {
			return fmt.Errorf("api-keys[%d].value: expanded to empty", i)
		}
		if seen[k.Value] {
			return fmt.Errorf("api-keys: duplicate key values are not allowed")
		}
		seen[k.Value] = true
	}
	if c.Catalog.RefreshInterval < time.Minute {
		return fmt.Errorf("catalog.refresh-interval: must be at least 1m")
	}
	if c.MaxResponseBytes <= 0 {
		return fmt.Errorf("max-response-bytes: must be positive")
	}
	if c.ModelPrefix.Enabled && !validPrefix(c.ModelPrefix.Value) {
		return fmt.Errorf("model-prefix.value: invalid provider-ID characters %q", c.ModelPrefix.Value)
	}
	return nil
}

func validateURL(name, raw string, allowHTTP bool) error {
	if raw == "" {
		return fmt.Errorf("%s: must not be empty", name)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid URL", name)
	}
	if u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("%s: invalid URL %s://%s", name, u.Scheme, u.Host)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("%s: must not contain query, fragment, or userinfo", name)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowHTTP {
			return fmt.Errorf("%s: http scheme requires allow-http", name)
		}
	default:
		return fmt.Errorf("%s: unsupported scheme %q; use https", name, u.Scheme)
	}
	return nil
}

func validPrefix(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		alnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if i == 0 && !alnum {
			return false
		}
		if !alnum && r != '.' && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func normalizeModelWhitelist(raw []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, m := range raw {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

func parseDuration(name string, p *string, def time.Duration) (time.Duration, error) {
	if p == nil || strings.TrimSpace(*p) == "" {
		return def, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(*p))
	if err != nil {
		return 0, fmt.Errorf("%s: invalid duration", name)
	}
	return d, nil
}

func orDefault[T any](p *T, def T) T {
	if p != nil {
		return *p
	}
	return def
}
