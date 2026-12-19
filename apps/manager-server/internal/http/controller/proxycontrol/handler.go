package proxycontrol

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/app"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/http/middleware"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/http/response"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
	proxycontrolsvc "github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/proxycontrol"
)

// AgyService defines operations for managing per-account agy exit-IP isolation.
type AgyService interface {
	Overview(ctx context.Context) (model.AgyBindingsOverview, error)
	ListCandidateNodes(ctx context.Context, includeIncompatible bool, dedupeByServer bool) (model.AgyCandidateNodesResponse, error)
	BindAccount(ctx context.Context, account string, req model.AgyBindRequest) (model.AgyAccountBinding, error)
	UnbindAccount(ctx context.Context, account string) error
	Probe(ctx context.Context, account string) (model.AgyBindingsOverview, error)
	AutoAssign(ctx context.Context, req model.AgyAutoAssignRequest) (model.AgyAutoAssignResult, error)
	GetPolicy(ctx context.Context) (model.AgyProxyPolicy, error)
	UpdatePolicy(ctx context.Context, req model.AgyProxyPolicy) (model.AgyProxyPolicy, error)
	UpdateAccountRule(ctx context.Context, account string, rule model.AgyAccountProxyRule) (model.AgyProxyPolicy, error)
	EvaluateFallback(ctx context.Context, req model.AgyFallbackRequest) (model.AgyFallbackResult, error)
	DirectStatus(ctx context.Context, cpaUpstreamURL string) (model.AgyDirectStatusResponse, error)
	DirectCACert(ctx context.Context) ([]byte, error)
	DirectClientBundle(ctx context.Context, cpaUpstreamURL string) (model.AgyDirectClientBundle, error)
	DirectReloadSlots(ctx context.Context, cpaUpstreamURL string) (model.AgyDirectControlResponse, error)
	DirectResetCooldown(ctx context.Context, cpaUpstreamURL, slot string) (model.AgyDirectControlResponse, error)
	DirectBootstrapScript(ctx context.Context, cpaUpstreamURL string) ([]byte, error)
	DirectLauncherScript(ctx context.Context, cpaUpstreamURL string) ([]byte, error)
	DirectIssueLaunchTicket(ctx context.Context, cpaUpstreamURL, slot, clientName string) (model.AgyDirectLaunchTicketResponse, error)
}

type Handler struct {
	App        *app.Context
	Service    proxycontrolsvc.ProxyControl
	AgyService AgyService
}

func (h *Handler) getService() proxycontrolsvc.ProxyControl {
	if h.Service != nil {
		return h.Service
	}
	if h.App != nil && h.App.ProxyControlService != nil {
		return h.App.ProxyControlService
	}
	return proxycontrolsvc.NewUnavailableProxyControl()
}

func (h *Handler) getAgyService() AgyService {
	if h.AgyService != nil {
		return h.AgyService
	}
	if h.App != nil && h.App.AgyProxyService != nil {
		return h.App.AgyProxyService
	}
	return nil
}

