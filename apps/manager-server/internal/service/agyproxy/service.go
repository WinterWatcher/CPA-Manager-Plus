package agyproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/config"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/cpa"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/cpaauthfiles"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/managerconfig"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/proxycontrol"
)

const (
	defaultIPCheckURL     = "https://api.ipify.org"
	defaultGoogleCheckURL = "https://daily-cloudcode-pa.googleapis.com"
	maxProbeConcurrency   = 4
	maxAutoAssignAttempts = 4
)

var (
	accountNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
	allowedNodeTypes   = map[string]struct{}{
		"vless":       {},
		"hysteria2":   {},
		"tuic":        {},
		"vmess":       {},
		"trojan":      {},
		"shadowsocks": {},
	}
	incompatibleCountries = map[string]struct{}{
		"HK": {},
		"CN": {},
		"MO": {},
	}
	defaultPreferredCountries = []string{"SG", "JP", "US", "DE", "GB", "CA", "AU", "TW", "KR"}
)

type persistedProbeState struct {
	ExitIP              string `json:"exit_ip,omitempty"`
	GoogleReachable     *bool  `json:"google_reachable,omitempty"`
	GoogleLatencyMS     *int   `json:"google_latency_ms,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures,omitempty"`
	LastCheckedAt       string `json:"last_checked_at,omitempty"`
	LastFallbackAt      string `json:"last_fallback_at,omitempty"`
	LastError           string `json:"last_error,omitempty"`
}

type muxParsedBinding struct {
	account       string
	port          int
	proxyURL      string
	nodeTag       string
	nodeServer    string
	nodeType      string
	nodeCategory  string
	nodeTransport string
	domainGroup   string
	exitIP        string
}

type subRawOutbound struct {
	raw        map[string]any
	tag        string
	nodeType   string
	server     string
	serverPort int
	candidate  model.AgyCandidateNode
}

type cpaAgyCredential struct {
	account       string
	authFileName  string
	email         string
	disabled      bool
	authStatus    string
	statusMessage string
	authProxyURL  string
}

// Service manages dedicated sing-box local proxy ports for each agy credential.
type Service struct {
	cfg              config.AgyProxyConfig
	managerConfig    *managerconfig.Service
	authClient       *cpaauthfiles.Client
	httpClient       *http.Client
	ipCheckURL       string
	googleCheckURL   string
	portWaitTimeout  time.Duration
	reloadGraceDelay time.Duration
	mu               sync.Mutex
}

// New constructs an agyproxy Service instance.
func New(cfg config.AgyProxyConfig, managerConfig *managerconfig.Service) *Service {
	httpClient := &http.Client{Timeout: 10 * time.Second}
	return &Service{
		cfg:              cfg,
		managerConfig:    managerConfig,
		authClient:       cpaauthfiles.New(httpClient, 10*time.Second),
		httpClient:       httpClient,
		ipCheckURL:       defaultIPCheckURL,
		googleCheckURL:   defaultGoogleCheckURL,
		portWaitTimeout:  3500 * time.Millisecond,
		reloadGraceDelay: 600 * time.Millisecond,
	}
}

// Enabled reports whether agy proxy mux configuration is active.
func (s *Service) Enabled() bool {
	return s != nil && strings.TrimSpace(s.cfg.MuxConfigPath) != ""
}

