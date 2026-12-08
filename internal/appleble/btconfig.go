package appleble

import (
	"bufio"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
)

type BondedDevice struct {
	Address, Name     string
	IRK               [16]byte
	HasIRK, Encrypted bool
	RawLEKeyPID       string
}

func ParseBTConfig(r io.Reader) []BondedDevice {
	var out []BondedDevice
	var d *BondedDevice
	s := bufio.NewScanner(r)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if strings.HasPrefix(line, "[") {
			d = nil
			a, e := ParseMAC(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]"))
			if e == nil {
				out = append(out, BondedDevice{Address: FormatMAC(a)})
				d = &out[len(out)-1]
			}
			continue
		}
		if d == nil {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Name":
			d.Name = v
		case "LE_KEY_PID":
			d.RawLEKeyPID = v
			_, err := hex.DecodeString(v)
			d.Encrypted = err != nil || len(v) < 32
			if !d.Encrypted {
				d.IRK, err = ParseIRK("le:" + v[:32])
				d.HasIRK = err == nil
			}
		}
	}
	return out
}
func DiscoverBondedDevices(paths []string) ([]BondedDevice, string, error) {
	if len(paths) == 0 {
		paths = []string{"/data/misc/bluedroid/bt_config.conf", "/data/misc/bluetooth/bt_config.conf"}
	}
	var errs []error
	for _, p := range paths {
		f, e := os.Open(p)
		if e != nil {
			errs = append(errs, e)
			continue
		}
		defer f.Close()
		return ParseBTConfig(f), p, nil
	}
	return nil, "", errors.Join(errs...)
}