func (h *Handler) Handle(w http.ResponseWriter, r *http.Request) {
	if !middleware.AuthorizePanel(w, r, h.App.AdminAuthService) {
		return
	}

	path := strings.TrimRight(r.URL.Path, "/")
	subPath := path
	if strings.HasPrefix(subPath, "/v0/management/proxy") {
		subPath = strings.TrimPrefix(subPath, "/v0/management/proxy")
	} else if strings.HasPrefix(subPath, "/api/proxy") {
		subPath = strings.TrimPrefix(subPath, "/api/proxy")
	}
	subPath = strings.TrimRight(subPath, "/")

	svc := h.getService()
	ctx := r.Context()

	if subPath == "/agy-bindings" || strings.HasPrefix(subPath, "/agy-bindings/") {
		h.handleAgyBindings(w, r, subPath)
		return
	}
	if subPath == "/agy-direct" || strings.HasPrefix(subPath, "/agy-direct/") {
		h.handleAgyDirect(w, r, subPath)
		return
	}

	switch {
	case (subPath == "" || subPath == "/status") && r.Method == http.MethodGet:
		status, err := svc.Status(ctx)
		if err != nil {
			response.Error(w, http.StatusInternalServerError, err)
			return
		}
		response.JSON(w, http.StatusOK, status)

	case subPath == "/nodes" && r.Method == http.MethodGet:
		filter := parseNodeFilter(r)
		list, err := svc.Nodes(ctx, filter)
		if err != nil {
			response.Error(w, http.StatusInternalServerError, err)
			return
		}
		response.JSON(w, http.StatusOK, list)

	case subPath == "/policy" && r.Method == http.MethodGet:
		pol, err := svc.Policy(ctx)
		if err != nil {
			response.Error(w, http.StatusInternalServerError, err)
			return
		}
		response.JSON(w, http.StatusOK, pol)

	case subPath == "/policy" && r.Method == http.MethodPut:
		var pol model.ProxyPolicy
		if err := json.NewDecoder(r.Body).Decode(&pol); err != nil {
			response.Error(w, http.StatusBadRequest, err)
			return
		}
		if err := svc.UpdatePolicy(ctx, pol); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, model.ErrControllerUnavailable) || errors.Is(err, model.ErrReadOnlyMode) {
				status = http.StatusServiceUnavailable
			}
			response.Error(w, status, err)
			return
		}
		updated, _ := svc.Policy(ctx)
		response.JSON(w, http.StatusOK, updated)

	case subPath == "/health-check" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		var req model.HealthCheckRequest
		req.DryRun = true
		if r.Method == http.MethodPost && r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		res, err := svc.HealthCheck(ctx, req)
		if err != nil {
			response.Error(w, http.StatusBadRequest, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/select/dry-run" && r.Method == http.MethodPost:
		var req model.SelectRequest
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		req.DryRun = true
		res, err := svc.DryRunSelect(ctx, req)
		if err != nil {
			response.Error(w, http.StatusBadRequest, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/select" && r.Method == http.MethodPost:
		var req model.SelectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			response.Error(w, http.StatusBadRequest, err)
			return
		}
		if !req.Confirm {
			response.Error(w, http.StatusBadRequest, model.ErrConfirmationRequired)
			return
		}
		res, err := svc.Select(ctx, req)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, model.ErrReadOnlyMode) {
				status = http.StatusForbidden
			}
			response.Error(w, status, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/rollback" && r.Method == http.MethodPost:
		var req model.RollbackRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			response.Error(w, http.StatusBadRequest, err)
			return
		}
		if !req.Confirm {
			response.Error(w, http.StatusBadRequest, model.ErrConfirmationRequired)
			return
		}
		if err := svc.Rollback(ctx, req.RollbackID); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, model.ErrReadOnlyMode) {
				status = http.StatusForbidden
			}
			response.Error(w, status, err)
			return
		}
		response.JSON(w, http.StatusOK, map[string]any{"ok": true, "rolled_back": true})

	case subPath == "/history" && r.Method == http.MethodGet:
		filter := parseHistoryFilter(r)
		page, err := svc.History(ctx, filter)
		if err != nil {
			response.Error(w, http.StatusInternalServerError, err)
			return
		}
		response.JSON(w, http.StatusOK, page)

	default:
		response.MethodNotAllowed(w)
	}
}