// Overview returns current per-account bindings, exit IP collision checks, and CPA hardening audit.
func (s *Service) Overview(ctx context.Context) (model.AgyBindingsOverview, error) {
	if !s.Enabled() {
		return model.AgyBindingsOverview{
			Enabled:   false,
			Hardening: model.AgyHardeningAudit{Checks: []model.AgyHardeningCheck{}},
			Bindings:  []model.AgyAccountBinding{},
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}, nil
	}

	s.mu.Lock()
	muxBindings, _, errMux := s.loadMuxStateLocked()
	stateMap, _ := s.loadProbeStateLocked()
	subNodes, subErr := s.loadSubscriptionOutboundsLocked()
	pol := s.loadPolicyLocked()
	history := s.loadFallbackHistoryLocked()
	s.mu.Unlock()
	if errMux != nil {
		return model.AgyBindingsOverview{}, errMux
	}

	subByTag := make(map[string]subRawOutbound, len(subNodes))
	subByServer := make(map[string]subRawOutbound, len(subNodes))
	for _, n := range subNodes {
		subByTag[n.tag] = n
		if n.server != "" {
			if _, exists := subByServer[n.server]; !exists {
				subByServer[n.server] = n
			}
		}
	}

	creds, hardening := s.fetchCPAState(ctx)

	accountSet := make(map[string]struct{}, len(creds)+len(muxBindings))
	for acc := range creds {
		accountSet[acc] = struct{}{}
	}
	for acc := range muxBindings {
		accountSet[acc] = struct{}{}
	}
	accounts := make([]string, 0, len(accountSet))
	for acc := range accountSet {
		accounts = append(accounts, acc)
	}
	sort.Strings(accounts)

	bindings := make([]model.AgyAccountBinding, 0, len(accounts))
	for _, acc := range accounts {
		item := model.AgyAccountBinding{
			Account:      acc,
			AuthFileName: fmt.Sprintf("agy-%s.json", acc),
		}
		if cred, ok := creds[acc]; ok {
			item.AuthFileName = cred.authFileName
			item.Email = cred.email
			item.Disabled = cred.disabled
			item.AuthStatus = cred.authStatus
			item.StatusMessage = cred.statusMessage
			item.AuthProxyURL = cred.authProxyURL
		}
		if mb, ok := muxBindings[acc]; ok {
			item.Bound = true
			item.Port = mb.port
			item.ProxyURL = mb.proxyURL
			if item.ProxyURL == "" && mb.port > 0 {
				item.ProxyURL = fmt.Sprintf("http://127.0.0.1:%d", mb.port)
			}
			item.NodeTag = mb.nodeTag
			item.NodeServer = mb.nodeServer
			item.NodeType = mb.nodeType
			item.NodeCategory = mb.nodeCategory
			item.NodeTransport = mb.nodeTransport
			item.DomainGroup = mb.domainGroup
			item.ExitIP = mb.exitIP

			if item.NodeTag == "" && mb.nodeServer != "" {
				if matched, ok := subByServer[mb.nodeServer]; ok {
					item.NodeTag = matched.tag
				}
			}
			if item.NodeTag != "" {
				if matched, ok := subByTag[item.NodeTag]; ok {
					item.NodeDisplayName = matched.candidate.DisplayName
					item.NodeCountry = matched.candidate.Country
					if item.NodeType == "" {
						item.NodeType = matched.nodeType
					}
					if item.NodeCategory == "" {
						item.NodeCategory = matched.candidate.Category
					}
					if item.NodeTransport == "" {
						item.NodeTransport = matched.candidate.Transport
					}
					if item.DomainGroup == "" {
						item.DomainGroup = matched.candidate.DomainGroup
					}
					if item.NodeServer == "" {
						item.NodeServer = matched.server
					}
				} else {
					display, country, _ := sanitizeNodeMeta(item.NodeTag)
					item.NodeDisplayName = display
					item.NodeCountry = country
					if item.NodeCategory == "" {
						cat, _, dg := classifyNodeMeta(item.NodeTag, item.NodeServer, nil)
						item.NodeCategory = cat
						if item.DomainGroup == "" {
							item.DomainGroup = dg
						}
					}
				}
			}
		}
		if ps, ok := stateMap[acc]; ok {
			if strings.TrimSpace(ps.ExitIP) != "" && (item.ExitIP == "" || item.ExitIP == "pending") {
				item.ExitIP = strings.TrimSpace(ps.ExitIP)
			}
			item.GoogleReachable = ps.GoogleReachable
			item.GoogleLatencyMS = ps.GoogleLatencyMS
			item.ConsecutiveFailures = ps.ConsecutiveFailures
			item.LastCheckedAt = ps.LastCheckedAt
			item.LastFallbackAt = ps.LastFallbackAt
			item.LastError = ps.LastError
		}
		if rule, ok := pol.AccountRules[acc]; ok {
			rCopy := rule
			item.Rule = &rCopy
		}
		bindings = append(bindings, item)
	}

	// Parallel TCP reachability checks on local mux HTTP ports.
	var wg sync.WaitGroup
	for i := range bindings {
		if !bindings[i].Bound || bindings[i].Port <= 0 {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			bindings[idx].PortListening = isLocalPortOpen(bindings[idx].Port, 150*time.Millisecond)
		}(i)
	}
	wg.Wait()

	// Exit IP collision analysis + summary counts.
	ipOwners := make(map[string][]string)
	for _, b := range bindings {
		ip := normalizeExitIP(b.ExitIP)
		if b.Bound && ip != "" {
			ipOwners[ip] = append(ipOwners[ip], b.Account)
		}
	}

	summary := model.AgyBindingsSummary{
		TotalAccounts: len(bindings),
		UniqueExitIPs: len(ipOwners),
	}
	for i := range bindings {
		b := &bindings[i]
		if !b.Disabled {
			summary.ActiveAccounts++
		}
		if b.Bound {
			summary.BoundAccounts++
		} else if !b.Disabled {
			summary.UnboundActiveAccounts++
		}

		ip := normalizeExitIP(b.ExitIP)
		if b.Bound && ip != "" {
			owners := ipOwners[ip]
			if len(owners) > 1 {
				b.IPCollision = true
				others := make([]string, 0, len(owners)-1)
				for _, owner := range owners {
					if owner != b.Account {
						others = append(others, owner)
					}
				}
				b.CollisionWith = others
			}
		}

		b.Health = deriveBindingHealth(*b)
		if b.IPCollision {
			summary.CollisionCount++
		}
		if b.Health == "healthy" {
			summary.HealthyCount++
		}
	}

	return model.AgyBindingsOverview{
		Enabled:               true,
		MuxConfigPath:         s.cfg.MuxConfigPath,
		SubscriptionAvailable: subErr == nil && len(subNodes) > 0,
		Summary:               summary,
		Hardening:             hardening,
		Policy:                pol,
		FallbackHistory:       history,
		Bindings:              bindings,
		UpdatedAt:             time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// ListCandidateNodes returns sanitized proxy nodes from subscription JSON without exposing credentials.
func (s *Service) ListCandidateNodes(ctx context.Context, includeIncompatible bool, dedupeByServer bool) (model.AgyCandidateNodesResponse, error) {
	if !s.Enabled() {
		return model.AgyCandidateNodesResponse{}, model.ErrAgyProxyDisabled
	}

	s.mu.Lock()
	muxBindings, _, _ := s.loadMuxStateLocked()
	subNodes, errSub := s.loadSubscriptionOutboundsLocked()
	pol := s.loadPolicyLocked()
	s.mu.Unlock()

	if errSub != nil {
		if os.IsNotExist(errSub) {
			return model.AgyCandidateNodesResponse{
				Items:                 []model.AgyCandidateNode{},
				Total:                 0,
				SubscriptionAvailable: false,
			}, nil
		}
		return model.AgyCandidateNodesResponse{}, errSub
	}

	standbySet := make(map[string]struct{}, len(pol.StandbyPool))
	for _, t := range pol.StandbyPool {
		standbySet[t] = struct{}{}
	}

	tagUsers := make(map[string][]string)
	serverUsers := make(map[string][]string)
	for acc, b := range muxBindings {
		if b.nodeTag != "" {
			tagUsers[b.nodeTag] = append(tagUsers[b.nodeTag], acc)
		}
		if b.nodeServer != "" {
			serverUsers[b.nodeServer] = append(serverUsers[b.nodeServer], acc)
		}
	}

	items := make([]model.AgyCandidateNode, 0, len(subNodes))
	if dedupeByServer {
		byServer := make(map[string]subRawOutbound, len(subNodes))
		noServer := make([]subRawOutbound, 0)
		for _, n := range subNodes {
			if !includeIncompatible && !n.candidate.GoogleCompatible {
				continue
			}
			if n.server == "" {
				noServer = append(noServer, n)
				continue
			}
			existing, exists := byServer[n.server]
			if !exists || preferOutboundCandidate(n, existing, tagUsers) {
				byServer[n.server] = n
			}
		}
		for _, n := range byServer {
			cand := attachNodeUsage(n.candidate, tagUsers, serverUsers)
			_, cand.InStandbyPool = standbySet[cand.Tag]
			items = append(items, cand)
		}
		for _, n := range noServer {
			cand := attachNodeUsage(n.candidate, tagUsers, serverUsers)
			_, cand.InStandbyPool = standbySet[cand.Tag]
			items = append(items, cand)
		}
	} else {
		for _, n := range subNodes {
			if !includeIncompatible && !n.candidate.GoogleCompatible {
				continue
			}
			cand := attachNodeUsage(n.candidate, tagUsers, serverUsers)
			_, cand.InStandbyPool = standbySet[cand.Tag]
			items = append(items, cand)
		}
	}

	countryRank := buildCountryRankMap(defaultPreferredCountries)
	sort.Slice(items, func(i, j int) bool {
		if items[i].GoogleCompatible != items[j].GoogleCompatible {
			return items[i].GoogleCompatible
		}
		ri := countryRankWithFallback(countryRank, items[i].Country)
		rj := countryRankWithFallback(countryRank, items[j].Country)
		if ri != rj {
			return ri < rj
		}
		ci := categoryPriority(items[i].Category)
		cj := categoryPriority(items[j].Category)
		if ci != cj {
			return ci < cj
		}
		ui := len(items[i].InUseBy) > 0
		uj := len(items[j].InUseBy) > 0
		if ui != uj {
			return !ui
		}
		return items[i].Tag < items[j].Tag
	})

	return model.AgyCandidateNodesResponse{
		Items:                 items,
		Total:                 len(items),
		SubscriptionAvailable: true,
	}, nil
}

// BindAccount binds or switches an account to a specific subscription node and local HTTP proxy port.
func (s *Service) BindAccount(ctx context.Context, account string, req model.AgyBindRequest) (model.AgyAccountBinding, error) {
	if !s.Enabled() {
		return model.AgyAccountBinding{}, model.ErrAgyProxyDisabled
	}
	account = normalizeAccountName(account)
	if !isValidAccountName(account) {
		return model.AgyAccountBinding{}, model.ErrAgyInvalidAccount
	}
	nodeTag := strings.TrimSpace(req.NodeTag)
	if nodeTag == "" {
		return model.AgyAccountBinding{}, model.ErrAgyNodeNotFound
	}

	s.mu.Lock()
	subNodes, errSub := s.loadSubscriptionOutboundsLocked()
	if errSub != nil {
		s.mu.Unlock()
		return model.AgyAccountBinding{}, errSub
	}
	var targetNode *subRawOutbound
	for i := range subNodes {
		if subNodes[i].tag == nodeTag {
			targetNode = &subNodes[i]
			break
		}
	}
	if targetNode == nil {
		s.mu.Unlock()
		return model.AgyAccountBinding{}, model.ErrAgyNodeNotFound
	}

	muxDoc, bindings, errMux := s.loadMuxDocumentAndBindingsLocked()
	if errMux != nil {
		s.mu.Unlock()
		return model.AgyAccountBinding{}, errMux
	}

	port, errPort := s.resolveTargetPortLocked(account, req.Port, bindings)
	if errPort != nil {
		s.mu.Unlock()
		return model.AgyAccountBinding{}, errPort
	}

	clonedOut := cloneMap(targetNode.raw)
	clonedOut["tag"] = "agy_out_" + account
	sanitizeSingBoxOutbound(clonedOut)
	proxyURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	upsertMuxAccount(muxDoc, account, port, clonedOut)
	if err := writeJSONAtomic(s.cfg.MuxConfigPath, muxDoc, 0o600); err != nil {
		s.mu.Unlock()
		return model.AgyAccountBinding{}, fmt.Errorf("write mux config: %w", err)
	}

	bindings[account] = muxParsedBinding{
		account:    account,
		port:       port,
		proxyURL:   proxyURL,
		nodeTag:    targetNode.tag,
		nodeServer: targetNode.server,
		nodeType:   targetNode.nodeType,
		exitIP:     "pending",
	}
	if err := s.writeMapFileLocked(bindings); err != nil {
		s.mu.Unlock()
		return model.AgyAccountBinding{}, fmt.Errorf("write proxy map file: %w", err)
	}

	// Clear stale probe status for this account until newly probed.
	stateMap, _ := s.loadProbeStateLocked()
	delete(stateMap, account)
	_ = s.saveProbeStateLocked(stateMap)
	s.mu.Unlock()

	if req.SyncAuthFile == nil || *req.SyncAuthFile {
		_ = s.syncAuthFileProxyURL(ctx, account, proxyURL)
	}

	// Wait briefly for systemd.path reload to stop the previous sing-box listener and open the updated port.
	if s.reloadGraceDelay > 0 {
		timer := time.NewTimer(s.reloadGraceDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	waitDur := s.portWaitTimeout
	if waitDur <= 0 {
		waitDur = 3500 * time.Millisecond
	}
	waitForLocalPort(port, waitDur)

	if req.ProbeAfterBind == nil || *req.ProbeAfterBind {
		if _, errProbe := s.Probe(ctx, account); errProbe != nil {
			// Binding itself succeeded; return overview with LastError captured in state.
		}
	}

	ov, err := s.Overview(ctx)
	if err != nil {
		return model.AgyAccountBinding{}, err
	}
	for _, b := range ov.Bindings {
		if b.Account == account {
			return b, nil
		}
	}
	return model.AgyAccountBinding{Account: account, Bound: true, Port: port, ProxyURL: proxyURL, NodeTag: nodeTag}, nil
}

// UnbindAccount removes an account's dedicated sing-box listener and clears its auth-file proxy_url.
func (s *Service) UnbindAccount(ctx context.Context, account string) error {
	if !s.Enabled() {
		return model.ErrAgyProxyDisabled
	}
	account = normalizeAccountName(account)
	if !isValidAccountName(account) {
		return model.ErrAgyInvalidAccount
	}

	s.mu.Lock()
	muxDoc, bindings, errMux := s.loadMuxDocumentAndBindingsLocked()
	if errMux != nil {
		s.mu.Unlock()
		return errMux
	}

	removeMuxAccount(muxDoc, account)
	if err := writeJSONAtomic(s.cfg.MuxConfigPath, muxDoc, 0o600); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("write mux config: %w", err)
	}
	delete(bindings, account)
	if err := s.writeMapFileLocked(bindings); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("write proxy map file: %w", err)
	}
	stateMap, _ := s.loadProbeStateLocked()
	delete(stateMap, account)
	_ = s.saveProbeStateLocked(stateMap)
	s.mu.Unlock()

	_ = s.syncAuthFileProxyURL(ctx, account, "")
	return nil
}

// Probe tests live egress IP and Google CloudCode endpoint reachability for one or all bound accounts.
func (s *Service) Probe(ctx context.Context, account string) (model.AgyBindingsOverview, error) {
	if !s.Enabled() {
		return model.AgyBindingsOverview{}, model.ErrAgyProxyDisabled
	}
	targetAcc := normalizeAccountName(account)
	if targetAcc != "" && !isValidAccountName(targetAcc) {
		return model.AgyBindingsOverview{}, model.ErrAgyInvalidAccount
	}

	s.mu.Lock()
	bindings, _, errMux := s.loadMuxStateLocked()
	s.mu.Unlock()
	if errMux != nil {
		return model.AgyBindingsOverview{}, errMux
	}

	targets := make([]muxParsedBinding, 0, len(bindings))
	if targetAcc != "" {
		if b, ok := bindings[targetAcc]; ok {
			targets = append(targets, b)
		}
	} else {
		for _, b := range bindings {
			targets = append(targets, b)
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i].account < targets[j].account })
	}

	results := make(map[string]persistedProbeState, len(targets))
	var resMu sync.Mutex
	sem := make(chan struct{}, maxProbeConcurrency)
	var wg sync.WaitGroup

	for _, t := range targets {
		wg.Add(1)
		go func(binding muxParsedBinding) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			res := s.probeSinglePort(ctx, binding.proxyURL, binding.port)
			resMu.Lock()
			results[binding.account] = res
			resMu.Unlock()
		}(t)
	}
	wg.Wait()

	if len(results) > 0 {
		s.mu.Lock()
		stateMap, _ := s.loadProbeStateLocked()
		latestBindings, _, errReload := s.loadMuxStateLocked()
		applyProbeState := func(acc string, res persistedProbeState) {
			prev := stateMap[acc]
			res.LastFallbackAt = prev.LastFallbackAt
			probeOK := normalizeExitIP(res.ExitIP) != "" && res.GoogleReachable != nil && *res.GoogleReachable
			if probeOK {
				res.ConsecutiveFailures = 0
			} else {
				res.ConsecutiveFailures = prev.ConsecutiveFailures + 1
			}
			stateMap[acc] = res
		}
		if errReload == nil {
			mapChanged := false
			for acc, res := range results {
				applyProbeState(acc, res)
				if b, ok := latestBindings[acc]; ok && normalizeExitIP(res.ExitIP) != "" {
					b.exitIP = strings.TrimSpace(res.ExitIP)
					latestBindings[acc] = b
					mapChanged = true
				}
			}
			_ = s.saveProbeStateLocked(stateMap)
			if mapChanged {
				_ = s.writeMapFileLocked(latestBindings)
			}
		} else {
			for acc, res := range results {
				applyProbeState(acc, res)
			}
			_ = s.saveProbeStateLocked(stateMap)
		}
		s.mu.Unlock()
	}

	return s.Overview(ctx)
}

