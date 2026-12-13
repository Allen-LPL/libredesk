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
