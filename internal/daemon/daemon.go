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
	Scan(context.Context, config.Config, time.Duration) ([]appleble.Advertisement, error)
}
type Hotspot interface {
	StartHotspot(context.Context, config.Config) error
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
	return state.Policy{ScanDuration: c.ScanDuration, BackoffSchedule: c.BackoffSchedule, WifiDisconnectGrace: c.WifiDisconnectGrace, TriggerCooldown: c.TriggerCooldown, HotspotOffCooldown: c.HotspotOffCooldown}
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
	if !d.cfg.HasTargets() {
		return state.EnvSnapshot{Now: d.Clock.Now()}, nil
	}
	e, err := d.Inspector.Inspect(ctx)
	e.Now = d.Clock.Now()
	e.HasTargets = d.cfg.HasTargets()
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
	for ctx.Err() == nil {
		d.load(false)
		env, e := d.inspect(ctx)
		var a state.Action
		if e == nil {
			a = d.m.Step(env)
		} else {
			d.m.LastError = e.Error()
		}
		if e = d.save(); e != nil {
			return e
		}
		if a.Kind == state.ActionScan {
			d.scan(ctx, a.ScanDuration)
			continue
		}
		delay := d.cfg.IdlePollInterval
		if !a.WaitUntil.IsZero() {
			delay = max(0, min(delay, a.WaitUntil.Sub(d.Clock.Now())))
		}
		select {
		case <-ctx.Done():
		case <-d.Wake.Events():
		case force := <-d.Reload:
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
	go func() { ads, e := d.Scanner.Scan(scanCtx, c, duration); done <- result{ads, e} }()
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
	v := appleble.NewMatcher(c.IRKs, c.IdentityMACs, c.ContinuityTypes, c.RSSIThreshold, c.ConfirmHits).Evaluate(r.ads)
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
