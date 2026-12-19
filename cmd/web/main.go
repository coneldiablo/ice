//go:build js && wasm

// Browser bridge. Only the TLS byte stream crosses the relay.
package main

import (
	"crypto/tls"
	"net"
	"sync"
	"syscall/js"
	"time"

	"github.com/coneldiablo/ice/internal/pqchat"
)

type link struct {
	id         string
	link, wire net.Conn
	frames     chan []byte
	messages   chan string
	done       chan struct{}
	once       sync.Once
}

var cert tls.Certificate
var links = map[string]*link{}
var mu sync.Mutex

func emit(id, kind string, payload any) { js.Global().Call("iceEvent", id, kind, payload) }
func (l *link) stop() {
	l.once.Do(func() {
		mu.Lock()
		delete(links, l.id)
		mu.Unlock()
		close(l.done)
		l.wire.Close()
		l.link.Close()
		emit(l.id, "closed", nil)
	})
}
func (l *link) incoming() {
	defer l.stop()
	for {
		select {
		case data := <-l.frames:
			if _, err := l.wire.Write(data); err != nil {
				return
			}
		case <-l.done:
			return
		}
	}
}
func (l *link) outgoing() {
	defer l.stop()
	var b [20 << 10]byte
	for {
		n, err := l.wire.Read(b[:])
		if err != nil {
			return
		}
		data := js.Global().Get("Uint8Array").New(n)
		js.CopyBytesToJS(data, b[:n])
		emit(l.id, "wire", data)
	}
}
func (l *link) run(host bool, pin string, census pqchat.Census) {
	defer l.stop()
	var conn *pqchat.Conn
	var err error
	if host {
		conn, err = pqchat.Accept(l.link, pqchat.ServerConfig(cert), census)
	} else {
		conn, err = pqchat.Dial(l.link, pin)
	}
	if err != nil {
		return
	}
	defer conn.Close()
	c := conn.Census()
	emit(l.id, "secure", map[string]any{"nests": int(c.Pairs), "day": c.DayUTC, "wind": float64(c.Wind.SpeedTenths) / 10, "deg": int(c.Wind.Direction), "weather": !c.Wind.SampleUTC.IsZero()})
	go func() {
		defer l.stop()
		for {
			select {
			case msg := <-l.messages:
				if conn.WriteMessage(msg) != nil {
					return
				}
			case <-l.done:
				return
			}
		}
	}()
	for {
		plain, err := conn.ReadMessage()
		if err != nil {
			return
		}
		emit(l.id, "message", plain)
	}
}

func command(_ js.Value, args []js.Value) any {
	if len(args) != 3 {
		return false
	}
	id, op, v := args[0].String(), args[1].String(), args[2]
	if len(id) > 80 {
		return false
	}
	mu.Lock()
	l := links[id]
	if op == "open" && l == nil && len(links) < 16 {
		a, b := net.Pipe()
		l = &link{id: id, link: a, wire: b, frames: make(chan []byte, 48), messages: make(chan string, 96), done: make(chan struct{})}
		links[id] = l
		mu.Unlock()
		c := pqchat.Census{Pairs: uint32(v.Get("nests").Int())}
		if sample := v.Get("sample").Float(); sample > 0 {
			c.Wind = pqchat.Wind{SpeedTenths: uint16(v.Get("wind").Int()), Direction: uint16(v.Get("deg").Int()), SampleUTC: time.Unix(int64(sample), 0).UTC()}
		}
		go l.incoming()
		go l.outgoing()
		go l.run(v.Get("host").Bool(), v.Get("pin").String(), c)
		return true
	}
	mu.Unlock()
	if l == nil {
		return false
	}
	switch op {
	case "close":
		go l.stop()
		return true
	case "send":
		value := v.String()
		if len(value) > 32<<10 {
			return false
		}
		select {
		case l.messages <- value:
			return true
		default:
			go l.stop()
		}
	case "wire":
		if v.Length() > 20<<10 || v.Length() < 1 {
			return false
		}
		data := make([]byte, v.Length())
		js.CopyBytesToGo(data, v)
		select {
		case l.frames <- data:
			return true
		default:
			go l.stop()
		}
	}
	return false
}
func main() {
	var err error
	var pin string
	cert, pin, err = pqchat.Identity()
	if err != nil {
		panic(err)
	}
	js.Global().Set("iceCore", js.FuncOf(command))
	emit("", "ready", pin)
	select {}
}
