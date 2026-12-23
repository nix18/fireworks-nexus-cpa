package plugin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/config"
)

const (
	managedAuthPrefix        = "fireworks-nexus-key-"
	managedAuthStagingSuffix = ".reconcile-removing-"
)

func authRecordID(key string) string {
	digest := sha256.Sum256([]byte(key))
	return managedAuthPrefix + hex.EncodeToString(digest[:])
}

func managedAuthRecordID(id string) bool {
	suffix, ok := strings.CutPrefix(strings.TrimSpace(id), managedAuthPrefix)
	return ok && len(suffix) == 64 && isLowerHex(suffix)
}

func entryIsOurs(entry pluginapi.HostAuthFileEntry) bool {
	if provider := strings.TrimSpace(entry.Provider); provider != "" && provider != ProviderID {
		return false
	}
	if kind := strings.TrimSpace(entry.Type); kind != "" && kind != ProviderID {
		return false
	}
	return strings.TrimSpace(entry.Provider) == ProviderID ||
		strings.TrimSpace(entry.Type) == ProviderID ||
		managedAuthRecordID(entry.ID)
}

func (m *Manager) reconcileAuthRecords(ctx context.Context, cfg config.Config) error {
	if m.bridge == nil {
		return nil
	}
	if err := m.bridge.WaitAuthSaves(ctx); err != nil {
		return err
	}
	entries, err := m.bridge.AuthList(ctx)
	if err != nil {
		return fmt.Errorf("list existing auth records: %w", err)
	}
	expected := make(map[string]struct{}, len(cfg.APIKeys))
	keyByID := make(map[string]string, len(cfg.APIKeys))
	for _, key := range cfg.APIKeys {
		id := authRecordID(key.Value)
		expected[id] = struct{}{}
		keyByID[id] = key.Value
	}
	if err := m.createMissingAuthRecords(ctx, cfg, entries); err != nil {
		return err
	}
	return m.reconcileManagedAuthState(ctx, cfg, entries, expected, keyByID)
}

func (m *Manager) createMissingAuthRecords(ctx context.Context, cfg config.Config, entries []pluginapi.HostAuthFileEntry) error {
	existing := make(map[string]struct{}, len(entries)*3)
	labels := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entryIsOurs(entry) && !entry.RuntimeOnly {
			if id := strings.TrimSpace(entry.ID); managedAuthRecordID(id) {
				existing[id] = struct{}{}
			} else if recovered, ok := recoverAPIKeyRecordID(entry.Path); ok {
				existing[recovered] = struct{}{}
			}
		}
		if name := strings.TrimSpace(entry.Name); name != "" {
			existing[name] = struct{}{}
			existing[strings.ToLower(name)] = struct{}{}
		}
		if id := strings.TrimSpace(entry.ID); id != "" {
			existing[id] = struct{}{}
		}
		if label := strings.TrimSpace(entry.Label); label != "" {
			labels[strings.ToLower(label)] = struct{}{}
		}
	}
	for i, key := range cfg.APIKeys {
		id := authRecordID(key.Value)
		if _, ok := existing[id]; ok {
			continue
		}
		if _, ok := existing[id+".json"]; ok {
			continue
		}
		label := uniqueLabel(accountLabel(cfg, key.Value, "", i), labels)
		name := availableAuthName(label, existing)
		record, err := json.Marshal(struct {
			Type   string `json:"type"`
			ID     string `json:"id"`
			Label  string `json:"label"`
			APIKey string `json:"api_key"`
		}{
			Type: ProviderID, ID: id, Label: label, APIKey: key.Value,
		})
		if err != nil {
			return fmt.Errorf("build auth record")
		}
		if err := m.bridge.AuthSave(ctx, pluginapi.HostAuthSaveRequest{Name: name, JSON: record}); err != nil {
			return err
		}
		existing[id] = struct{}{}
		existing[id+".json"] = struct{}{}
		existing[name] = struct{}{}
		existing[strings.ToLower(name)] = struct{}{}
		labels[strings.ToLower(label)] = struct{}{}
	}
	return nil
}

func (m *Manager) maintainAuthRecords(ctx context.Context, cfg config.Config) error {
	if err := m.bridge.WaitAuthSaves(ctx); err != nil {
		return err
	}
	entries, err := m.bridge.AuthList(ctx)
	if err != nil {
		return err
	}
	if err := m.createMissingAuthRecords(ctx, cfg, entries); err != nil {
		return err
	}
	for _, key := range cfg.APIKeys {
		id := authRecordID(key.Value)
		for _, entry := range entries {
			if strings.TrimSpace(entry.ID) != id || entry.RuntimeOnly || !managedAuthFileMissing(entry.Name, entry.Path) {
				continue
			}
			if err := m.saveManagedAuthRecord(ctx, cfg, id, key.Value, entry.Name); err != nil {
				return err
			}
			_ = m.bridge.Log("info", fmt.Sprintf("fireworks-nexus credential %s restored: file deleted while key is still configured", shortAuthID(id)), nil)
			break
		}
	}
	return nil
}

