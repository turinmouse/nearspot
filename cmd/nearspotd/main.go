package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"nearspot/internal/android"
	"nearspot/internal/appleble"
	"nearspot/internal/config"
	"nearspot/internal/daemon"
	"nearspot/internal/state"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

var version = "v0.1.0"

func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected daemon, status, scan-once, discover-irk, check-rpa, tether-start, tether-stop or version")
	}
	cmd := args[0]
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	path := f.String("config", "/data/adb/nearspot/config.conf", "configuration path")
	raw := f.Bool("json", false, "JSON status")
	duration := f.Duration("duration", 0, "scan duration")
	bt := f.String("bt-config", "", "Bluetooth configuration path")
	irk := f.String("irk", "", "IRK")
	mac := f.String("mac", "", "advertising address")
	if e := f.Parse(args[1:]); e != nil {
		return e
	}
	switch cmd {
	case "version":
		fmt.Println(version)
		return nil
	case "discover-irk":
		var paths []string
		if *bt != "" {
			paths = []string{*bt}
		}
		ds, p, e := appleble.DiscoverBondedDevices(paths)
		if e != nil {
			return e
		}
		fmt.Println(p)
		for _, d := range ds {
			key := "unavailable"
			if d.Encrypted {
				key = "encrypted"
			} else if d.HasIRK {
				key = fmt.Sprintf("%x", d.IRK)
			}
			fmt.Printf("%s\t%q\tirk=%s\n", d.Address, d.Name, key)
		}
		return nil
	case "check-rpa":
		k, e := appleble.ParseIRK(*irk)
		if e != nil {
			return e
		}
		a, e := appleble.ParseMAC(*mac)
		if e != nil {
			return e
		}
		if !appleble.ResolveRPA(k, a) {
			return errors.New("mismatch")
		}
		fmt.Println("match")
		return nil
	}
	c, e := config.Load(*path)
	if e != nil {
		if cmd != "status" {
			return e
		}
		fmt.Fprintln(os.Stderr, e)
		c = config.Default()
		c.DataDir = filepath.Dir(*path)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	sys := android.System{}
	b := new(android.BridgeRunner)
	lock := filepath.Join(c.DataDir, "daemon.lock")
	switch cmd {
	case "daemon":
		if e = os.MkdirAll(c.DataDir, 0700); e != nil {
			return e
		}
		l, e := android.AcquireLock(lock)
		if e != nil {
			return e
		}
		defer l.Release()
		log.SetOutput(&daemon.Log{Path: filepath.Join(c.DataDir, "nearspot.log"), MaxBytes: c.MaxLogBytes})
		w := make(daemon.Events, 1)
		go android.WatchNetwork(ctx, w)
		signals := make(chan os.Signal, 2)
		signal.Notify(signals, syscall.SIGHUP, syscall.SIGUSR1)
		defer signal.Stop(signals)
		reload := make(chan bool)
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case s := <-signals:
					select {
					case reload <- s == syscall.SIGUSR1:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
		d := daemon.Daemon{Inspector: sys, Scanner: b, Hotspot: b, Wake: w, Clock: daemon.RealClock{}, ConfigPath: *path, Reload: reload}
		return d.Run(ctx, c)
	case "status":
		running, e := android.LockHeld(lock)
		if e != nil {
			return e
		}
		var s state.Snapshot
		data, e := os.ReadFile(filepath.Join(c.DataDir, "runtime.json"))
		if e == nil {
			if e = json.Unmarshal(data, &s); e != nil {
				return e
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if *raw {
			return json.NewEncoder(os.Stdout).Encode(struct {
				state.Snapshot
				Running bool
			}{s, running})
		}
		phase := string(s.Phase)
		if phase == "" {
			phase = "uninitialized"
		}
		rssi := "none"
		if s.LastSeenTarget {
			rssi = fmt.Sprintf("%d", s.LastSeenRSSI)
		}
		fmt.Printf("running=%t phase=%s wifi=%t hotspot=%t bluetooth=%t backoff=%d hits=%d rssi=%s error=%q\n", running, phase, s.WifiConnected, s.HotspotActive, s.BluetoothEnabled, s.BackoffIndex, s.LastHitCount, rssi, s.LastError)
		return nil
	case "scan-once":
		d := *duration
		if d == 0 {
			d = c.ScanDuration
		}
		if d <= 0 || d > 30*time.Second {
			return errors.New("duration must be positive and at most 30s")
		}
		ads, e := b.Scan(ctx, c, d, nil)
		if e != nil {
			return e
		}
		m := appleble.NewMatcher(c.IRKs, c.IdentityMACs, c.ContinuityTypes, c.RSSIThreshold, c.ConfirmHits)
		for _, a := range ads {
			fmt.Printf("%s\t%d\t%X\ttarget=%t\n", appleble.FormatMAC(a.Address), a.RSSI, a.ManufacturerData, m.Evaluate([]appleble.Advertisement{a}).HasSeenTarget)
		}
		return json.NewEncoder(os.Stdout).Encode(m.Evaluate(ads))
	case "tether-start":
		env, e := sys.Inspect(ctx)
		if e != nil || env.HotspotActive {
			return e
		}
		return b.StartHotspot(ctx, c)
	case "tether-stop":
		return b.StopHotspot(ctx, c)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}
