package proxycontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/app"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
	adminauthsvc "github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/adminauth"
	proxycontrolsvc "github.com/seakee/cpa-manager-plus/apps/manager-server/internal/service/proxycontrol"
	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/testutil"
)

type stubAgyService struct {
	overviewErr  error
	bindErr      error
	unbindErr    error
	lastAccount  string
	lastBindReq  model.AgyBindRequest
	lastProbe    string
	lastAssign   model.AgyAutoAssignRequest
	lastIncomp   bool
	lastDedupe   bool
	lastPolicy   model.AgyProxyPolicy
	lastRule     model.AgyAccountProxyRule
	lastFallback model.AgyFallbackRequest
}

func (s *stubAgyService) Overview(ctx context.Context) (model.AgyBindingsOverview, error) {
	if s.overviewErr != nil {
		return model.AgyBindingsOverview{}, s.overviewErr
	}
	return model.AgyBindingsOverview{
		Enabled: true,
		Summary: model.AgyBindingsSummary{
			TotalAccounts: 1,
			BoundAccounts: 1,
			UniqueExitIPs: 1,
			HealthyCount:  1,
		},
		Bindings: []model.AgyAccountBinding{
			{
				Account: "berggrenoram975",
				Bound:   true,
				Port:    2401,
				ExitIP:  "133.157.88.86",
				Health:  "healthy",
			},
		},
	}, nil
}

func (s *stubAgyService) ListCandidateNodes(ctx context.Context, includeIncompatible bool, dedupeByServer bool) (model.AgyCandidateNodesResponse, error) {
	s.lastIncomp = includeIncompatible
	s.lastDedupe = dedupeByServer
	return model.AgyCandidateNodesResponse{
		SubscriptionAvailable: true,
		Total:                 1,
		Items: []model.AgyCandidateNode{
			{Tag: "SG-SGP-10", DisplayName: "SG-SGP-10", Country: "SG", Type: "vless", GoogleCompatible: true},
		},
	}, nil
}

func (s *stubAgyService) BindAccount(ctx context.Context, account string, req model.AgyBindRequest) (model.AgyAccountBinding, error) {
	s.lastAccount = account
	s.lastBindReq = req
	if s.bindErr != nil {
		return model.AgyAccountBinding{}, s.bindErr
	}
	return model.AgyAccountBinding{
		Account: account,
		Bound:   true,
		Port:    2401,
		NodeTag: req.NodeTag,
		Health:  "healthy",
	}, nil
}

func (s *stubAgyService) UnbindAccount(ctx context.Context, account string) error {
	s.lastAccount = account
	return s.unbindErr
}

func (s *stubAgyService) Probe(ctx context.Context, account string) (model.AgyBindingsOverview, error) {
	s.lastProbe = account
	return s.Overview(ctx)
}

func (s *stubAgyService) AutoAssign(ctx context.Context, req model.AgyAutoAssignRequest) (model.AgyAutoAssignResult, error) {
	s.lastAssign = req
	ov, _ := s.Overview(ctx)
	return model.AgyAutoAssignResult{Overview: ov}, nil
}

func (s *stubAgyService) GetPolicy(_ context.Context) (model.AgyProxyPolicy, error) {
	return s.lastPolicy, nil
}

func (s *stubAgyService) UpdatePolicy(_ context.Context, req model.AgyProxyPolicy) (model.AgyProxyPolicy, error) {
	s.lastPolicy = req
	return req, nil
}

func (s *stubAgyService) UpdateAccountRule(_ context.Context, account string, rule model.AgyAccountProxyRule) (model.AgyProxyPolicy, error) {
	s.lastAccount = account
	s.lastRule = rule
	if s.lastPolicy.AccountRules == nil {
		s.lastPolicy.AccountRules = map[string]model.AgyAccountProxyRule{}
	}
	s.lastPolicy.AccountRules[account] = rule
	return s.lastPolicy, nil
}

func (s *stubAgyService) EvaluateFallback(ctx context.Context, req model.AgyFallbackRequest) (model.AgyFallbackResult, error) {
	s.lastFallback = req
	ov, _ := s.Overview(ctx)
	return model.AgyFallbackResult{DryRun: req.DryRun, Overview: ov}, nil
}

func (s *stubAgyService) DirectStatus(_ context.Context, _ string) (model.AgyDirectStatusResponse, error) {
	return model.AgyDirectStatusResponse{
		Enabled:          true,
		ServerHost:       "111.229.196.126",
		SyncDomain:       "agy-sync.local",
		CACertAvailable:  true,
		GatewayReachable: true,
		Pool: &model.AgyDirectPoolSummary{
			Total:   1,
			Healthy: 1,
		},
		TargetHosts: []string{"agy-sync.local", "daily-cloudcode-pa.googleapis.com"},
	}, nil
}

