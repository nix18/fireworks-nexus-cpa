package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/config"
)

type authProvider struct{ cfg config.Config }

var _ pluginapi.AuthProvider = authProvider{}

func (authProvider) Identifier() string { return ProviderID }

func (p authProvider) ParseAuth(_ context.Context, req pluginapi.AuthParseRequest) (pluginapi.AuthParseResponse, error) {
	var raw struct {
		Type     string `json:"type"`
		Provider string `json:"provider"`
		ID       string `json:"id"`
		Label    string `json:"label"`
		APIKey   string `json:"api_key"`
	}
	if err := json.Unmarshal(req.RawJSON, &raw); err != nil {
		if req.Provider == ProviderID {
			return pluginapi.AuthParseResponse{}, fmt.Errorf("fireworks-nexus auth record has invalid JSON")
		}
		return pluginapi.AuthParseResponse{}, nil
	}
	if (req.Provider != "" && req.Provider != ProviderID) || (raw.Type != ProviderID && raw.Provider != ProviderID) {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	if strings.TrimSpace(raw.APIKey) == "" {
		return pluginapi.AuthParseResponse{}, fmt.Errorf("fireworks-nexus auth record has no api key")
	}
	if raw.ID == "" {
		raw.ID = req.FileName
	}
	return pluginapi.AuthParseResponse{
		Handled: true,
		Auth: pluginapi.AuthData{
			Provider:    ProviderID,
			ID:          raw.ID,
			FileName:    req.FileName,
			Label:       accountLabel(p.cfg, raw.APIKey, raw.Label, 0),
			StorageJSON: req.RawJSON,
			Attributes:  map[string]string{"api_key": raw.APIKey},
		},
	}, nil
}

func (authProvider) StartLogin(context.Context, pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	return pluginapi.AuthLoginStartResponse{}, fmt.Errorf("fireworks-nexus login is unsupported; configure an API key in plugin settings")
}

func (authProvider) PollLogin(context.Context, pluginapi.AuthLoginPollRequest) (pluginapi.AuthLoginPollResponse, error) {
	return pluginapi.AuthLoginPollResponse{}, fmt.Errorf("fireworks-nexus login is unsupported; configure an API key in plugin settings")
}

func (authProvider) RefreshAuth(_ context.Context, req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	return pluginapi.AuthRefreshResponse{
		Auth: pluginapi.AuthData{
			Provider:    req.AuthProvider,
			ID:          req.AuthID,
			StorageJSON: req.StorageJSON,
			Metadata:    req.Metadata,
			Attributes:  req.Attributes,
		},
	}, nil
}

const DefaultCredentialName = "fireworks-nexus"

func accountLabel(cfg config.Config, key, existing string, fallbackIndex int) string {
	index, configured := fallbackIndex, ""
	for i, entry := range cfg.APIKeys {
		if entry.Value == key {
			configured = strings.TrimSpace(entry.Name)
			index = i
			break
		}
	}
	label := strings.TrimSpace(existing)
	base := configured
	if base == "" {
		if label != "" && !generatedAccountLabel(label) {
			return label
		}
		base = DefaultCredentialName
		if len(cfg.APIKeys) > 1 {
			base = fmt.Sprintf("%s-%d", DefaultCredentialName, index+1)
		}
	}
	if label != "" && sameLabelFamily(label, base) {
		return label
	}
	return base
}

func sameLabelFamily(label, base string) bool {
	root := base
	if i := strings.LastIndexByte(base, '-'); i > 0 {
		if _, err := strconv.Atoi(base[i+1:]); err == nil {
			root = base[:i]
		}
	}
	l, r := strings.ToLower(label), strings.ToLower(root)
	if l == strings.ToLower(base) || l == r {
		return true
	}
	suffix, ok := strings.CutPrefix(l, r+"-")
	if !ok || suffix == "" {
		return false
	}
	_, err := strconv.Atoi(suffix)
	return err == nil
}

func generatedAccountLabel(label string) bool {
	switch {
	case label == DefaultCredentialName:
		return true
	case strings.HasPrefix(label, DefaultCredentialName+"-") && numericSuffix(label, DefaultCredentialName+"-"):
		return true
	case strings.HasPrefix(label, managedAuthPrefix):
		return true
	}
	return false
}

func labelTaken(taken map[string]struct{}, label string) bool {
	_, ok := taken[strings.ToLower(label)]
	return ok
}

func uniqueLabel(base string, taken map[string]struct{}) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = DefaultCredentialName
	}
	if !labelTaken(taken, base) {
		return base
	}
	root, n := base, 1
	if i := strings.LastIndexByte(base, '-'); i > 0 && i < len(base)-1 {
		if v, err := strconv.Atoi(base[i+1:]); err == nil && v > 0 {
			root, n = base[:i], v
		}
	}
	for {
		n++
		candidate := fmt.Sprintf("%s-%d", root, n)
		if !labelTaken(taken, candidate) {
			return candidate
		}
	}
}

func numericSuffix(label, prefix string) bool {
	_, err := strconv.Atoi(strings.TrimPrefix(label, prefix))
	return err == nil
}
