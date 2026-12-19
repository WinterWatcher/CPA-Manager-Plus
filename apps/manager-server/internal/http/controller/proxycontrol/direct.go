package proxycontrol

import (
	"encoding/json"
	"net/http"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/http/response"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
)

func (h *Handler) handleAgyDirect(w http.ResponseWriter, r *http.Request, subPath string) {
	agySvc := h.getAgyService()
	if agySvc == nil {
		response.Error(w, http.StatusServiceUnavailable, model.ErrAgyProxyDisabled)
		return
	}

	cpaUpstreamURL := ""
	if h.App != nil {
		cpaUpstreamURL = h.App.Config.CPAUpstreamURL
	}
	ctx := r.Context()

	switch {
	case (subPath == "/agy-direct" || subPath == "/agy-direct/status") && r.Method == http.MethodGet:
		res, err := agySvc.DirectStatus(ctx, cpaUpstreamURL)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/agy-direct/ca.crt" && r.Method == http.MethodGet:
		certBytes, err := agySvc.DirectCACert(ctx)
		if err != nil {
			response.Error(w, http.StatusNotFound, err)
			return
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="agy-direct-ca.crt"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(certBytes)

	case subPath == "/agy-direct/client-bundle" && r.Method == http.MethodGet:
		bundle, err := agySvc.DirectClientBundle(ctx, cpaUpstreamURL)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, bundle)

	case subPath == "/agy-direct/bootstrap-script" && r.Method == http.MethodGet:
		script, err := agySvc.DirectBootstrapScript(ctx, cpaUpstreamURL)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="setup-agy-direct.ps1"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(script)

	case subPath == "/agy-direct/launcher-script" && r.Method == http.MethodGet:
		script, err := agySvc.DirectLauncherScript(ctx, cpaUpstreamURL)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="install-agy-launcher.ps1"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(script)

	case subPath == "/agy-direct/launch-ticket" && r.Method == http.MethodPost:
		var req model.AgyDirectLaunchTicketRequest
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
		res, err := agySvc.DirectIssueLaunchTicket(ctx, cpaUpstreamURL, req.Slot, req.Client)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/agy-direct/reload" && r.Method == http.MethodPost:
		res, err := agySvc.DirectReloadSlots(ctx, cpaUpstreamURL)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	case subPath == "/agy-direct/reset-cooldown" && r.Method == http.MethodPost:
		var req model.AgyDirectResetCooldownRequest
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
		res, err := agySvc.DirectResetCooldown(ctx, cpaUpstreamURL, req.Slot)
		if err != nil {
			writeAgyError(w, err)
			return
		}
		response.JSON(w, http.StatusOK, res)

	default:
		response.MethodNotAllowed(w)
	}
}
