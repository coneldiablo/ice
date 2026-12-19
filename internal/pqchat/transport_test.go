package pqchat

import (
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"time"
)

func TestRoomSession(t *testing.T) {
	cert, pin, err := Identity()
	if err != nil {
		t.Fatal(err)
	}
	wanted := Census{Pairs: 170, Wind: Wind{SpeedTenths: 98, Direction: 232, SampleUTC: time.Now().UTC().Truncate(time.Second)}}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	accepted := make(chan *Conn, 1)
	go func() {
		server, err := Accept(a, ServerConfig(cert), wanted)
		if err != nil {
			t.Error(err)
		}
		accepted <- server
	}()
	client, err := Dial(b, pin)
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	if server == nil {
		t.Fatal("missing host")
	}
	state := client.tls.ConnectionState()
	if state.Version != tls.VersionTLS13 || state.CurveID != tls.SecP384r1MLKEM1024 {
		t.Fatal("incorrect exchange")
	}
	if client.census.Pairs != 170 || client.census.Wind != wanted.Wind {
		t.Fatal("wrong public data")
	}
	base, err := penguinKeys(state, client.census)
	if err != nil {
		t.Fatal(err)
	}
	alt := client.census
	alt.Pairs++
	other, err := penguinKeys(state, alt)
	if err != nil || string(base[:32]) == string(other[:32]) || string(base[32:]) == string(other[32:]) {
		t.Fatal("census not applied")
	}
	alt = client.census
	alt.Wind.Direction++
	other, err = penguinKeys(state, alt)
	if err != nil || string(base) == string(other) {
		t.Fatal("wind not applied")
	}
	for i := range 5 {
		msg := strings.Repeat("Привет! 🐧", 1+200*i)
		done := make(chan error, 1)
		go func() { done <- client.WriteMessage(msg) }()
		v, err := server.ReadMessage()
		if err != nil || v != msg {
			t.Fatal("delivery failed", err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		client, server = server, client
	}
}
func TestWrongPin(t *testing.T) {
	c, _, err := Identity()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	b, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	go func() { Accept(a, ServerConfig(c), Census{Pairs: 170}) }()
	if _, err := Dial(b, strings.Repeat("00", 32)); err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("expected pin mismatch, got %v", err)
	}
}
