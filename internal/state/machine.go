package state

import "time"

type Phase string

const (
	PhaseInit               Phase = "init"
	PhasePausedDisabled     Phase = "paused_disabled"
	PhasePausedNoTarget     Phase = "paused_no_target"
	PhasePausedHotspot      Phase = "paused_hotspot"
	PhasePausedWifi         Phase = "paused_wifi"
	PhasePausedBluetoothOff Phase = "paused_bluetooth_off"
	PhaseScanning           Phase = "scanning"
	PhaseCooldown           Phase = "cooldown"
)

type CooldownReason string

const (
	CooldownNone           CooldownReason = ""
	CooldownTriggerSuccess CooldownReason = "trigger_success"
	CooldownTriggerFailed  CooldownReason = "trigger_failed"
	CooldownHotspotOff     CooldownReason = "hotspot_off"
)

type Policy struct {
	ScanDuration                                             time.Duration
	BackoffSchedule                                          []time.Duration
	WifiDisconnectGrace, TriggerCooldown, HotspotOffCooldown time.Duration
	AutoHotspot, StopHotspotOnWifi                           bool
}
type EnvSnapshot struct {
	Now                                                                   time.Time
	HasTargets, WifiConnected, HotspotActive, BluetoothEnabled, Inspected bool
}
type ActionKind string

const (
	ActionWait        ActionKind = "wait"
	ActionScan        ActionKind = "scan"
	ActionStopHotspot ActionKind = "stop_hotspot"
)

type Action struct {
	Kind         ActionKind
	WaitUntil    time.Time
	ScanDuration time.Duration
}
type ScanOutcome struct {
	Matched, Canceled, SeenTarget   bool
	BestRSSI, HitCount, TotalFrames int
	Err                             error
}
type Snapshot struct {
	Phase                                                     Phase
	CooldownReason                                            CooldownReason
	BackoffIndex                                              int
	CurrentIntervalSeconds                                    int
	NextScanAt, CooldownUntil, LastScanAt                     time.Time
	LastScanFrames                                            int
	LastSeenTarget                                            bool
	LastSeenRSSI, LastHitCount                                int
	LastTriggerAt, LastStopHotspotAt                          time.Time
	LastError                                                 string
	WifiConnected, HotspotActive, BluetoothEnabled, Inspected bool
	UpdatedAt                                                 time.Time
}
type Machine struct {
	Snapshot
	policy           Policy
	stopBackoffIndex int
	nextStopAt       time.Time
}

