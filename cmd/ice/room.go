package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/coneldiablo/ice/internal/pqchat"
)

const home = "https://coneldiablo.github.io/ice/"

var nickPattern = regexp.MustCompile(`^[\pL\pN_-]{1,20}$`)

func validID(s string, size int) bool {
	if len(s) != size {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
func randomHex(n int) string {
	data := make([]byte, n)
	rand.Read(data)
	return hex.EncodeToString(data)
}
func number(max int) int {
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(max)))
	return int(n.Int64()) + 1
}
func invite(pin, access string) string {
	b, _ := hex.DecodeString(pin + access)
	return home + "#" + base64.RawURLEncoding.EncodeToString(b)
}
func parseInvite(text string) (string, string, bool) {
	code := strings.TrimPrefix(strings.TrimSpace(text), home+"#")
	if len(code) != 64 {
		return "", "", false
	}
	buf, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || len(buf) != 48 {
		return "", "", false
	}
	return hex.EncodeToString(buf[:32]), hex.EncodeToString(buf[32:]), true
}
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, s)
}
func validText(body string) bool { return len(body) > 0 && len(utf16.Encode([]rune(body))) <= 2000 }

type person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type message struct {
	Kind   string   `json:"kind"`
	ID     string   `json:"id,omitempty"`
	Name   string   `json:"name,omitempty"`
	Access string   `json:"access,omitempty"`
	Resume string   `json:"resume,omitempty"`
	List   []person `json:"list,omitempty"`
	Key    string   `json:"key,omitempty"`
	From   string   `json:"from,omitempty"`
	To     string   `json:"to,omitempty"`
	At     int64    `json:"at,omitempty"`
	Text   string   `json:"text,omitempty"`
	Body   string   `json:"body,omitempty"`
}
type room struct {
	ui                  *console
	config              *tls.Config
	pin, access, resume string
	me                  person
	public              *penguinCensus
	wind                *petermannWind
	conditions          pqchat.Census
	relays              map[*relay]bool
	peers               map[key]*peer
	current             *peer
	people              []person
	history             []message
	seen                map[string]bool
	ids                 []string
	lastProbe, lastPing time.Time
	connected, ended    bool
}