func (h *Handler) handleAgyBindings(w http.ResponseWriter, r *http.Request, subPath string) {
	agySvc := h.getAgyService()
	if agySvc == nil {
		response.Error(w, http.StatusServiceUnavailable, model.ErrAgyProxyDisabled)
		return
	}
	ctx := r.Context()

	switch {
	case subPath == "/agy-bindings" && r.Method == http.MethodGet:
		ov, err := agySvc.Overview(ctx)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, ov)

	case subPath == "/agy-bindings/nodes" && r.Method == http.MethodGet:
		q := r.URL.Query()
		includeIncompatible := q.Get("include_incompatible") == "true"
		dedupeServer := true
		if raw := strings.TrimSpace(q.Get("dedupe_server")); raw != "" {
			dedupeServer = raw != "false" && raw != "0"
		}
		res, err := agySvc.ListCandidateNodes(ctx, includeIncompatible, dedupeServer)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/agy-bindings/probe" && r.Method == http.MethodPost:
		var req model.AgyProbeRequest
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				response.Error(w, http.StatusBadRequest, err)
				return
			}
		}
		ov, err := agySvc.Probe(ctx, req.Account)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, ov)

	case subPath == "/agy-bindings/auto-assign" && r.Method == http.MethodPost:
		var req model.AgyAutoAssignRequest
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				response.Error(w, http.StatusBadRequest, err)
				return
			}
		}
		res, err := agySvc.AutoAssign(ctx, req)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/agy-bindings/policy" && r.Method == http.MethodGet:
		pol, err := agySvc.GetPolicy(ctx)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, pol)

	case subPath == "/agy-bindings/policy" && r.Method == http.MethodPut:
		var req model.AgyProxyPolicy
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			response.Error(w, http.StatusBadRequest, err)
			return
		}
		pol, err := agySvc.UpdatePolicy(ctx, req)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, pol)

	case subPath == "/agy-bindings/fallback" && r.Method == http.MethodPost:
		var req model.AgyFallbackRequest
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				response.Error(w, http.StatusBadRequest, err)
				return
			}
		}
		res, err := agySvc.EvaluateFallback(ctx, req)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case strings.HasPrefix(subPath, "/agy-bindings/") && strings.HasSuffix(subPath, "/rule"):
		if r.Method != http.MethodPut {
			response.MethodNotAllowed(w)
			return
		}
		rawAcc := strings.TrimSuffix(strings.TrimPrefix(subPath, "/agy-bindings/"), "/rule")
		if rawAcc == "" || strings.Contains(rawAcc, "/") {
			response.Error(w, http.StatusNotFound, model.ErrAgyInvalidAccount)
			return
		}
		account, errUnescape := url.PathUnescape(rawAcc)
		if errUnescape != nil {
			response.Error(w, http.StatusBadRequest, model.ErrAgyInvalidAccount)
			return
		}
		var rule model.AgyAccountProxyRule
		if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
			response.Error(w, http.StatusBadRequest, err)
			return
		}
		pol, err := agySvc.UpdateAccountRule(ctx, account, rule)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, pol)

	case strings.HasPrefix(subPath, "/agy-bindings/"):
		rawAcc := strings.TrimPrefix(subPath, "/agy-bindings/")
		if rawAcc == "" || strings.Contains(rawAcc, "/") {
			response.Error(w, http.StatusNotFound, model.ErrAgyInvalidAccount)
			return
		}
		account, errUnescape := url.PathUnescape(rawAcc)
		if errUnescape != nil {
			response.Error(w, http.StatusBadRequest, model.ErrAgyInvalidAccount)
			return
		}
		switch r.Method {
		case http.MethodPut:
			var req model.AgyBindRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				response.Error(w, http.StatusBadRequest, err)
				return
			}
			binding, err := agySvc.BindAccount(ctx, account, req)
			if err != nil {
				writeAgyError(w, err)
				return
			}
			response.JSON(w, http.StatusOK, binding)
		case http.MethodDelete:
			if err := agySvc.UnbindAccount(ctx, account); err != nil {
				writeAgyError(w, err)
				return
			}
			response.JSON(w, http.StatusOK, map[string]any{"ok": true, "account": account})
		default:
			response.MethodNotAllowed(w)
		}

	default:
		response.MethodNotAllowed(w)
	}
}

func writeAgyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, model.ErrAgyProxyDisabled):
		response.Error(w, http.StatusServiceUnavailable, err)
	case errors.Is(err, model.ErrAgyInvalidAccount):
		response.Error(w, http.StatusBadRequest, err)
	case errors.Is(err, model.ErrAgyNodeNotFound):
		response.Error(w, http.StatusNotFound, err)
	case errors.Is(err, model.ErrAgyPortConflict), errors.Is(err, model.ErrAgyNoAvailablePort):
		response.Error(w, http.StatusConflict, err)
	default:
		response.Error(w, http.StatusInternalServerError, err)
	}
}

func parseNodeFilter(r *http.Request) model.NodeFilter {
	q := r.URL.Query()
	f := model.NodeFilter{
		Country:       q.Get("country"),
		Health:        q.Get("health"),
		PreferredOnly: q.Get("preferred") == "true",
		Sort:          q.Get("sort"),
		Page:          1,
		PageSize:      50,
	}
	if p, err := strconv.Atoi(q.Get("page")); err == nil && p > 0 {
		f.Page = p
	}
	if ps, err := strconv.Atoi(q.Get("page_size")); err == nil && ps > 0 {
		f.PageSize = ps
	}
	if sel := q.Get("selected"); sel != "" {
		b := (sel == "true")
		f.Selected = &b
	}
	return f
}

func parseHistoryFilter(r *http.Request) model.ProxyHistoryFilter {
	q := r.URL.Query()
	f := model.ProxyHistoryFilter{
		Operation: q.Get("operation"),
		Page:      1,
		PageSize:  50,
	}
	if p, err := strconv.Atoi(q.Get("page")); err == nil && p > 0 {
		f.Page = p
	}
	if ps, err := strconv.Atoi(q.Get("page_size")); err == nil && ps > 0 {
		f.PageSize = ps
	}
	return f
}
