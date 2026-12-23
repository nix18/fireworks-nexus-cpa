// Package catalog fetches the Fireworks Nexus serverless model catalog,
// normalizes models, routers, aliases, and the canonical auto router, and
// serves the last good snapshot.
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"fireworks-nexus-cpa/internal/config"
)

const (
	catalogBudgetFloor = 16 << 20
	maxCatalogPages    = 20

	AutoModelID      = "auto"
	AutoDisplayName  = "Nexus Auto"
	AutoContextLimit = int64(1048575)
	AutoOutputLimit  = int64(131072)

	modelsPrefix  = "accounts/fireworks/models/"
	routersPrefix = "accounts/fireworks/routers/"

	PrioritySuffix = ":priority"
)

// ModelRecord is one routable Fireworks Nexus model or router entry.
type ModelRecord struct {
	PublicID     string // client-facing ID (e.g. "fireworks-nexus/glm-latest")
	ShortID      string // unprefixed short ID (e.g. "glm-latest", "auto", "glm-5p3:priority")
	WireID       string // upstream wire ID sent to Fireworks (e.g. "accounts/fireworks/routers/glm-latest" or "auto")
	ServiceTier  string // optional request service_tier override (e.g. "priority")
	DisplayName  string
	ContextLimit int64
	OutputLimit  int64
	InputModes   []string
	OutputModes  []string
	Serverless   string // serving mode: "", "standard", "priority", "flex", "fast", "ultrafast", "us", "router"
}

// HostClient issues HTTP requests through the CPA host bridge.
type HostClient interface {
	Do(ctx context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
}

type rawModel struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	DisplayName        string   `json:"display_name"`
	DisplayNameCamel   string   `json:"displayName"`
	Kind               string   `json:"kind"`
	UsageIdentifier    string   `json:"usage_identifier"`
	UsageIdentifierCam string   `json:"usageIdentifier"`
	Aliases            []string `json:"aliases"`
	ServerlessMode     string   `json:"serverless_mode"`
	ServerlessModeCam  string   `json:"serverlessMode"`
	UseCases           []string `json:"use_cases"`
	UseCasesCam        []string `json:"useCases"`
	ContextLength      int64    `json:"context_length"`
	ContextLengthCam   int64    `json:"contextLength"`
	MaxOutputTokens    int64    `json:"max_output_tokens"`
	MaxOutputTokensCam int64    `json:"maxOutputTokens"`
	SupportsImage      *bool    `json:"supports_image_input"`
	SupportsImageCam   *bool    `json:"supportsImageInput"`
	SupportsChat       *bool    `json:"supports_chat"`
	SupportsChatCam    *bool    `json:"supportsChat"`
	InputModalities    []string `json:"input_modalities"`
	InputModalitiesCam []string `json:"inputModalities"`
	OutputModalities   []string `json:"output_modalities"`
}

func (m rawModel) resourceID() string {
	if m.Name != "" {
		return strings.TrimSpace(m.Name)
	}
	return strings.TrimSpace(m.ID)
}

func (m rawModel) usageID() string {
	if m.UsageIdentifier != "" {
		return strings.TrimSpace(m.UsageIdentifier)
	}
	return strings.TrimSpace(m.UsageIdentifierCam)
}

func (m rawModel) mode() string {
	v := strings.ToLower(strings.TrimSpace(m.ServerlessMode))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(m.ServerlessModeCam))
	}
	if v == "" || v == "standard" {
		return "standard"
	}
	return v
}

func (m rawModel) useCases() []string {
	if m.UseCases != nil {
		return m.UseCases
	}
	return m.UseCasesCam
}

func (m rawModel) displayName() string {
	if s := strings.TrimSpace(m.DisplayName); s != "" {
		return s
	}
	return strings.TrimSpace(m.DisplayNameCamel)
}

func (m rawModel) contextLimit() int64 {
	if m.ContextLength > 0 {
		return m.ContextLength
	}
	return m.ContextLengthCam
}

func (m rawModel) outputLimit() int64 {
	if m.MaxOutputTokens > 0 {
		return m.MaxOutputTokens
	}
	return m.MaxOutputTokensCam
}

