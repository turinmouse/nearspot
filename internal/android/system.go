package android

import (
	"context"
	"errors"
	"nearspot/internal/state"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type System struct{}

func (System) Inspect(ctx context.Context) (state.EnvSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	run := func(name string, args ...string) (string, error) {
		b, e := exec.CommandContext(ctx, "/system/bin/"+name, args...).Output()
		return string(b), e
	}
	var (
		w, conn, t, ap, b, on string
		we, te, be            error
		wg                    sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		w, we = run("cmd", "wifi", "status")
		lw := strings.ToLower(w)
		if !strings.Contains(lw, "wifi is connected to") && !strings.Contains(lw, "wifi is not connected") && !strings.Contains(lw, "wifi is disabled") {
			conn, we = run("dumpsys", "connectivity")
		}
	}()
	go func() {
		defer wg.Done()
		t, te = run("dumpsys", "tethering")
		active, recognized := parseTether(t)
		if !active && (te != nil || !recognized) {
			var ae error
			ap, ae = run("dumpsys", "wifi")
			if te != nil {
				te = ae
			}
		}
	}()
	go func() {
		defer wg.Done()
		b, be = run("dumpsys", "bluetooth_manager")
		if !btOn.MatchString(b) && !btOff.MatchString(b) {
			on, be = run("settings", "get", "global", "bluetooth_on")
		}
	}()
	wg.Wait()
	return state.EnvSnapshot{WifiConnected: ParseWifiConnected(w, conn), HotspotActive: ParseHotspotActive(t, ap), BluetoothEnabled: ParseBluetoothEnabled(on, b)}, errors.Join(we, te, be, ctx.Err())
}
