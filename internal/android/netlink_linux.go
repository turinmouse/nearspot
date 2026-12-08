//go:build linux

package android

import (
	"context"
	"errors"
	"log"
	"os"
	"syscall"
)

const (
	rtmgrpLink       = 0x1
	rtmgrpIPv4IfAddr = 0x10
	rtmgrpIPv6IfAddr = 0x100
)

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
		if _, err := socket.Read(buf); err != nil {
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
		select {
		case out <- struct{}{}:
		default:
		}
	}
}
