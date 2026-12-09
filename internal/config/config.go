package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"nearspot/internal/appleble"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Config struct {
	IRKs                                                                       [][16]byte
	IdentityMACs                                                               [][6]byte
	ContinuityTypes                                                            []byte
	RSSIThreshold, ConfirmHits                                                 int
	ScanDuration                                                               time.Duration
	BackoffSchedule                                                            []time.Duration
	WifiDisconnectGrace, TriggerCooldown, HotspotOffCooldown, IdlePollInterval time.Duration
	ScannerUID, HotspotCommand, DataDir, BridgePath                            string
	MaxLogBytes                                                                int64
	AutoHotspot, StopHotspotOnWifi, Debug                                      bool
}

type Patch struct {
	IRKs              *string
	IdentityMACs      *string
	AutoHotspot       *bool
	StopHotspotOnWifi *bool
}

func Default() Config {
	s := time.Second
	return Config{RSSIThreshold: -65, ConfirmHits: 2, ScanDuration: 4 * s, BackoffSchedule: []time.Duration{5 * s, 5 * s, 10 * s, 15 * s, 30 * s, 60 * s, 120 * s, 300 * s}, WifiDisconnectGrace: 0, TriggerCooldown: 60 * s, HotspotOffCooldown: 120 * s, IdlePollInterval: 300 * s, ScannerUID: "auto", DataDir: "/data/adb/nearspot", BridgePath: "/data/adb/modules/nearspot/bridge.jar", MaxLogBytes: 524288, AutoHotspot: true}
}
func (c Config) HasTargets() bool { return len(c.IRKs)+len(c.IdentityMACs) > 0 }
func (c Config) ValidateForRun() error {
	if !c.HasTargets() {
		return errors.New("no configured target")
	}
	return nil
}
func Load(path string) (Config, error) {
	f, e := os.Open(path)
	if e != nil {
		return Config{}, e
	}
	defer f.Close()
	return Parse(f)
}
func Parse(r io.Reader) (Config, error) {
	c := Default()
	s := bufio.NewScanner(r)
	for line := 1; s.Scan(); line++ {
		v := strings.TrimSpace(s.Text())
		if v == "" || strings.HasPrefix(v, ";") || strings.HasPrefix(v, "#") {
			continue
		}
		k, v, ok := strings.Cut(v, "=")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok {
			return Config{}, fmt.Errorf("line %d: expected key=value", line)
		}
		if len(v) > 0 && (v[0] == '"' || v[0] == 39) {
			if len(v) < 2 || v[len(v)-1] != v[0] {
				return Config{}, fmt.Errorf("line %d: unmatched quote", line)
			}
			v = v[1 : len(v)-1]
		}
		if e := c.set(k, v); e != nil {
			return Config{}, fmt.Errorf("line %d (%s): %w", line, k, e)
		}
	}
	return c, s.Err()
}
func number(v string, lo, hi int) (int, error) {
	n, e := strconv.Atoi(v)
	if e != nil || n < lo || n > hi {
		return 0, fmt.Errorf("expected integer in [%d,%d]", lo, hi)
	}
	return n, nil
}
func (c *Config) set(k, v string) error {
	var e error
	switch k {
	case "irks", "identity_macs", "continuity_types", "backoff_seconds":
		switch k {
		case "irks":
			c.IRKs = nil
		case "identity_macs":
			c.IdentityMACs = nil
		case "continuity_types":
			c.ContinuityTypes = nil
		case "backoff_seconds":
			c.BackoffSchedule = nil
		}
		if v == "" && k != "backoff_seconds" {
			return nil
		}
		for _, x := range strings.Split(v, ",") {
			x = strings.TrimSpace(x)
			switch k {
			case "irks":
				key, e := appleble.ParseIRK(x)
				if e != nil {
					return e
				}
				c.IRKs = append(c.IRKs, key)
			case "identity_macs":
				a, e := appleble.ParseMAC(x)
				if e != nil || a == [6]byte{} || a == [6]byte{255, 255, 255, 255, 255, 255} {
					return errors.New("invalid identity MAC")
				}
				c.IdentityMACs = append(c.IdentityMACs, a)
			case "continuity_types":
				b, e := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(x), "0x"), 16, 8)
				if e != nil {
					return errors.New("invalid type")
				}
				c.ContinuityTypes = append(c.ContinuityTypes, byte(b))
			case "backoff_seconds":
				n, e := number(x, 1, 3600)
				if e != nil {
					return e
				}
				d := time.Duration(n) * time.Second
				s := c.BackoffSchedule
				if len(s) > 0 && d < s[len(s)-1] {
					return errors.New("backoff must be non-decreasing")
				}
				c.BackoffSchedule = append(s, d)
			}
		}
	case "rssi_threshold":
		c.RSSIThreshold, e = number(v, -100, -10)
	case "confirm_hits":
		c.ConfirmHits, e = number(v, 1, 20)
	case "max_log_bytes":
		var n int
		n, e = number(v, 4096, 10485760)
		c.MaxLogBytes = int64(n)
	case "scanner_uid":
		switch v {
		case "auto", "0", "1000", "2000":
			c.ScannerUID = v
		default:
			return errors.New("unsupported scanner UID")
		}
	case "data_dir", "bridge_path":
		if !filepath.IsAbs(v) {
			return errors.New("expected absolute path")
		}
		if k == "data_dir" {
			c.DataDir = v
		} else {
			c.BridgePath = v
		}
	case "hotspot_command":
		c.HotspotCommand = v
	case "auto_hotspot":
		c.AutoHotspot, e = strconv.ParseBool(v)
	case "stop_hotspot_on_wifi":
		c.StopHotspotOnWifi, e = strconv.ParseBool(v)
	case "debug":
		c.Debug, e = strconv.ParseBool(v)
	default:
		durations := map[string]struct {
			p      *time.Duration
			lo, hi int
		}{"scan_duration_seconds": {&c.ScanDuration, 1, 30}, "wifi_disconnect_grace_seconds": {&c.WifiDisconnectGrace, 0, 60}, "trigger_cooldown_seconds": {&c.TriggerCooldown, 5, 3600}, "hotspot_off_cooldown_seconds": {&c.HotspotOffCooldown, 0, 3600}, "idle_poll_seconds": {&c.IdlePollInterval, 5, 600}}
		d, ok := durations[k]
		if !ok {
			return errors.New("unknown key")
		}
		n, e := number(v, d.lo, d.hi)
		if e != nil {
			return e
		}
		*d.p = time.Duration(n) * time.Second
	}
	return e
}