func (m *Manager) saveManagedAuthRecord(ctx context.Context, cfg config.Config, id, value, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || !strings.HasSuffix(name, ".json") || filepath.Base(name) != name {
		name = id + ".json"
	}
	index := 0
	for i, entry := range cfg.APIKeys {
		if entry.Value == value {
			index = i
			break
		}
	}
	record, err := json.Marshal(struct {
		Type   string `json:"type"`
		ID     string `json:"id"`
		Label  string `json:"label"`
		APIKey string `json:"api_key"`
	}{
		Type: ProviderID, ID: id, Label: accountLabel(cfg, value, "", index), APIKey: value,
	})
	if err != nil {
		return fmt.Errorf("build auth record")
	}
	return m.bridge.AuthSave(ctx, pluginapi.HostAuthSaveRequest{Name: name, JSON: record})
}

func (m *Manager) reconcileManagedAuthState(ctx context.Context, cfg config.Config, entries []pluginapi.HostAuthFileEntry, expected map[string]struct{}, keyByID map[string]string) error {
	deferred := 0
	for _, entry := range entries {
		if !entryIsOurs(entry) || entry.RuntimeOnly {
			continue
		}
		id := strings.TrimSpace(entry.ID)
		if id != "" && !managedAuthRecordID(id) {
			_ = m.bridge.Log("warn", "fireworks-nexus credential not reconciled: host id does not match canonical record id", nil)
			continue
		}
		if strings.TrimSpace(entry.AuthIndex) == "" {
			if id == "" {
				if recovered, ok := recoverAuthRecordID(entry.Path); ok {
					id = recovered
				}
			}
			if _, configured := expected[id]; id == "" || !configured {
				deferred++
			}
			continue
		}
		fetched, err := m.bridge.AuthGet(ctx, entry.AuthIndex)
		if err != nil {
			value, configured := keyByID[id]
			if configured && managedAuthFileMissing(entry.Name, entry.Path) {
				if err := m.saveManagedAuthRecord(ctx, cfg, id, value, entry.Name); err != nil {
					_ = m.bridge.Log("warn", fmt.Sprintf("fireworks-nexus credential %s not restored: %v", shortAuthID(id), err), nil)
				}
				continue
			}
			_ = m.bridge.Log("warn", fmt.Sprintf("fireworks-nexus credential %s not reconciled: %v", shortAuthID(id), err), nil)
			continue
		}
		if id == "" {
			if derived, ok := authRecordIDFromRaw(fetched.JSON); ok {
				id = derived
			} else {
				continue
			}
		}
		if fetched.AuthIndex != entry.AuthIndex {
			continue
		}
		if name := strings.TrimSpace(fetched.Name); name != "" && name != strings.TrimSpace(entry.Name) {
			continue
		}
		if path := strings.TrimSpace(fetched.Path); path != "" && path != strings.TrimSpace(entry.Path) {
			continue
		}
		_, managed, err := inspectManagedAuthRecord(id, fetched.JSON)
		if err != nil || !managed {
			continue
		}
		if _, configured := expected[id]; !configured {
			if err := m.removeManagedAuthRecord(ctx, id, entry.Name, entry.Path); err != nil {
				_ = m.bridge.Log("warn", fmt.Sprintf("fireworks-nexus credential %s not removed: %v", shortAuthID(id), err), nil)
				continue
			}
			_ = m.bridge.Log("info", fmt.Sprintf("fireworks-nexus credential %s removed: no longer in api-keys", shortAuthID(id)), nil)
		}
	}
	if deferred > 0 {
		_ = m.bridge.Log("info", fmt.Sprintf("fireworks-nexus credential reconciliation deferred for %d record(s)", deferred), nil)
	}
	return nil
}

func recoverAPIKeyRecordID(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var record struct {
		APIKey string `json:"api_key"`
	}
	if json.Unmarshal(raw, &record) != nil || record.APIKey == "" {
		return "", false
	}
	return authRecordID(record.APIKey), true
}

func recoverAuthRecordID(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return authRecordIDFromRaw(raw)
}

