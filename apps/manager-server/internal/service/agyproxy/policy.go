package agyproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
)

const (
	maxFallbackHistoryEntries = 50
	maxFallbackAttempts       = 6
)

func (s *Service) policyFilePath() string {
	statePath := strings.TrimSpace(s.cfg.StateFilePath)
	if statePath != "" {
		return filepath.Join(filepath.Dir(statePath), "agy-proxy-policy.json")
	}
	if strings.TrimSpace(s.cfg.MuxConfigPath) != "" {
		return filepath.Join(filepath.Dir(s.cfg.MuxConfigPath), "agy-proxy-policy.json")
	}
	return ""
}

func (s *Service) historyFilePath() string {
	p := s.policyFilePath()
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "agy-proxy-fallback-history.json")
}

func defaultProxyPolicy() model.AgyProxyPolicy {
	return model.AgyProxyPolicy{
		AutoFallbackEnabled:   false,
		ProbeIntervalSeconds:  300,
		FailureThreshold:      2,
		CooldownSeconds:       300,
		FailClosed:            true,
		DefaultFallbackMode:   "standby_then_filter",
		DefaultCountries:      []string{"US", "SG", "JP", "DE", "GB"},
		DefaultNodeTypes:      []string{"vless", "hysteria2", "tuic"},
		DefaultNodeCategories: []string{"direct", "residential"},
		ExcludedDomains:       []string{},
		StandbyPool:           []string{},
		AccountRules:          map[string]model.AgyAccountProxyRule{},
	}
}

func normalizePolicy(p model.AgyProxyPolicy) model.AgyProxyPolicy {
	if p.ProbeIntervalSeconds <= 0 {
		p.ProbeIntervalSeconds = 300
	} else if p.ProbeIntervalSeconds < 30 {
		p.ProbeIntervalSeconds = 30
	} else if p.ProbeIntervalSeconds > 3600 {
		p.ProbeIntervalSeconds = 3600
	}

	if p.FailureThreshold <= 0 {
		p.FailureThreshold = 2
	} else if p.FailureThreshold > 20 {
		p.FailureThreshold = 20
	}

	if p.CooldownSeconds < 0 {
		p.CooldownSeconds = 0
	} else if p.CooldownSeconds > 86400 {
		p.CooldownSeconds = 86400
	}

	switch strings.ToLower(strings.TrimSpace(p.DefaultFallbackMode)) {
	case "disabled", "standby_only", "standby_then_filter":
		p.DefaultFallbackMode = strings.ToLower(strings.TrimSpace(p.DefaultFallbackMode))
	default:
		p.DefaultFallbackMode = "standby_then_filter"
	}

	p.DefaultCountries = normalizeStringSlice(p.DefaultCountries, true)
	p.DefaultNodeTypes = normalizeStringSlice(p.DefaultNodeTypes, false)
	p.DefaultNodeCategories = normalizeStringSlice(p.DefaultNodeCategories, false)
	p.ExcludedDomains = normalizeStringSlice(p.ExcludedDomains, false)
	p.StandbyPool = normalizeRawSlice(p.StandbyPool)

	normalizedRules := make(map[string]model.AgyAccountProxyRule, len(p.AccountRules))
	for rawAcc, rule := range p.AccountRules {
		acc := normalizeAccountName(rawAcc)
		if !isValidAccountName(acc) {
			continue
		}
		normalizedRules[acc] = normalizeAccountRule(rule)
	}
	p.AccountRules = normalizedRules
	return p
}

func normalizeAccountRule(r model.AgyAccountProxyRule) model.AgyAccountProxyRule {
	switch strings.ToLower(strings.TrimSpace(r.FallbackMode)) {
	case "", "inherit":
		r.FallbackMode = "inherit"
	case "disabled", "standby_only", "standby_then_filter":
		r.FallbackMode = strings.ToLower(strings.TrimSpace(r.FallbackMode))
	default:
		r.FallbackMode = "inherit"
	}
	r.PreferredCountries = normalizeStringSlice(r.PreferredCountries, true)
	r.AllowedNodeTypes = normalizeStringSlice(r.AllowedNodeTypes, false)
	r.AllowedCategories = normalizeStringSlice(r.AllowedCategories, false)
	r.ExcludedDomains = normalizeStringSlice(r.ExcludedDomains, false)
	r.BackupNodes = normalizeRawSlice(r.BackupNodes)
	r.PrimaryNodeTag = strings.TrimSpace(r.PrimaryNodeTag)
	r.Notes = strings.TrimSpace(r.Notes)
	return r
}

