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
	overviewErr error
	bindErr     error
	unbindErr   error
	lastAccount string
	lastBindReq model.AgyBindRequest
	lastProbe   string
	lastAssign  model.AgyAutoAssignRequest
	lastIncomp  bool
	lastDedupe  bool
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
}