// AutoAssign assigns distinct Google-compatible exit-IP nodes to unbound or colliding accounts.
func (s *Service) AutoAssign(ctx context.Context, req model.AgyAutoAssignRequest) (model.AgyAutoAssignResult, error) {
	if !s.Enabled() {
		return model.AgyAutoAssignResult{}, model.ErrAgyProxyDisabled
	}

	overview, err := s.Overview(ctx)
	if err != nil {
		return model.AgyAutoAssignResult{}, err
	}

	targetsMap := make(map[string]struct{})
	for _, b := range overview.Bindings {
		if !b.Bound && (!b.Disabled || req.IncludeDisabled) {
			targetsMap[b.Account] = struct{}{}
		}
	}

	if req.RebalanceCollisions {
		byIP := make(map[string][]model.AgyAccountBinding)
		for _, b := range overview.Bindings {
			if !b.Bound {
				continue
			}
			ip := normalizeExitIP(b.ExitIP)
			if ip == "" {
				continue
			}
			byIP[ip] = append(byIP[ip], b)
		}
		for _, group := range byIP {
			if len(group) <= 1 {
				continue
			}
			sort.Slice(group, func(i, j int) bool {
				iLocked := group[i].Rule != nil && group[i].Rule.Locked
				jLocked := group[j].Rule != nil && group[j].Rule.Locked
				if iLocked != jLocked {
					return iLocked
				}
				if group[i].Disabled != group[j].Disabled {
					return !group[i].Disabled
				}
				return group[i].Account < group[j].Account
			})
			for _, b := range group[1:] {
				if b.Rule != nil && b.Rule.Locked {
					continue
				}
				if !b.Disabled || req.IncludeDisabled {
					targetsMap[b.Account] = struct{}{}
				}
			}
		}
	}

	targets := make([]string, 0, len(targetsMap))
	for acc := range targetsMap {
		targets = append(targets, acc)
	}
	sort.Strings(targets)

	usedExitIPs := make(map[string]struct{})
	usedServers := make(map[string]struct{})
	for _, b := range overview.Bindings {
		if _, isTarget := targetsMap[b.Account]; isTarget || !b.Bound {
			continue
		}
		if ip := normalizeExitIP(b.ExitIP); ip != "" {
			usedExitIPs[ip] = struct{}{}
		}
		if b.NodeServer != "" {
			usedServers[b.NodeServer] = struct{}{}
		}
	}

	candidatesResp, err := s.ListCandidateNodes(ctx, false, !req.UseStandbyPoolFirst)
	if err != nil {
		return model.AgyAutoAssignResult{}, err
	}
	pol := overview.Policy
	candidates := candidatesResp.Items

	// Pre-sort by standby preference, country, category, protocol
	reqCountries := normalizeStringSlice(req.PreferredCountries, true)
	reqTypes := normalizeStringSlice(req.AllowedNodeTypes, false)
	reqCategories := normalizeStringSlice(req.AllowedCategories, false)
	reqExcluded := mergeStringSlicesUnique(pol.ExcludedDomains, req.ExcludedDomains)

	standbyOrder := make(map[string]int, len(pol.StandbyPool))
	for idx, tag := range pol.StandbyPool {
		standbyOrder[tag] = idx
	}
	rankCountries := reqCountries
	if len(rankCountries) == 0 {
		rankCountries = pol.DefaultCountries
	}
	rank := buildCountryRankMap(rankCountries)
	sort.SliceStable(candidates, func(i, j int) bool {
		if req.UseStandbyPoolFirst {
			si, okI := standbyOrder[candidates[i].Tag]
			sj, okJ := standbyOrder[candidates[j].Tag]
			if okI != okJ {
				return okI
			}
			if okI && okJ && si != sj {
				return si < sj
			}
		}
		ri := countryRankWithFallback(rank, candidates[i].Country)
		rj := countryRankWithFallback(rank, candidates[j].Country)
		if ri != rj {
			return ri < rj
		}
		ci := categoryPriority(candidates[i].Category)
		cj := categoryPriority(candidates[j].Category)
		if ci != cj {
			return ci < cj
		}
		return candidates[i].Tag < candidates[j].Tag
	})

	assigned := make([]model.AgyAccountBinding, 0, len(targets))
	skipped := make([]string, 0)
	assignErrors := make([]string, 0)
	triedTags := make(map[string]struct{})

	for _, acc := range targets {
		rule := pol.AccountRules[acc]
		if rule.Locked {
			skipped = append(skipped, acc)
			continue
		}
		effCountries := reqCountries
		if len(effCountries) == 0 {
			effCountries = rule.PreferredCountries
		}
		effTypes := reqTypes
		if len(effTypes) == 0 {
			effTypes = rule.AllowedNodeTypes
		}
		effCategories := reqCategories
		if len(effCategories) == 0 {
			effCategories = rule.AllowedCategories
		}
		effExcluded := mergeStringSlicesUnique(reqExcluded, rule.ExcludedDomains)

		var matched *model.AgyAccountBinding
		var lastAccErr string
		attempts := 0

		for _, cand := range candidates {
			if attempts >= maxAutoAssignAttempts {
				break
			}
			if _, seen := triedTags[cand.Tag]; seen {
				continue
			}
			if cand.Server != "" {
				if _, usedSrv := usedServers[cand.Server]; usedSrv {
					continue
				}
			}
			if len(cand.InUseBy) > 0 {
				continue
			}
			if len(effCountries) > 0 && !containsFold(effCountries, cand.Country) {
				continue
			}
			if len(effTypes) > 0 && !containsFold(effTypes, cand.Type) {
				continue
			}
			if len(effCategories) > 0 && !containsFold(effCategories, cand.Category) {
				continue
			}
			if domainExcluded(cand, effExcluded) {
				continue
			}

			triedTags[cand.Tag] = struct{}{}
			attempts++
			probeTrue := true
			syncTrue := true
			bound, bindErr := s.BindAccount(ctx, acc, model.AgyBindRequest{
				NodeTag:        cand.Tag,
				ProbeAfterBind: &probeTrue,
				SyncAuthFile:   &syncTrue,
			})
			if bindErr != nil {
				lastAccErr = fmt.Sprintf("%s (%s): %v", acc, cand.Tag, bindErr)
				continue
			}

			ip := normalizeExitIP(bound.ExitIP)
			googleOK := bound.GoogleReachable != nil && *bound.GoogleReachable
			if ip == "" || !googleOK {
				lastAccErr = fmt.Sprintf("%s (%s): exit probe failed (%s)", acc, cand.Tag, bound.LastError)
				continue
			}
			if _, dupIP := usedExitIPs[ip]; dupIP {
				lastAccErr = fmt.Sprintf("%s (%s): exit IP %s collides with existing account", acc, cand.Tag, ip)
				continue
			}

			usedExitIPs[ip] = struct{}{}
			if cand.Server != "" {
				usedServers[cand.Server] = struct{}{}
			}
			bCopy := bound
			matched = &bCopy
			break
		}

		if matched != nil {
			assigned = append(assigned, *matched)
		} else {
			skipped = append(skipped, acc)
			if lastAccErr != "" {
				assignErrors = append(assignErrors, lastAccErr)
			} else {
				assignErrors = append(assignErrors, fmt.Sprintf("%s: no unused Google-compatible node available", acc))
			}
		}
	}

	latestOverview, err := s.Overview(ctx)
	if err != nil {
		return model.AgyAutoAssignResult{}, err
	}

	return model.AgyAutoAssignResult{
		Assigned: assigned,
		Skipped:  skipped,
		Errors:   assignErrors,
		Overview: latestOverview,
	}, nil
}

