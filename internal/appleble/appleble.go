package appleble

import (
	"crypto/aes"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const AppleCompanyID = 0x004C
const InvalidRSSI = 127

type TLV struct {
	Type  byte
	Value []byte
}
type Advertisement struct {
	Address          [6]byte
	RSSI             int
	ManufacturerData []byte
	ObservedAt       time.Time
}
type MatchKind string

const (
	MatchNone        MatchKind = "none"
	MatchIRK         MatchKind = "irk"
	MatchIdentityMAC MatchKind = "identity_mac"
)

type Evaluation struct {
	Matched                                    bool
	HitCount, BestQualifyingRSSI, BestSeenRSSI int
	HasSeenTarget                              bool
	MatchKind                                  MatchKind
	MatchedAddress                             [6]byte
	MatchedIRKIndex                            int
	ContinuityTypes                            []byte
	TotalFrames                                int
}

func ParseMAC(s string) (a [6]byte, err error) {
	s = strings.TrimSpace(s)
	if len(s) == 17 {
		sep := s[2]
		if sep != ':' && sep != '-' {
			return a, errors.New("invalid MAC separator")
		}
		parts := strings.Split(s, string(sep))
		if len(parts) != 6 {
			return a, errors.New("invalid MAC")
		}
		for _, p := range parts {
			if len(p) != 2 {
				return a, errors.New("invalid MAC octet")
			}
		}
		s = strings.Join(parts, "")
	}
	b, e := hex.DecodeString(s)
	if e != nil || len(b) != 6 {
		return a, errors.New("invalid MAC")
	}
	copy(a[:], b)
	return a, nil
}
func FormatMAC(a [6]byte) string {
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", a[0], a[1], a[2], a[3], a[4], a[5])
}
func ParseIRK(s string) (k [16]byte, err error) {
	s = strings.TrimSpace(s)
	var b []byte
	if v, ok := strings.CutPrefix(s, "base64:"); ok {
		b, err = base64.StdEncoding.DecodeString(v)
	} else {
		v, le := strings.CutPrefix(s, "le:")
		v = strings.NewReplacer(" ", "", ":", "", "-", "").Replace(v)
		b, err = hex.DecodeString(strings.TrimPrefix(strings.ToLower(v), "0x"))
		if le {
			for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
				b[i], b[j] = b[j], b[i]
			}
		}
	}
	if err != nil || len(b) != 16 {
		return k, errors.New("invalid IRK encoding or length")
	}
	copy(k[:], b)
	if k == [16]byte{} {
		return k, errors.New("zero IRK")
	}
	return k, nil
}
func IsRPA(a [6]byte) bool { return a[0]&0xc0 == 0x40 }
func AH(k [16]byte, p [3]byte) [3]byte {
	var b [16]byte
	copy(b[13:], p[:])
	c, _ := aes.NewCipher(k[:])
	c.Encrypt(b[:], b[:])
	return [3]byte(b[13:])
}
func ResolveRPA(k [16]byte, a [6]byte) bool {
	if !IsRPA(a) {
		return false
	}
	h := AH(k, [3]byte(a[:3]))
	return subtle.ConstantTimeCompare(h[:], a[3:]) == 1
}
func ParseContinuityTLVs(b []byte) (out []TLV, complete bool) {
	for len(b) > 0 {
		if len(b) < 2 || int(b[1]) > len(b)-2 {
			return out, false
		}
		n := 2 + int(b[1])
		out = append(out, TLV{b[0], b[2:n]})
		b = b[n:]
	}
	return out, true
}

type Matcher struct {
	irks            [][16]byte
	macs            [][6]byte
	types           []byte
	threshold, hits int
}

func NewMatcher(k [][16]byte, a [][6]byte, t []byte, r, h int) *Matcher {
	return &Matcher{k, a, t, r, h}
}
func (m *Matcher) identity(a [6]byte) (MatchKind, int) {
	for _, v := range m.macs {
		if v == a {
			return MatchIdentityMAC, -1
		}
	}
	for i, k := range m.irks {
		if ResolveRPA(k, a) {
			return MatchIRK, i
		}
	}
	return MatchNone, -1
}
func (m *Matcher) Evaluate(ads []Advertisement) Evaluation {
	e := Evaluation{TotalFrames: len(ads), MatchedIRKIndex: -1, MatchKind: MatchNone, BestSeenRSSI: InvalidRSSI, BestQualifyingRSSI: InvalidRSSI}
	for _, a := range ads {
		if len(a.ManufacturerData) == 0 {
			continue
		}
		kind, i := m.identity(a.Address)
		if kind == MatchNone {
			continue
		}
		tlvs, _ := ParseContinuityTLVs(a.ManufacturerData)
		allowed := len(m.types) == 0
		for _, v := range tlvs {
			if slices.Contains(m.types, v.Type) {
				allowed = true
			}
		}
		if !allowed {
			continue
		}
		e.HasSeenTarget = true
		if a.RSSI > 0 {
			continue
		}
		if e.BestSeenRSSI == InvalidRSSI || a.RSSI > e.BestSeenRSSI {
			e.BestSeenRSSI = a.RSSI
		}
		if a.RSSI < m.threshold {
			continue
		}
		e.HitCount++
		if e.HitCount == 1 || a.RSSI > e.BestQualifyingRSSI {
			e.BestQualifyingRSSI = a.RSSI
			e.MatchedAddress = a.Address
			e.MatchedIRKIndex = i
			e.MatchKind = kind
		}
		for _, v := range tlvs {
			if !slices.Contains(e.ContinuityTypes, v.Type) {
				e.ContinuityTypes = append(e.ContinuityTypes, v.Type)
			}
		}
	}
	e.Matched = e.HitCount >= m.hits
	return e
}
