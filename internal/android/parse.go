package android

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"nearspot/internal/appleble"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var wifiTransport = regexp.MustCompile(`(?i)Transports:[^\n]*\bWIFI\b`)

func ParseWifiConnected(status, connectivity string) bool {
	s := strings.ToLower(status)
	if strings.Contains(s, "wifi is not connected") || strings.Contains(s, "wifi is disabled") {
		return false
	}
	if strings.Contains(s, "wifi is connected to") {
		return true
	}
	for _, r := range strings.Split(connectivity, "NetworkAgentInfo")[1:] {
		r, _, _ = strings.Cut(r, "\n\n")
		if strings.Contains(r, "CONNECTED/CONNECTED") && !strings.Contains(r, "DISCONNECTED") && !strings.Contains(strings.ToLower(r), "softap") && wifiTransport.MatchString(r) {
			return true
		}
	}
	return false
}

var downstream = regexp.MustCompile(`(?i)\b(ap_br_(?:wlan|softap)[0-9]+|wlan[0-9]+|ap[0-9]+|swlan[0-9]+|softap[0-9]+|wifi)\b`)
var softState = regexp.MustCompile(`(?i)mSoftApState\s*[=:]\s*13\b`)

func indentWidth(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func parseTether(tether string) (active, recognized bool) {
	section := false
	requests := false
	headerIndent := -1
	for _, line := range strings.Split(tether, "\n") {
		l := strings.ToLower(strings.TrimSpace(line))
		if l == "" {
			continue
		}
		indent := indentWidth(line)
		if (section || requests) && indent <= headerIndent {
			section = false
			requests = false
			headerIndent = -1
		}
		if v, ok := strings.CutPrefix(l, "tethered:"); ok {
			recognized = true
			if downstream.MatchString(v) {
				return true, true
			}
			continue
		}
		if strings.Contains(l, "mactivetetheringrequests") {
			recognized = true
			requests = true
			section = false
			headerIndent = indent
		}
		if requests && strings.Contains(l, "tethering_wifi") {
			return true, true
		}
		if l == "tether state:" || strings.Contains(l, "current tether state") {
			recognized = true
			section = true
			requests = false
			headerIndent = indent
			continue
		}
		if section && (strings.Contains(l, "tetheredstate") || strings.Contains(l, " - tethered -")) && downstream.MatchString(l) {
			return true, true
		}
	}
	return false, recognized
}

func ParseHotspotActive(tether, wifi string) bool {
	if active, _ := parseTether(tether); active {
		return true
	}
	if softState.MatchString(wifi) {
		return true
	}
	for _, r := range strings.Split(wifi, "SoftApManager")[1:] {
		r, _, _ = strings.Cut(r, "\n\n")
		if strings.Contains(r, "curState=StartedState") {
			return true
		}
	}
	return false
}

func ignoredNetlinkInterface(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	if n == "lo" || n == "bt-pan" {
		return true
	}
	for _, prefix := range []string{
		"rmnet", "r_rmnet", "ccmni", "wwan", "seth_lte", "clat", "v4-",
		"tun", "wg", "dummy", "ifb", "gre", "sit", "ip_vti", "ip6",
		"p2p", "wifi-aware", "miw_oem",
	} {
		if strings.HasPrefix(n, prefix) {
			return true
		}
	}
	return false
}

var btOn = regexp.MustCompile(`(?im)^\s*(?:enabled:\s*true|(?:ble_state|state):\s*(?:ble_)?on)\s*$`)
var btOff = regexp.MustCompile(`(?im)^\s*(?:enabled:\s*false|state:\s*off)\s*$`)

func ParseBluetoothEnabled(setting, dump string) bool {
	if btOn.MatchString(dump) {
		return true
	}
	if btOff.MatchString(dump) {
		return false
	}
	s := strings.TrimSpace(setting)
	return s == "1" || s == "2"
}
func ParseBridgeScanOutput(r io.Reader, now time.Time, enough func([]appleble.Advertisement) bool) ([]appleble.Advertisement, int, error) {
	s := bufio.NewScanner(r)
	var ads []appleble.Advertisement
	done := -1
	for s.Scan() {
		p := strings.Split(s.Text(), "\t")
		if len(p) == 2 && p[0] == "DONE" {
			n, e := strconv.Atoi(p[1])
			if e == nil && n >= 0 {
				done = n
			}
			continue
		}
		if len(p) != 4 || p[0] != "ADV" {
			continue
		}
		a, e := appleble.ParseMAC(p[1])
		v, re := strconv.ParseInt(p[2], 10, 8)
		b, he := hex.DecodeString(p[3])
		if e == nil && re == nil && he == nil && len(b) > 0 {
			ads = append(ads, appleble.Advertisement{Address: a, RSSI: int(v), ManufacturerData: b, ObservedAt: now})
			if enough != nil && enough(ads) {
				return ads, len(ads), nil
			}
		}
	}
	if e := s.Err(); e != nil {
		return ads, 0, e
	}
	if done < 0 {
		return ads, 0, fmt.Errorf("missing DONE record")
	}
	return ads, done, nil
}