func normalizeStringSlice(items []string, upper bool) []string {
	if len(items) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if upper {
			v = strings.ToUpper(v)
		} else {
			v = strings.ToLower(v)
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func normalizeRawSlice(items []string) []string {
	if len(items) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func classifyNodeMeta(tag, server string, raw map[string]any) (category, transport, domainGroup string) {
	upperTag := strings.ToUpper(strings.TrimSpace(tag))
	lowerSrv := strings.ToLower(strings.TrimSpace(server))

	switch {
	case strings.Contains(upperTag, "RES") ||
		strings.Contains(upperTag, "ISP") ||
		strings.Contains(upperTag, "STATIC") ||
		strings.Contains(upperTag, "HOME") ||
		strings.Contains(tag, "住宅") ||
		strings.Contains(tag, "家宽"):
		category = "residential"
	case strings.Contains(upperTag, "IEPL") ||
		strings.Contains(upperTag, "IPLC") ||
		strings.Contains(upperTag, "BGP") ||
		strings.Contains(tag, "专线"):
		category = "dedicated"
	case strings.Contains(upperTag, "-CDN") ||
		strings.Contains(upperTag, "_CDN") ||
		strings.Contains(upperTag, " CDN") ||
		strings.Contains(upperTag, ".CDN.") ||
		strings.Contains(lowerSrv, "-cdn."):
		category = "cdn"
	default:
		category = "direct"
	}

	if raw != nil {
		if tr, ok := raw["transport"].(map[string]any); ok {
			transport = strings.ToLower(strings.TrimSpace(asString(tr["type"])))
		}
		if transport == "" {
			nt := strings.ToLower(strings.TrimSpace(asString(raw["type"])))
			if nt == "hysteria2" || nt == "tuic" {
				transport = "quic"
			} else if nt != "" {
				transport = "tcp"
			}
		}
	}

	if lowerSrv != "" && net.ParseIP(lowerSrv) == nil {
		parts := strings.Split(lowerSrv, ".")
		if len(parts) >= 2 {
			domainGroup = parts[len(parts)-2] + "." + parts[len(parts)-1]
		} else {
			domainGroup = lowerSrv
		}
	}

	return category, transport, domainGroup
}

func (s *Service) loadPolicyLocked() model.AgyProxyPolicy {
	path := s.policyFilePath()
	if path == "" {
		return defaultProxyPolicy()
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return defaultProxyPolicy()
	}
	var parsed model.AgyProxyPolicy
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return defaultProxyPolicy()
	}
	// Preserve explicit false FailClosed vs missing key by defaulting when UpdatedAt is empty
	if strings.TrimSpace(parsed.UpdatedAt) == "" && !parsed.FailClosed {
		parsed.FailClosed = true
	}
	return normalizePolicy(parsed)
}

func (s *Service) savePolicyLocked(policy model.AgyProxyPolicy) error {
	path := s.policyFilePath()
	if path == "" {
		return nil
	}
	return writeJSONAtomic(path, policy, 0o600)
}

func (s *Service) loadFallbackHistoryLocked() []model.AgyFallbackEvent {
	path := s.historyFilePath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var events []model.AgyFallbackEvent
	if err := json.Unmarshal(raw, &events); err != nil {
		return nil
	}
	return events
}

func (s *Service) appendFallbackHistoryLocked(added []model.AgyFallbackEvent) error {
	if len(added) == 0 {
		return nil
	}
	path := s.historyFilePath()
	if path == "" {
		return nil
	}
	existing := s.loadFallbackHistoryLocked()
	combined := make([]model.AgyFallbackEvent, 0, len(added)+len(existing))
	// Keep newest first
	for i := len(added) - 1; i >= 0; i-- {
		combined = append(combined, added[i])
	}
	combined = append(combined, existing...)
	if len(combined) > maxFallbackHistoryEntries {
		combined = combined[:maxFallbackHistoryEntries]
	}
	return writeJSONAtomic(path, combined, 0o600)
}

// GetPolicy returns the normalized global + per-account proxy binding/fallback policy.
func (s *Service) GetPolicy(_ context.Context) (model.AgyProxyPolicy, error) {
	if !s.Enabled() {
		return model.AgyProxyPolicy{}, model.ErrAgyProxyDisabled
	}
	s.mu.Lock()
	pol := s.loadPolicyLocked()
	s.mu.Unlock()
	return pol, nil
}

// UpdatePolicy validates, normalizes, and persists the AGY proxy binding/fallback policy.
func (s *Service) UpdatePolicy(_ context.Context, req model.AgyProxyPolicy) (model.AgyProxyPolicy, error) {
	if !s.Enabled() {
		return model.AgyProxyPolicy{}, model.ErrAgyProxyDisabled
	}
	normalized := normalizePolicy(req)
	normalized.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	err := s.savePolicyLocked(normalized)
	s.mu.Unlock()
	if err != nil {
		return model.AgyProxyPolicy{}, err
	}
	return normalized, nil
}

// UpdateAccountRule updates a single account's proxy binding rule (lock, fallback mode, constraints, backup pool).
func (s *Service) UpdateAccountRule(_ context.Context, account string, rule model.AgyAccountProxyRule) (model.AgyProxyPolicy, error) {
	if !s.Enabled() {
		return model.AgyProxyPolicy{}, model.ErrAgyProxyDisabled
	}
	account = normalizeAccountName(account)
	if !isValidAccountName(account) {
		return model.AgyProxyPolicy{}, model.ErrAgyInvalidAccount
	}

	s.mu.Lock()
	pol := s.loadPolicyLocked()
	if pol.AccountRules == nil {
		pol.AccountRules = map[string]model.AgyAccountProxyRule{}
	}
	pol.AccountRules[account] = normalizeAccountRule(rule)
	pol.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	err := s.savePolicyLocked(pol)
	s.mu.Unlock()
	if err != nil {
		return model.AgyProxyPolicy{}, err
	}
	return pol, nil
}

type effectiveAccountConstraint struct {
	locked             bool
	fallbackMode       string
	preferredCountries []string
	allowedNodeTypes   []string
	allowedCategories  []string
	excludedDomains    []string
	backupNodes        []string
}

func resolveEffectiveConstraint(pol model.AgyProxyPolicy, account string) effectiveAccountConstraint {
	rule := pol.AccountRules[account]
	mode := strings.ToLower(strings.TrimSpace(rule.FallbackMode))
	if mode == "" || mode == "inherit" {
		mode = pol.DefaultFallbackMode
	}
	if mode == "" {
		mode = "standby_then_filter"
	}

	countries := rule.PreferredCountries
	if len(countries) == 0 {
		countries = pol.DefaultCountries
	}
	nodeTypes := rule.AllowedNodeTypes
	if len(nodeTypes) == 0 {
		nodeTypes = pol.DefaultNodeTypes
	}
	categories := rule.AllowedCategories
	if len(categories) == 0 {
		categories = pol.DefaultNodeCategories
	}
	excluded := mergeStringSlicesUnique(pol.ExcludedDomains, rule.ExcludedDomains)

	return effectiveAccountConstraint{
		locked:             rule.Locked,
		fallbackMode:       mode,
		preferredCountries: countries,
		allowedNodeTypes:   nodeTypes,
		allowedCategories:  categories,
		excludedDomains:    excluded,
		backupNodes:        rule.BackupNodes,
	}
}

func mergeStringSlicesUnique(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, item := range list {
			v := strings.ToLower(strings.TrimSpace(item))
			if v == "" {
				continue
			}
			if _, ok := seen[v]; ok {
				continue
			}
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func nodeMatchesConstraint(n model.AgyCandidateNode, c effectiveAccountConstraint, ignoreCountry bool) bool {
	if !n.GoogleCompatible {
		return false
	}
	if !ignoreCountry && len(c.preferredCountries) > 0 {
		if !containsFold(c.preferredCountries, n.Country) {
			return false
		}
	}
	if len(c.allowedNodeTypes) > 0 && !containsFold(c.allowedNodeTypes, n.Type) {
		return false
	}
	if len(c.allowedCategories) > 0 && !containsFold(c.allowedCategories, n.Category) {
		return false
	}
	if domainExcluded(n, c.excludedDomains) {
		return false
	}
	return true
}

func domainExcluded(n model.AgyCandidateNode, excludedDomains []string) bool {
	if len(excludedDomains) == 0 {
		return false
	}
	srv := strings.ToLower(strings.TrimSpace(n.Server))
	grp := strings.ToLower(strings.TrimSpace(n.DomainGroup))
	for _, dom := range excludedDomains {
		d := strings.ToLower(strings.TrimSpace(dom))
		if d == "" {
			continue
		}
		if grp == d || srv == d || strings.HasSuffix(srv, "."+d) || strings.Contains(srv, d) {
			return true
		}
	}
	return false
}

func containsFold(items []string, target string) bool {
	t := strings.TrimSpace(target)
	if t == "" {
		return false
	}
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), t) {
			return true
		}
	}
	return false
}

type fallbackCandidateChoice struct {
	node   model.AgyCandidateNode
	source string // account_backup | global_standby | dynamic_filter
}

// EvaluateFallback checks unhealthy or explicitly targeted accounts and performs (or dry-runs) fallback node switching.
func (s *Service) EvaluateFallback(ctx context.Context, req model.AgyFallbackRequest) (model.AgyFallbackResult, error) {
	if !s.Enabled() {
		return model.AgyFallbackResult{}, model.ErrAgyProxyDisabled
	}

	trigger := strings.TrimSpace(req.Trigger)
	if trigger == "" {
		trigger = "manual"
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		if req.DryRun {
			reason = "manual_dry_run"
		} else if req.Force {
			reason = "manual_force_fallback"
		} else {
			reason = "unhealthy_exit_fallback"
		}
	}

	overview, err := s.Overview(ctx)
	if err != nil {
		return model.AgyFallbackResult{}, err
	}
	candidatesResp, err := s.ListCandidateNodes(ctx, false, false)
	if err != nil {
		return model.AgyFallbackResult{}, err
	}

	pol := overview.Policy
	nodeByTag := make(map[string]model.AgyCandidateNode, len(candidatesResp.Items))
	for _, n := range candidatesResp.Items {
		nodeByTag[n.Tag] = n
	}

	targetAcc := normalizeAccountName(req.Account)
	if targetAcc != "" && !isValidAccountName(targetAcc) {
		return model.AgyFallbackResult{}, model.ErrAgyInvalidAccount
	}

	var targets []model.AgyAccountBinding
	for _, b := range overview.Bindings {
		if !b.Bound {
			continue
		}
		if targetAcc != "" {
			if b.Account == targetAcc {
				targets = append(targets, b)
			}
			continue
		}
		if b.Disabled {
			continue
		}
		if req.Force || b.Health == "failed" || b.IPCollision {
			targets = append(targets, b)
		}
	}

	usedExitIPs := make(map[string]struct{})
	usedServers := make(map[string]struct{})
	for _, b := range overview.Bindings {
		if !b.Bound {
			continue
		}
		if ip := normalizeExitIP(b.ExitIP); ip != "" {
			usedExitIPs[ip] = struct{}{}
		}
		if b.NodeServer != "" {
			usedServers[b.NodeServer] = struct{}{}
		}
	}

	switched := make([]model.AgyFallbackEvent, 0)
	skipped := make([]string, 0)
	evalErrors := make([]string, 0)
	liveHistory := make([]model.AgyFallbackEvent, 0)
	reservedTags := make(map[string]struct{})

	now := time.Now().UTC()

	for _, b := range targets {
		cons := resolveEffectiveConstraint(pol, b.Account)
		if cons.locked {
			skipped = append(skipped, fmt.Sprintf("%s: locked", b.Account))
			continue
		}
		if cons.fallbackMode == "disabled" {
			skipped = append(skipped, fmt.Sprintf("%s: fallback_disabled", b.Account))
			continue
		}
		if !req.Force && !req.DryRun && pol.CooldownSeconds > 0 && b.LastFallbackAt != "" {
			if prevAt, errParse := time.Parse(time.RFC3339, b.LastFallbackAt); errParse == nil {
				if now.Sub(prevAt) < time.Duration(pol.CooldownSeconds)*time.Second {
					skipped = append(skipped, fmt.Sprintf("%s: cooldown", b.Account))
					continue
				}
			}
		}

		// Free current binding's own server/IP for collision re-check on replacement
		if b.NodeServer != "" {
			delete(usedServers, b.NodeServer)
		}
		if ip := normalizeExitIP(b.ExitIP); ip != "" {
			delete(usedExitIPs, ip)
		}

		choices := buildFallbackCandidateChain(b, cons, pol.StandbyPool, candidatesResp.Items, nodeByTag, usedServers, reservedTags)
		if len(choices) == 0 {
			ev := model.AgyFallbackEvent{
				ID:          fmt.Sprintf("fb-%d-%s", now.UnixNano(), b.Account),
				Timestamp:   now.Format(time.RFC3339),
				Account:     b.Account,
				Trigger:     trigger,
				Reason:      reason,
				Source:      "none",
				FromNodeTag: b.NodeTag,
				FromExitIP:  b.ExitIP,
				DryRun:      req.DryRun,
				Success:     false,
				Error:       "no eligible fallback candidate matched",
			}
			switched = append(switched, ev)
			evalErrors = append(evalErrors, fmt.Sprintf("%s: no eligible fallback candidate", b.Account))
			if !req.DryRun {
				liveHistory = append(liveHistory, ev)
			}
			if b.NodeServer != "" {
				usedServers[b.NodeServer] = struct{}{}
			}
			if ip := normalizeExitIP(b.ExitIP); ip != "" {
				usedExitIPs[ip] = struct{}{}
			}
			continue
		}

		if req.DryRun {
			first := choices[0]
			reservedTags[first.node.Tag] = struct{}{}
			if first.node.Server != "" {
				usedServers[first.node.Server] = struct{}{}
			}
			switched = append(switched, model.AgyFallbackEvent{
				ID:          fmt.Sprintf("fb-%d-%s", now.UnixNano(), b.Account),
				Timestamp:   now.Format(time.RFC3339),
				Account:     b.Account,
				Trigger:     trigger,
				Reason:      reason,
				Source:      first.source,
				FromNodeTag: b.NodeTag,
				ToNodeTag:   first.node.Tag,
				FromExitIP:  b.ExitIP,
				DryRun:      true,
				Success:     true,
			})
			continue
		}

		// Live execution: try up to maxFallbackAttempts candidates.
		var succeeded *model.AgyFallbackEvent
		var lastErr string
		attempts := 0

		for _, ch := range choices {
			if attempts >= maxFallbackAttempts {
				break
			}
			attempts++
			probeTrue := true
			syncTrue := true
			bound, bindErr := s.BindAccount(ctx, b.Account, model.AgyBindRequest{
				NodeTag:        ch.node.Tag,
				Port:           b.Port,
				ProbeAfterBind: &probeTrue,
				SyncAuthFile:   &syncTrue,
			})
			if bindErr != nil {
				lastErr = fmt.Sprintf("%s: %v", ch.node.Tag, bindErr)
				continue
			}
			newIP := normalizeExitIP(bound.ExitIP)
			googleOK := bound.GoogleReachable != nil && *bound.GoogleReachable
			if newIP == "" || !googleOK {
				lastErr = fmt.Sprintf("%s: probe failed (%s)", ch.node.Tag, bound.LastError)
				continue
			}
			if _, dup := usedExitIPs[newIP]; dup {
				lastErr = fmt.Sprintf("%s: exit IP %s collision", ch.node.Tag, newIP)
				continue
			}

			usedExitIPs[newIP] = struct{}{}
			if ch.node.Server != "" {
				usedServers[ch.node.Server] = struct{}{}
			}
			reservedTags[ch.node.Tag] = struct{}{}

			nowStr := time.Now().UTC().Format(time.RFC3339)
			s.mu.Lock()
			stateMap, _ := s.loadProbeStateLocked()
			ps := stateMap[b.Account]
			ps.LastFallbackAt = nowStr
			ps.ConsecutiveFailures = 0
			stateMap[b.Account] = ps
			_ = s.saveProbeStateLocked(stateMap)
			s.mu.Unlock()

			succeeded = &model.AgyFallbackEvent{
				ID:          fmt.Sprintf("fb-%d-%s", time.Now().UnixNano(), b.Account),
				Timestamp:   nowStr,
				Account:     b.Account,
				Trigger:     trigger,
				Reason:      reason,
				Source:      ch.source,
				FromNodeTag: b.NodeTag,
				ToNodeTag:   ch.node.Tag,
				FromExitIP:  b.ExitIP,
				ToExitIP:    newIP,
				DryRun:      false,
				Success:     true,
			}
			break
		}

		if succeeded != nil {
			switched = append(switched, *succeeded)
			liveHistory = append(liveHistory, *succeeded)
		} else {
			// Restore previous node if possible so the account keeps its original binding.
			if b.NodeTag != "" {
				probeFalse := false
				syncTrue := true
				_, _ = s.BindAccount(ctx, b.Account, model.AgyBindRequest{
					NodeTag:        b.NodeTag,
					Port:           b.Port,
					ProbeAfterBind: &probeFalse,
					SyncAuthFile:   &syncTrue,
				})
				if b.NodeServer != "" {
					usedServers[b.NodeServer] = struct{}{}
				}
				if ip := normalizeExitIP(b.ExitIP); ip != "" {
					usedExitIPs[ip] = struct{}{}
				}
			}
			ev := model.AgyFallbackEvent{
				ID:          fmt.Sprintf("fb-%d-%s", time.Now().UnixNano(), b.Account),
				Timestamp:   time.Now().UTC().Format(time.RFC3339),
				Account:     b.Account,
				Trigger:     trigger,
				Reason:      reason,
				Source:      "none",
				FromNodeTag: b.NodeTag,
				FromExitIP:  b.ExitIP,
				DryRun:      false,
				Success:     false,
				Error:       lastErr,
			}
			switched = append(switched, ev)
			liveHistory = append(liveHistory, ev)
			evalErrors = append(evalErrors, fmt.Sprintf("%s: %s", b.Account, lastErr))
		}
	}

	if len(liveHistory) > 0 {
		s.mu.Lock()
		_ = s.appendFallbackHistoryLocked(liveHistory)
		s.mu.Unlock()
	}

	latestOverview, err := s.Overview(ctx)
	if err != nil {
		return model.AgyFallbackResult{}, err
	}

	return model.AgyFallbackResult{
		DryRun:   req.DryRun,
		Switched: switched,
		Skipped:  skipped,
		Errors:   evalErrors,
		Overview: latestOverview,
	}, nil
}

func buildFallbackCandidateChain(
	b model.AgyAccountBinding,
	cons effectiveAccountConstraint,
	globalStandby []string,
	allNodes []model.AgyCandidateNode,
	nodeByTag map[string]model.AgyCandidateNode,
	usedServers map[string]struct{},
	reservedTags map[string]struct{},
) []fallbackCandidateChoice {
	seenTags := make(map[string]struct{})
	choices := make([]fallbackCandidateChoice, 0)

	tryAddTag := func(tag string, source string, applyFilter bool) {
		if tag == "" || tag == b.NodeTag {
			return
		}
		if _, dup := seenTags[tag]; dup {
			return
		}
		if _, res := reservedTags[tag]; res {
			return
		}
		node, ok := nodeByTag[tag]
		if !ok || !node.GoogleCompatible {
			return
		}
		if domainExcluded(node, cons.excludedDomains) {
			return
		}
		if applyFilter && !nodeMatchesConstraint(node, cons, false) {
			return
		}
		if node.Server != "" {
			if _, used := usedServers[node.Server]; used {
				return
			}
		}
		otherUser := false
		for _, u := range node.InUseBy {
			if u != b.Account {
				otherUser = true
				break
			}
		}
		if otherUser {
			return
		}
		seenTags[tag] = struct{}{}
		choices = append(choices, fallbackCandidateChoice{node: node, source: source})
	}

	// Tier 1: per-account backup pool (only reject excluded domains, honor explicit selection)
	for _, tag := range cons.backupNodes {
		tryAddTag(tag, "account_backup", false)
	}

	// Tier 2: global standby pool (respect country/type/category/excluded_domains if configured)
	for _, tag := range globalStandby {
		tryAddTag(tag, "global_standby", false)
	}

	if cons.fallbackMode == "standby_only" {
		return choices
	}

	// Tier 3: dynamic candidate pool filtered by countries, node types, categories, excluded domains
	rank := buildCountryRankMap(cons.preferredCountries)
	var filtered []model.AgyCandidateNode
	for _, n := range allNodes {
		if n.Tag == b.NodeTag {
			continue
		}
		if _, seen := seenTags[n.Tag]; seen {
			continue
		}
		if _, res := reservedTags[n.Tag]; res {
			continue
		}
		if n.Server != "" {
			if _, used := usedServers[n.Server]; used {
				continue
			}
		}
		otherUser := false
		for _, u := range n.InUseBy {
			if u != b.Account {
				otherUser = true
				break
			}
		}
		if otherUser {
			continue
		}
		if nodeMatchesConstraint(n, cons, false) {
			filtered = append(filtered, n)
		}
	}

	sort.Slice(filtered, func(i, j int) bool {
		ri := countryRankWithFallback(rank, filtered[i].Country)
		rj := countryRankWithFallback(rank, filtered[j].Country)
		if ri != rj {
			return ri < rj
		}
		ci := categoryPriority(filtered[i].Category)
		cj := categoryPriority(filtered[j].Category)
		if ci != cj {
			return ci < cj
		}
		if (filtered[i].Type == "vless") != (filtered[j].Type == "vless") {
			return filtered[i].Type == "vless"
		}
		return filtered[i].Tag < filtered[j].Tag
	})

	for _, n := range filtered {
		seenTags[n.Tag] = struct{}{}
		choices = append(choices, fallbackCandidateChoice{node: n, source: "dynamic_filter"})
	}

	return choices
}

func categoryPriority(category string) int {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "residential":
		return 0
	case "dedicated":
		return 1
	case "direct":
		return 2
	case "cdn":
		return 3
	default:
		return 4
	}
}

