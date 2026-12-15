package sitemanage_test

import (
	"testing"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/sitemanage"
)

func TestZoneRootAndCanManage(t *testing.T) {
	cfg, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
  - name: api.example.com
    parent: example.com
    type: static
    root: public
  - name: backoffice.example.com
    parent: example.com
    type: static
    root: public
  - name: bakingo.example.com
    parent: example.com
    managed_by: api.example.com
    type: static
    root: public
  - name: dev.example.com
    parent: example.com
    zone: true
    type: static
    root: public
  - name: api.dev.example.com
    parent: dev.example.com
    type: static
    root: public
  - name: t.dev.example.com
    parent: dev.example.com
    managed_by: api.dev.example.com
    type: static
    root: public
`))
	if err != nil {
		t.Fatal(err)
	}

	zr, err := sitemanage.ZoneRootOf(cfg, "api.example.com")
	if err != nil || zr != "example.com" {
		t.Fatalf("api zone root: %q %v", zr, err)
	}
	zr, err = sitemanage.ZoneRootOf(cfg, "api.dev.example.com")
	if err != nil || zr != "dev.example.com" {
		t.Fatalf("api.dev zone root: %q %v", zr, err)
	}
	zr, err = sitemanage.ZoneRootOf(cfg, "dev.example.com")
	if err != nil || zr != "dev.example.com" {
		t.Fatalf("dev zone root: %q %v", zr, err)
	}

	if err := sitemanage.CanManage(cfg, "api.example.com", "bakingo.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := sitemanage.CanManage(cfg, "api.example.com", "backoffice.example.com"); err == nil {
		t.Fatal("expected deny backoffice")
	}
	if err := sitemanage.CanManage(cfg, "api.dev.example.com", "t.dev.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := sitemanage.CanManage(cfg, "api.dev.example.com", "bakingo.example.com"); err == nil {
		t.Fatal("dev manager must not manage prod tenant")
	}

	apex, err := sitemanage.ApexOf(cfg, "t.dev.example.com")
	if err != nil || apex != "example.com" {
		t.Fatalf("ultimate apex: %q %v", apex, err)
	}
}

func TestResolveSiteRejectsRoot(t *testing.T) {
	_, _, err := sitemanage.ResolveSite(&config.Config{Version: 1}, 0)
	if err == nil {
		t.Fatal("expected root rejection")
	}
}

func TestZoneValidation(t *testing.T) {
	_, err := config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
  - name: mid.example.com
    parent: example.com
    type: static
    root: public
  - name: deep.mid.example.com
    parent: mid.example.com
    type: static
    root: public
`))
	if err == nil {
		t.Fatal("expected reject child-of-non-zone")
	}

	_, err = config.Parse([]byte(`
version: 1
panel:
  port: 0
sites:
  - name: example.com
    type: static
    root: public
    zone: true
`))
	if err == nil {
		t.Fatal("expected reject zone on apex")
	}
}
