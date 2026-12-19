package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coneldiablo/ice/internal/pqchat"
	"golang.org/x/term"
)

const (
	mint  = "\033[1;92m"
	cyan  = "\033[1;96m"
	gold  = "\033[1;93m"
	reset = "\033[0m"
)

type privateHistory struct{ term.History }

func (h privateHistory) Add(line string) {
	if strings.Contains(line, "/ice/#") {
		return
	}
	if _, _, ok := parseInvite(line); !ok {
		h.History.Add(line)
	}
}

type console struct {
	out    io.Writer
	read   func() (string, error)
	color  bool
	editor *term.Terminal
}

func openTerminal() (*console, func()) {
	sc := bufio.NewScanner(os.Stdin)
	ui := &console{out: os.Stdout, read: func() (string, error) {
		if sc.Scan() {
			return sc.Text(), nil
		}
		return "", io.EOF
	}}
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(out) || os.Getenv("TERM") == "dumb" {
		return ui, func() {}
	}
	cleanup := enableANSI()
	state, err := term.MakeRaw(in)
	if err != nil {
		cleanup()
		return ui, func() {}
	}
	ui.color = os.Getenv("NO_COLOR") == ""
	ed := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{os.Stdin, os.Stdout}, "")
	if w, h, err := term.GetSize(out); err == nil && w >= 10 {
		ed.SetSize(w, h)
	}
	ed.History = privateHistory{ed.History}
	ed.SetBracketedPasteMode(true)
	ui.editor = ed
	ui.read = func() (string, error) {
		line, e := ed.ReadLine()
		if errors.Is(e, term.ErrPasteIndicator) {
			e = nil
		}
		return line, e
	}
	ui.out = ed
	return ui, func() { ed.SetBracketedPasteMode(false); term.Restore(in, state); cleanup() }
}
func (u *console) line(color, body string) {
	if color != "" && u.color {
		body = color + body + reset
	}
	fmt.Fprintln(u.out, body)
}
func (u *console) info(s string) { u.line(cyan, " * "+s) }
func (u *console) prompt(text string) {
	if u.editor != nil {
		u.editor.SetPrompt(text)
	}
}
func (u *console) help() {
	u.info("/who  участники  ·  /nick Имя  сменить ник")
	u.info("/msg Ник текст  личка  ·  /me действие  ·  /roll 6")
	u.info("/link  показать ссылку  ·  /copy  скопировать")
	u.info("/ice  пингвины и ветер")
	u.info("/clear  очистить экран  ·  /exit  выйти")
}

func (r *room) command(s string) {
	s = strings.TrimSpace(clean(s))
	if s == "" {
		return
	}
	parts := strings.Fields(s)
	switch parts[0] {
	case "/quit", "/exit":
		r.ended = true
	case "/help", "/?":
		r.ui.help()
	case "/who":
		r.who()
	case "/copy":
		if !r.host() {
			r.ui.info("Ссылку выдаёт создатель комнаты.")
			return
		}
		if copyLink(context.Background(), invite(r.pin, r.access)) {
			r.ui.info("Ссылка скопирована. Отправь её другу в личке.")
		} else {
			r.ui.info("Буфер обмена недоступен. Скопируй строку вручную.")
			r.link()
		}
	case "/link":
		if r.host() {
			r.link()
		} else {
			r.ui.info("Ссылку выдаёт создатель комнаты.")
		}
	case "/ice", "/penguins":
		r.weather()
	case "/clear":
		if r.ui.editor != nil {
			r.ui.line("", "\033[2J\033[H")
		}
	case "/nick":
		if len(parts) != 2 || !nickPattern.MatchString(parts[1]) {
			r.ui.info("Ник — 1–20 букв, цифры, дефис или _")
			return
		}
		if r.host() {
			r.me.Name = r.unique(parts[1], r.me.ID)
			r.roster()
		} else if r.connected {
			r.current.send(message{Kind: "rename", Name: parts[1]})
		} else {
			r.me.Name = parts[1]
			r.ui.info("Ник · " + r.me.Name)
		}
	default:
		if strings.HasPrefix(s, "/") && parts[0] != "/me" && parts[0] != "/msg" && parts[0] != "/roll" {
			r.ui.info("Неизвестная команда. Помощь — /help")
			return
		}
		if !validText(s) {
			r.ui.info("Сообщение длиннее 2000 символов.")
			return
		}
		if !r.connected {
			r.ui.info("Нет связи. Сообщение не отправлено.")
			return
		}
		if r.host() {
			r.text(r.me, s, nil)
		} else {
			r.current.send(message{Kind: "text", Body: s})
		}
	}
}

