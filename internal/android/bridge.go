package android

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"nearspot/internal/appleble"
	"nearspot/internal/config"
	"os"
	"os/exec"
	"path/filepath"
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

const stagedBridgeDir = "/data/local/tmp/nearspot"

func needsPublicStage(path string) bool {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		st, err := os.Stat(dir)
		if err != nil || st.Mode().Perm()&0001 == 0 {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
	}
}

func stageBridgeTo(src, dir string) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if st, err := os.Lstat(dir); err == nil {
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return "", fmt.Errorf("unsafe bridge stage directory %s", dir)
		}
	} else if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	if err := os.Chown(dir, os.Getuid(), os.Getgid()); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0755); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, "bridge.jar")
	if existing, err := os.ReadFile(dst); err == nil && bytes.Equal(existing, data) {
		if st, se := os.Lstat(dst); se == nil && st.Mode().IsRegular() && st.Mode().Perm() == 0444 {
			return dst, nil
		}
	}
	tmp := dst + ".tmp"
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := os.WriteFile(tmp, data, 0444); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0444); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

func invoke(ctx context.Context, path string, u candidate, read func(io.Reader) bool, args ...string) (int, error) {
	classpath := path
	if u.uid != os.Getuid() && needsPublicStage(path) {
		staged, err := stageBridgeTo(path, stagedBridgeDir)
		if err != nil {
			return -1, fmt.Errorf("stage bridge: %w", err)
		}
		classpath = staged
	}
	cmd := exec.CommandContext(ctx, "/system/bin/app_process", append([]string{"/system/bin", "com.nearspot.Bridge"}, args...)...)
	cmd.Env = withClasspath(os.Environ(), classpath)
	setUID(cmd, u.uid)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	complete := false
	var e error
	if read == nil {
		e = cmd.Run()
	} else {
		var stdin io.WriteCloser
		var out io.ReadCloser
		stdin, e = cmd.StdinPipe()
		if e == nil {
			out, e = cmd.StdoutPipe()
		}
		if e == nil {
			cmd.Cancel = func() error {
				_, _ = stdin.Write([]byte("q\n"))
				_ = stdin.Close()
				return nil
			}
			cmd.WaitDelay = 500 * time.Millisecond
			if e = cmd.Start(); e == nil {
				if complete = read(out); complete {
					_, _ = stdin.Write([]byte("q\n"))
					_ = stdin.Close()
					go io.Copy(io.Discard, out)
					kill := time.AfterFunc(500*time.Millisecond, func() { _ = cmd.Process.Kill() })
					e = cmd.Wait()
					kill.Stop()
				} else {
					_ = stdin.Close()
					e = cmd.Wait()
				}
			} else {
				_ = stdin.Close()
			}
		}
	}
	if e != nil && !complete {
		return cmd.ProcessState.ExitCode(), fmt.Errorf("bridge: %w: %s", e, stderr.String())
	}
	return 0, nil
}

func (b *BridgeRunner) Scan(ctx context.Context, c config.Config, d time.Duration, enough func([]appleble.Advertisement) bool) ([]appleble.Advertisement, error) {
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
		var ads []appleble.Advertisement
		var pe error
		code, e := invoke(ctx, c.BridgePath, u, func(r io.Reader) bool {
			ads, _, pe = ParseBridgeScanOutput(r, time.Now(), enough)
			return pe == nil
		}, "scan", strconv.FormatInt(d.Milliseconds(), 10), u.pkg, "2")
		if e == nil {
			if pe == nil {
				b.cached = &u
			}
			return ads, pe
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
	code, e := invoke(ctx, c.BridgePath, candidate{0, "android"}, nil, action, "10000")
	if code == ExitSecurity {
		_, e = invoke(ctx, c.BridgePath, candidate{1000, "android"}, nil, action, "10000")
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
