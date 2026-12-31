package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"revlock/internal/engine"
	"revlock/internal/push"
	"revlock/internal/vault"
)

// Notifications go out only to places that a person switched on: a phone or browser, and this computer's own.

type pushing struct {
	Key   string     `json:"key"`
	Subs  []push.Sub `json:"subs"`
	Here  bool       `json:"here"`
	All   bool       `json:"all,omitempty"`   // every message at once, not only what blocks
	Hour  *int       `json:"hour,omitempty"`  // when the rest comes, in one message
	Slack string     `json:"slack,omitempty"` // the address of a channel that gets every message
}

func (d *Daemon) pushing() (p pushing, err error) {
	t, err := d.e.Trust()
	if err == nil && len(t.Push) > 0 {
		err = json.Unmarshal(t.Push, &p)
	}
	return p, err
}

func (d *Daemon) editPushing(f func(*pushing) error) error {
	return d.e.EditTrust(func(t *engine.Trust) error {
		var p pushing
		if len(t.Push) > 0 {
			if err := json.Unmarshal(t.Push, &p); err != nil {
				return err
			}
		}
		if p.Key == "" {
			p.Key = push.NewKey()
		}
		if err := f(&p); err != nil {
			return err
		}
		t.Push, _ = json.Marshal(p)
		return nil
	})
}

type message struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	At    string `json:"at"` // the screen it opens
}

// notify tells the person at once, because work stands still without them.
func (d *Daemon) notify(title, text, at string) { d.send(title, text, at) }

// news is good to know and blocks nothing, so it waits for the one message of the day.
func (d *Daemon) news(title, text, at string) {
	p, err := d.pushing()
	if err != nil {
		return
	}
	if p.Slack != "" {
		go d.slack(p.Slack, title, text)
		p.Slack = ""
	}
	if !p.Here && len(p.Subs) == 0 {
		return
	}
	if p.All {
		d.reach(p, title, text, at)
	} else {
		d.bundle(title, text, at)
	}
}

func (d *Daemon) send(title, text, at string) {
	if p, err := d.pushing(); err == nil {
		d.reach(p, title, text, at)
	}
}

// channel accepts only the addresses that Slack and Discord hand out, so nothing else on the network can be reached.
var channel = regexp.MustCompile(`^https://(hooks\.slack\.com/services/[\w/-]{20,120}|discord\.com/api/webhooks/\d{10,25}/[\w-]{40,120})$`)

var forSlack = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func (d *Daemon) slack(to, title, text string) error {
	if !channel.MatchString(to) {
		return errors.New("this is not an address of a Slack or Discord channel")
	}
	b, _ := json.Marshal(map[string]any{"text": "*" + forSlack.Replace(title) + "*\n" + forSlack.Replace(text)})
	if strings.HasPrefix(to, "https://discord.com/") {
		b, _ = json.Marshal(map[string]any{"content": "**" + title + "**\n" + text, "allowed_mentions": map[string]any{"parse": []string{}}})
	}
	return tellChannel(d.ctx, to, b)
}

var tellChannel = func(ctx context.Context, to string, b []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	q, err := http.NewRequestWithContext(ctx, "POST", to, bytes.NewReader(b))
	if err != nil {
		return err
	}
	q.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(q)
	if err != nil {
		return errors.New("the channel could not be reached") // the error itself would hold the secret address
	}
	res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("the channel did not take the message (%s)", res.Status)
	}
	return nil
}

func (d *Daemon) reach(p pushing, title, text, at string) {
	if p.Slack != "" {
		go d.slack(p.Slack, title, text)
	}
	if p.Here {
		go here(title, text)
	}
	if len([]rune(text)) > 300 {
		text = string([]rune(text)[:300]) + "…"
	}
	_, site := rpID()
	for _, s := range p.Subs {
		go func() {
			ctx, cancel := context.WithTimeout(d.ctx, 25*time.Second)
			defer cancel()
			if err := push.Send(ctx, p.Key, site, s, message{title, text, at}, approvalTTL); errors.Is(err, push.ErrGone) {
				d.dropSub(s.Endpoint)
			} else if err != nil {
				log.Printf("message to %s: %v", s.Name, err)
			}
		}()
	}
}

