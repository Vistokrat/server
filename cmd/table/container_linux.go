//go:build preferans_docker

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const endpoint = "127.0.0.1:18655"
const credentials = "/identity/table"

// The Linux process is stopped by Docker's SIGTERM, not by the launcher's stdin.
var localStop <-chan struct{}

func main() {
	if os.Geteuid() == 0 || len(os.Args) != 2 {
		log.Fatal("use Compose as a non-root user")
	}
	switch os.Args[1] {
	case "version":
		printVersion()
	case "init":
		if err := provision(credentials); err != nil {
			log.Fatal(err)
		}
	case "serve":
		run(startContainer())
	case "gateway":
		if err := gateway(); err != nil {
			log.Fatal(err)
		}
	case "public":
		root, err := os.ReadFile(filepath.Join(credentials, "ca.pem"))
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(map[string][]byte{"PREF_ONLINE_ROOT": root}); err != nil {
			log.Fatal(err)
		}
	case "health":
		if err := checkHealth(); err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatal("unknown table command")
	}
}

// Persist only the serving key and public certificates. Never replace a broken
// or expired identity silently, since each Android build trusts one local CA.
func provision(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		_, err = loadPair(dir)
		return err
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	issuer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	server, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Preferans local test issuer"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 3, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Preferans loopback"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	root, err := x509.CreateCertificate(rand.Reader, ca, ca, &issuer.PublicKey, issuer)
	if err != nil {
		return err
	}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, &server.PublicKey, issuer)
	if err != nil {
		return err
	}
	key, err := x509.MarshalPKCS8PrivateKey(server)
	if err != nil {
		return err
	}
	defer clear(key)
	for _, f := range []struct {
		name, kind string
		data       []byte
	}{
		{"ca.pem", "CERTIFICATE", root}, {"cert.pem", "CERTIFICATE", cert}, {"key.pem", "PRIVATE KEY", key},
	} {
		block := pem.EncodeToMemory(&pem.Block{Type: f.kind, Bytes: f.data})
		err = os.WriteFile(filepath.Join(tmp, f.name), block, 0600)
		clear(block)
		if err != nil {
			return err
		}
	}
	if _, err = loadPair(tmp); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

func roots(dir string) (*x509.CertPool, error) {
	root, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(root) {
		return nil, errors.New("invalid lab CA")
	}
	return pool, nil
}

func loadPair(dir string) (tls.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		return tls.Certificate{}, err
	}
	pool, err := roots(dir)
	if err != nil {
		return tls.Certificate{}, err
	}
	if pair.Leaf == nil {
		return tls.Certificate{}, errors.New("invalid leaf certificate")
	}
	_, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "127.0.0.1"})
	return pair, err
}

func startContainer() (*http.Server, net.Listener, error) {
	pair, err := loadPair(credentials)
	if err != nil {
		return nil, nil, err
	}
	// A crash can leave a stale socket while the gateway keeps the volume alive.
	if info, err := os.Lstat(socketPath); err == nil && info.Mode()&os.ModeSocket != 0 {
		if err := os.Remove(socketPath); err != nil {
			return nil, nil, err
		}
	}
	l, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, nil, err
	}
	return serveTable(tls.NewListener(l, &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair},
	}), endpoint)
}

func checkHealth() error {
	pool, err := roots(credentials)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
		},
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13},
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequest(http.MethodPost, "https://"+endpoint+apiPrefix+"view", bytes.NewBufferString("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	setProbeHeaders(req.Header)
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("unexpected health response %d", response.StatusCode)
	}
	return nil
}
