package state

import (
	"errors"
	"testing"
	"time"
)

func TestTransitions(t *testing.T) {
	s := time.Second
	m := New(Policy{s, []time.Duration{s, 2 * s, 3 * s}, s, 5 * s, 4 * s})
	e := EnvSnapshot{Now: time.Unix(0, 0), BluetoothEnabled: true}
	check := func(p Phase, k ActionKind) {
		t.Helper()
		a := m.Step(e)
		if m.Phase != p || a.Kind != k {
			t.Fatal(m.Snapshot, a)
		}
	}
	check(PhasePausedNoTarget, ActionWait)
	e.HasTargets = true
	check(PhaseScanning, ActionScan)
	for _, d := range []time.Duration{s, 2 * s, 3 * s, 3 * s} {
		m.OnScanResult(e.Now, ScanOutcome{})
		if m.NextScanAt.Sub(e.Now) != d {
			t.Fatal(m.Snapshot)
		}
		check(PhaseScanning, ActionWait)
		e.Now = m.NextScanAt
		check(PhaseScanning, ActionScan)
	}
	e.WifiConnected = true
	check(PhasePausedWifi, ActionWait)
	e.WifiConnected = false
	check(PhaseScanning, ActionWait)
	if m.BackoffIndex != 0 || m.NextScanAt.Sub(e.Now) != s {
		t.Fatal(m.Snapshot)
	}
	e.Now = m.NextScanAt
	check(PhaseScanning, ActionScan)
	m.OnScanResult(e.Now, ScanOutcome{Canceled: true})
	if m.BackoffIndex != 0 {
		t.Fatal(m.Snapshot)
	}
	e.HotspotActive = true
	check(PhasePausedHotspot, ActionWait)
	e.HotspotActive = false
	check(PhaseCooldown, ActionWait)
	if m.CooldownReason != CooldownHotspotOff {
		t.Fatal(m.Snapshot)
	}
	e.WifiConnected = true
	check(PhasePausedWifi, ActionWait)
	e.WifiConnected = false
	check(PhaseScanning, ActionWait)
	m.ForceWake(e.Now)
	check(PhaseScanning, ActionScan)
	m.OnTriggerResult(e.Now, errors.New("fail"))
	check(PhaseCooldown, ActionWait)
	e.Now = m.CooldownUntil
	check(PhaseScanning, ActionScan)
	if m.BackoffIndex != 1 {
		t.Fatal(m.Snapshot)
	}
	m.OnTriggerResult(e.Now, nil)
	check(PhaseCooldown, ActionWait)
	m.ForceWake(e.Now)
	check(PhaseScanning, ActionScan)
	e.BluetoothEnabled = false
	check(PhasePausedBluetoothOff, ActionWait)
	e.BluetoothEnabled = true
	check(PhaseScanning, ActionScan)
}

func TestHotspotPausedWithWifiDoesNotEnterHotspotOffCooldown(t *testing.T) {
	s := time.Second
	m := New(Policy{s, []time.Duration{s}, 0, 60 * s, 120 * s})
	now := time.Unix(100, 0)
	m.Step(EnvSnapshot{Now: now, HasTargets: true, WifiConnected: true, HotspotActive: true, BluetoothEnabled: true})
	if m.Phase != PhasePausedHotspot {
		t.Fatal(m.Snapshot)
	}
	a := m.Step(EnvSnapshot{Now: now, HasTargets: true, WifiConnected: false, HotspotActive: false, BluetoothEnabled: true})
	if m.Phase != PhaseScanning || a.Kind != ActionScan {
		t.Fatal(m.Snapshot, a)
	}
}
