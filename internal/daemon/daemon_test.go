package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"nearspot/internal/appleble"
	"nearspot/internal/config"
	"nearspot/internal/state"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct{ now time.Time }

func (f fakeClock) Now() time.Time                       { return f.now }
func (f fakeClock) After(time.Duration) <-chan time.Time { return nil }

type inspectorFunc func(context.Context) (state.EnvSnapshot, error)

func (f inspectorFunc) Inspect(c context.Context) (state.EnvSnapshot, error) { return f(c) }

type scannerFunc func(context.Context, config.Config, time.Duration, func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error)

func (f scannerFunc) Scan(c context.Context, cfg config.Config, d time.Duration, enough func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error) {
	return f(c, cfg, d, enough)
}

type hotspotFunc func(context.Context, config.Config) error

func (f hotspotFunc) StartHotspot(c context.Context, cfg config.Config) error { return f(c, cfg) }
func (f hotspotFunc) StopHotspot(context.Context, config.Config) error        { return nil }

type fakeHotspot struct {
	start func(context.Context, config.Config) error
	stop  func(context.Context, config.Config) error
}

func (f fakeHotspot) StartHotspot(c context.Context, cfg config.Config) error {
	if f.start == nil {
		return nil
	}
	return f.start(c, cfg)
}
func (f fakeHotspot) StopHotspot(c context.Context, cfg config.Config) error {
	if f.stop == nil {
		return nil
	}
	return f.stop(c, cfg)
}
func fixture(t *testing.T) (*Daemon, config.Config) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.conf")
	if e := os.WriteFile(path, []byte("data_dir="+dir+"\nirks=ec0234a357c8ad05341010a60a397d9b\nwifi_disconnect_grace_seconds=2\n"), 0600); e != nil {
		t.Fatal(e)
	}
	c, e := config.Load(path)
	if e != nil {
		t.Fatal(e)
	}
	d := &Daemon{ConfigPath: path, cfg: c, Clock: fakeClock{time.Unix(100, 0)}, Wake: make(Events, 1), m: state.New(policy(c))}
	d.m.Step(state.EnvSnapshot{Now: d.Clock.Now(), HasTargets: true, BluetoothEnabled: true})
	return d, c
}
func TestFinalInspection(t *testing.T) {
	for _, active := range []bool{false, true} {
		d, c := fixture(t)
		d.Inspector = inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
			return state.EnvSnapshot{BluetoothEnabled: true, HotspotActive: active}, nil
		})
		mac, _ := appleble.ParseMAC("70:81:94:0D:FB:AA")
		a := appleble.Advertisement{Address: mac, RSSI: -55, ManufacturerData: []byte{16, 0}}
		d.Scanner = scannerFunc(func(context.Context, config.Config, time.Duration, func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error) {
			return []appleble.Advertisement{a, a}, nil
		})
		calls := 0
		d.Hotspot = hotspotFunc(func(context.Context, config.Config) error { calls++; return nil })
		d.scan(context.Background(), c.ScanDuration)
		if (active && calls != 0) || (!active && calls != 1) || d.m.LastHitCount != 2 {
			t.Fatal(active, calls, d.m.Snapshot)
		}
	}
}
func TestWakeCancelsScan(t *testing.T) {
	d, c := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var mu sync.Mutex
	wifi := false
	started := make(chan struct{})
	d.Scanner = scannerFunc(func(ctx context.Context, _ config.Config, _ time.Duration, _ func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	d.Inspector = inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
		mu.Lock()
		defer mu.Unlock()
		return state.EnvSnapshot{WifiConnected: wifi, BluetoothEnabled: true}, nil
	})
	go func() { <-started; mu.Lock(); wifi = true; mu.Unlock(); d.Wake.(Events) <- struct{}{} }()
	d.scan(ctx, c.ScanDuration)
	if ctx.Err() != nil || d.m.Phase != state.PhasePausedWifi || d.m.BackoffIndex != 0 {
		t.Fatal(d.m.Snapshot)
	}
	a := d.m.Step(state.EnvSnapshot{Now: d.Clock.Now(), HasTargets: true, BluetoothEnabled: true})
	if a.WaitUntil != d.Clock.Now().Add(c.WifiDisconnectGrace) {
		t.Fatal(a)
	}
}
func TestReloadAndSnapshot(t *testing.T) {
	d, c := fixture(t)
	for _, tc := range []struct {
		text string
		bad  bool
	}{{"confirm_hits=3", false}, {"invalid", true}} {
		if e := os.WriteFile(d.ConfigPath, []byte("data_dir="+c.DataDir+"\n"+tc.text), 0600); e != nil {
			t.Fatal(e)
		}
		d.load(true)
		if d.cfg.ConfirmHits != 3 || (d.reloadError != "") != tc.bad {
			t.Fatal(d.cfg, d.reloadError)
		}
		if e := d.save(); e != nil {
			t.Fatal(e)
		}
		b, e := os.ReadFile(filepath.Join(c.DataDir, "runtime.json"))
		if e != nil || !json.Valid(b) {
			t.Fatal(string(b), e)
		}
		if _, e = os.Stat(filepath.Join(c.DataDir, "runtime.json.tmp")); !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
}

type timerRequest struct {
	duration time.Duration
	tick     chan time.Time
}
type manualClock struct {
	now   time.Time
	waits chan timerRequest
}

func (c *manualClock) Now() time.Time { return c.now }
func (c *manualClock) After(d time.Duration) <-chan time.Time {
	tick := make(chan time.Time, 1)
	c.waits <- timerRequest{d, tick}
	return tick
}
func TestEventLoopWifiRestartsBackoff(t *testing.T) {
	d, c := fixture(t)
	clock := &manualClock{now: time.Unix(100, 0), waits: make(chan timerRequest, 1)}
	d.Clock = clock
	var wifi atomic.Bool
	d.Inspector = inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
		return state.EnvSnapshot{BluetoothEnabled: true, WifiConnected: wifi.Load()}, nil
	})
	d.Scanner = scannerFunc(func(context.Context, config.Config, time.Duration, func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error) {
		return nil, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, c) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	wait := func(interval time.Duration, phase state.Phase, index int) timerRequest {
		t.Helper()
		select {
		case timer := <-clock.waits:
			var snapshot state.Snapshot
			data, err := os.ReadFile(filepath.Join(c.DataDir, "runtime.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(data, &snapshot); err != nil {
				t.Fatal(err)
			}
			if snapshot.BackoffIndex != index || snapshot.Phase != phase || timer.duration != interval {
				t.Fatalf("timer %s snapshot %+v", timer.duration, snapshot)
			}
			return timer
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return timerRequest{}
		}
	}
	for i := 0; i < 2; i++ {
		timer := wait(c.BackoffSchedule[i], state.PhaseScanning, i+1)
		clock.now = clock.now.Add(timer.duration)
		timer.tick <- clock.now
	}
	wait(c.BackoffSchedule[2], state.PhaseScanning, 3)
	wifi.Store(true)
	d.Wake.(Events) <- struct{}{}
	wait(c.IdlePollInterval, state.PhasePausedWifi, 0)
	wifi.Store(false)
	d.Wake.(Events) <- struct{}{}
	wait(c.WifiDisconnectGrace, state.PhaseScanning, 0)
}
func TestScanStopsAtConfirmHits(t *testing.T) {
	d, c := fixture(t)
	d.Inspector = inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
		return state.EnvSnapshot{BluetoothEnabled: true}, nil
	})
	mac, _ := appleble.ParseMAC("70:81:94:0D:FB:AA")
	a := appleble.Advertisement{Address: mac, RSSI: -55, ManufacturerData: []byte{16, 0}}
	frames := 0
	d.Scanner = scannerFunc(func(_ context.Context, _ config.Config, _ time.Duration, enough func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error) {
		var ads []appleble.Advertisement
		for range 50 {
			frames++
			ads = append(ads, a)
			if enough(ads) {
				break
			}
		}
		return ads, nil
	})
	calls := 0
	d.Hotspot = hotspotFunc(func(context.Context, config.Config) error { calls++; return nil })
	d.scan(context.Background(), c.ScanDuration)
	if frames != c.ConfirmHits || calls != 1 {
		t.Fatal(frames, calls)
	}
}
func TestDefaultConfigScansImmediatelyAfterWifiDrops(t *testing.T) {
	m := state.New(policy(config.Default()))
	now := time.Unix(100, 0)
	m.Step(state.EnvSnapshot{Now: now, HasTargets: true, BluetoothEnabled: true, WifiConnected: true})
	if a := m.Step(state.EnvSnapshot{Now: now, HasTargets: true, BluetoothEnabled: true}); a.Kind != state.ActionScan {
		t.Fatal(a)
	}
}
func TestPausedBluetoothOffCapsPollDelay(t *testing.T) {
	d, c := fixture(t)
	clock := &manualClock{now: time.Unix(100, 0), waits: make(chan timerRequest, 1)}
	d.Clock = clock
	d.Inspector = inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
		return state.EnvSnapshot{BluetoothEnabled: false}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, c) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	select {
	case timer := <-clock.waits:
		if timer.duration != 30*time.Second {
			t.Fatalf("got %s want 30s", timer.duration)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
func TestWakeSettlesDelayedEnvChange(t *testing.T) {
	d, c := fixture(t)
	clock := &manualClock{now: time.Unix(100, 0), waits: make(chan timerRequest, 1)}
	d.Clock = clock
	var hotspot atomic.Bool
	hotspot.Store(true)
	d.Inspector = inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
		return state.EnvSnapshot{BluetoothEnabled: true, WifiConnected: true, HotspotActive: hotspot.Load()}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, c) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	next := func(want time.Duration) timerRequest {
		t.Helper()
		select {
		case tr := <-clock.waits:
			if tr.duration != want {
				t.Fatalf("got wait %s want %s", tr.duration, want)
			}
			return tr
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return timerRequest{}
		}
	}
	next(c.IdlePollInterval)
	d.Wake.(Events) <- struct{}{}
	tr := next(250 * time.Millisecond)
	hotspot.Store(false)
	clock.now = clock.now.Add(tr.duration)
	tr.tick <- clock.now
	next(c.IdlePollInterval)
	if d.m.Phase != state.PhasePausedWifi {
		t.Fatalf("got phase %s want %s", d.m.Phase, state.PhasePausedWifi)
	}
}

func TestStopHotspotOnWifiSettlesWithoutSpamAndRetriesAfterBackoff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.conf")
	if err := os.WriteFile(path, []byte("data_dir="+dir+"\nauto_hotspot=false\nstop_hotspot_on_wifi=true\nbackoff_seconds=5,10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := &manualClock{now: time.Unix(100, 0), waits: make(chan timerRequest, 1)}
	var wifi, hotspot atomic.Bool
	hotspot.Store(true)
	var stopCalls atomic.Int32
	var stopErr atomic.Pointer[error]
	d := &Daemon{
		ConfigPath: path,
		Clock:      clock,
		Wake:       make(Events, 1),
		Inspector: inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
			return state.EnvSnapshot{WifiConnected: wifi.Load(), HotspotActive: hotspot.Load(), BluetoothEnabled: true}, nil
		}),
		Hotspot: fakeHotspot{stop: func(context.Context, config.Config) error {
			stopCalls.Add(1)
			if p := stopErr.Load(); p != nil {
				return *p
			}
			return nil
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, c) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	next := func(want time.Duration) timerRequest {
		t.Helper()
		select {
		case tr := <-clock.waits:
			if tr.duration != want {
				t.Fatalf("got wait %s want %s (stopCalls=%d)", tr.duration, want, stopCalls.Load())
			}
			return tr
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return timerRequest{}
		}
	}

	next(c.IdlePollInterval)
	if stopCalls.Load() != 0 {
		t.Fatalf("unexpected stop call before wifi connected: %d", stopCalls.Load())
	}

	wifi.Store(true)
	d.Wake.(Events) <- struct{}{}
	tr := next(250 * time.Millisecond)
	if stopCalls.Load() != 1 {
		t.Fatalf("expected 1 stop call, got %d", stopCalls.Load())
	}
	clock.now = clock.now.Add(tr.duration)
	tr.tick <- clock.now

	tr = next(750 * time.Millisecond)
	if stopCalls.Load() != 1 {
		t.Fatalf("settle poll spammed StopHotspot: %d", stopCalls.Load())
	}
	clock.now = clock.now.Add(tr.duration)
	tr.tick <- clock.now

	tr = next(4 * time.Second)
	if stopCalls.Load() != 1 {
		t.Fatalf("second settle poll spammed StopHotspot: %d", stopCalls.Load())
	}

	boom := errors.New("softap busy")
	stopErr.Store(&boom)
	clock.now = clock.now.Add(tr.duration)
	tr.tick <- clock.now
	tr = next(10 * time.Second)
	if stopCalls.Load() != 2 {
		t.Fatalf("expected retry after backoff, got %d", stopCalls.Load())
	}

	var snap state.Snapshot
	data, err := os.ReadFile(filepath.Join(dir, "runtime.json"))
	if err != nil || json.Unmarshal(data, &snap) != nil {
		t.Fatal(string(data), err)
	}
	if snap.Phase != state.PhasePausedDisabled || !snap.Inspected || snap.LastError != "softap busy" || snap.LastStopHotspotAt != time.Unix(100, 0) {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	hotspot.Store(false)
	d.Wake.(Events) <- struct{}{}
	next(c.IdlePollInterval)
	if stopCalls.Load() != 2 {
		t.Fatalf("unexpected stop call after hotspot stopped: %d", stopCalls.Load())
	}
}

func TestDisabledSkipsInspectAndReloadToggles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.conf")
	writeCfg := func(auto, stop bool) {
		t.Helper()
		if _, err := config.UpdateFile(path, config.Patch{AutoHotspot: &auto, StopHotspotOnWifi: &stop}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte("data_dir="+dir+"\nirks=ec0234a357c8ad05341010a60a397d9b\nauto_hotspot=false\nstop_hotspot_on_wifi=false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := &manualClock{now: time.Unix(200, 0), waits: make(chan timerRequest, 1)}
	reload := make(chan bool, 1)
	var inspectCalls, stopCalls atomic.Int32
	d := &Daemon{
		ConfigPath: path,
		Clock:      clock,
		Wake:       make(Events, 1),
		Reload:     reload,
		Inspector: inspectorFunc(func(context.Context) (state.EnvSnapshot, error) {
			inspectCalls.Add(1)
			return state.EnvSnapshot{WifiConnected: true, HotspotActive: true, BluetoothEnabled: true}, nil
		}),
		Hotspot: fakeHotspot{stop: func(context.Context, config.Config) error {
			stopCalls.Add(1)
			return nil
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, c) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	readSnap := func() state.Snapshot {
		t.Helper()
		var s state.Snapshot
		b, err := os.ReadFile(filepath.Join(dir, "runtime.json"))
		if err != nil || json.Unmarshal(b, &s) != nil {
			t.Fatal(string(b), err)
		}
		return s
	}

	<-clock.waits
	if inspectCalls.Load() != 0 {
		t.Fatalf("expected Inspect skipped when both features disabled, got %d", inspectCalls.Load())
	}
	if s := readSnap(); s.Phase != state.PhasePausedDisabled || s.Inspected {
		t.Fatalf("unexpected snapshot: %+v", s)
	}

	writeCfg(false, true)
	reload <- true
	tr := <-clock.waits
	if tr.duration != 250*time.Millisecond || inspectCalls.Load() == 0 || stopCalls.Load() != 1 {
		t.Fatalf("expected reload to enable stop_hotspot_on_wifi: wait=%s inspect=%d stop=%d", tr.duration, inspectCalls.Load(), stopCalls.Load())
	}
	if s := readSnap(); s.Phase != state.PhasePausedDisabled || !s.Inspected {
		t.Fatalf("unexpected snapshot after reload: %+v", s)
	}

	writeCfg(true, false)
	reload <- true
	<-clock.waits
	if s := readSnap(); s.Phase != state.PhasePausedHotspot || !s.Inspected || stopCalls.Load() != 1 {
		t.Fatalf("expected PhasePausedHotspot without stopping hotspot: %+v stops=%d", s, stopCalls.Load())
	}
}