func (s *stubAgyService) DirectCACert(_ context.Context) ([]byte, error) {
	return []byte("-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n"), nil
}

func (s *stubAgyService) DirectClientBundle(ctx context.Context, up string) (model.AgyDirectClientBundle, error) {
	st, _ := s.DirectStatus(ctx, up)
	return model.AgyDirectClientBundle{
		ServerHost:  st.ServerHost,
		ServerPort:  443,
		SyncDomain:  st.SyncDomain,
		SyncPath:    "/agy-sync/login",
		CAPEM:       "-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n",
		TargetHosts: st.TargetHosts,
		Pool:        st.Pool,
	}, nil
}

func (s *stubAgyService) DirectReloadSlots(_ context.Context, _ string) (model.AgyDirectControlResponse, error) {
	return model.AgyDirectControlResponse{Status: "ok"}, nil
}

func (s *stubAgyService) DirectResetCooldown(_ context.Context, _, _ string) (model.AgyDirectControlResponse, error) {
	return model.AgyDirectControlResponse{Status: "ok", ResetCount: 1}, nil
}

func (s *stubAgyService) DirectBootstrapScript(_ context.Context, _ string) ([]byte, error) {
	return []byte("# mock bootstrap script\n"), nil
}

func (s *stubAgyService) DirectLauncherScript(_ context.Context, _ string) ([]byte, error) {
	return []byte("# mock launcher script\n"), nil
}

func (s *stubAgyService) DirectIssueLaunchTicket(_ context.Context, _, slot, clientName string) (model.AgyDirectLaunchTicketResponse, error) {
	return model.AgyDirectLaunchTicketResponse{
		Status:     "ok",
		Ticket:     "agytkt_mock",
		Slot:       slot,
		Client:     clientName,
		ServerHost: "111.229.196.126",
		ServerPort: 443,
		SyncDomain: "agy-sync.local",
		ExpiresIn:  300,
		LaunchURI:  "agy-direct://launch?ticket=agytkt_mock",
	}, nil
}

func newTestAgyHandler(t *testing.T, stub *stubAgyService) (*Handler, string) {
	t.Helper()
	cfg := testutil.NewConfig(t)
	st := testutil.NewStore(t, cfg)
	appCtx := &app.Context{
		Config:              cfg,
		AdminAuthService:    adminauthsvc.New(cfg, st),
		ProxyControlService: proxycontrolsvc.NewMockProxyControl(),
	}
	return &Handler{App: appCtx, AgyService: stub}, "Bearer " + testutil.AdminKey
}

