//go:build preferans_docker

package main

/*
#cgo LDFLAGS: -lseccomp
#include <seccomp.h>
#include <sys/socket.h>
#include <errno.h>

// Add a filter to the current process, on top of Docker's default profile.
// Accept on the existing listener remains possible. New sockets are Unix only.
static int restrict_sockets(void) {
	scmp_filter_ctx ctx = seccomp_init(SCMP_ACT_ALLOW);
	if (!ctx) return -ENOMEM;
	int ret = seccomp_attr_set(ctx, SCMP_FLTATR_CTL_TSYNC, 1);
	if (!ret) ret = seccomp_rule_add(ctx, SCMP_ACT_ERRNO(EPERM), SCMP_SYS(socket),
		1, SCMP_A0(SCMP_CMP_NE, AF_UNIX));
	if (!ret) ret = seccomp_load(ctx);
	seccomp_release(ctx);
	return ret;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"syscall"
)

func restrictSockets() error {
	if rc := C.restrict_sockets(); rc != 0 {
		return fmt.Errorf("could not isolate gateway sockets: %d", rc)
	}
	// Fail closed on a missed filter, without sending any network packets.
	for _, family := range []int{syscall.AF_INET, syscall.AF_INET6} {
		for _, kind := range []int{syscall.SOCK_STREAM, syscall.SOCK_DGRAM} {
			fd, err := syscall.Socket(family, kind, 0)
			if fd >= 0 {
				syscall.Close(fd)
			}
			if !errors.Is(err, syscall.EPERM) {
				return errors.New("gateway network isolation check failed")
			}
		}
	}
	return nil
}
