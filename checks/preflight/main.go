// Run from server/ with the Dart SDK on PATH. The normal server must be stopped.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"time"
)

const endpoint = "127.0.0.1:18655"

// Each sensitive operation needs its own successful, anonymous status reply.
var script = []string{
	"old", "chat2", "bad-status",
	"status", "profile",
	"status", "messages",
	"status", "lobby",
	"old", "fill2",
	"status", "fill",
	"status", "pulse",
	"duplicate",
}

type probe struct {
	mu     sync.Mutex
	calls  int
	failed bool
}

func valid(r *http.Request, route string) bool {
	contentType := r.Header.Get("Content-Type")
	if r.TLS == nil || r.Method != "POST" || r.Host != endpoint || r.RequestURI != "/v2/"+route ||
		(contentType != "application/json" && contentType != "application/json; charset=utf-8") {
		return false
	}
	expected := map[string]string{
		"X-Vistokrat-App": "0.1.16", "X-Vistokrat-Protocol": "2",
		"X-Vistokrat-Rules": "1", "X-Vistokrat-Engine": "0.1.1",
	}
	body := map[string]any{}
	key := strings.Repeat("a", 64)
	switch route {
	case "profile":
		body = map[string]any{"profileKey": key, "nick": "Tester"}
	case "messages":
		expected["X-Vistokrat-Friends"] = "1"
		expected["X-Vistokrat-Chat"] = "1"
		body = map[string]any{"profileKey": key, "peer": strings.Repeat("B", 12),
			"channel": strings.Repeat("C", 26), "request": strings.Repeat("d", 32), "text": "Loopback test"}
	case "lobby", "fill":
		expected["Authorization"] = "Bearer " + strings.Repeat("T", 32)
		if route == "fill" {
			body["members"] = float64(1)
			expected["X-Vistokrat-Fill"] = "1"
		}
	case "pulse":
		expected["X-Vistokrat-Friends"] = "1"
		body = map[string]any{"profileKey": key, "active": true}
	}
	for k, v := range expected {
		if !reflect.DeepEqual(r.Header.Values(k), []string{v}) {
			return false
		}
	}
	for k := range r.Header {
		switch k {
		case "Content-Type", "Content-Length", "User-Agent", "Accept-Encoding", "Connection":
		default:
			if _, ok := expected[k]; !ok {
				return false
			}
		}
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	if err != nil || len(b) > 4096 {
		return false
	}
	if route == "status" {
		return string(b) == "{}"
	}
	var actual map[string]any
	return json.Unmarshal(b, &actual) == nil && reflect.DeepEqual(body, actual)
}

func (p *probe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	index := p.calls
	p.calls++
	if index >= len(script) {
		p.failed = true
		w.WriteHeader(400)
		return
	}
	step := script[index]
	route := "status"
	switch step {
	case "profile", "messages", "lobby", "fill", "pulse":
		route = step
	}
	if !valid(r, route) {
		p.failed = true
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if step == "old" {
		w.WriteHeader(http.StatusUpgradeRequired)
		fmt.Fprint(w, `{"error":"update_required"}`)
		return
	}
	for key, value := range map[string]string{
		"Server": "0.3.0", "Engine-Build": "0.1.1+2", "Engine": "0.1.1", "Rules": "1",
		"Protocol": "2", "Update": "current", "Chat": "1", "Friends": "1", "Fill": "1",
	} {
		h.Set("X-Vistokrat-"+key, value)
	}
	switch step {
	case "chat2":
		h.Set("X-Vistokrat-Chat", "2")
	case "fill2":
		h.Set("X-Vistokrat-Fill", "2")
	case "duplicate":
		h.Add("X-Vistokrat-Friends", "1")
	case "bad-status":
		fmt.Fprint(w, `{"ok":false}`)
		return
	case "lobby":
		fmt.Fprint(w, `{"room":"123456","seats":6,"members":1,"seat":0,"target":10,"names":["Tester"]}`)
		return
	}
	fmt.Fprint(w, `{"ok":true}`)
}

func run() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(5 * time.Minute),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, BasicConstraintsValid: true, IsCA: true,
		KeyUsage:    x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", endpoint)
	if err != nil {
		return err
	} // Never send the test to an existing service.
	trace := &probe{}
	s := &httptest.Server{
		Listener: listener,
		TLS:      &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}},
		Config: &http.Server{Handler: trace, ErrorLog: log.New(io.Discard, "", 0),
			ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second},
	}
	s.StartTLS()
	defer s.Close()
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "dart", "-DPREF_ONLINE_ROOT="+base64.StdEncoding.EncodeToString(pemBytes), "checks/check_preflight.dart")
	// Only test-step names are safe to report, never headers, bodies or credentials.
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	err = cmd.Run()
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if trace.failed || trace.calls != len(script) {
		return fmt.Errorf("unexpected HTTPS sequence after %d requests (Dart result: %v)", trace.calls, err)
	}
	if err != nil {
		return errors.New("Dart client rejected the expected preflight results")
	}
	fmt.Printf("Dart preflight verified: %d HTTPS requests, including profile, chat, restored seat, fill and presence.\n", trace.calls)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
