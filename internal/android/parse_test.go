package android

import (
	"nearspot/internal/appleble"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnvironment(t *testing.T) {
	for _, v := range []string{"Wifi is disabled", "Wifi is not connected"} {
		if ParseWifiConnected(v, "NetworkAgentInfo CONNECTED/CONNECTED Transports: WIFI") {
			t.Fatal(v)
		}
	}
	if !ParseWifiConnected("Wifi is connected to \"home\"", "") || !ParseWifiConnected("", "NetworkAgentInfo CONNECTED/CONNECTED Transports: WIFI") || !ParseWifiConnected("", "NetworkAgentInfo CONNECTED/CONNECTED Transports: CELLULAR|WIFI") {
		t.Fatal("wifi")
	}
	for _, v := range []string{"wlan1", "ap0", "swlan0", "softap0", "ap_br_wlan0", "ap_br_softap0", "wlan2", "wifi", "rndis0", "bt-pan", ""} {
		if ParseHotspotActive("Tethered: ["+v+"]", "") != (v != "" && v != "rndis0" && v != "bt-pan") {
			t.Fatal(v)
		}
	}
	if !ParseHotspotActive("", "SoftApManager\ncurState=StartedState") || !ParseHotspotActive("", "mSoftApState=13") || !ParseHotspotActive("Tethered: []", "SoftApManager\ncurState=StartedState") || !ParseHotspotActive("Tethered: [rndis0]", "mSoftApState=13") || !ParseHotspotActive("Tethered: [rndis0]\nmActiveTetheringRequests:\n  type=TETHERING_WIFI", "") {
		t.Fatal("softap")
	}
	if !ParseBluetoothEnabled("0", "state: BLE_ON") || ParseBluetoothEnabled("1", "state: OFF") || !ParseBluetoothEnabled("2", "") {
		t.Fatal("bluetooth")
	}
}
func TestProtocol(t *testing.T) {
	a, n, e := ParseBridgeScanOutput(strings.NewReader("ADV\tbad\t5\tff\nADV\t010203040506\t-60\t1000\nDONE\t2\n"), time.Now(), nil)
	if e != nil || len(a) != 1 || n != 2 {
		t.Fatal(a, n, e)
	}
}

func TestTetheringSections(t *testing.T) {
	for _, s := range []string{
		"Current tether state:\n  wlan1 - TetheredState - lastError=0",
		"  Tether state:\n    wlan2 - TetheredState - lastError = 0\n    Upstream wanted: true",
		"mActiveTetheringRequests:\n  type=TETHERING_WIFI",
	} {
		active, recognized := parseTether(s)
		if !active || !recognized || !ParseHotspotActive(s, "") {
			t.Fatal(s, active, recognized)
		}
	}
	for _, s := range []string{
		"Current tether state:\n  wlan1 - AvailableState",
		"  Tether state:\n    Upstream wanted: false\n    Current upstream interface(s): null",
		"mActiveTetheringRequests:\n  type=TETHERING_USB\nHistory:\n  TETHERING_WIFI",
		"Tethering:\n  mActiveTetheringRequests:\n    type=TETHERING_USB\n  Entitlement:\n    Type: TETHERING_WIFI, Value: empty",
	} {
		active, recognized := parseTether(s)
		if active || !recognized || ParseHotspotActive(s, "") {
			t.Fatal(s, active, recognized)
		}
	}
	if active, recognized := parseTether("unrelated output"); active || recognized {
		t.Fatal(active, recognized)
	}
}

func TestIgnoredNetlinkInterface(t *testing.T) {
	for _, name := range []string{"lo", "rmnet_data3", "r_rmnet_data0", "tun0", "p2p0", "dummy0", "bt-pan", "wifi-aware0"} {
		if !ignoredNetlinkInterface(name) {
			t.Fatalf("expected %s to be ignored", name)
		}
	}
	for _, name := range []string{"", "wlan0", "wlan2", "ap_br_wlan0", "softap0", "swlan0"} {
		if ignoredNetlinkInterface(name) {
			t.Fatalf("expected %s to wake daemon", name)
		}
	}
}

func TestStageBridge(t *testing.T) {
	root := t.TempDir()
	priv := filepath.Join(root, "priv")
	if err := os.Mkdir(priv, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(priv, "bridge.jar")
	if err := os.WriteFile(src, []byte("dex-v1"), 0644); err != nil {
		t.Fatal(err)
	}
	if !needsPublicStage(src) {
		t.Fatal("expected 0700 parent to require staging")
	}
	stageDir := filepath.Join(root, "stage")
	dst, err := stageBridgeTo(src, stageDir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(dst)
	if err != nil || st.Mode().Perm() != 0444 {
		t.Fatal(st, err)
	}
	if err := os.WriteFile(src, []byte("dex-v2"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := stageBridgeTo(src, stageDir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "dex-v2" {
		t.Fatal(string(got), err)
	}
	linkDir := filepath.Join(root, "link")
	if err := os.Symlink(stageDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if _, err := stageBridgeTo(src, linkDir); err == nil {
		t.Fatal("expected symlink directory rejection")
	}
}

func TestWithClasspathReplacesExisting(t *testing.T) {
	env := withClasspath([]string{"PATH=/bin", "CLASSPATH=/old.jar", "HOME=/root"}, "/new/bridge.jar")
	count := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, "CLASSPATH=") {
			count++
			if entry != "CLASSPATH=/new/bridge.jar" {
				t.Fatal(entry)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 CLASSPATH entry, got %d: %v", count, env)
	}
}

func TestBridgeScanOutputStopsWhenEnough(t *testing.T) {
	r := strings.NewReader("ADV\t010203040506\t-60\t10\nADV\t010203040506\t-60\t10\nADV\t010203040506\t-60\t10\n")
	a, n, e := ParseBridgeScanOutput(r, time.Now(), func(ads []appleble.Advertisement) bool { return len(ads) == 2 })
	if e != nil || len(a) != 2 || n != 2 {
		t.Fatal(a, n, e)
	}
}
