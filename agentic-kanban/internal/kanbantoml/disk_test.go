package kanbantoml

import (
	"encoding/json"
	"testing"
)

func TestDiskWarnValues(t *testing.T) {
	if gb, pct := (*DiskSection)(nil).WarnFreeValues(); gb != DefaultDiskWarnFreeGB || pct != DefaultDiskWarnFreePercent {
		t.Fatalf("nil section = (%v, %v)", gb, pct)
	}
	if gb, pct := (&DiskSection{}).WarnFreeValues(); gb != 20 || pct != 5 {
		t.Fatalf("defaults = (%v, %v)", gb, pct)
	}
	gb, pct := 1.5, 12.0
	if gotGB, gotPct := (&DiskSection{WarnFreeGB: &gb, WarnFreePercent: &pct}).WarnFreeValues(); gotGB != 1.5 || gotPct != 12 {
		t.Fatalf("custom = (%v, %v)", gotGB, gotPct)
	}
	zero := 0.0
	if gotGB, gotPct := (&DiskSection{WarnFreeGB: &zero, WarnFreePercent: &zero}).WarnFreeValues(); gotGB != 0 || gotPct != 0 {
		t.Fatalf("zeros = (%v, %v)", gotGB, gotPct)
	}
}

func TestDiskConfigAPIKeys(t *testing.T) {
	if v, err := NormalizeValue("disk.warn_free_gb", json.RawMessage(`12.5`)); err != nil || v != 12.5 {
		t.Fatalf("normalize gb = %v, %v", v, err)
	}
	if _, err := NormalizeValue("disk.warn_free_gb", json.RawMessage(`-1`)); err == nil {
		t.Fatal("negative gb accepted")
	}
	if v, err := NormalizeValue("disk.warn_free_percent", json.RawMessage(`10`)); err != nil || v != 10.0 {
		t.Fatalf("normalize percent = %v, %v", v, err)
	}
	if _, err := NormalizeValue("disk.warn_free_percent", json.RawMessage(`101`)); err == nil {
		t.Fatal("percent above 100 accepted")
	}
	if v, err := CoerceCLIValue("disk.warn_free_gb", "3"); err != nil || v != 3.0 {
		t.Fatalf("coerce gb = %v, %v", v, err)
	}

	gb, pct := 4.0, 6.0
	f := File{Disk: &DiskSection{WarnFreeGB: &gb, WarnFreePercent: &pct}}
	if v, ok := GetValue(f, "disk.warn_free_gb"); !ok || v != 4.0 {
		t.Fatalf("GetValue gb = %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "disk.warn_free_percent"); !ok || v != 6.0 {
		t.Fatalf("GetValue percent = %v, %v", v, ok)
	}

	project := File{Disk: &DiskSection{WarnFreeGB: &gb}}
	userPct := 2.0
	merged := merge(project, File{Disk: &DiskSection{WarnFreePercent: &userPct}})
	if merged.Disk == nil || merged.Disk.WarnFreeGB == nil || *merged.Disk.WarnFreeGB != 4.0 ||
		merged.Disk.WarnFreePercent == nil || *merged.Disk.WarnFreePercent != 2.0 {
		t.Fatalf("merge disk = %+v", merged.Disk)
	}
}
