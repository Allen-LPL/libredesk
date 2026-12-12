package main

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/ws"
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