// StartWatchdog launches a background loop that probes bound active accounts and triggers fallback when configured.
func (s *Service) StartWatchdog(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()

		var lastRun time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				pol, err := s.GetPolicy(ctx)
				if err != nil || !pol.AutoFallbackEnabled {
					continue
				}
				interval := time.Duration(pol.ProbeIntervalSeconds) * time.Second
				if interval < 30*time.Second {
					interval = 30 * time.Second
				}
				if !lastRun.IsZero() && now.Sub(lastRun) < interval {
					continue
				}
				lastRun = now

				ov, errProbe := s.Probe(ctx, "")
				if errProbe != nil {
					continue
				}
				for _, b := range ov.Bindings {
					if !b.Bound || b.Disabled {
						continue
					}
					if b.ConsecutiveFailures < pol.FailureThreshold {
						continue
					}
					cons := resolveEffectiveConstraint(ov.Policy, b.Account)
					if cons.locked || cons.fallbackMode == "disabled" {
						continue
					}
					_, _ = s.EvaluateFallback(ctx, model.AgyFallbackRequest{
						Account: b.Account,
						Trigger: "watchdog",
						Reason:  fmt.Sprintf("consecutive_failures=%d", b.ConsecutiveFailures),
					})
				}
			}
		}
	}()
}