func (r *room) host() bool { return r.config != nil }
func (r *room) snapshot() pqchat.Census {
	if r.host() {
		return pqchat.Census{Pairs: r.public.pairs(), Wind: r.wind.snapshot(time.Now())}
	}
	return r.conditions
}
func (r *room) weather() {
	c := r.snapshot()
	if c.Pairs == 0 {
		return
	}
	wind := "ветер неизвестен"
	if !c.Wind.SampleUTC.IsZero() {
		wind = fmt.Sprintf("%.1f км/ч · %d°", float64(c.Wind.SpeedTenths)/10, c.Wind.Direction)
	}
	place := "Петерман"
	if c.Pairs == pqchat.DefaultPenguinPairs {
		place = "Дейнджер (резерв)"
	}
	r.ui.info(fmt.Sprintf("%s · %d гнёзд · %s", place, c.Pairs, wind))
}
func (r *room) link() {
	r.ui.info("Приглашение для друзей · /copy копирует ссылку")
	r.ui.line("", invite(r.pin, r.access))
}
func (r *room) who() {
	names := make([]string, 0, len(r.people))
	for _, u := range r.people {
		n := u.Name
		if u.ID == r.me.ID {
			n += " (вы)"
		}
		names = append(names, n)
	}
	r.ui.info(fmt.Sprintf("В сети %d/6 · %s", len(names), strings.Join(names, ", ")))
}
func (r *room) unique(name, id string) string {
	original := []rune(name)
	base := string(original[:min(16, len(original))])
	for i := 2; ; i++ {
		found := false
		for _, u := range r.people {
			if u.ID != id && strings.EqualFold(name, u.Name) {
				found = true
				break
			}
		}
		if !found {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}
func (r *room) roster() {
	r.people = []person{r.me}
	for _, p := range r.peers {
		if p.user != nil {
			r.people = append(r.people, *p.user)
		}
	}
	for _, p := range r.peers {
		if p.user != nil {
			p.send(message{Kind: "roster", List: r.people})
		}
	}
	r.who()
}
func (r *room) display(m message) {
	if !validID(m.Key, 24) || r.seen[m.Key] || !nickPattern.MatchString(m.Name) || !validText(m.Body) {
		return
	}
	r.seen[m.Key] = true
	r.ids = append(r.ids, m.Key)
	if len(r.ids) > 500 {
		delete(r.seen, r.ids[0])
		r.ids = r.ids[1:]
	}
	label, color := m.Name, cyan
	if m.From == r.me.ID {
		color = mint
	}
	if m.To != "" {
		color = gold
		if m.From == r.me.ID {
			label = "лично → " + clean(m.To)
		} else {
			label = "лично от " + m.Name
		}
	}
	r.ui.line(color, fmt.Sprintf("%s  <%s> %s", time.UnixMilli(m.At).Format("15:04"), label, clean(m.Body)))
}
func (r *room) text(u person, body string, src *peer) {
	body = strings.TrimSpace(clean(body))
	if !validText(body) {
		return
	}
	var to, recipient string
	parts := strings.Fields(body)
	switch parts[0] {
	case "/msg":
		if len(parts) >= 3 {
			for _, v := range r.people {
				if parts[1] == v.Name && v.ID != u.ID {
					recipient = v.ID
					to = v.Name
					break
				}
			}
		}
		if recipient == "" {
			hint := "Проверь ник через /who. Формат /msg Ник текст"
			if src == nil {
				r.ui.info(hint)
			} else {
				src.send(message{Kind: "notice", Text: hint})
			}
			return
		}
		body = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(body, "/msg")), parts[1]))
	case "/roll":
		maxRoll := 100
		if len(parts) > 1 {
			if n, e := strconv.Atoi(parts[1]); e == nil {
				maxRoll = min(1000000, max(2, n))
			}
		}
		body = fmt.Sprintf("🎲 %d из %d", number(maxRoll), maxRoll)
	case "/me":
		body = "✦ " + u.Name + " " + strings.TrimSpace(strings.TrimPrefix(body, "/me"))
	}
	m := message{Kind: "line", Name: u.Name, From: u.ID, To: to, Body: body, At: time.Now().UnixMilli(), Key: randomHex(12)}
	if to == "" {
		r.history = append(r.history, m)
		if len(r.history) > 50 {
			r.history = r.history[1:]
		}
	}
	if to == "" || src == nil || recipient == r.me.ID {
		r.display(m)
	}
	for _, p := range r.peers {
		if p.user != nil && (to == "" || p == src || p.user.ID == recipient) {
			p.send(m)
		}
	}
}
func (r *room) remove(p *peer) {
	if r.peers[p.key] != p {
		return
	}
	delete(r.peers, p.key)
	p.close()
	if r.host() {
		if p.user != nil {
			r.roster()
		}
	} else if p == r.current {
		r.current = nil
		r.connected = false
		r.ui.info("Восстанавливаем соединение…")
		// The host can still associate this session id with the previous TLS stream.
		// Reconnect on a new MQTT subscription with a fresh session id.
		delete(r.relays, p.r)
		if p.r.cancel != nil {
			p.r.cancel()
		}
	}
}
func (r *room) fromGuest(p *peer, m message) {
	if p.user == nil {
		if m.Kind != "join" || subtle.ConstantTimeCompare([]byte(m.Access), []byte(r.access)) != 1 || !validID(m.Resume, 48) || !nickPattern.MatchString(m.Name) {
			r.remove(p)
			return
		}
		id := randomHex(12)
		for _, old := range r.peers {
			if old.user != nil && old.resume == m.Resume {
				id = old.user.ID
				r.remove(old)
				break
			}
		}
		if len(r.people) >= 6 {
			p.send(message{Kind: "full"})
			return
		}
		p.user = &person{ID: id, Name: r.unique(m.Name, id)}
		p.resume = m.Resume
		p.send(message{Kind: "welcome", ID: id, Name: p.user.Name})
		r.roster()
		for _, line := range r.history {
			p.send(line)
		}
		return
	}
	switch m.Kind {
	case "ping":
		p.send(message{Kind: "pong"})
	case "bye":
		r.remove(p)
	case "rename":
		if nickPattern.MatchString(m.Name) {
			p.user.Name = r.unique(m.Name, p.user.ID)
			r.roster()
		}
	case "text":
		r.text(*p.user, m.Body, p)
	}
}
func (r *room) fromHost(p *peer, m message) {
	if p != r.current {
		return
	}
	switch m.Kind {
	case "denied":
		r.ui.info("Приглашение отклонено. Попроси ссылку из /link.")
		r.ended = true
	case "full":
		r.ui.info("Комната заполнена. Заняты все шесть мест.")
		r.ended = true
	case "welcome":
		if !validID(m.ID, 24) || !nickPattern.MatchString(m.Name) {
			r.remove(p)
			return
		}
		r.me = person{ID: m.ID, Name: m.Name}
		r.connected = true
		r.ui.info("Вход выполнен · " + m.Name)
		r.weather()
	case "bye":
		r.ui.info("Создатель закрыл комнату.")
		r.ended = true
	case "roster":
		if !r.connected || len(m.List) > 6 {
			return
		}
		for _, u := range m.List {
			if !validID(u.ID, 24) || !nickPattern.MatchString(u.Name) {
				return
			}
		}
		for _, u := range m.List {
			if u.ID == r.me.ID {
				r.me = u
			}
		}
		r.people = m.List
		r.who()
	case "notice":
		r.ui.info(clean(m.Text))
	case "line":
		if r.connected {
			r.display(m)
		}
	}
}
func (r *room) packet(ctx context.Context, f frame, ev chan<- incoming) {
	switch f.state {
	case "up":
		r.relays[f.r] = true
		if r.host() && !r.connected {
			r.connected = true
			r.ui.info("Комната открыта · " + r.me.Name)
			r.weather()
			r.link()
		}
		if !r.host() && r.current == nil {
			go f.r.send(f.r.sid, []byte{1})
		}
		return
	case "down":
		delete(r.relays, f.r)
		for _, p := range r.peers {
			if p.r == f.r {
				r.remove(p)
			}
		}
		if r.host() && len(r.relays) == 0 {
			r.connected = false
			r.ui.info("Связь прервалась. Подключаемся снова…")
		}
		return
	}
	if !r.relays[f.r] || len(f.data) == 0 {
		return
	}
	k := key{f.r, f.sid}
	if len(f.data) == 1 {
		if r.host() && f.data[0] == 1 {
			select {
			case f.r.probes <- struct{}{}:
				go func() { defer func() { <-f.r.probes }(); f.r.send(f.sid, []byte{2}) }()
			default:
			}
		}
		if !r.host() && r.current == nil && f.sid == f.r.sid && f.data[0] == 2 {
			r.current = newPeer(k)
			r.peers[k] = r.current
			go r.current.run(ctx, nil, r.pin, pqchat.Census{}, ev)
		}
		return
	}
	p := r.peers[k]
	if r.host() && p == nil && len(r.peers) < 14 && len(f.data) >= 5 && f.data[0] == 22 {
		p = newPeer(k)
		r.peers[k] = p
		go p.run(ctx, r.config, r.pin, r.snapshot(), ev)
	}
	if p != nil {
		p.receive(f.data)
	}
}
func (r *room) event(e incoming) {
	if r.peers[e.p.key] != e.p {
		return
	}
	if e.closed {
		r.remove(e.p)
		return
	}
	if e.census.Pairs != 0 {
		if !r.host() {
			r.conditions = e.census
			e.p.send(message{Kind: "join", Access: r.access, Resume: r.resume, Name: r.me.Name})
		}
		return
	}
	e.p.last = time.Now()
	if r.host() {
		r.fromGuest(e.p, e.msg)
	} else {
		r.fromHost(e.p, e.msg)
	}
}
func (r *room) tick(now time.Time) {
	for _, p := range r.peers {
		limit := 24 * time.Second
		if p.user != nil || !r.host() && r.connected {
			limit = 95 * time.Second
		}
		if now.Sub(p.last) > limit {
			r.remove(p)
		}
	}
	if r.host() {
		return
	}
	if r.current == nil && now.Sub(r.lastProbe) >= 5*time.Second {
		for b := range r.relays {
			go b.send(b.sid, []byte{1})
		}
		r.lastProbe = now
	}
	if r.connected && r.current != nil && now.Sub(r.lastPing) >= 20*time.Second {
		r.current.send(message{Kind: "ping"})
		r.lastPing = now
	}
}