func (s *Service) probeSinglePort(ctx context.Context, proxyURL string, port int) persistedProbeState {
	if proxyURL == "" && port > 0 {
		proxyURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	parsedProxy, err := url.Parse(proxyURL)
	if err != nil {
		return persistedProbeState{
			LastCheckedAt: time.Now().UTC().Format(time.RFC3339),
			LastError:     "invalid proxy URL",
		}
	}

	transport := &http.Transport{
		Proxy: http.ProxyURL(parsedProxy),
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   8 * time.Second,
	}

	out := persistedProbeState{
		LastCheckedAt: time.Now().UTC().Format(time.RFC3339),
	}
	var errs []string

	// 1. Check egress IP
	ipReq, err := http.NewRequestWithContext(ctx, http.MethodGet, s.ipCheckURL, nil)
	if err != nil {
		errs = append(errs, "ip_request_error")
	} else {
		ipResp, errDo := client.Do(ipReq)
		if errDo != nil {
			errs = append(errs, "ip_probe_failed")
		} else {
			bodyBytes, _ := io.ReadAll(io.LimitReader(ipResp.Body, 256))
			_ = ipResp.Body.Close()
			if ipResp.StatusCode >= 200 && ipResp.StatusCode < 300 {
				ipStr := strings.TrimSpace(string(bodyBytes))
				if parsed := net.ParseIP(ipStr); parsed != nil {
					out.ExitIP = parsed.String()
				} else {
					errs = append(errs, "invalid_exit_ip")
				}
			} else {
				errs = append(errs, fmt.Sprintf("ip_http_%d", ipResp.StatusCode))
			}
		}
	}

	// 2. Check Google CloudCode reachability
	start := time.Now()
	googleReq, err := http.NewRequestWithContext(ctx, http.MethodGet, s.googleCheckURL, nil)
	if err != nil {
		reachable := false
		out.GoogleReachable = &reachable
		errs = append(errs, "google_request_error")
	} else {
		gResp, errDo := client.Do(googleReq)
		latency := int(time.Since(start).Milliseconds())
		if errDo != nil {
			reachable := false
			out.GoogleReachable = &reachable
			errs = append(errs, "google_unreachable")
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(gResp.Body, 512))
			_ = gResp.Body.Close()
			reachable := gResp.StatusCode < 500 && gResp.StatusCode != http.StatusForbidden
			out.GoogleReachable = &reachable
			out.GoogleLatencyMS = &latency
			if !reachable {
				errs = append(errs, fmt.Sprintf("google_http_%d", gResp.StatusCode))
			}
		}
	}

	if len(errs) > 0 {
		out.LastError = strings.Join(errs, "; ")
	}
	return out
}