func UpdateFile(path string, p Patch) (Config, error) {
	type entry struct{ key, val string }
	var ordered []entry
	addStr := func(k string, v *string) error {
		if v == nil {
			return nil
		}
		if strings.ContainsAny(*v, "\r\n") {
			return fmt.Errorf("%s: value must be single-line", k)
		}
		ordered = append(ordered, entry{k, *v})
		return nil
	}
	if e := addStr("irks", p.IRKs); e != nil {
		return Config{}, e
	}
	if e := addStr("identity_macs", p.IdentityMACs); e != nil {
		return Config{}, e
	}
	if p.AutoHotspot != nil {
		ordered = append(ordered, entry{"auto_hotspot", strconv.FormatBool(*p.AutoHotspot)})
	}
	if p.StopHotspotOnWifi != nil {
		ordered = append(ordered, entry{"stop_hotspot_on_wifi", strconv.FormatBool(*p.StopHotspotOnWifi)})
	}
	updates := make(map[string]string, len(ordered))
	for _, it := range ordered {
		updates[it.key] = it.val
	}
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return Config{}, e
	}
	lock, e := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return Config{}, e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); e != nil {
		return Config{}, e
	}
	data, e := os.ReadFile(path)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return Config{}, e
	}
	raw := string(data)
	var out []string
	seen := make(map[string]bool, len(ordered))
	if raw != "" {
		for _, line := range strings.Split(strings.TrimSuffix(raw, "\n"), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, ";") && !strings.HasPrefix(trimmed, "#") {
				if k, _, ok := strings.Cut(line, "="); ok {
					key := strings.TrimSpace(k)
					if val, patched := updates[key]; patched {
						if !seen[key] {
							seen[key] = true
							out = append(out, key+"="+val)
						}
						continue
					}
				}
			}
			out = append(out, line)
		}
	}
	for _, it := range ordered {
		if !seen[it.key] {
			out = append(out, it.key+"="+it.val)
		}
	}
	next := "\n"
	if len(out) > 0 {
		next = strings.Join(out, "\n") + "\n"
	}
	cfg, e := Parse(strings.NewReader(next))
	if e != nil {
		return Config{}, e
	}
	tmp, e := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if e != nil {
		return Config{}, e
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if e = tmp.Chmod(0600); e == nil {
		_, e = tmp.WriteString(next)
	}
	if e == nil {
		e = tmp.Sync()
	}
	if e = errors.Join(e, tmp.Close()); e != nil {
		return Config{}, e
	}
	if e = os.Rename(tmpPath, path); e != nil {
		return Config{}, e
	}
	cleanup = false
	return cfg, nil
}
