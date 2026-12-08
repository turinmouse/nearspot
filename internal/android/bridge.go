package android

import (
	"bytes"
	"context"
	"fmt"
	"nearspot/internal/appleble"
	"nearspot/internal/config"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	ExitOK            = 0
	ExitUsage         = 2
	ExitSecurity      = 3
	ExitBTUnavailable = 4
)

type BridgeRunner struct{ cached *candidate }
type candidate struct {
	uid int
	pkg string
}

func withClasspath(env []string, path string) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, "CLASSPATH=") {
			out = append(out, entry)
		}
	}
	return append(out, "CLASSPATH="+path)
}

func invoke(ctx context.Context, path string, u candidate, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, "/system/bin/app_process", append([]string{"/system/bin", "com.nearspot.Bridge"}, args...)...)
	cmd.Env = withClasspath(os.Environ(), path)
	setUID(cmd, u.uid)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, e := cmd.Output()
	if e != nil {
		return nil, cmd.ProcessState.ExitCode(), fmt.Errorf("bridge: %w: %s", e, stderr.String())
	}
	return b, 0, nil
}
func (b *BridgeRunner) Scan(ctx context.Context, c config.Config, d time.Duration) ([]appleble.Advertisement, error) {
	ctx, cancel := context.WithTimeout(ctx, d+5*time.Second)
	defer cancel()
	order := []candidate{{1000, "android"}, {2000, "com.android.shell"}, {0, "android"}}
	if b.cached != nil {
		order = append([]candidate{*b.cached}, order...)
	}
	seen := map[int]bool{}
	var last error
	for _, u := range order {
		if seen[u.uid] || (c.ScannerUID != "auto" && c.ScannerUID != strconv.Itoa(u.uid)) {
			continue
		}
		seen[u.uid] = true
		if u.uid == 2000 {
			for _, args := range [][]string{{"pm", "grant", u.pkg, "android.permission.BLUETOOTH_SCAN"}, {"pm", "grant", u.pkg, "android.permission.ACCESS_FINE_LOCATION"}, {"appops", "set", u.pkg, "BLUETOOTH_SCAN", "allow"}} {
				_ = exec.CommandContext(ctx, "/system/bin/"+args[0], args[1:]...).Run()
			}
		}
		out, code, e := invoke(ctx, c.BridgePath, u, "scan", strconv.FormatInt(d.Milliseconds(), 10), u.pkg)
		if e == nil {
			ads, _, e := ParseBridgeScanOutput(bytes.NewReader(out), time.Now())
			if e == nil {
				b.cached = &u
			}
			return ads, e
		}
		last = e
		if code != ExitSecurity || ctx.Err() != nil {
			break
		}
		b.cached = nil
	}
	return nil, last
}
func tether(ctx context.Context, c config.Config, action string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, code, e := invoke(ctx, c.BridgePath, candidate{0, "android"}, action, "10000")
	if code == ExitSecurity {
		_, _, e = invoke(ctx, c.BridgePath, candidate{1000, "android"}, action, "10000")
	}
	return e
}
func (b *BridgeRunner) StartHotspot(ctx context.Context, c config.Config) error {
	if c.HotspotCommand != "" {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "/system/bin/sh", "-c", c.HotspotCommand).Run()
	}
	return tether(ctx, c, "tether-start")
}
func (b *BridgeRunner) StopHotspot(ctx context.Context, c config.Config) error {
	return tether(ctx, c, "tether-stop")
}