func (r *room) prepare(ctx context.Context) error {
	c, pin, err := pqchat.Identity()
	if err != nil {
		return err
	}
	r.config = pqchat.ServerConfig(c)
	r.pin = pin
	r.access = randomHex(16)
	r.me.ID = randomHex(12)
	r.people = []person{r.me}
	cache := ""
	if base, e := os.UserCacheDir(); e == nil {
		dir := filepath.Join(base, "rechat")
		if os.MkdirAll(dir, 0700) == nil {
			cache = filepath.Join(dir, penguinCacheFile)
		}
	}
	r.public = newPenguinCensus(cache, mapppdURL)
	r.wind = newPetermannWind(petermannWindURL)
	var wait sync.WaitGroup
	wait.Go(func() { r.public.refreshAndReport(ctx) })
	wait.Go(func() { r.wind.refreshAndReport(ctx) })
	wait.Wait()
	go r.public.poll(ctx)
	go r.wind.poll(ctx)
	return nil
}

func (r *room) loop(ctx context.Context) {
	frames := make(chan frame, 256)
	events := make(chan incoming, 256)
	lines := make(chan string)
	go func() {
		defer close(lines)
		for {
			s, e := r.ui.read()
			if e != nil {
				return
			}
			select {
			case lines <- s:
			case <-ctx.Done():
				return
			}
		}
	}()
	root := "rechat-ice/1/" + r.pin[:32]
	for _, url := range routes {
		go relayLoop(ctx, url, root, r.host(), frames)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	hint := time.After(17 * time.Second)
	r.lastProbe = time.Now()
	for !r.ended {
		select {
		case <-ctx.Done():
			r.ended = true
		case line, ok := <-lines:
			if !ok {
				r.ended = true
				break
			}
			r.command(line)
		case f := <-frames:
			r.packet(ctx, f, events)
		case ev := <-events:
			r.event(ev)
		case now := <-tick.C:
			r.tick(now)
		case <-hint:
			if !r.connected {
				r.ui.info("Нет ответа. Проверь сеть и приглашение. Повторяем до /exit.")
			}
		}
	}
	for _, p := range r.peers {
		if p.user != nil || (!r.host() && r.connected) {
			p.send(message{Kind: "bye"})
		}
	}
	if len(r.peers) > 0 {
		time.Sleep(350 * time.Millisecond)
	}
	for _, p := range r.peers {
		p.close()
	}
}
func run() error {
	nick := flag.String("nick", "", "Ник, например Полярник")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "reChat · Льдина\n  ice             Enter создаёт комнату, ссылка подключает\n  ice host        создать комнату\n  ice join        запросить приглашение\n  ice -nick Имя   свой ник")
	}
	flag.Parse()
	if flag.NArg() > 1 || (flag.Arg(0) != "" && flag.Arg(0) != "join" && flag.Arg(0) != "host") {
		flag.Usage()
		return fmt.Errorf("вставь ссылку после запуска")
	}
	if *nick != "" && !nickPattern.MatchString(*nick) {
		return fmt.Errorf("ник — 1–20 букв, цифры, дефис или _")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	ui, restore := openTerminal()
	defer restore()
	log.SetOutput(io.Discard)
	ui.line(mint, "  ╭────────────────────────────────╮")
	ui.line(mint, "  │  reChat  //  ЛЬДИНА    v1.1    │")
	ui.line(mint, "  ╰────────────────────────────────╯")
	ui.info("TLS 1.3 · P-384 + ML-KEM-1024 · AES-256-GCM")
	ui.info("Комната до 6 человек. Хост может читать личку.")
	r := room{ui: ui, relays: map[*relay]bool{}, peers: map[key]*peer{}, seen: map[string]bool{}, resume: randomHex(24)}
	host := flag.Arg(0) == "host"
	if !host {
		if flag.Arg(0) == "" {
			ui.line(gold, "  Enter — создать комнату")
		}
		ui.line(gold, "  Вставь приглашение друга и нажми Enter для входа")
		ui.prompt("ice > ")
		for {
			s, err := ui.read()
			if err != nil {
				return nil
			}
			s = strings.TrimSpace(s)
			if s == "/exit" {
				return nil
			}
			if s == "" && flag.Arg(0) == "" {
				host = true
				break
			}
			var ok bool
			r.pin, r.access, ok = parseInvite(s)
			if ok {
				break
			}
			ui.info("Нужна полная ссылка из /link или кнопки «Пригласить».")
		}
	}
	if *nick != "" {
		r.me.Name = *nick
	} else {
		label := "Адели"
		if host {
			label = "Капитан"
		}
		r.me.Name = fmt.Sprintf("%s-%d", label, 99+number(900))
	}
	if host {
		ui.info("Готовим комнату и запрашиваем погоду…")
		if err := r.prepare(ctx); err != nil {
			return err
		}
	} else {
		ui.info("Ищем комнату…")
	}
	ui.info("/help — команды · /exit — выход")
	ui.prompt("ice › ")
	r.loop(ctx)
	ui.info("Рыба сдана, лёд одобрил.")
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