func (s *Service) fetchCPAState(ctx context.Context) (map[string]cpaAgyCredential, model.AgyHardeningAudit) {
	creds := make(map[string]cpaAgyCredential)
	hardening := model.AgyHardeningAudit{Checks: []model.AgyHardeningCheck{}}

	if s.managerConfig == nil {
		return creds, hardening
	}
	setup, ok, err := s.managerConfig.ResolveSetup(ctx)
	if err != nil || !ok {
		return creds, hardening
	}

	if files, errFetch := s.authClient.Fetch(ctx, setup.CPAUpstreamURL, setup.ManagementKey); errFetch == nil {
		for _, f := range files {
			provider := strings.ToLower(strings.TrimSpace(f.Provider))
			if provider == "" {
				provider = strings.ToLower(rawString(f.Raw, "type"))
			}
			isAgy := provider == "agy" || (strings.HasPrefix(f.Name, "agy-") && strings.HasSuffix(f.Name, ".json"))
			if !isAgy {
				continue
			}
			acc := extractAccountFromAuthFile(f.Name)
			if acc == "" {
				continue
			}
			creds[acc] = cpaAgyCredential{
				account:       acc,
				authFileName:  f.Name,
				email:         rawString(f.Raw, "email"),
				disabled:      f.Disabled,
				authStatus:    rawString(f.Raw, "status"),
				statusMessage: rawString(f.Raw, "status_message"),
				authProxyURL:  rawString(f.Raw, "proxy_url"),
			}
		}
	}

	if rawYAML, errYAML := s.fetchCPAConfigYAML(ctx, setup.CPAUpstreamURL, setup.ManagementKey); errYAML == nil {
		hardening = ParseHardeningAuditFromYAML(rawYAML)
	}
	return creds, hardening
}