func (m rawModel) inputModes() []string {
	if len(m.InputModalities) > 0 {
		return normalizeModes(m.InputModalities)
	}
	if len(m.InputModalitiesCam) > 0 {
		return normalizeModes(m.InputModalitiesCam)
	}
	img := m.SupportsImage
	if img == nil {
		img = m.SupportsImageCam
	}
	if img != nil {
		if *img {
			return []string{"text", "image"}
		}
		return []string{"text"}
	}
	return nil
}

func (m rawModel) chatDisabled() bool {
	if m.SupportsChat != nil && !*m.SupportsChat {
		return true
	}
	if m.SupportsChatCam != nil && !*m.SupportsChatCam {
		return true
	}
	return false
}

// Manager owns the Fireworks Nexus catalog snapshot.
type Manager struct {
	cfg    config.Config
	client HostClient

	mu     sync.Mutex
	raw    []rawModel
	models []ModelRecord
	index  map[string]ModelRecord
	warns  []string
}

func New(cfg config.Config, client HostClient) *Manager {
	return &Manager{cfg: cfg, client: client}
}

// SeedFrom rebuilds records from prev's raw entries against m's own config.
func (m *Manager) SeedFrom(prev *Manager) {
	prev.mu.Lock()
	raw := prev.raw
	prev.mu.Unlock()
	if len(raw) == 0 {
		return
	}
	m.swap(raw)
}

// SeedAuto seeds the canonical Nexus Auto entry when a cold-start refresh fails.
func (m *Manager) SeedAuto() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.models) > 0 {
		return
	}
	rec := autoRecord(m.cfg)
	m.models = []ModelRecord{rec}
	m.index = map[string]ModelRecord{
		rec.PublicID: rec,
		rec.ShortID:  rec,
		rec.WireID:   rec,
	}
}

// Refresh fetches all pages from catalog-url and replaces the snapshot.
func (m *Manager) Refresh(ctx context.Context, apiKey string) error {
	if m.client == nil {
		return m.fail("host client unavailable")
	}
	var all []rawModel
	var warns []string
	pageToken := ""
	budget := max(m.cfg.MaxResponseBytes, catalogBudgetFloor)

	for page := 0; page < maxCatalogPages; page++ {
		pageURL, err := withPageToken(m.cfg.CatalogURL, pageToken)
		if err != nil {
			return m.fail("invalid catalog url")
		}
		headers := http.Header{"Accept": {"application/json"}}
		if strings.TrimSpace(apiKey) != "" {
			headers.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		}
		resp, err := m.client.Do(ctx, pluginapi.HTTPRequest{
			Method:  http.MethodGet,
			URL:     pageURL,
			Headers: headers,
		})
		if err != nil {
			return m.fail("network error")
		}
		if int64(len(resp.Body)) > budget {
			return m.fail("response exceeds max-response-bytes")
		}
		if resp.StatusCode != http.StatusOK {
			return m.fail(fmt.Sprintf("http %d", resp.StatusCode))
		}
		var env struct {
			Data          json.RawMessage `json:"data"`
			NextPageToken string          `json:"nextPageToken"`
			NextPageSnake string          `json:"next_page_token"`
		}
		if err := json.Unmarshal(resp.Body, &env); err != nil {
			return m.fail("invalid json")
		}
		if env.Data == nil {
			// A malformed 200 without "data" must not wipe a working catalog.
			return m.fail(`missing "data" field`)
		}
		var rows []rawModel
		if err := json.Unmarshal(env.Data, &rows); err != nil {
			return m.fail("invalid json")
		}
		all = append(all, rows...)
		next := strings.TrimSpace(env.NextPageToken)
		if next == "" {
			next = strings.TrimSpace(env.NextPageSnake)
		}
		if next == "" || next == pageToken {
			break
		}
		pageToken = next
		if page == maxCatalogPages-1 {
			warns = append(warns, "catalog pagination truncated at page limit")
		}
	}

	m.swap(all, warns...)
	return nil
}

func (m *Manager) fail(category string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cfg.Catalog.StaleWhileUnavailable {
		m.raw, m.models, m.index, m.warns = nil, nil, nil, nil
	}
	return fmt.Errorf("catalog refresh failed: %s", category)
}

