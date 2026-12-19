package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/coneldiablo/ice/internal/pqchat"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

var routes = []string{"wss://broker.emqx.io:8084/mqtt", "wss://mqtt.iotbhai.io/mqtt"}

// Each new MQTT connection has a distinct identity. A failed route does not
// tear down other clients connected to the same host through another broker.
type relay struct {
	client     mqtt.Client
	probes     chan struct{}
	cancel     context.CancelFunc
	sendPrefix string
	sid        string
}
type frame struct {
	r     *relay
	sid   string
	data  []byte
	state string
}
type key struct {
	r   *relay
	sid string
}
type incoming struct {
	p      *peer
	msg    message
	closed bool
	census pqchat.Census
}

func (r *relay) send(sid string, data []byte) bool {
	if !r.client.IsConnectionOpen() {
		return false
	}
	tok := r.client.Publish(r.sendPrefix+sid, 0, false, data)
	return tok.WaitTimeout(6*time.Second) && tok.Error() == nil
}

func relayLoop(ctx context.Context, url, root string, host bool, ch chan<- frame) {
	for ctx.Err() == nil {
		runRelay(ctx, url, root, host, ch)
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Second):
		}
	}
}
func runRelay(ctx context.Context, url, root string, host bool, ch chan<- frame) {
	incoming, outgoing := root+"/in/", root+"/out/"
	r := &relay{sid: randomHex(12), probes: make(chan struct{}, 16)}
	if !host {
		incoming, outgoing = outgoing, incoming
	}
	r.sendPrefix = outgoing
	sub := incoming + "+"
	if !host {
		sub = incoming + r.sid
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.cancel = cancel
	opts := mqtt.NewClientOptions().AddBroker(url).SetProtocolVersion(4).SetAutoReconnect(false).
		SetClientID("ice" + randomHex(10)).SetCleanSession(true).SetConnectTimeout(9 * time.Second).
		SetWriteTimeout(7 * time.Second).SetKeepAlive(30 * time.Second).SetOrderMatters(true)
	opts.SetConnectionLostHandler(func(mqtt.Client, error) { cancel() })
	r.client = mqtt.NewClient(opts)
	defer r.client.Disconnect(150)
	wait := func(tok mqtt.Token) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(12 * time.Second):
			return false
		case <-tok.Done():
			return tok.Error() == nil
		}
	}
	if !wait(r.client.Connect()) {
		return
	}
	s := r.client.Subscribe(sub, 0, func(_ mqtt.Client, m mqtt.Message) {
		sid, ok := strings.CutPrefix(m.Topic(), incoming)
		if !ok || !validID(sid, 24) || m.Retained() || len(m.Payload()) == 0 || len(m.Payload()) > 20480 {
			return
		}
		select {
		case ch <- frame{r: r, sid: sid, data: append([]byte(nil), m.Payload()...)}:
		case <-ctx.Done():
		default:
		}
	})
	if !wait(s) {
		return
	}
	if ack, ok := s.(*mqtt.SubscribeToken); ok && ack.Result()[sub] >= 128 {
		return
	}
	select {
	case ch <- frame{r: r, state: "up"}:
	case <-ctx.Done():
		return
	}
	<-ctx.Done()
	select {
	case ch <- frame{r: r, state: "down"}:
	case <-time.After(time.Second):
	}
}

type peer struct {
	key
	plain, wire net.Conn
	packets     chan []byte
	outgoing    chan message
	done        chan struct{}
	once        sync.Once
	// Fields below are only read and written in the room loop.
	last   time.Time
	user   *person
	resume string
}

func newPeer(k key) *peer {
	a, b := net.Pipe()
	return &peer{key: k, plain: a, wire: b, packets: make(chan []byte, 128), outgoing: make(chan message, 128), done: make(chan struct{}), last: time.Now()}
}
func (p *peer) close() {
	p.once.Do(func() { close(p.done); p.plain.Close(); p.wire.Close() })
}
func (p *peer) send(m message) {
	select {
	case p.outgoing <- m:
	default:
		p.close()
	}
}
func (p *peer) receive(b []byte) {
	select {
	case p.packets <- b:
	default:
		p.close()
	}
}

// Match the WASM bridge: each publication carries a slice of a TLS byte stream.
// The public broker sees probe bytes and TLS traffic only.
func (p *peer) bridge() {
	go func() {
		defer p.close()
		for {
			select {
			case b := <-p.packets:
				if _, err := p.wire.Write(b); err != nil {
					return
				}
			case <-p.done:
				return
			}
		}
	}()
	go func() {
		defer p.close()
		for {
			buf := make([]byte, 20480)
			n, err := p.wire.Read(buf)
			if err != nil || !p.r.send(p.sid, buf[:n]) {
				return
			}
		}
	}()
}

func (p *peer) run(ctx context.Context, config *tls.Config, pin string, census pqchat.Census, events chan<- incoming) {
	defer func() {
		p.close()
		select {
		case events <- incoming{p: p, closed: true}:
		case <-ctx.Done():
		}
	}()
	p.bridge()
	var conn *pqchat.Conn
	var err error
	if config != nil {
		conn, err = pqchat.Accept(p.plain, config, census)
	} else {
		conn, err = pqchat.Dial(p.plain, pin)
	}
	if err != nil {
		return
	}
	select {
	case events <- incoming{p: p, census: conn.Census()}:
	case <-ctx.Done():
		return
	}
	go func() {
		defer p.close()
		for {
			select {
			case <-p.done:
				return
			case m := <-p.outgoing:
				raw, err := json.Marshal(m)
				if err != nil || conn.WriteMessage(string(raw)) != nil {
					return
				}
			}
		}
	}()
	for {
		raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal([]byte(raw), &m) != nil {
			return
		}
		select {
		case events <- incoming{p: p, msg: m}:
		case <-p.done:
			return
		case <-ctx.Done():
			return
		}
	}
}