func authRecordIDFromRaw(raw []byte) (string, bool) {
	var record struct {
		Type   string `json:"type"`
		ID     string `json:"id"`
		APIKey string `json:"api_key"`
	}
	if json.Unmarshal(raw, &record) != nil || record.Type != ProviderID || record.APIKey == "" {
		return "", false
	}
	id := authRecordID(record.APIKey)
	if record.ID != "" && record.ID != id {
		return "", false
	}
	return id, true
}

func inspectManagedAuthRecord(id string, raw []byte) (disabled, managed bool, err error) {
	var record struct {
		Type     string `json:"type"`
		ID       string `json:"id"`
		APIKey   string `json:"api_key"`
		Disabled *bool  `json:"disabled"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		return false, false, err
	}
	digest := sha256.Sum256([]byte(record.APIKey))
	owned := record.Type == ProviderID && record.ID == id && record.APIKey != "" &&
		hex.EncodeToString(digest[:]) == strings.TrimPrefix(id, managedAuthPrefix)
	if !owned {
		return false, false, nil
	}
	return record.Disabled != nil && *record.Disabled, true, nil
}

func setAuthRecordDisabled(raw []byte, disabled bool) ([]byte, error) {
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if disabled {
		fields["disabled"] = json.RawMessage("true")
	} else {
		delete(fields, "disabled")
	}
	return json.Marshal(fields)
}

func (m *Manager) removeManagedAuthRecord(ctx context.Context, id, name, path string) error {
	name = strings.TrimSpace(name)
	path = strings.TrimSpace(path)
	if name == "" || path == "" || !filepath.IsAbs(path) || filepath.Base(path) != name {
		return fmt.Errorf("host did not report a usable auth file path")
	}
	if info, err := os.Lstat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspect auth file failed")
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("auth file is not a regular file")
	}
	staged, err := stageManagedAuthFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(staged)
	if err != nil {
		return restoreStagedAuthFile(staged, path, "read auth file before removal failed")
	}
	if _, owned, errInspect := inspectManagedAuthRecord(id, raw); errInspect != nil || !owned {
		return restoreStagedAuthFile(staged, path, "auth file is not plugin-managed")
	}
	patched, err := setAuthRecordDisabled(raw, true)
	if err != nil {
		return restoreStagedAuthFile(staged, path, "undecodable credential JSON")
	}
	if err := m.bridge.AuthSave(ctx, pluginapi.HostAuthSaveRequest{Name: name, JSON: patched}); err != nil {
		return restoreStagedAuthFile(staged, path, err.Error())
	}
	if err := os.Remove(staged); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("unlink auth file failed")
	}
	written, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read auth file after disabling failed")
	}
	if _, owned, errInspect := inspectManagedAuthRecord(id, written); errInspect != nil || !owned {
		return fmt.Errorf("auth file changed while removing; left in place")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("unlink auth file failed")
	}
	return nil
}

func stageManagedAuthFile(path string) (string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		var suffix [8]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return "", fmt.Errorf("stage auth file failed")
		}
		staged := path + managedAuthStagingSuffix + hex.EncodeToString(suffix[:])
		handle, err := os.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return "", fmt.Errorf("stage auth file failed")
		}
		if err := handle.Close(); err != nil {
			_ = os.Remove(staged)
			return "", fmt.Errorf("stage auth file failed")
		}
		if err := os.Rename(path, staged); err != nil {
			_ = os.Remove(staged)
			if errors.Is(err, fs.ErrNotExist) {
				return "", fs.ErrNotExist
			}
			return "", fmt.Errorf("stage auth file failed")
		}
		return staged, nil
	}
	return "", fmt.Errorf("stage auth file failed")
}

func restoreStagedAuthFile(staged, path, cause string) error {
	if err := os.Link(staged, path); err != nil {
		if _, errStat := os.Lstat(path); !errors.Is(errStat, fs.ErrNotExist) {
			return fmt.Errorf("%s; preserved at %s", cause, staged)
		}
		if errRename := os.Rename(staged, path); errRename != nil {
			return fmt.Errorf("%s; preserved at %s", cause, staged)
		}
		return fmt.Errorf("%s", cause)
	}
	if err := os.Remove(staged); err != nil {
		return fmt.Errorf("%s; preserved at %s", cause, staged)
	}
	return fmt.Errorf("%s", cause)
}

func managedAuthFileMissing(name, path string) bool {
	name = strings.TrimSpace(name)
	path = strings.TrimSpace(path)
	if name == "" || !strings.HasSuffix(name, ".json") || filepath.Base(name) != name {
		return false
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != name {
		return false
	}
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func shortAuthID(id string) string {
	hash := strings.TrimPrefix(id, managedAuthPrefix)
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