func TestAgyBindingsRoutes(t *testing.T) {
	stub := &stubAgyService{}
	h, auth := newTestAgyHandler(t, stub)

	t.Run("GET overview", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v0/management/proxy/agy-bindings", nil)
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		h.Handle(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var ov model.AgyBindingsOverview
		if err := json.NewDecoder(rec.Body).Decode(&ov); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !ov.Enabled || len(ov.Bindings) != 1 || ov.Bindings[0].Account != "berggrenoram975" {
			t.Fatalf("unexpected overview: %#v", ov)
		}
	})

	t.Run("GET candidate nodes query params", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v0/management/proxy/agy-bindings/nodes?include_incompatible=true&dedupe_server=false", nil)
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		h.Handle(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if !stub.lastIncomp || stub.lastDedupe {
			t.Fatalf("flags = (%v, %v), want (true, false)", stub.lastIncomp, stub.lastDedupe)
		}
	})

	t.Run("PUT bind and error mapping", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/v0/management/proxy/agy-bindings/bowedeen", bytes.NewBufferString(`{"node_tag":"SG-SGP-10","port":2402}`))
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		h.Handle(rec, req)
		if rec.Code != http.StatusOK || stub.lastAccount != "bowedeen" || stub.lastBindReq.NodeTag != "SG-SGP-10" || stub.lastBindReq.Port != 2402 {
			t.Fatalf("code=%d account=%q req=%#v", rec.Code, stub.lastAccount, stub.lastBindReq)
		}

		stub.bindErr = model.ErrAgyPortConflict
		req2 := httptest.NewRequest(http.MethodPut, "/v0/management/proxy/agy-bindings/bowedeen", bytes.NewBufferString(`{"node_tag":"SG-SGP-10","port":2401}`))
		req2.Header.Set("Authorization", auth)
		rec2 := httptest.NewRecorder()
		h.Handle(rec2, req2)
		if rec2.Code != http.StatusConflict {
			t.Fatalf("conflict status = %d, want 409", rec2.Code)
		}
		stub.bindErr = nil
	})

	t.Run("POST probe and auto-assign and DELETE unbind", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v0/management/proxy/agy-bindings/probe", bytes.NewBufferString(`{"account":"bowedeen"}`))
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		h.Handle(rec, req)
		if rec.Code != http.StatusOK || stub.lastProbe != "bowedeen" {
			t.Fatalf("probe code=%d account=%q", rec.Code, stub.lastProbe)
		}

		reqA := httptest.NewRequest(http.MethodPost, "/v0/management/proxy/agy-bindings/auto-assign", bytes.NewBufferString(`{"rebalance_collisions":true}`))
		reqA.Header.Set("Authorization", auth)
		recA := httptest.NewRecorder()
		h.Handle(recA, reqA)
		if recA.Code != http.StatusOK || !stub.lastAssign.RebalanceCollisions {
			t.Fatalf("auto-assign code=%d req=%#v", recA.Code, stub.lastAssign)
		}

		reqD := httptest.NewRequest(http.MethodDelete, "/v0/management/proxy/agy-bindings/bowedeen", nil)
		reqD.Header.Set("Authorization", auth)
		recD := httptest.NewRecorder()
		h.Handle(recD, reqD)
		if recD.Code != http.StatusOK || stub.lastAccount != "bowedeen" {
			t.Fatalf("delete code=%d account=%q", recD.Code, stub.lastAccount)
		}
	})

	t.Run("policy, rule, and fallback routes", func(t *testing.T) {
		reqPut := httptest.NewRequest(http.MethodPut, "/v0/management/proxy/agy-bindings/policy", bytes.NewBufferString(`{"auto_fallback_enabled":true,"default_countries":["US","SG"],"excluded_domains":["skyapp.me"]}`))
		reqPut.Header.Set("Authorization", auth)
		recPut := httptest.NewRecorder()
		h.Handle(recPut, reqPut)
		if recPut.Code != http.StatusOK || !stub.lastPolicy.AutoFallbackEnabled || len(stub.lastPolicy.ExcludedDomains) != 1 {
			t.Fatalf("PUT policy code=%d policy=%#v", recPut.Code, stub.lastPolicy)
		}

		reqGet := httptest.NewRequest(http.MethodGet, "/v0/management/proxy/agy-bindings/policy", nil)
		reqGet.Header.Set("Authorization", auth)
		recGet := httptest.NewRecorder()
		h.Handle(recGet, reqGet)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET policy code=%d", recGet.Code)
		}

		reqRule := httptest.NewRequest(http.MethodPut, "/v0/management/proxy/agy-bindings/mierzwavernita/rule", bytes.NewBufferString(`{"locked":true,"fallback_mode":"disabled","backup_nodes":["JP-TOK-05"]}`))
		reqRule.Header.Set("Authorization", auth)
		recRule := httptest.NewRecorder()
		h.Handle(recRule, reqRule)
		if recRule.Code != http.StatusOK || stub.lastAccount != "mierzwavernita" || !stub.lastRule.Locked {
			t.Fatalf("PUT rule code=%d acc=%q rule=%#v", recRule.Code, stub.lastAccount, stub.lastRule)
		}

		reqFb := httptest.NewRequest(http.MethodPost, "/v0/management/proxy/agy-bindings/fallback", bytes.NewBufferString(`{"account":"berggrenoram975","dry_run":true}`))
		reqFb.Header.Set("Authorization", auth)
		recFb := httptest.NewRecorder()
		h.Handle(recFb, reqFb)
		if recFb.Code != http.StatusOK || stub.lastFallback.Account != "berggrenoram975" || !stub.lastFallback.DryRun {
			t.Fatalf("POST fallback code=%d req=%#v", recFb.Code, stub.lastFallback)
		}
	})

	t.Run("agy-direct status, ca.crt, and client-bundle routes", func(t *testing.T) {
		reqSt := httptest.NewRequest(http.MethodGet, "/v0/management/proxy/agy-direct/status", nil)
		reqSt.Header.Set("Authorization", auth)
		recSt := httptest.NewRecorder()
		h.Handle(recSt, reqSt)
		if recSt.Code != http.StatusOK {
			t.Fatalf("GET agy-direct/status code=%d body=%s", recSt.Code, recSt.Body.String())
		}

		reqCA := httptest.NewRequest(http.MethodGet, "/v0/management/proxy/agy-direct/ca.crt", nil)
		reqCA.Header.Set("Authorization", auth)
		recCA := httptest.NewRecorder()
		h.Handle(recCA, reqCA)
		if recCA.Code != http.StatusOK || recCA.Header().Get("Content-Type") != "application/x-x509-ca-cert" {
			t.Fatalf("GET agy-direct/ca.crt code=%d ct=%q", recCA.Code, recCA.Header().Get("Content-Type"))
		}

		reqB := httptest.NewRequest(http.MethodGet, "/v0/management/proxy/agy-direct/client-bundle", nil)
		reqB.Header.Set("Authorization", auth)
		recB := httptest.NewRecorder()
		h.Handle(recB, reqB)
		if recB.Code != http.StatusOK {
			t.Fatalf("GET agy-direct/client-bundle code=%d", recB.Code)
		}
	})
}
