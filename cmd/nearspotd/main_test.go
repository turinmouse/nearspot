package main

import (
	"bytes"
	"encoding/json"
	"nearspot/internal/appleble"
	"nearspot/internal/config"
	"nearspot/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testIRKHexBE = "ec0234a357c8ad05341010a60a397d9b"
	testIRKHexLE = "9b7d390aa610103405adc857a33402ec"
)

func writeSampleBTConfig(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "bt_config.conf")
	content := strings.Join([]string{
		"[aa:bb:cc:dd:ee:05]",
		"Name = Unbonded Phone",
		"DevClass = 5a020c",
		"[aa:bb:cc:dd:ee:04]",
		"Name = zebra classic",
		"LinkKey = 0102030405060708090a0b0c0d0e0f10",
		"[aa:bb:cc:dd:ee:03]",
		"LinkKey = 0102030405060708090a0b0c0d0e0f10",
		"[aa:bb:cc:dd:ee:02]",
		"Name = Encrypted iPhone",
		"LE_KEY_PID = ENC:opaque",
		"[aa:bb:cc:dd:ee:01]",
		"Name = Bravo iPhone",
		"LE_KEY_PID = " + testIRKHexLE + "00",
		"[aa:bb:cc:dd:ee:00]",
		"Name = alpha iPhone",
		"LE_KEY_PID = 11223344556677889900aabbccddeeff00",
	}, "\n")
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := run(args, &out, &errOut)
	return out.String(), err
}

func decodeUIState(t *testing.T, raw string) uiState {
	t.Helper()
	var st uiState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatalf("invalid json %q: %v", raw, err)
	}
	return st
}

func TestUsageListsUICommands(t *testing.T) {
	_, err := runCLI(t)
	if err == nil || !strings.Contains(err.Error(), "ui-state") || !strings.Contains(err.Error(), "ui-apply") {
		t.Fatalf("unexpected usage error: %v", err)
	}
}

func TestUIStateMissingConfigAndBTConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "missing.conf")
	btPath := filepath.Join(dir, "missing_bt.conf")
	raw, err := runCLI(t, "ui-state", "-config", cfgPath, "-bt-config", btPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"devices":[]`) {
		t.Fatalf("expected devices as [], got: %s", raw)
	}
	st := decodeUIState(t, raw)
	if st.Config.ConfigError != "" || !st.Config.AutoHotspot || st.Config.StopHotspotOnWifi || st.Config.CustomTarget || st.Config.SelectedAddress != "" {
		t.Fatalf("unexpected config: %+v", st.Config)
	}
	if st.BTConfigError == "" || st.BTConfigPath != "" || len(st.Devices) != 0 {
		t.Fatalf("unexpected bt fields: %+v", st)
	}
}

func TestUIStateCorruptConfigAndRuntimeFormatting(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.conf")
	if err := os.WriteFile(cfgPath, []byte("not_valid_line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	snap := state.Snapshot{
		Phase:             state.PhasePausedWifi,
		WifiConnected:     true,
		BluetoothEnabled:  true,
		Inspected:         true,
		LastSeenTarget:    false,
		LastSeenRSSI:      appleble.InvalidRSSI,
		LastHitCount:      0,
		LastTriggerAt:     time.Date(2026, 12, 1, 10, 20, 30, 0, time.UTC),
		LastStopHotspotAt: time.Date(2026, 12, 1, 10, 25, 0, 0, time.UTC),
		UpdatedAt:         time.Date(2026, 12, 1, 10, 25, 1, 0, time.UTC),
	}
	b, _ := json.Marshal(snap)
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := runCLI(t, "ui-state", "-config", cfgPath, "-bt-config", filepath.Join(dir, "missing_bt.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "last_seen_rssi") {
		t.Fatalf("expected last_seen_rssi omitted when LastSeenTarget=false: %s", raw)
	}
	st := decodeUIState(t, raw)
	if st.Config.ConfigError == "" {
		t.Fatal("expected config_error for corrupt config")
	}
	if st.Runtime.Phase != state.PhasePausedWifi || !st.Runtime.Inspected || st.Runtime.LastTriggerAt != "2026-12-01T10:20:30Z" || st.Runtime.LastStopHotspotAt != "2026-12-01T10:25:00Z" || st.Runtime.UpdatedAt != "2026-12-01T10:25:01Z" {
		t.Fatalf("unexpected runtime: %+v", st.Runtime)
	}

	snap.LastSeenTarget = true
	snap.LastSeenRSSI = -58
	snap.LastHitCount = 2
	b, _ = json.Marshal(snap)
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err = runCLI(t, "ui-state", "-config", cfgPath, "-bt-config", filepath.Join(dir, "missing_bt.conf"))
	if err != nil {
		t.Fatal(err)
	}
	st = decodeUIState(t, raw)
	if !st.Runtime.LastSeenTarget || st.Runtime.LastSeenRSSI != -58 || st.Runtime.LastHitCount != 2 {
		t.Fatalf("unexpected runtime rssi: %+v", st.Runtime)
	}
}

func TestUIStateSortingSelectionAndNoIRKLeak(t *testing.T) {
	dir := t.TempDir()
	btPath := writeSampleBTConfig(t, dir)
	cfgPath := filepath.Join(dir, "config.conf")

	cases := []struct {
		name         string
		cfg          string
		wantSelected string
		wantCustom   bool
		wantIRKs     int
		wantMACs     int
	}{
		{
			name:         "irk_and_mac",
			cfg:          "irks=" + testIRKHexBE + "\nidentity_macs=AA:BB:CC:DD:EE:01\n",
			wantSelected: "AA:BB:CC:DD:EE:01",
			wantIRKs:     1,
			wantMACs:     1,
		},
		{
			name:         "irk_only_legacy",
			cfg:          "irks=" + testIRKHexBE + "\n",
			wantSelected: "AA:BB:CC:DD:EE:01",
			wantIRKs:     1,
		},
		{
			name:       "encrypted_mac_only",
			cfg:        "identity_macs=AA:BB:CC:DD:EE:02\n",
			wantCustom: true,
			wantMACs:   1,
		},
		{
			name:       "encrypted_mac_plus_extra_irk",
			cfg:        "irks=33333333333333333333333333333333\nidentity_macs=AA:BB:CC:DD:EE:02\n",
			wantCustom: true,
			wantIRKs:   1,
			wantMACs:   1,
		},
		{
			name:       "multi_device",
			cfg:        "irks=" + testIRKHexBE + "\nidentity_macs=AA:BB:CC:DD:EE:02\n",
			wantCustom: true,
			wantIRKs:   1,
			wantMACs:   1,
		},
		{
			name:       "extra_unknown_mac",
			cfg:        "irks=" + testIRKHexBE + "\nidentity_macs=AA:BB:CC:DD:EE:01,AA:BB:CC:DD:EE:99\n",
			wantCustom: true,
			wantIRKs:   1,
			wantMACs:   2,
		},
		{
			name:       "unknown_target",
			cfg:        "identity_macs=AA:BB:CC:DD:EE:99\n",
			wantCustom: true,
			wantMACs:   1,
		},
	}

	wantOrder := []string{
		"AA:BB:CC:DD:EE:00",
		"AA:BB:CC:DD:EE:01",
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(cfgPath, []byte("data_dir="+dir+"\n"+tc.cfg), 0600); err != nil {
				t.Fatal(err)
			}
			raw, err := runCLI(t, "ui-state", "-config", cfgPath, "-bt-config", btPath)
			if err != nil {
				t.Fatal(err)
			}
			lower := strings.ToLower(raw)
			if strings.Contains(lower, testIRKHexBE) || strings.Contains(lower, testIRKHexLE) || strings.Contains(lower, "ffeeddccbbaa") {
				t.Fatalf("IRK leaked in ui-state output: %s", raw)
			}
			st := decodeUIState(t, raw)
			if st.Config.SelectedAddress != tc.wantSelected || st.Config.CustomTarget != tc.wantCustom || st.Config.IRKCount != tc.wantIRKs || st.Config.IdentityMACCount != tc.wantMACs {
				t.Fatalf("got %+v, want selected=%q custom=%t irks=%d macs=%d", st.Config, tc.wantSelected, tc.wantCustom, tc.wantIRKs, tc.wantMACs)
			}
			if len(st.Devices) != len(wantOrder) {
				t.Fatalf("got %d devices: %+v", len(st.Devices), st.Devices)
			}
			for i, addr := range wantOrder {
				if st.Devices[i].Address != addr || st.Devices[i].KeyStatus != appleble.KeyStatusIRK || !st.Devices[i].Bonded {
					t.Fatalf("order[%d] got %+v want addr=%s irk bonded (all: %+v)", i, st.Devices[i], addr, st.Devices)
				}
			}
		})
	}
}

func TestUIApplyLifecycleAndValidation(t *testing.T) {
	dir := t.TempDir()
	btPath := writeSampleBTConfig(t, dir)
	cfgPath := filepath.Join(dir, "config.conf")
	if err := os.WriteFile(cfgPath, []byte("# user note\ndata_dir="+dir+"\nconfirm_hits=3\n"), 0600); err != nil {
		t.Fatal(err)
	}

	raw, err := runCLI(t, "ui-apply", "-config", cfgPath, "-bt-config", btPath, "-select-device", "aa-bb-cc-dd-ee-01")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(raw), testIRKHexBE) || strings.Contains(strings.ToLower(raw), testIRKHexLE) {
		t.Fatalf("IRK leaked in ui-apply output: %s", raw)
	}
	st := decodeUIState(t, raw)
	if st.Config.SelectedAddress != "AA:BB:CC:DD:EE:01" || st.Config.IRKCount != 1 || st.Config.IdentityMACCount != 1 || !st.Config.AutoHotspot || st.Config.StopHotspotOnWifi {
		t.Fatalf("unexpected state after IRK select: %+v", st.Config)
	}
	disk, err := config.Load(cfgPath)
	if err != nil || len(disk.IRKs) != 1 || len(disk.IdentityMACs) != 1 || disk.ConfirmHits != 3 {
		t.Fatalf("unexpected disk config: %+v err=%v", disk, err)
	}

	missingBT := filepath.Join(dir, "absent_bt.conf")
	raw, err = runCLI(t, "ui-apply", "-config", cfgPath, "-bt-config", missingBT, "-auto-hotspot=false", "-stop-hotspot-on-wifi=true")
	if err != nil {
		t.Fatalf("toggle should not fail when bt_config missing: %v", err)
	}
	st = decodeUIState(t, raw)
	if st.Config.AutoHotspot || !st.Config.StopHotspotOnWifi || st.Config.CustomTarget || st.Config.IRKCount != 1 || st.Config.IdentityMACCount != 1 || st.BTConfigError == "" {
		t.Fatalf("unexpected state after toggle: %+v", st)
	}
	diskAfterToggle, err := config.Load(cfgPath)
	if err != nil || diskAfterToggle.IRKs[0] != disk.IRKs[0] || diskAfterToggle.IdentityMACs[0] != disk.IdentityMACs[0] {
		t.Fatalf("toggle altered targets: %+v vs %+v", diskAfterToggle, disk)
	}

	beforeReject, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, mac := range []string{"AA:BB:CC:DD:EE:02", "AA:BB:CC:DD:EE:04", "AA:BB:CC:DD:EE:05"} {
		if _, err := runCLI(t, "ui-apply", "-config", cfgPath, "-bt-config", btPath, "-select-device", mac); err == nil || !strings.Contains(err.Error(), "no readable IRK") {
			t.Fatalf("expected no readable IRK error for %s, got: %v", mac, err)
		}
		afterReject, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(beforeReject, afterReject) {
			t.Fatalf("config modified after rejecting %s", mac)
		}
	}

	raw, err = runCLI(t, "ui-apply", "-config", cfgPath, "-bt-config", btPath, "-clear-device")
	if err != nil {
		t.Fatal(err)
	}
	st = decodeUIState(t, raw)
	if st.Config.SelectedAddress != "" || st.Config.CustomTarget || st.Config.IRKCount != 0 || st.Config.IdentityMACCount != 0 || st.Config.AutoHotspot || !st.Config.StopHotspotOnWifi {
		t.Fatalf("unexpected state after clear: %+v", st.Config)
	}

	badInvocations := [][]string{
		{"ui-apply", "-config", cfgPath, "-bt-config", btPath},
		{"ui-apply", "-config", cfgPath, "-bt-config", btPath, "-clear-device=false"},
		{"ui-apply", "-config", cfgPath, "-bt-config", btPath, "-select-device", "AA:BB:CC:DD:EE:01", "-clear-device"},
		{"ui-apply", "-config", cfgPath, "-bt-config", btPath, "-select-device", "not-a-mac"},
		{"ui-apply", "-config", cfgPath, "-bt-config", btPath, "-select-device", "AA:BB:CC:DD:EE:99"},
		{"ui-apply", "-config", cfgPath, "-bt-config", missingBT, "-select-device", "AA:BB:CC:DD:EE:01"},
	}
	for _, args := range badInvocations {
		if _, err := runCLI(t, args...); err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
}
