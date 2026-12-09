package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"nearspot/internal/android"
	"nearspot/internal/appleble"
	"nearspot/internal/config"
	"nearspot/internal/daemon"
	"nearspot/internal/state"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

var version = "v0.1.0"

type uiDevice struct {
	Address   string             `json:"address"`
	Name      string             `json:"name"`
	KeyStatus appleble.KeyStatus `json:"key_status"`
	Bonded    bool               `json:"bonded"`
	Selected  bool               `json:"selected"`
}
type uiConfig struct {
	AutoHotspot       bool   `json:"auto_hotspot"`
	StopHotspotOnWifi bool   `json:"stop_hotspot_on_wifi"`
	SelectedAddress   string `json:"selected_address,omitempty"`
	CustomTarget      bool   `json:"custom_target"`
	IRKCount          int    `json:"irk_count"`
	IdentityMACCount  int    `json:"identity_mac_count"`
	ConfigError       string `json:"config_error,omitempty"`
}
type uiRuntime struct {
	Running           bool        `json:"running"`
	Phase             state.Phase `json:"phase"`
	WifiConnected     bool        `json:"wifi_connected"`
	HotspotActive     bool        `json:"hotspot_active"`
	BluetoothEnabled  bool        `json:"bluetooth_enabled"`
	Inspected         bool        `json:"inspected"`
	LastSeenTarget    bool        `json:"last_seen_target"`
	LastSeenRSSI      int         `json:"last_seen_rssi,omitempty"`
	LastHitCount      int         `json:"last_hit_count"`
	LastTriggerAt     string      `json:"last_trigger_at,omitempty"`
	LastStopHotspotAt string      `json:"last_stop_hotspot_at,omitempty"`
	LastError         string      `json:"last_error,omitempty"`
	UpdatedAt         string      `json:"updated_at,omitempty"`
}
type uiState struct {
	Version       string     `json:"version"`
	ConfigPath    string     `json:"config_path"`
	BTConfigPath  string     `json:"bt_config_path,omitempty"`
	BTConfigError string     `json:"bt_config_error,omitempty"`
	Config        uiConfig   `json:"config"`
	Runtime       uiRuntime  `json:"runtime"`
	Devices       []uiDevice `json:"devices"`
	Reloaded      bool       `json:"reloaded,omitempty"`
}