func (m *Manager) Models() []ModelRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ModelRecord, len(m.models))
	copy(out, m.models)
	return out
}

func (m *Manager) Lookup(id string) (ModelRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.index[strings.TrimSpace(id)]
	return rec, ok
}

func (m *Manager) Warnings() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.warns))
	copy(out, m.warns)
	return out
}

func (m *Manager) swap(raw []rawModel, extraWarns ...string) {
	filtered := filterRows(raw, m.cfg.Catalog.CodingOnly)
	records := buildRecords(m.cfg, filtered)
	index := make(map[string]ModelRecord, len(records)*3)
	deduped := make([]ModelRecord, 0, len(records))
	var warns []string
	warns = append(warns, extraWarns...)

	for _, rec := range records {
		if _, clash := index[rec.PublicID]; clash {
			warns = append(warns, fmt.Sprintf("duplicate model id %q ignored", rec.PublicID))
			continue
		}
		deduped = append(deduped, rec)
		index[rec.PublicID] = rec
		if _, ok := index[rec.ShortID]; !ok {
			index[rec.ShortID] = rec
		}
		if rec.ServiceTier == "" {
			if _, ok := index[rec.WireID]; !ok {
				index[rec.WireID] = rec
			}
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.raw = raw
	m.models = deduped
	m.index = index
	m.warns = warns
}

// filterRows applies coding-only filtering when enabled and rows carry use_cases tags.
// Keeps coding-tagged rows, auto router rows, and untagged serving-mode variants
// (flex, fast, ultrafast, priority) whose base model is tagged coding.
func filterRows(rows []rawModel, codingOnly bool) []rawModel {
	if !codingOnly {
		return rows
	}
	hasTags := false
	codingBase := map[string]bool{}
	for _, r := range rows {
		if uc := r.useCases(); uc != nil {
			hasTags = true
			if containsFold(uc, "coding") {
				if id := r.resourceID(); id != "" {
					codingBase[id] = true
				}
			}
		}
	}
	if !hasTags {
		return rows
	}
	out := make([]rawModel, 0, len(rows))
	for _, r := range rows {
		if isAutoRow(r) || containsFold(r.useCases(), "coding") {
			out = append(out, r)
			continue
		}
		mode := r.mode()
		if len(r.useCases()) == 0 && codingBase[r.resourceID()] &&
			(mode == "flex" || mode == "fast" || mode == "ultrafast" || mode == "priority") {
			out = append(out, r)
		}
	}
	return out
}

func isSpotMode(mode string) bool {
	return mode == "spot" || strings.HasSuffix(mode, "-spot")
}

func buildRecords(cfg config.Config, rows []rawModel) []ModelRecord {
	byShort := map[string]ModelRecord{}
	tiersByModel := map[string]map[string]bool{}
	aliasesByModel := map[string][]string{}
	baseMeta := map[string]ModelRecord{}
	priorityModels := map[string]bool{}
	priorityRouters := map[string]bool{}

	for _, r := range rows {
		if r.chatDisabled() {
			continue
		}
		if isAutoRow(r) {
			rec := autoRecord(cfg)
			byShort[rec.ShortID] = rec
			continue
		}
		mode := r.mode()
		if isSpotMode(mode) {
			continue
		}
		resID := r.resourceID()
		usageID := r.usageID()
		if resID == "" {
			continue
		}
		if isRetired(resID) || isRetired(usageID) {
			continue
		}

		// Plain non-Fireworks model ID (e.g. custom OpenAI-compatible gateway or direct slug).
		if !strings.Contains(resID, "/models/") && !strings.Contains(resID, "/routers/") {
			short := shortID(resID)
			if isRetired(short) {
				continue
			}
			if _, exists := byShort[short]; !exists {
				byShort[short] = makeRecord(cfg, short, resID, r.displayName(), r.contextLimit(), r.outputLimit(), r.inputModes(), r.OutputModalities, mode)
			}
			continue
		}

		regional := isUSRouter(usageID)
		tier := mode
		if regional {
			tier = "us"
		}
		if tiersByModel[resID] == nil {
			tiersByModel[resID] = map[string]bool{}
		}
		tiersByModel[resID][tier] = true

		if _, seen := baseMeta[resID]; !seen {
			short := shortID(resID)
			baseMeta[resID] = makeRecord(cfg, short, resID, r.displayName(), r.contextLimit(), r.outputLimit(), r.inputModes(), r.OutputModalities, "standard")
		} else {
			// Fill missing metadata from sibling mode rows.
			bm := baseMeta[resID]
			if bm.ContextLimit == 0 && r.contextLimit() > 0 {
				bm.ContextLimit = r.contextLimit()
			}
			if bm.OutputLimit == 0 && r.outputLimit() > 0 {
				bm.OutputLimit = r.outputLimit()
			}
			if len(bm.InputModes) == 0 && len(r.inputModes()) > 0 {
				bm.InputModes = r.inputModes()
			}
			baseMeta[resID] = bm
		}

		for _, alias := range r.Aliases {
			alias = strings.TrimSpace(alias)
			if alias != "" && !isRetired(alias) {
				aliasesByModel[resID] = append(aliasesByModel[resID], alias)
			}
		}

		if mode == "priority" {
			if strings.Contains(usageID, "/routers/") {
				priorityRouters[shortID(usageID)] = true
			} else {
				priorityModels[resID] = true
			}
		}

		// Register explicit router lane (e.g. -flex, -fast, -ultrafast, -us).
		if strings.Contains(usageID, "/routers/") && !isRetired(usageID) {
			short := shortID(usageID)
			bm := baseMeta[resID]
			if _, exists := byShort[short]; !exists {
				byShort[short] = makeRecord(cfg, short, usageID, "", bm.ContextLimit, bm.OutputLimit, bm.InputModes, bm.OutputModes, tier)
			}
		}
	}

	// Register bare model IDs only when the account has a standard/priority row
	// (not exclusively router-only lanes like flex/fast/ultrafast/us).
	for resID, bm := range baseMeta {
		tiers := tiersByModel[resID]
		if hasDirectModelTier(tiers) {
			if _, exists := byShort[bm.ShortID]; !exists {
				byShort[bm.ShortID] = bm
			}
			if cfg.Catalog.PrioritySuffix && priorityModels[resID] {
				pRec := priorityVariant(cfg, bm)
				byShort[pRec.ShortID] = pRec
			}
		}
	}

	// Register :priority variants for priority-capable regional routers (e.g. *-us).
	if cfg.Catalog.PrioritySuffix {
		for short := range priorityRouters {
			if baseRec, ok := byShort[short]; ok {
				pRec := priorityVariant(cfg, baseRec)
				if _, exists := byShort[pRec.ShortID]; !exists {
					byShort[pRec.ShortID] = pRec
				}
			}
		}
	}

	// Register API-advertised router aliases (e.g. glm-latest, glm-fast-latest)
	// when the matching serving tier is present.
	for resID, aliases := range aliasesByModel {
		bm := baseMeta[resID]
		tiers := tiersByModel[resID]
		for _, alias := range aliases {
			if !strings.Contains(alias, "/routers/") {
				continue
			}
			short := shortID(alias)
			if short == AutoModelID || isRetired(short) {
				continue
			}
			target := aliasTargetTier(short)
			if target != "" && !tiers[target] {
				continue
			}
			if _, exists := byShort[short]; !exists {
				rec := makeRecord(cfg, short, alias, "", bm.ContextLimit, bm.OutputLimit, bm.InputModes, bm.OutputModes, "router")
				byShort[short] = rec
				if cfg.Catalog.PrioritySuffix && target == "standard" && priorityModels[resID] {
					pRec := priorityVariant(cfg, rec)
					byShort[pRec.ShortID] = pRec
				}
			}
		}
	}

	// Ensure canonical Nexus Auto is always present in a non-empty or Nexus catalog.
	if _, ok := byShort[AutoModelID]; !ok {
		byShort[AutoModelID] = autoRecord(cfg)
	}

	out := make([]ModelRecord, 0, len(byShort))
	for _, rec := range byShort {
		out = append(out, rec)
	}
	// Put `auto` first, then sort alphabetically by ShortID.
	sort.Slice(out, func(i, j int) bool {
		if out[i].ShortID == AutoModelID {
			return true
		}
		if out[j].ShortID == AutoModelID {
			return false
		}
		return out[i].ShortID < out[j].ShortID
	})
	return out
}

func priorityVariant(cfg config.Config, base ModelRecord) ModelRecord {
	short := base.ShortID + PrioritySuffix
	return ModelRecord{
		PublicID:     config.PublicID(cfg, short),
		ShortID:      short,
		WireID:       base.WireID,
		ServiceTier:  "priority",
		DisplayName:  base.DisplayName + " (Priority)",
		ContextLimit: base.ContextLimit,
		OutputLimit:  base.OutputLimit,
		InputModes:   base.InputModes,
		OutputModes:  base.OutputModes,
		Serverless:   "priority",
	}
}

func makeRecord(cfg config.Config, short, wire, display string, ctxLim, outLim int64, inModes, outModes []string, mode string) ModelRecord {
	if display == "" {
		display = prettyModelName(short)
	}
	if len(outModes) == 0 {
		outModes = []string{"text"}
	}
	return ModelRecord{
		PublicID:     config.PublicID(cfg, short),
		ShortID:      short,
		WireID:       wire,
		DisplayName:  display,
		ContextLimit: ctxLim,
		OutputLimit:  outLim,
		InputModes:   inModes,
		OutputModes:  normalizeModes(outModes),
		Serverless:   mode,
	}
}

func autoRecord(cfg config.Config) ModelRecord {
	return ModelRecord{
		PublicID:     config.PublicID(cfg, AutoModelID),
		ShortID:      AutoModelID,
		WireID:       AutoModelID,
		DisplayName:  AutoDisplayName,
		ContextLimit: AutoContextLimit,
		OutputLimit:  AutoOutputLimit,
		InputModes:   []string{"text", "image"},
		OutputModes:  []string{"text"},
		Serverless:   "router",
	}
}

func hasDirectModelTier(tiers map[string]bool) bool {
	for t := range tiers {
		if t != "flex" && t != "fast" && t != "ultrafast" && t != "us" && !isSpotMode(t) {
			return true
		}
	}
	return false
}

func aliasTargetTier(short string) string {
	if strings.HasSuffix(short, "-fast-latest") {
		return "fast"
	}
	if strings.HasSuffix(short, "-latest") {
		return "standard"
	}
	return ""
}

func isAutoRow(r rawModel) bool {
	if strings.EqualFold(strings.TrimSpace(r.Kind), "router") {
		s := strings.ToLower(shortID(r.usageID()))
		if s == AutoModelID {
			return true
		}
	}
	s := strings.ToLower(shortID(r.resourceID()))
	return s == AutoModelID
}

func isRetired(id string) bool {
	s := strings.ToLower(shortID(id))
	return s == "firerouter" || s == "auto-instant"
}

func isUSRouter(usageID string) bool {
	return strings.Contains(usageID, "/routers/") && strings.HasSuffix(shortID(usageID), "-us")
}

func shortID(id string) string {
	id = strings.TrimSpace(id)
	if idx := strings.LastIndex(id, "/"); idx >= 0 {
		return id[idx+1:]
	}
	return id
}

func prettyModelName(short string) string {
	if short == AutoModelID {
		return AutoDisplayName
	}
	parts := strings.FieldsFunc(short, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) == 0 {
			continue
		}
		lower := strings.ToLower(p)
		switch lower {
		case "glm", "gpt", "us", "vl", "oss":
			parts[i] = strings.ToUpper(lower)
		default:
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

func normalizeModes(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, m := range in {
		m = strings.ToLower(strings.TrimSpace(m))
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

func containsFold(items []string, target string) bool {
	for _, s := range items {
		if strings.EqualFold(strings.TrimSpace(s), target) {
			return true
		}
	}
	return false
}

func withPageToken(rawURL, token string) (string, error) {
	if token == "" {
		return rawURL, nil
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("pageToken", token)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
