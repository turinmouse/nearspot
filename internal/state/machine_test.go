package state

import (
	"errors"
	"testing"
	"time"
)

func TestTransitions(t *testing.T) {
	s := time.Second
	m := New(Policy{
		ScanDuration:        s,
		BackoffSchedule:     []time.Duration{s, 2 * s, 3 * s},
		WifiDisconnectGrace: s,
		TriggerCooldown:     5 * s,
		HotspotOffCooldown:  4 * s,
		AutoHotspot:         true,
	})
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
	m := New(Policy{
		ScanDuration:       s,
		BackoffSchedule:    []time.Duration{s},
		TriggerCooldown:    60 * s,
		HotspotOffCooldown: 120 * s,
		AutoHotspot:        true,
	})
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

func TestPausedDisabledPriorityAndInspected(t *testing.T) {
	s := time.Second
	m := New(Policy{ScanDuration: s, BackoffSchedule: []time.Duration{s}, AutoHotspot: false})
	a := m.Step(EnvSnapshot{Now: time.Unix(10, 0), HasTargets: false, WifiConnected: true, HotspotActive: true, BluetoothEnabled: false, Inspected: false})
	if m.Phase != PhasePausedDisabled || a.Kind != ActionWait || m.Inspected {
		t.Fatal(m.Snapshot, a)
	}
	a = m.Step(EnvSnapshot{Now: time.Unix(11, 0), HasTargets: true, BluetoothEnabled: true, Inspected: true})
	if m.Phase != PhasePausedDisabled || a.Kind != ActionWait || !m.Inspected {
		t.Fatal(m.Snapshot, a)
	}
}

func TestStopHotspotOnWifiAcrossPauseModes(t *testing.T) {
	s := time.Second
	cases := []struct {
		name        string
		autoHotspot bool
		hasTargets  bool
		wantPhase   Phase
	}{
		{"enabled_with_target", true, true, PhasePausedHotspot},
		{"disabled_with_target", false, true, PhasePausedDisabled},
		{"enabled_no_target", true, false, PhasePausedNoTarget},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New(Policy{
				ScanDuration:      s,
				BackoffSchedule:   []time.Duration{5 * s, 10 * s},
				AutoHotspot:       tc.autoHotspot,
				StopHotspotOnWifi: true,
			})
			now := time.Unix(100, 0)
			a := m.Step(EnvSnapshot{Now: now, HasTargets: tc.hasTargets, WifiConnected: true, HotspotActive: true, BluetoothEnabled: true, Inspected: true})
			if a.Kind != ActionStopHotspot || m.Phase != tc.wantPhase {
				t.Fatalf("got action %+v phase %s, want stop_hotspot %s", a, m.Phase, tc.wantPhase)
			}
		})
	}
}

func TestStopHotspotBackoffAndReset(t *testing.T) {
	s := time.Second
	pol := Policy{
		ScanDuration:       s,
		BackoffSchedule:    []time.Duration{5 * s, 10 * s, 20 * s},
		HotspotOffCooldown: 120 * s,
		AutoHotspot:        true,
		StopHotspotOnWifi:  true,
	}
	m := New(pol)
	now := time.Unix(100, 0)
	both := func(ts time.Time) EnvSnapshot {
		return EnvSnapshot{Now: ts, HasTargets: true, WifiConnected: true, HotspotActive: true, BluetoothEnabled: true, Inspected: true}
	}

	if a := m.Step(both(now)); a.Kind != ActionStopHotspot {
		t.Fatal(a)
	}
	until := m.OnStopHotspotResult(now, nil)
	if until != now.Add(5*s) || m.LastStopHotspotAt != now || m.LastError != "" {
		t.Fatal(until, m.Snapshot)
	}
	if a := m.Step(both(now.Add(250 * time.Millisecond))); a.Kind != ActionWait || a.WaitUntil != until {
		t.Fatal(a)
	}

	now = until
	if a := m.Step(both(now)); a.Kind != ActionStopHotspot {
		t.Fatal(a)
	}
	until = m.OnStopHotspotResult(now, errors.New("tether busy"))
	if until != now.Add(10*s) || m.LastError != "tether busy" || m.LastStopHotspotAt != time.Unix(100, 0) {
		t.Fatal(until, m.Snapshot)
	}

	polShort := pol
	polShort.BackoffSchedule = []time.Duration{2 * s, 4 * s}
	m.UpdatePolicy(polShort)
	now = until
	if a := m.Step(both(now)); a.Kind != ActionStopHotspot {
		t.Fatal(a)
	}
	until = m.OnStopHotspotResult(now, nil)
	if until != now.Add(4*s) || m.LastError != "" || m.LastStopHotspotAt != now {
		t.Fatal(until, m.Snapshot)
	}

	m.ForceWake(now.Add(s))
	if a := m.Step(both(now.Add(s))); a.Kind != ActionStopHotspot {
		t.Fatal(a)
	}
	if until = m.OnStopHotspotResult(now.Add(s), nil); until != now.Add(3*s) {
		t.Fatalf("expected reset to first backoff 2s, got %s", until.Sub(now.Add(s)))
	}

	polOff := pol
	polOff.StopHotspotOnWifi = false
	m.UpdatePolicy(polOff)
	if a := m.Step(both(now.Add(2 * s))); a.Kind != ActionWait || !a.WaitUntil.IsZero() {
		t.Fatal(a)
	}
	m.UpdatePolicy(pol)
	if a := m.Step(both(now.Add(2 * s))); a.Kind != ActionStopHotspot {
		t.Fatal(a)
	}
	m.OnStopHotspotResult(now.Add(2*s), nil)

	tDrop := now.Add(3 * s)
	m.Step(EnvSnapshot{Now: tDrop, HasTargets: true, WifiConnected: false, HotspotActive: true, BluetoothEnabled: true, Inspected: true})
	if a := m.Step(both(tDrop)); a.Kind != ActionStopHotspot {
		t.Fatalf("expected immediate stop after !WifiConnected reset, got %+v", a)
	}
	m.OnStopHotspotResult(tDrop, nil)

	m.Step(EnvSnapshot{Now: tDrop.Add(s), HasTargets: true, WifiConnected: true, HotspotActive: false, BluetoothEnabled: true, Inspected: true})
	if m.Phase != PhasePausedWifi {
		t.Fatal(m.Snapshot)
	}
	a := m.Step(EnvSnapshot{Now: tDrop.Add(2 * s), HasTargets: true, WifiConnected: false, HotspotActive: false, BluetoothEnabled: true, Inspected: true})
	if m.Phase != PhaseScanning || a.Kind != ActionScan {
		t.Fatalf("expected immediate scan with no HotspotOffCooldown, got %+v %+v", m.Snapshot, a)
	}
}
