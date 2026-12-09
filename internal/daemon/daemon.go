package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"nearspot/internal/appleble"
	"nearspot/internal/config"
	"nearspot/internal/state"
	"os"
	"path/filepath"
	"time"
)

type Inspector interface {
	Inspect(context.Context) (state.EnvSnapshot, error)
}
type Scanner interface {
	Scan(ctx context.Context, c config.Config, d time.Duration, enough func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error)
}
type Hotspot interface {
	StartHotspot(context.Context, config.Config) error
	StopHotspot(context.Context, config.Config) error
}
type WakeSource interface{ Events() <-chan struct{} }
type Events chan struct{}

func (e Events) Events() <-chan struct{} { return e }

type Clock interface {
	Now() time.Time
	After(time.Duration) <-chan time.Time
}
type RealClock struct{}

func (RealClock) Now() time.Time                         { return time.Now() }
func (RealClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

type Daemon struct {
	Inspector   Inspector
	Scanner     Scanner
	Hotspot     Hotspot
	Wake        WakeSource
	Clock       Clock
	ConfigPath  string
	Reload      <-chan bool
	cfg         config.Config
	m           *state.Machine
	mtime       time.Time
	reloadError string
}

func policy(c config.Config) state.Policy {
	return state.Policy{ScanDuration: c.ScanDuration, BackoffSchedule: c.BackoffSchedule, WifiDisconnectGrace: c.WifiDisconnectGrace, TriggerCooldown: c.TriggerCooldown, HotspotOffCooldown: c.HotspotOffCooldown, AutoHotspot: c.AutoHotspot, StopHotspotOnWifi: c.StopHotspotOnWifi}
}
func (d *Daemon) load(force bool) {
	st, e := os.Stat(d.ConfigPath)
	if e == nil {
		if !force && st.ModTime().Equal(d.mtime) {
			return
		}
		d.mtime = st.ModTime()
		var c config.Config
		c, e = config.Load(d.ConfigPath)
		if e == nil && c.DataDir != d.cfg.DataDir {
			e = errors.New("restart required to change data_dir")
		}
		if e == nil {
			d.cfg = c
			if writer, ok := log.Writer().(*Log); ok {
				writer.SetLimit(c.MaxLogBytes)
			}
			d.m.UpdatePolicy(policy(c))
			d.reloadError = ""
			return
		}
	}
	d.reloadError = e.Error()
}
func (d *Daemon) inspect(ctx context.Context) (state.EnvSnapshot, error) {
	if (!d.cfg.AutoHotspot || !d.cfg.HasTargets()) && !d.cfg.StopHotspotOnWifi {
		return state.EnvSnapshot{Now: d.Clock.Now(), HasTargets: d.cfg.HasTargets(), Inspected: false}, nil
	}
	e, err := d.Inspector.Inspect(ctx)
	e.Now = d.Clock.Now()
	e.HasTargets = d.cfg.HasTargets()
	e.Inspected = err == nil
	return e, err
}
func persist(path string, v state.Snapshot) error {
	f, e := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer os.Remove(path + ".tmp")
	e = json.NewEncoder(f).Encode(v)
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return os.Rename(path+".tmp", path)
}
func (d *Daemon) save() error {
	s := d.m.Snapshot
	if d.reloadError != "" {
		s.LastError = d.reloadError
	}
	return persist(filepath.Join(d.cfg.DataDir, "runtime.json"), s)
}
func (d *Daemon) Run(ctx context.Context, c config.Config) error {
	d.cfg = c
	d.m = state.New(policy(c))
	if st, e := os.Stat(d.ConfigPath); e == nil {
		d.mtime = st.ModTime()
	}
	var (
		settle                []time.Duration
		prevWifi, prevHotspot bool
		havePrev, woke        bool
	)
	for ctx.Err() == nil {
		d.load(false)
		env, e := d.inspect(ctx)
		var a state.Action
		if e == nil {
			changed := !havePrev || env.WifiConnected != prevWifi || env.HotspotActive != prevHotspot
			prevWifi, prevHotspot, havePrev = env.WifiConnected, env.HotspotActive, true
			a = d.m.Step(env)
			if changed || a.Kind == state.ActionScan {
				settle = nil
			} else if woke {
				settle = []time.Duration{250 * time.Millisecond, 750 * time.Millisecond}
			}
		} else {
			d.m.LastError = e.Error()
			settle = nil
		}
		woke = false
		if e = d.save(); e != nil {
			return e
		}
		if a.Kind == state.ActionScan {
			d.scan(ctx, a.ScanDuration)
			havePrev = false
			continue
		}
		if a.Kind == state.ActionStopHotspot {
			stopErr := d.Hotspot.StopHotspot(ctx, d.cfg)
			if ctx.Err() != nil {
				return nil
			}
			a.WaitUntil = d.m.OnStopHotspotResult(d.Clock.Now(), stopErr)
			if stopErr == nil {
				settle = []time.Duration{250 * time.Millisecond, 750 * time.Millisecond}
			} else {
				settle = nil
			}
			if e = d.save(); e != nil {
				return e
			}
		}
		delay := d.cfg.IdlePollInterval
		if d.m.Phase == state.PhasePausedBluetoothOff {
			delay = min(delay, 30*time.Second)
		}
		if !a.WaitUntil.IsZero() {
			delay = max(0, min(delay, a.WaitUntil.Sub(d.Clock.Now())))
		}
		if len(settle) > 0 {
			delay = min(delay, settle[0])
			settle = settle[1:]
		}
		select {
		case <-ctx.Done():
		case <-d.Wake.Events():
			woke = true
		case force := <-d.Reload:
			settle = nil
			d.load(true)
			if force {
				d.m.ForceWake(d.Clock.Now())
			}
		case <-d.Clock.After(delay):
		}
	}
	return nil
}
func (d *Daemon) scan(ctx context.Context, duration time.Duration) {
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		ads []appleble.Advertisement
		err error
	}
	done := make(chan result, 1)
	c := d.cfg
	matcher := appleble.NewMatcher(c.IRKs, c.IdentityMACs, c.ContinuityTypes, c.RSSIThreshold, c.ConfirmHits)
	enough := func(ads []appleble.Advertisement) bool { return matcher.Evaluate(ads).Matched }
	go func() { ads, e := d.Scanner.Scan(scanCtx, c, duration, enough); done <- result{ads, e} }()
	var r result
	canceled := false
loop:
	for {
		select {
		case r = <-done:
			break loop
		case <-ctx.Done():
			canceled = true
		case force := <-d.Reload:
			d.load(true)
			if force {
				d.m.ForceWake(d.Clock.Now())
			}
			canceled = true
		case <-d.Wake.Events():
			env, e := d.inspect(ctx)
			if e != nil || d.m.Step(env).Kind != state.ActionScan {
				canceled = true
			}
		}
		if canceled {
			cancel()
			r = <-done
			break
		}
	}
	v := matcher.Evaluate(r.ads)
	if c.Debug {
		log.Printf("scan frames=%d hits=%d canceled=%t", v.TotalFrames, v.HitCount, canceled)
	}
	d.m.OnScanResult(d.Clock.Now(), state.ScanOutcome{Matched: v.Matched, Canceled: canceled, SeenTarget: v.HasSeenTarget, BestRSSI: v.BestSeenRSSI, HitCount: v.HitCount, TotalFrames: v.TotalFrames, Err: r.err})
	if canceled || r.err != nil || !v.Matched || ctx.Err() != nil {
		return
	}
	d.load(false)
	c = d.cfg
	v = appleble.NewMatcher(c.IRKs, c.IdentityMACs, c.ContinuityTypes, c.RSSIThreshold, c.ConfirmHits).Evaluate(r.ads)
	env, e := d.inspect(ctx)
	if e != nil {
		d.m.OnTriggerResult(d.Clock.Now(), e)
		return
	}
	if !v.Matched {
		d.m.OnScanResult(d.Clock.Now(), state.ScanOutcome{SeenTarget: v.HasSeenTarget, BestRSSI: v.BestSeenRSSI, HitCount: v.HitCount, TotalFrames: v.TotalFrames})
		return
	}
	if d.m.Step(env).Kind == state.ActionScan {
		e = d.Hotspot.StartHotspot(ctx, c)
		d.m.OnTriggerResult(d.Clock.Now(), e)
	}
}
