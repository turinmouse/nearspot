//go:build linux

package android

import (
	"context"
	"encoding/binary"
	"errors"
	"log"
	"net"
	"os"
	"strings"
	"syscall"
)

const (
	rtmgrpLink       = 0x1
	rtmgrpIPv4IfAddr = 0x10
	rtmgrpIPv6IfAddr = 0x100
)

func shouldWakeNetlink(pkt []byte) bool {
	msgs, err := syscall.ParseNetlinkMessage(pkt)
	if err != nil {
		return true
	}
	for _, m := range msgs {
		switch m.Header.Type {
		case syscall.RTM_NEWLINK, syscall.RTM_DELLINK:
			attrs, err := syscall.ParseNetlinkRouteAttr(&m)
			if err != nil {
				return true
			}
			found := false
			for _, a := range attrs {
				if a.Attr.Type == syscall.IFLA_IFNAME {
					found = true
					if !ignoredNetlinkInterface(strings.TrimRight(string(a.Value), "\x00")) {
						return true
					}
					break
				}
			}
			if !found {
				return true
			}
		case syscall.RTM_NEWADDR, syscall.RTM_DELADDR:
			if len(m.Data) < 8 {
				return true
			}
			idx := int(binary.NativeEndian.Uint32(m.Data[4:8]))
			ifc, err := net.InterfaceByIndex(idx)
			if err != nil || !ignoredNetlinkInterface(ifc.Name) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func WatchNetwork(ctx context.Context, out chan<- struct{}) {
	const linkAndAddressGroups = rtmgrpLink | rtmgrpIPv4IfAddr | rtmgrpIPv6IfAddr
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, syscall.NETLINK_ROUTE)
	if err != nil {
		log.Print(err)
		return
	}
	socket := os.NewFile(uintptr(fd), "netlink-route")
	defer socket.Close()
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: linkAndAddressGroups}); err != nil {
		log.Print(err)
		return
	}
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	defer stop()
	buf := make([]byte, 8192)
	for ctx.Err() == nil {
		n, err := socket.Read(buf)
		if err != nil {
			if errors.Is(err, syscall.ENOBUFS) {
				select {
				case out <- struct{}{}:
				default:
				}
				continue
			}
			if ctx.Err() == nil {
				log.Print(err)
			}
			return
		}
		if !shouldWakeNetlink(buf[:n]) {
			continue
		}
		select {
		case out <- struct{}{}:
		default:
		}
	}
}
