//go:build !preferans_docker

package main

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"os"
)

var localStop = make(chan struct{})

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		printVersion()
		return
	}
	run(startLocal())
}

// Only the local launcher supplies a server certificate and the unsealed key,
// via a private stdin pipe. Never place either credential on a command line.
func startLocal() (*http.Server, net.Listener, error) {
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		return nil, nil, errors.New("use server/run.ps1 -Mode serve")
	}
	cert, err := base64.StdEncoding.DecodeString(scanner.Text())
	if err != nil || !scanner.Scan() {
		return nil, nil, errors.New("invalid local certificate")
	}
	key, err := base64.StdEncoding.DecodeString(scanner.Text())
	if err != nil {
		return nil, nil, errors.New("missing server key")
	}
	defer clear(key)
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, nil, errors.New("local certificate mismatch")
	}
	if pair.Leaf == nil || pair.Leaf.VerifyHostname("127.0.0.1") != nil {
		return nil, nil, errors.New("invalid loopback certificate")
	}
	l, err := tls.Listen("tcp4", "127.0.0.1:18655", &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}})
	if err != nil {
		return nil, nil, err
	}
	// A closed parent pipe or an explicit stop from the launcher ends the lab.
	go func() {
		for scanner.Scan() {
			if scanner.Text() == "stop" {
				break
			}
		}
		close(localStop)
	}()
	return startWithListener(l)
}
