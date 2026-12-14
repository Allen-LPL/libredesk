package main

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
	"golang.org/x/mod/semver"
)

func TestInitHandlersRegistersEscrowRoutesWithoutConflict(t *testing.T) {
	lo := logf.New(logf.Opts{})
	hub := ws.NewHub(&lo, nil)
	g := fastglue.NewGlue()

	// Must not panic on duplicate or conflicting route patterns.
	initHandlers(g, hub)
}

func TestEscrowMigrationRegisteredInOrder(t *testing.T) {
	found := false
	for i, m := range migList {
		if m.version == "v2.11.0-yx-escrow" {
			found = true
			if m.fn == nil {
				t.Fatal("v2.11.0-yx-escrow migration function is nil")
			}
		}
		if i > 0 && semver.Compare(migList[i-1].version, m.version) >= 0 {
			t.Fatalf("migList out of order: %s >= %s", migList[i-1].version, m.version)
		}
	}
	if !found {
		t.Fatal("v2.11.0-yx-escrow migration not registered in migList")
	}
}

func TestAgentWSCheckOriginSameHostHTTPWhenDevEnabled(t *testing.T) {
	origDisable := ko.Bool("app.server.disable_secure_cookies")
	origEnv := ko.String("app.env")
	t.Cleanup(func() {
		_ = ko.Set("app.server.disable_secure_cookies", origDisable)
		_ = ko.Set("app.env", origEnv)
	})

	makeCtx := func(host, origin string) *fasthttp.RequestCtx {
		var ctx fasthttp.RequestCtx
		ctx.Request.SetHost(host)
		if origin != "" {
			ctx.Request.Header.Set("Origin", origin)
		}
		return &ctx
	}

	// Production mode: plain HTTP non-localhost must be rejected.
	_ = ko.Set("app.server.disable_secure_cookies", false)
	_ = ko.Set("app.env", "production")
	if agentUpgrader.CheckOrigin(makeCtx("100.64.0.2:9000", "http://100.64.0.2:9000")) {
		t.Fatal("expected HTTP non-localhost origin to be rejected in production")
	}
	if !agentUpgrader.CheckOrigin(makeCtx("support.example.com", "https://support.example.com")) {
		t.Fatal("expected HTTPS same-origin to be allowed in production")
	}

	// Dev / Tailscale HTTP mode: same-host HTTP allowed, cross-host HTTP still rejected.
	_ = ko.Set("app.server.disable_secure_cookies", true)
	if !agentUpgrader.CheckOrigin(makeCtx("100.64.0.2:9000", "http://100.64.0.2:9000")) {
		t.Fatal("expected same-host HTTP origin to be allowed when disable_secure_cookies=true")
	}
	if agentUpgrader.CheckOrigin(makeCtx("100.64.0.2:9000", "http://evil.example.com:9000")) {
		t.Fatal("expected cross-host HTTP origin to remain rejected")
	}
}

func TestEscrowOpenAuthEnforcesConfiguredKey(t *testing.T) {
	origKey := ko.String("escrow.open_api_key")
	origEnv := ko.String("app.env")
	t.Cleanup(func() {
		_ = ko.Set("escrow.open_api_key", origKey)
		_ = ko.Set("app.env", origEnv)
	})

	_ = ko.Set("app.env", "dev")
	_ = ko.Set("escrow.open_api_key", "yx-escrow-bridge-key-2026")

	app := newValidatorTestApp(t)
	called := false
	wrapped := escrowOpenAuth(func(r *fastglue.Request) error {
		called = true
		return r.SendEnvelope(true)
	})

	runReq := func(hdrKey, hdrVal string) int {
		called = false
		ctx := &fasthttp.RequestCtx{}
		ctx.Init(&fasthttp.Request{}, nil, nil)
		ctx.Request.SetRequestURI("http://127.0.0.1:9000/api/v1/open/escrow/rooms")
		if hdrKey != "" {
			ctx.Request.Header.Set(hdrKey, hdrVal)
		}
		r := &fastglue.Request{RequestCtx: ctx, Context: app}
		_ = wrapped(r)
		return ctx.Response.StatusCode()
	}

	// Valid configured key succeeds.
	if status := runReq("X-Escrow-Open-Key", "yx-escrow-bridge-key-2026"); status != fasthttp.StatusOK || !called {
		t.Fatalf("expected 200 with valid X-Escrow-Open-Key, got status=%d called=%v", status, called)
	}

	// Wrong key must be rejected even in dev env.
	if status := runReq("X-Escrow-Open-Key", "wrong-key"); status != fasthttp.StatusUnauthorized || called {
		t.Fatalf("expected 401 with wrong X-Escrow-Open-Key, got status=%d called=%v", status, called)
	}

	// X-Escrow-Dev-Open must NOT bypass a configured open_api_key.
	if status := runReq("X-Escrow-Dev-Open", "true"); status != fasthttp.StatusUnauthorized || called {
		t.Fatalf("expected 401 when X-Escrow-Dev-Open tries to bypass configured key, got status=%d called=%v", status, called)
	}
}