func main() {
	if e := run(os.Args[1:], os.Stdout, os.Stderr); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func readRuntime(dataDir string) (state.Snapshot, bool, error) {
	running, e := android.LockHeld(filepath.Join(dataDir, "daemon.lock"))
	if e != nil {
		return state.Snapshot{}, false, e
	}
	var s state.Snapshot
	data, e := os.ReadFile(filepath.Join(dataDir, "runtime.json"))
	if e == nil {
		if e = json.Unmarshal(data, &s); e != nil {
			return state.Snapshot{}, false, e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return state.Snapshot{}, false, e
	}
	return s, running, nil
}
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
func keyRank(s appleble.KeyStatus) int {
	switch s {
	case appleble.KeyStatusIRK:
		return 0
	case appleble.KeyStatusEncrypted:
		return 1
	default:
		return 2
	}
}
func accountsForAllTargets(c config.Config, d appleble.BondedDevice, addr [6]byte) bool {
	if !c.HasTargets() {
		return false
	}
	for _, k := range c.IRKs {
		if !d.HasIRK || k != d.IRK {
			return false
		}
	}
	for _, a := range c.IdentityMACs {
		if a != addr {
			return false
		}
	}
	return true
}
func buildUIState(configPath string, btPaths []string) (uiState, error) {
	c, cfgErr := config.Load(configPath)
	var cfgErrText string
	if cfgErr != nil {
		c = config.Default()
		c.DataDir = filepath.Dir(configPath)
		if !errors.Is(cfgErr, os.ErrNotExist) {
			cfgErrText = cfgErr.Error()
		}
	}
	s, running, err := readRuntime(c.DataDir)
	if err != nil {
		return uiState{}, err
	}
	rt := uiRuntime{
		Running:           running,
		Phase:             s.Phase,
		WifiConnected:     s.WifiConnected,
		HotspotActive:     s.HotspotActive,
		BluetoothEnabled:  s.BluetoothEnabled,
		Inspected:         s.Inspected,
		LastSeenTarget:    s.LastSeenTarget,
		LastHitCount:      s.LastHitCount,
		LastTriggerAt:     formatTime(s.LastTriggerAt),
		LastStopHotspotAt: formatTime(s.LastStopHotspotAt),
		LastError:         s.LastError,
		UpdatedAt:         formatTime(s.UpdatedAt),
	}
	if s.LastSeenTarget {
		rt.LastSeenRSSI = s.LastSeenRSSI
	}
	out := uiState{
		Version:    version,
		ConfigPath: configPath,
		Config: uiConfig{
			AutoHotspot:       c.AutoHotspot,
			StopHotspotOnWifi: c.StopHotspotOnWifi,
			IRKCount:          len(c.IRKs),
			IdentityMACCount:  len(c.IdentityMACs),
			ConfigError:       cfgErrText,
		},
		Runtime: rt,
		Devices: []uiDevice{},
	}
	ds, btPath, btErr := appleble.DiscoverBondedDevices(btPaths)
	if btErr != nil {
		out.BTConfigError = btErr.Error()
		return out, nil
	}
	out.BTConfigPath = btPath
	type matchedDevice struct {
		dev  appleble.BondedDevice
		addr [6]byte
	}
	var matched []matchedDevice
	devices := make([]uiDevice, 0, len(ds))
	for _, d := range ds {
		addr, parseErr := appleble.ParseMAC(d.Address)
		isMatch := (d.HasIRK && slices.Contains(c.IRKs, d.IRK)) || (parseErr == nil && slices.Contains(c.IdentityMACs, addr))
		if isMatch {
			matched = append(matched, matchedDevice{d, addr})
		}
		devices = append(devices, uiDevice{
			Address:   d.Address,
			Name:      d.Name,
			KeyStatus: d.KeyStatus(),
			Bonded:    d.Bonded,
			Selected:  isMatch,
		})
	}
	if len(matched) == 1 && accountsForAllTargets(c, matched[0].dev, matched[0].addr) {
		out.Config.SelectedAddress = matched[0].dev.Address
	} else if c.HasTargets() {
		out.Config.CustomTarget = true
	}
	slices.SortFunc(devices, func(a, b uiDevice) int {
		if a.Bonded != b.Bonded {
			if a.Bonded {
				return -1
			}
			return 1
		}
		if r := cmp.Compare(keyRank(a.KeyStatus), keyRank(b.KeyStatus)); r != 0 {
			return r
		}
		if (a.Name != "") != (b.Name != "") {
			if a.Name != "" {
				return -1
			}
			return 1
		}
		if r := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); r != 0 {
			return r
		}
		return cmp.Compare(a.Address, b.Address)
	})
	out.Devices = devices
	return out, nil
}
func run(args []string, out, errOut io.Writer) error {
	if len(args) == 0 {
		return errors.New("expected daemon, status, ui-state, ui-apply, scan-once, discover-irk, check-rpa, tether-start, tether-stop or version")
	}
	cmd := args[0]
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	f.SetOutput(errOut)
	path := f.String("config", "/data/adb/nearspot/config.conf", "configuration path")
	raw := f.Bool("json", false, "JSON status")
	duration := f.Duration("duration", 0, "scan duration")
	bt := f.String("bt-config", "", "Bluetooth configuration path")
	irk := f.String("irk", "", "IRK")
	mac := f.String("mac", "", "advertising address")
	selectDevice := f.String("select-device", "", "select Bluetooth device MAC")
	clearDevice := f.Bool("clear-device", false, "clear selected Bluetooth device")
	autoHotspot := f.Bool("auto-hotspot", false, "enable auto-hotspot on nearby BLE trigger")
	stopHotspotOnWifi := f.Bool("stop-hotspot-on-wifi", false, "stop hotspot when Wi-Fi connects")
	if e := f.Parse(args[1:]); e != nil {
		return e
	}
	set := map[string]bool{}
	f.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	var btPaths []string
	if *bt != "" {
		btPaths = []string{*bt}
	}
	switch cmd {
	case "version":
		fmt.Fprintln(out, version)
		return nil
	case "discover-irk":
		ds, p, e := appleble.DiscoverBondedDevices(btPaths)
		if e != nil {
			return e
		}
		fmt.Fprintln(out, p)
		for _, d := range ds {
			key := "unavailable"
			if d.Encrypted {
				key = "encrypted"
			} else if d.HasIRK {
				key = fmt.Sprintf("%x", d.IRK)
			}
			fmt.Fprintf(out, "%s\t%q\tirk=%s\n", d.Address, d.Name, key)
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
		fmt.Fprintln(out, "match")
		return nil
	case "ui-state":
		st, e := buildUIState(*path, btPaths)
		if e != nil {
			return e
		}
		return json.NewEncoder(out).Encode(st)
	case "ui-apply":
		selecting := set["select-device"]
		clearing := set["clear-device"] && *clearDevice
		togglingAuto := set["auto-hotspot"]
		togglingStop := set["stop-hotspot-on-wifi"]
		if !selecting && !clearing && !togglingAuto && !togglingStop {
			return errors.New("no changes specified")
		}
		if selecting && clearing {
			return errors.New("cannot combine -select-device and -clear-device")
		}
		var patch config.Patch
		if selecting {
			a, e := appleble.ParseMAC(*selectDevice)
			if e != nil {
				return e
			}
			want := appleble.FormatMAC(a)
			ds, _, e := appleble.DiscoverBondedDevices(btPaths)
			if e != nil {
				return e
			}
			idx := slices.IndexFunc(ds, func(d appleble.BondedDevice) bool { return d.Address == want })
			if idx < 0 {
				return fmt.Errorf("device %s not found", want)
			}
			d := ds[idx]
			irks := ""
			if d.HasIRK {
				irks = fmt.Sprintf("%x", d.IRK)
			}
			macs := d.Address
			patch.IRKs = &irks
			patch.IdentityMACs = &macs
		} else if clearing {
			empty := ""
			patch.IRKs = &empty
			patch.IdentityMACs = &empty
		}
		if togglingAuto {
			v := *autoHotspot
			patch.AutoHotspot = &v
		}
		if togglingStop {
			v := *stopHotspotOnWifi
			patch.StopHotspotOnWifi = &v
		}
		updated, e := config.UpdateFile(*path, patch)
		if e != nil {
			return e
		}
		reloaded := false
		if exe, err := os.Executable(); err == nil {
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				exe = resolved
			}
			reloaded = android.SignalDaemon(filepath.Join(updated.DataDir, "daemon.lock"), exe, syscall.SIGUSR1)
		}
		st, e := buildUIState(*path, btPaths)
		if e != nil {
			return e
		}
		st.Reloaded = reloaded
		return json.NewEncoder(out).Encode(st)
	}
	c, e := config.Load(*path)
	if e != nil {
		if cmd != "status" {
			return e
		}
		fmt.Fprintln(errOut, e)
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
		s, running, e := readRuntime(c.DataDir)
		if e != nil {
			return e
		}
		if *raw {
			return json.NewEncoder(out).Encode(struct {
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
		fmt.Fprintf(out, "running=%t phase=%s wifi=%t hotspot=%t bluetooth=%t backoff=%d hits=%d rssi=%s error=%q\n", running, phase, s.WifiConnected, s.HotspotActive, s.BluetoothEnabled, s.BackoffIndex, s.LastHitCount, rssi, s.LastError)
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
			fmt.Fprintf(out, "%s\t%d\t%X\ttarget=%t\n", appleble.FormatMAC(a.Address), a.RSSI, a.ManufacturerData, m.Evaluate([]appleble.Advertisement{a}).HasSeenTarget)
		}
		return json.NewEncoder(out).Encode(m.Evaluate(ads))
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