func (s *Service) fetchCPAConfigYAML(ctx context.Context, baseURL string, managementKey string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	endpoint := cpa.NormalizeBaseURL(baseURL) + "/v0/management/config.yaml"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+managementKey)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("config.yaml HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *Service) syncAuthFileProxyURL(ctx context.Context, account string, proxyURL string) error {
	if s.managerConfig == nil {
		return nil
	}
	setup, ok, err := s.managerConfig.ResolveSetup(ctx)
	if err != nil || !ok {
		return err
	}

	authFileName := fmt.Sprintf("agy-%s.json", account)
	var val any = proxyURL
	if strings.TrimSpace(proxyURL) == "" {
		val = nil
	}
	payload := map[string]any{
		"name":      authFileName,
		"proxy_url": val,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	endpoint := cpa.NormalizeBaseURL(setup.CPAUpstreamURL) + "/v0/management/auth-files/fields"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPatch, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+setup.ManagementKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("PATCH auth-files/fields HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Service) loadMuxStateLocked() (map[string]muxParsedBinding, map[string]any, error) {
	muxDoc, bindings, err := s.loadMuxDocumentAndBindingsLocked()
	return bindings, muxDoc, err
}

func (s *Service) loadMuxDocumentAndBindingsLocked() (map[string]any, map[string]muxParsedBinding, error) {
	bindings := make(map[string]muxParsedBinding)
	muxDoc := map[string]any{
		"log":       map[string]any{"level": "warn", "timestamp": true},
		"inbounds":  []any{},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
		"route":     map[string]any{"rules": []any{}, "final": "direct"},
	}

	if raw, err := os.ReadFile(s.cfg.MuxConfigPath); err == nil {
		var parsed map[string]any
		if len(bytes.TrimSpace(raw)) > 0 {
			if errUnmarshal := json.Unmarshal(raw, &parsed); errUnmarshal != nil {
				return nil, nil, fmt.Errorf("parse mux config: %w", errUnmarshal)
			}
			muxDoc = parsed
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, fmt.Errorf("read mux config: %w", err)
	}

	if inbounds, ok := muxDoc["inbounds"].([]any); ok {
		for _, rawIn := range inbounds {
			inMap, okMap := rawIn.(map[string]any)
			if !okMap {
				continue
			}
			tag, _ := inMap["tag"].(string)
			if !strings.HasPrefix(tag, "agy_in_") {
				continue
			}
			acc := strings.TrimPrefix(tag, "agy_in_")
			port := asInt(inMap["listen_port"])
			b := bindings[acc]
			b.account = acc
			b.port = port
			if port > 0 {
				b.proxyURL = fmt.Sprintf("http://127.0.0.1:%d", port)
			}
			bindings[acc] = b
		}
	}

	if outbounds, ok := muxDoc["outbounds"].([]any); ok {
		for _, rawOut := range outbounds {
			outMap, okMap := rawOut.(map[string]any)
			if !okMap {
				continue
			}
			tag, _ := outMap["tag"].(string)
			if !strings.HasPrefix(tag, "agy_out_") {
				continue
			}
			acc := strings.TrimPrefix(tag, "agy_out_")
			b := bindings[acc]
			b.account = acc
			b.nodeServer, _ = outMap["server"].(string)
			b.nodeType, _ = outMap["type"].(string)
			cat, tr, dg := classifyNodeMeta("", b.nodeServer, outMap)
			b.nodeCategory = cat
			b.nodeTransport = tr
			b.domainGroup = dg
			bindings[acc] = b
		}
	}

	for acc, meta := range s.loadMapFileLocked() {
		b, exists := bindings[acc]
		if !exists {
			continue
		}
		if b.proxyURL == "" {
			b.proxyURL = meta.proxyURL
		}
		if b.port == 0 && meta.port > 0 {
			b.port = meta.port
		}
		b.exitIP = meta.exitIP
		b.nodeTag = meta.nodeTag
		if b.nodeTag != "" {
			cat, tr, dg := classifyNodeMeta(b.nodeTag, b.nodeServer, nil)
			if cat != "" {
				b.nodeCategory = cat
			}
			if b.nodeTransport == "" {
				b.nodeTransport = tr
			}
			if b.domainGroup == "" {
				b.domainGroup = dg
			}
		}
		bindings[acc] = b
	}

	return muxDoc, bindings, nil
}

func (s *Service) loadMapFileLocked() map[string]muxParsedBinding {
	out := make(map[string]muxParsedBinding)
	path := strings.TrimSpace(s.cfg.MapFilePath)
	if path == "" {
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		acc := fields[0]
		proxyURL := fields[1]
		var port int
		if u, errParse := url.Parse(proxyURL); errParse == nil {
			if p, errPort := strconv.Atoi(u.Port()); errPort == nil {
				port = p
			}
		}
		exitIP := ""
		if len(fields) >= 3 && fields[2] != "pending" {
			exitIP = fields[2]
		}
		nodeTag := ""
		if len(fields) >= 4 {
			// Preserve exact node_tag including spaces after exit_ip.
			idxProxy := strings.Index(trimmed, proxyURL)
			rest := strings.TrimSpace(trimmed[idxProxy+len(proxyURL):])
			if idxExit := strings.Index(rest, fields[2]); idxExit >= 0 {
				nodeTag = strings.TrimSpace(rest[idxExit+len(fields[2]):])
			}
		}
		out[acc] = muxParsedBinding{
			account:  acc,
			port:     port,
			proxyURL: proxyURL,
			exitIP:   exitIP,
			nodeTag:  nodeTag,
		}
	}
	return out
}

func (s *Service) writeMapFileLocked(bindings map[string]muxParsedBinding) error {
	path := strings.TrimSpace(s.cfg.MapFilePath)
	if path == "" {
		return nil
	}
	accounts := make([]string, 0, len(bindings))
	for acc := range bindings {
		accounts = append(accounts, acc)
	}
	sort.Slice(accounts, func(i, j int) bool {
		pi := bindings[accounts[i]].port
		pj := bindings[accounts[j]].port
		if pi != pj {
			return pi < pj
		}
		return accounts[i] < accounts[j]
	})

	var buf strings.Builder
	buf.WriteString("# Format: <account_local> <proxy_url> <exit_ip> <node_tag>\n")
	for _, acc := range accounts {
		b := bindings[acc]
		exitIP := strings.TrimSpace(b.exitIP)
		if exitIP == "" {
			exitIP = "pending"
		}
		nodeTag := strings.TrimSpace(b.nodeTag)
		if nodeTag == "" {
			nodeTag = b.nodeServer
		}
		fmt.Fprintf(&buf, "%s %s %s %s\n", acc, b.proxyURL, exitIP, nodeTag)
	}
	return writeFileAtomic(path, []byte(buf.String()), 0o644)
}

func (s *Service) loadSubscriptionOutboundsLocked() ([]subRawOutbound, error) {
	subPath := strings.TrimSpace(s.cfg.SubscriptionPath)
	if subPath == "" {
		return nil, os.ErrNotExist
	}
	raw, err := os.ReadFile(subPath)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse subscription JSON: %w", err)
	}

	out := make([]subRawOutbound, 0, len(doc.Outbounds))
	for _, ob := range doc.Outbounds {
		nodeType := strings.ToLower(strings.TrimSpace(asString(ob["type"])))
		if _, allowed := allowedNodeTypes[nodeType]; !allowed {
			continue
		}
		tag := strings.TrimSpace(asString(ob["tag"]))
		if tag == "" {
			continue
		}
		server := strings.TrimSpace(asString(ob["server"]))
		serverPort := asInt(ob["server_port"])
		display, country, region := sanitizeNodeMeta(tag)
		_, incompatible := incompatibleCountries[country]
		category, transport, domainGroup := classifyNodeMeta(tag, server, ob)

		out = append(out, subRawOutbound{
			raw:        ob,
			tag:        tag,
			nodeType:   nodeType,
			server:     server,
			serverPort: serverPort,
			candidate: model.AgyCandidateNode{
				Tag:              tag,
				DisplayName:      display,
				Type:             nodeType,
				Category:         category,
				Transport:        transport,
				DomainGroup:      domainGroup,
				Server:           server,
				ServerPort:       serverPort,
				Country:          country,
				Region:           region,
				GoogleCompatible: !incompatible,
			},
		})
	}
	return out, nil
}

func (s *Service) loadProbeStateLocked() (map[string]persistedProbeState, error) {
	out := make(map[string]persistedProbeState)
	path := strings.TrimSpace(s.cfg.StateFilePath)
	if path == "" {
		return out, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return make(map[string]persistedProbeState), err
	}
	return out, nil
}

func (s *Service) saveProbeStateLocked(state map[string]persistedProbeState) error {
	path := strings.TrimSpace(s.cfg.StateFilePath)
	if path == "" {
		return nil
	}
	return writeJSONAtomic(path, state, 0o600)
}

func (s *Service) resolveTargetPortLocked(account string, requested int, bindings map[string]muxParsedBinding) (int, error) {
	portStart := s.cfg.PortStart
	portEnd := s.cfg.PortEnd
	if portStart <= 0 {
		portStart = 2401
	}
	if portEnd < portStart {
		portEnd = 2499
	}

	usedByOther := make(map[int]string, len(bindings))
	for acc, b := range bindings {
		if acc != account && b.port > 0 {
			usedByOther[b.port] = acc
		}
	}

	if requested > 0 {
		if requested < portStart || requested > portEnd {
			return 0, model.ErrAgyPortConflict
		}
		if _, busy := usedByOther[requested]; busy {
			return 0, model.ErrAgyPortConflict
		}
		return requested, nil
	}

	if existing, ok := bindings[account]; ok && existing.port >= portStart && existing.port <= portEnd {
		if _, busy := usedByOther[existing.port]; !busy {
			return existing.port, nil
		}
	}

	for p := portStart; p <= portEnd; p++ {
		if _, busy := usedByOther[p]; !busy {
			return p, nil
		}
	}
	return 0, model.ErrAgyNoAvailablePort
}

func upsertMuxAccount(muxDoc map[string]any, account string, port int, outbound map[string]any) {
	inTag := "agy_in_" + account
	outTag := "agy_out_" + account

	// Update inbounds
	inbounds := sliceFromAny(muxDoc["inbounds"])
	nextInbounds := make([]any, 0, len(inbounds)+1)
	for _, item := range inbounds {
		if m, ok := item.(map[string]any); ok && asString(m["tag"]) == inTag {
			continue
		}
		nextInbounds = append(nextInbounds, item)
	}
	nextInbounds = append(nextInbounds, map[string]any{
		"type":        "http",
		"tag":         inTag,
		"listen":      "127.0.0.1",
		"listen_port": port,
	})
	sort.Slice(nextInbounds, func(i, j int) bool {
		mi, _ := nextInbounds[i].(map[string]any)
		mj, _ := nextInbounds[j].(map[string]any)
		return asInt(mi["listen_port"]) < asInt(mj["listen_port"])
	})
	muxDoc["inbounds"] = nextInbounds

	// Update outbounds (keeping final direct outbound at end)
	outbounds := sliceFromAny(muxDoc["outbounds"])
	nextOutbounds := make([]any, 0, len(outbounds)+1)
	var directOutbound map[string]any
	for _, item := range outbounds {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tag := asString(m["tag"])
		if tag == outTag {
			continue
		}
		if tag == "direct" && strings.EqualFold(asString(m["type"]), "direct") {
			directOutbound = m
			continue
		}
		nextOutbounds = append(nextOutbounds, item)
	}
	nextOutbounds = append(nextOutbounds, outbound)
	sort.Slice(nextOutbounds, func(i, j int) bool {
		mi, _ := nextOutbounds[i].(map[string]any)
		mj, _ := nextOutbounds[j].(map[string]any)
		return asString(mi["tag"]) < asString(mj["tag"])
	})
	if directOutbound == nil {
		directOutbound = map[string]any{"type": "direct", "tag": "direct"}
	}
	nextOutbounds = append(nextOutbounds, directOutbound)
	muxDoc["outbounds"] = nextOutbounds

	// Update route rules
	routeMap, _ := muxDoc["route"].(map[string]any)
	if routeMap == nil {
		routeMap = map[string]any{}
	}
	rules := sliceFromAny(routeMap["rules"])
	nextRules := make([]any, 0, len(rules)+1)
	for _, item := range rules {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if asString(m["outbound"]) == outTag {
			continue
		}
		nextRules = append(nextRules, item)
	}
	nextRules = append(nextRules, map[string]any{
		"inbound":  []string{inTag},
		"outbound": outTag,
	})
	sort.Slice(nextRules, func(i, j int) bool {
		mi, _ := nextRules[i].(map[string]any)
		mj, _ := nextRules[j].(map[string]any)
		return asString(mi["outbound"]) < asString(mj["outbound"])
	})
	routeMap["rules"] = nextRules
	if strings.TrimSpace(asString(routeMap["final"])) == "" {
		routeMap["final"] = "direct"
	}
	muxDoc["route"] = routeMap
	if muxDoc["log"] == nil {
		muxDoc["log"] = map[string]any{"level": "warn", "timestamp": true}
	}
}

func removeMuxAccount(muxDoc map[string]any, account string) {
	inTag := "agy_in_" + account
	outTag := "agy_out_" + account

	inbounds := sliceFromAny(muxDoc["inbounds"])
	nextInbounds := make([]any, 0, len(inbounds))
	for _, item := range inbounds {
		if m, ok := item.(map[string]any); ok && asString(m["tag"]) == inTag {
			continue
		}
		nextInbounds = append(nextInbounds, item)
	}
	muxDoc["inbounds"] = nextInbounds

	outbounds := sliceFromAny(muxDoc["outbounds"])
	nextOutbounds := make([]any, 0, len(outbounds))
	for _, item := range outbounds {
		if m, ok := item.(map[string]any); ok && asString(m["tag"]) == outTag {
			continue
		}
		nextOutbounds = append(nextOutbounds, item)
	}
	muxDoc["outbounds"] = nextOutbounds

	if routeMap, ok := muxDoc["route"].(map[string]any); ok && routeMap != nil {
		rules := sliceFromAny(routeMap["rules"])
		nextRules := make([]any, 0, len(rules))
		for _, item := range rules {
			if m, okMap := item.(map[string]any); okMap && asString(m["outbound"]) == outTag {
				continue
			}
			nextRules = append(nextRules, item)
		}
		routeMap["rules"] = nextRules
		muxDoc["route"] = routeMap
	}
}

func sanitizeNodeMeta(tag string) (displayName, country, region string) {
	displayName, country, region = proxycontrol.SanitizeProxyNodeName(tag)
	if country != "UN" {
		return displayName, country, region
	}
	upper := strings.ToUpper(strings.TrimSpace(tag))
	prefixes := []string{"CA", "AU", "IN", "NL", "FR", "CN", "MO", "SG", "JP", "US", "GB", "DE", "TW", "KR", "HK"}
	for _, code := range prefixes {
		if strings.HasPrefix(upper, code+"-") || strings.HasPrefix(upper, code+"_") || strings.Contains(upper, " "+code+" ") {
			return displayName, code, code
		}
	}
	return displayName, country, region
}

func preferOutboundCandidate(next subRawOutbound, existing subRawOutbound, tagUsers map[string][]string) bool {
	nextUsed := len(tagUsers[next.tag]) > 0
	existingUsed := len(tagUsers[existing.tag]) > 0
	if nextUsed != existingUsed {
		return nextUsed
	}
	if (next.nodeType == "vless") != (existing.nodeType == "vless") {
		return next.nodeType == "vless"
	}
	return next.tag < existing.tag
}

func attachNodeUsage(cand model.AgyCandidateNode, tagUsers, serverUsers map[string][]string) model.AgyCandidateNode {
	seen := make(map[string]struct{})
	var users []string
	for _, acc := range tagUsers[cand.Tag] {
		if _, ok := seen[acc]; !ok {
			seen[acc] = struct{}{}
			users = append(users, acc)
		}
	}
	if cand.Server != "" {
		for _, acc := range serverUsers[cand.Server] {
			if _, ok := seen[acc]; !ok {
				seen[acc] = struct{}{}
				users = append(users, acc)
			}
		}
	}
	sort.Strings(users)
	cand.InUseBy = users
	return cand
}

func deriveBindingHealth(b model.AgyAccountBinding) string {
	if !b.Bound {
		return "unbound"
	}
	if !b.PortListening {
		return "failed"
	}
	if b.GoogleReachable != nil && !*b.GoogleReachable {
		return "failed"
	}
	if b.IPCollision {
		return "degraded"
	}
	if b.GoogleReachable != nil && *b.GoogleReachable && normalizeExitIP(b.ExitIP) != "" {
		return "healthy"
	}
	return "unknown"
}

func writeJSONAtomic(path string, v any, perm os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, perm)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agy-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func isLocalPortOpen(port int, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func waitForLocalPort(port int, maxWait time.Duration) bool {
	deadline := time.Now().Add(maxWait)
	for {
		if isLocalPortOpen(port, 150*time.Millisecond) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func extractAccountFromAuthFile(fileName string) string {
	base := filepath.Base(strings.TrimSpace(fileName))
	if !strings.HasPrefix(base, "agy-") || !strings.HasSuffix(base, ".json") {
		return ""
	}
	acc := strings.TrimSuffix(strings.TrimPrefix(base, "agy-"), ".json")
	if !isValidAccountName(acc) {
		return ""
	}
	return acc
}

func normalizeAccountName(account string) string {
	trimmed := strings.TrimSpace(account)
	trimmed = strings.TrimPrefix(trimmed, "agy-")
	trimmed = strings.TrimSuffix(trimmed, ".json")
	return trimmed
}

func isValidAccountName(account string) bool {
	return account != "" && accountNamePattern.MatchString(account)
}

func normalizeExitIP(ip string) string {
	trimmed := strings.TrimSpace(ip)
	if trimmed == "" || strings.EqualFold(trimmed, "pending") {
		return ""
	}
	return trimmed
}

func buildCountryRankMap(order []string) map[string]int {
	ranks := make(map[string]int, len(order))
	for idx, c := range order {
		code := strings.ToUpper(strings.TrimSpace(c))
		if code != "" {
			if _, exists := ranks[code]; !exists {
				ranks[code] = idx
			}
		}
	}
	return ranks
}

func countryRankWithFallback(ranks map[string]int, country string) int {
	if r, ok := ranks[strings.ToUpper(strings.TrimSpace(country))]; ok {
		return r
	}
	return len(ranks) + 100
}

func sanitizeSingBoxOutbound(outbound map[string]any) {
	if outbound == nil {
		return
	}
	delete(outbound, "tls_fragment")
	delete(outbound, "tls_record_fragment")
	delete(outbound, "domain_resolver")
	if tlsCfg, ok := outbound["tls"].(map[string]any); ok {
		delete(tlsCfg, "tls_tricks")
	}
}

func cloneMap(src map[string]any) map[string]any {
	raw, _ := json.Marshal(src)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = make(map[string]any)
	}
	return out
}

func sliceFromAny(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return []any{}
}

func rawString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return strings.TrimSpace(asString(m[key]))
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asInt(v any) int {
	switch typed := v.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		n, _ := typed.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(typed))
		return n
	default:
		return 0
	}
}
