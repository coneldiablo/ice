package main

import (
	"bytes"
	"crypto/tls"
	"strings"
	"testing"
)

func TestBrowserInvite(t *testing.T) {
	pin := randomHex(32)
	secret := randomHex(16)
	url := invite(pin, secret)
	for _, s := range []string{url, strings.TrimPrefix(url, home+"#"), " " + url + "\r\n"} {
		p, a, ok := parseInvite(s)
		if !ok || p != pin || a != secret {
			t.Fatal("invite round trip failed")
		}
	}
	for _, s := range []string{home, home + "?go", url + "?", url[:len(url)-1], "https://example.org/" + url} {
		if _, _, ok := parseInvite(s); ok {
			t.Fatal("bad invite accepted")
		}
	}
}
func TestTerminalSafety(t *testing.T) {
	out := clean("one\r\n\x1b[2J\u202e\u009bПривет")
	if strings.ContainsAny(out, "\r\n\x1b\u202e\u009b") || !strings.Contains(out, "Привет") {
		t.Fatal("unexpected terminal controls")
	}
	if validText(strings.Repeat("🐧", 1001)) || !validText(strings.Repeat("🐧", 1000)) {
		t.Fatal("browser UTF-16 limit differs")
	}
}
func TestPrivateAndReplay(t *testing.T) {
	var buf bytes.Buffer
	h := &room{config: &tls.Config{}, ui: &console{out: &buf}, me: person{ID: randomHex(12), Name: "host"}, peers: map[key]*peer{}, seen: map[string]bool{}, access: randomHex(16)}
	h.roster()
	join := func(nick, code string) *peer {
		p := newPeer(key{r: &relay{}, sid: randomHex(12)})
		h.peers[p.key] = p
		t.Cleanup(p.close)
		h.fromGuest(p, message{Kind: "join", Access: code, Resume: randomHex(24), Name: nick})
		return p
	}
	if p := join("guest", randomHex(16)); p.user != nil || len(h.peers) != 0 {
		t.Fatal("incorrect invitation admitted")
	}
	alice := join("Алиса", h.access)
	bob := join("Боб", h.access)
	beforeA, beforeB := len(alice.outgoing), len(bob.outgoing)
	h.fromGuest(alice, message{Kind: "text", Body: "/msg Боб приватно"})
	if len(h.history) != 0 || len(alice.outgoing) != beforeA+1 || len(bob.outgoing) != beforeB+1 || strings.Contains(buf.String(), "приватно") {
		t.Fatal("private delivery mismatch")
	}
	for range 55 {
		h.text(h.me, "общий", nil)
	}
	eve := join("Боб", h.access)
	if eve.user.Name == "Боб" {
		t.Fatal("duplicate nick")
	}
	count := 0
	for len(eve.outgoing) > 0 {
		m := <-eve.outgoing
		if m.Kind == "line" {
			count++
			if m.Body != "общий" {
				t.Fatal("wrong replay")
			}
		}
	}
	if count != 50 {
		t.Fatalf("expected 50, got %d", count)
	}
	join("D", h.access)
	join("E", h.access)
	if p := join("F", h.access); p.user != nil || (<-p.outgoing).Kind != "full" {
		t.Fatal("extra guest admitted")
	}
}
