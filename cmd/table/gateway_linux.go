//go:build preferans_docker

package main

import (
	"errors"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const socketPath = "/run/preferans/table.sock"

// The gateway has no access to the identity or the session volume. Its only
// upstream is a Unix socket. The end-to-end TLS stream is never decoded here.
func gateway() error {
	listener, err := net.Listen("tcp4", "0.0.0.0:18655")
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := restrictSockets(); err != nil {
		return err
	}
	log.Print("gateway ready: IPv4 and IPv6 socket creation denied")
	var streams sync.WaitGroup
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	go func() { <-stop; listener.Close() }()
	slots := make(chan struct{}, 128)
	for {
		client, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			// Give in-flight table responses time to reach their client.
			done := make(chan struct{})
			go func() { streams.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				log.Print("closing remaining gateway streams")
			}
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			streams.Add(1)
			go func() {
				defer streams.Done()
				defer func() { <-slots }()
				defer client.Close()
				server, err := net.DialTimeout("unix", socketPath, 2*time.Second)
				if err != nil {
					log.Print("table socket unavailable")
					return
				}
				defer server.Close()
				go copyStream(server, client)
				copyStream(client, server)
			}()
		default:
			client.Close()
		}
	}
}

// A peer closing one direction must wake blocked reads in the other direction.
func copyStream(dst, src net.Conn) {
	_, err := io.Copy(dst, src)
	if err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, syscall.ECONNRESET) {
		log.Print("interrupted TLS stream")
	}
	dst.Close()
	src.Close()
}