func (d *Daemon) dropSub(endpoint string) error {
	return d.editPushing(func(p *pushing) error {
		for i, s := range p.Subs {
			if s.Endpoint == endpoint {
				p.Subs = append(p.Subs[:i], p.Subs[i+1:]...)
				break
			}
		}
		return nil
	})
}

func here(title, text string) {
	switch runtime.GOOS {
	case "darwin":
		// Passed as arguments, so nothing in a title can become a command.
		exec.Command("/usr/bin/osascript", "-e", "on run a", "-e", "display notification (item 2 of a) with title (item 1 of a)", "-e", "end run", "--", "Revlock: "+title, text).Run()
	case "linux":
		exec.Command("notify-send", "--app-name=Revlock", "--", "Revlock: "+title, text).Run()
	}
}

func (d *Daemon) pushRoutes(m *http.ServeMux) {
	view := func() (any, error) {
		p, err := d.pushing()
		type sub struct {
			Name string `json:"name"`
			ID   string `json:"id"`
		}
		l := []sub{}
		for i, s := range p.Subs {
			l = append(l, sub{s.Name, strconv.Itoa(i) + s.Endpoint[max(0, len(s.Endpoint)-12):]})
		}
		return map[string]any{"devices": l, "here": p.Here, "slack": p.Slack != "", "all": p.All, "hour": p.hour(), "can_here": runtime.GOOS != "windows" && vault.Default(d.e.Home)}, err
	}
	m.HandleFunc("GET /api/push", func(w http.ResponseWriter, r *http.Request) { v, err := view(); write(w, v, err) })
	m.HandleFunc("POST /api/push/{act}", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			push.Sub
			ID   string
			On   bool
			All  bool
			Hour int
			URL  string
		}
		err := read(r, &b)
		if err != nil {
			write(w, nil, err)
			return
		}
		switch r.PathValue("act") {
		case "key":
			var key string
			err = d.editPushing(func(p *pushing) error { key = push.Public(p.Key); return nil })
			write(w, map[string]string{"key": key}, err)
			return
		case "add":
			if !push.Known(b.Endpoint) {
				err = errors.New("this browser uses a push service that Revlock does not know")
				break
			}
			if b.Name = strings.TrimSpace(b.Name); b.Name == "" || len(b.Name) > 60 {
				b.Name = "A browser"
			}
			err = d.editPushing(func(p *pushing) error {
				for i, s := range p.Subs {
					if s.Endpoint == b.Endpoint {
						p.Subs[i] = b.Sub
						return nil
					}
				}
				if len(p.Subs) >= 10 {
					return errors.New("ten devices get messages already. Remove one first")
				}
				p.Subs = append(p.Subs, b.Sub)
				return nil
			})
		case "drop":
			err = d.editPushing(func(p *pushing) error {
				for i, s := range p.Subs {
					if strconv.Itoa(i)+s.Endpoint[max(0, len(s.Endpoint)-12):] == b.ID {
						p.Subs = append(p.Subs[:i], p.Subs[i+1:]...)
						return nil
					}
				}
				return errors.New("this device is not in the list any more")
			})
		case "here":
			err = d.editPushing(func(p *pushing) error { p.Here = b.On; return nil })
		case "slack":
			if b.URL = strings.TrimSpace(b.URL); b.URL != "" {
				if err = d.slack(b.URL, "Revlock", "Messages from Revlock come here from now on."); err != nil {
					break
				}
			}
			err = d.editPushing(func(p *pushing) error { p.Slack = b.URL; return nil })
		case "calm":
			err = d.setCalm(b.All, b.Hour)
		case "test":
			d.notify("It works", "This is how Revlock will tell you that an agent waits for you.", "agents")
		default:
			err = errors.New("unknown action")
		}
		v, verr := view()
		write(w, v, errors.Join(err, verr))
	})
}