func New(p Policy) *Machine { m := &Machine{}; m.Phase = PhaseInit; m.UpdatePolicy(p); return m }
func (m *Machine) UpdatePolicy(p Policy) {
	if len(p.BackoffSchedule) == 0 {
		p.BackoffSchedule = []time.Duration{time.Second}
	}
	m.policy = p
	m.index(m.BackoffIndex)
	m.stopBackoffIndex = min(m.stopBackoffIndex, len(p.BackoffSchedule)-1)
	if !p.StopHotspotOnWifi {
		m.clearStop()
	}
}
func (m *Machine) clearStop() { m.stopBackoffIndex = 0; m.nextStopAt = time.Time{} }
func (m *Machine) index(i int) {
	m.BackoffIndex = min(i, len(m.policy.BackoffSchedule)-1)
	m.CurrentIntervalSeconds = int(m.policy.BackoffSchedule[m.BackoffIndex] / time.Second)
}
func (m *Machine) advance() time.Duration {
	d := m.policy.BackoffSchedule[m.BackoffIndex]
	m.index(m.BackoffIndex + 1)
	return d
}
func (m *Machine) clearCooldown() { m.CooldownReason = CooldownNone; m.CooldownUntil = time.Time{} }
func (m *Machine) cool(reason CooldownReason, until time.Time) {
	m.Phase = PhaseCooldown
	m.CooldownReason = reason
	m.CooldownUntil = until
	m.NextScanAt = until
}
func (m *Machine) Step(e EnvSnapshot) Action {
	wasWifi := m.WifiConnected
	m.UpdatedAt = e.Now
	m.WifiConnected = e.WifiConnected
	m.HotspotActive = e.HotspotActive
	m.BluetoothEnabled = e.BluetoothEnabled
	m.Inspected = e.Inspected
	var pause Phase
	switch {
	case !m.policy.AutoHotspot:
		pause = PhasePausedDisabled
	case !e.HasTargets:
		pause = PhasePausedNoTarget
	case e.HotspotActive:
		pause = PhasePausedHotspot
	case e.WifiConnected:
		pause = PhasePausedWifi
	case !e.BluetoothEnabled:
		pause = PhasePausedBluetoothOff
	}
	if m.policy.StopHotspotOnWifi && e.WifiConnected && e.HotspotActive {
		m.Phase = pause
		m.index(0)
		m.clearCooldown()
		m.NextScanAt = time.Time{}
		if m.nextStopAt.IsZero() || !e.Now.Before(m.nextStopAt) {
			return Action{Kind: ActionStopHotspot}
		}
		return Action{Kind: ActionWait, WaitUntil: m.nextStopAt}
	}
	m.clearStop()
	if pause != "" {
		m.Phase = pause
		m.index(0)
		m.clearCooldown()
		m.NextScanAt = time.Time{}
		return Action{Kind: ActionWait}
	}
	switch m.Phase {
	case PhasePausedHotspot:
		if wasWifi {
			m.NextScanAt = e.Now.Add(m.policy.WifiDisconnectGrace)
		} else if d := m.policy.HotspotOffCooldown; d > 0 {
			m.cool(CooldownHotspotOff, e.Now.Add(d))
			return Action{Kind: ActionWait, WaitUntil: m.CooldownUntil}
		} else {
			m.NextScanAt = e.Now
		}
	case PhasePausedWifi:
		m.NextScanAt = e.Now.Add(m.policy.WifiDisconnectGrace)
	case PhaseCooldown:
		if e.Now.Before(m.CooldownUntil) {
			return Action{Kind: ActionWait, WaitUntil: m.CooldownUntil}
		}
		if m.CooldownReason != CooldownTriggerFailed {
			m.index(0)
		}
		m.clearCooldown()
		m.NextScanAt = e.Now
	case PhaseScanning:
	default:
		m.NextScanAt = e.Now
	}
	m.Phase = PhaseScanning
	if e.Now.Before(m.NextScanAt) {
		return Action{Kind: ActionWait, WaitUntil: m.NextScanAt}
	}
	return Action{Kind: ActionScan, ScanDuration: m.policy.ScanDuration}
}
func (m *Machine) OnScanResult(now time.Time, o ScanOutcome) {
	m.UpdatedAt = now
	m.LastScanAt = now
	m.LastScanFrames = o.TotalFrames
	m.LastSeenTarget = o.SeenTarget
	m.LastSeenRSSI = o.BestRSSI
	m.LastHitCount = o.HitCount
	if o.Canceled {
		if m.Phase == PhaseScanning {
			m.NextScanAt = now
		}
		return
	}
	m.LastError = ""
	if o.Err != nil {
		m.LastError = o.Err.Error()
	}
	if o.Err != nil || !o.Matched {
		m.NextScanAt = now.Add(m.advance())
	}
}
func (m *Machine) OnTriggerResult(now time.Time, err error) {
	m.UpdatedAt = now
	if err != nil {
		m.LastError = err.Error()
		m.cool(CooldownTriggerFailed, now.Add(m.advance()))
		return
	}
	m.LastError = ""
	m.LastTriggerAt = now
	m.index(0)
	m.cool(CooldownTriggerSuccess, now.Add(m.policy.TriggerCooldown))
}
func (m *Machine) OnStopHotspotResult(now time.Time, err error) time.Time {
	m.UpdatedAt = now
	d := m.policy.BackoffSchedule[m.stopBackoffIndex]
	m.stopBackoffIndex = min(m.stopBackoffIndex+1, len(m.policy.BackoffSchedule)-1)
	m.nextStopAt = now.Add(d)
	if err != nil {
		m.LastError = err.Error()
	} else {
		m.LastError = ""
		m.LastStopHotspotAt = now
	}
	return m.nextStopAt
}
func (m *Machine) ForceWake(now time.Time) {
	m.index(0)
	m.clearStop()
	if m.Phase == PhaseCooldown {
		m.Phase = PhaseScanning
		m.clearCooldown()
	}
	if m.Phase == PhaseScanning {
		m.NextScanAt = now
	}
}
