package config_test

import (
	"testing"

	"github.com/weborpanel/webor/internal/config"
)

func TestCPUQuotaFromCores(t *testing.T) {
	if got := config.CPUQuotaFromCores(1); got != "100%" {
		t.Fatalf("got %q", got)
	}
	if got := config.CoresFromCPUQuota("200%"); got != 2 {
		t.Fatalf("got %d", got)
	}
}

func TestValidatePanelLimitsDiskCeiling(t *testing.T) {
	err := config.ValidatePanelLimits(config.Limits{DiskQuota: "20G"}, 0, 0)
	if err == nil {
		t.Fatal("expected error for 20G")
	}
	if err := config.ValidatePanelLimits(config.Limits{DiskQuota: "10G"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := config.ValidatePanelLimits(config.Limits{DiskQuota: "10M"}, 0, 0); err != nil {
		t.Fatal(err)
	}
	if config.DefaultDiskQuota != "10M" {
		t.Fatalf("default=%q", config.DefaultDiskQuota)
	}
}

func TestMemoryOptionsForHost(t *testing.T) {
	opts := config.MemoryOptionsForHost(600 << 20) // 600 MiB
	for _, o := range opts {
		if o.Value == "1G" {
			t.Fatalf("1G should be filtered on 600M host: %+v", opts)
		}
	}
	found := false
	for _, o := range opts {
		if o.Value == "512M" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected 512M in %+v", opts)
	}
}

func TestUploadMaxEmptyAndCustom(t *testing.T) {
	got, err := config.CanonicalPanelLimits(config.Limits{DiskQuota: "10M"}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.UploadMax != "" {
		t.Fatalf("upload_max=%q", got.UploadMax)
	}
	got, err = config.CanonicalPanelLimits(config.Limits{DiskQuota: "10M", UploadMax: "2G"}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.UploadMax != "2G" {
		t.Fatalf("upload_max=%q", got.UploadMax)
	}
	if err := config.ValidateLimits(config.Limits{UploadMax: "huge"}); err == nil {
		t.Fatal("expected invalid upload_max")
	}
}

func TestPersistPaths(t *testing.T) {
	if err := config.ValidatePersistPaths([]string{"uploads", "data/files"}); err != nil {
		t.Fatal(err)
	}
	if err := config.ValidatePersistPaths([]string{"../etc"}); err == nil {
		t.Fatal("expected .. to fail")
	}
	if err := config.ValidatePersistPaths([]string{"/uploads"}); err == nil {
		t.Fatal("expected absolute to fail")
	}
	got := config.NormalizePersistPaths([]string{" uploads ", "uploads", ""})
	if len(got) != 1 || got[0] != "uploads" {
		t.Fatalf("%v", got)
	}
}

func TestCPUOptionsForHost(t *testing.T) {
	opts := config.CPUOptionsForHost(2)
	for _, o := range opts {
		if o.Value == "400%" {
			t.Fatalf("4c should be filtered on 2-CPU host: %+v", opts)
		}
	}
}
