package runner

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"revlock/internal/sys"
)

// A film shows somebody using the page: Revlock itself does the steps in a browser and records what is on the screen. It
// steers the browser through a pipe, so no port is open that another program could use.

type Step struct {
	Do   string `json:"do"` // see, click, type or wait
	On   string `json:"on,omitempty"`
	Text string `json:"text,omitempty"`
}

func (s Step) String() string {
	switch s.Do {
	case "see":
		return "See “" + s.Text + "”"
	case "click":
		return "Press “" + s.On + "”"
	case "type":
		return "Type “" + s.Text + "” into “" + s.On + "”"
	}
	return "Wait"
}

func (s Step) Check() error {
	switch {
	case len(s.On) > 300 || len(s.Text) > 1000:
		return errors.New("a step is too long")
	case s.Do == "see" && strings.TrimSpace(s.Text) == "":
		return errors.New("a step that sees needs the text that must be there")
	case (s.Do == "click" || s.Do == "type") && strings.TrimSpace(s.On) == "":
		return errors.New("a step that clicks or types needs on: the text of the button, the label of the field, or a CSS selector")
	case s.Do != "see" && s.Do != "click" && s.Do != "type" && s.Do != "wait":
		return errors.New("a step is see, click, type or wait")
	}
	return nil
}

type Frame struct {
	At  int    `json:"at"` // milliseconds
	JPG string `json:"jpg"`
}

type Done struct {
	At   int     `json:"at"`
	Text string  `json:"text"`
	OK   bool    `json:"ok"`
	Why  string  `json:"why,omitempty"`
	X    float64 `json:"x,omitempty"` // where it pressed, as a share of the picture
	Y    float64 `json:"y,omitempty"`
}

type Film struct {
	Frames []Frame `json:"frames"`
	Steps  []Done  `json:"steps"`
	Length int     `json:"length"`

	Last   []byte `json:"-"` // a sharp picture of the end
	Before bool   `json:"-"` // the last text was there before anything was done, so it proves nothing
	Lost   bool   `json:"-"` // a step found nothing to press, which may be the fault of whoever wrote the steps
}

func (f *Film) OK() bool {
	for _, s := range f.Steps {
		if !s.OK {
			return false
		}
	}
	return len(f.Steps) > 0
}

const (
	filmW, filmH = 1280, 800
	maxFrames    = 240
	maxFilm      = 3 << 20
)

type cdp struct {
	w       io.Writer
	mu      sync.Mutex
	n       int
	wait    map[int]chan reply
	dead    chan struct{}
	session string
	on      func(method string, p json.RawMessage)
}

type reply struct {
	r   json.RawMessage
	err error
}

func (c *cdp) read(r io.Reader) {
	defer close(c.dead)
	b := bufio.NewReaderSize(r, 1<<20)
	for {
		raw, err := b.ReadBytes(0)
		if err != nil {
			return
		}
		var m struct {
			ID     int
			Method string
			Params json.RawMessage
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if json.Unmarshal(raw[:len(raw)-1], &m) != nil {
			continue
		}
		if m.ID == 0 {
			if c.on != nil {
				c.on(m.Method, m.Params)
			}
			continue
		}
		c.mu.Lock()
		ch := c.wait[m.ID]
		delete(c.wait, m.ID)
		c.mu.Unlock()
		if ch != nil {
			x := reply{r: m.Result}
			if m.Error != nil {
				x.err = errors.New(m.Error.Message)
			}
			ch <- x
		}
	}
}

func (c *cdp) send(method string, params any, ch chan reply) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	m := map[string]any{"id": c.n, "method": method}
	if params != nil {
		m["params"] = params
	}
	if c.session != "" {
		m["sessionId"] = c.session
	}
	if ch != nil {
		c.wait[c.n] = ch
	}
	b, err := json.Marshal(m)
	if err == nil {
		_, err = c.w.Write(append(b, 0))
	}
	return err
}

func (c *cdp) call(ctx context.Context, method string, params, out any) error {
	ch := make(chan reply, 1)
	if err := c.send(method, params, ch); err != nil {
		return err
	}
	select {
	case x := <-ch:
		if x.err != nil {
			return fmt.Errorf("%s: %w", method, x.err)
		}
		if out != nil {
			return json.Unmarshal(x.r, out)
		}
		return nil
	case <-c.dead:
		return errors.New("the browser ended")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// find runs in a world of its own, so the page cannot change what it does. It looks only at what a person can see.
const find = `(on => {
  const shown = e => { const r = e.getBoundingClientRect(), s = getComputedStyle(e); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none' }
  const flat = s => (s || '').replace(/\s+/g, ' ').trim().toLowerCase()
  const want = flat(on), all = s => [...document.querySelectorAll(s)].filter(shown)
  const name = e => [e.innerText, e.value, e.getAttribute('aria-label'), e.placeholder, e.title, e.name, ...[...(e.labels || [])].map(l => l.innerText), ...[...e.querySelectorAll('img')].map(i => i.alt)].map(flat)
  const can = all('button,a,input,select,textarea,summary,label,[role=button],[role=link],[role=tab],[role=checkbox],[role=menuitem],[onclick],[contenteditable]')
  const fields = can.filter(e => e.matches('input,textarea,select,[contenteditable]'))
  const sets = TYPE ? [fields] : [can]
  let e = null
  for (const l of sets) e = e || l.find(e => name(e).includes(want)) || l.find(e => name(e).some(n => n && n.includes(want)))
  if (!e) try { e = all(on)[0] } catch {}
  if (!e) return null
  e.scrollIntoView({block: 'center', inline: 'center', behavior: 'instant'})
  if (TYPE) { e.focus(); if (e.select) e.select() }
  const r = e.getBoundingClientRect()
  return {x: r.x + r.width / 2, y: r.y + r.height / 2}
})`

const sees = `(t => { const f = s => s.replace(/\s+/g, ' ').trim().toLowerCase(); return f(document.body ? document.body.innerText + ' ' + [...document.querySelectorAll('input,textarea')].filter(e => e.type !== 'hidden').map(e => e.value).join(' ') : '').includes(f(t)) })`

// CanFilm says why there can be no film here, or nothing.
func CanFilm() error {
	if runtime.GOOS == "windows" {
		return errors.New("films work on macOS and Linux")
	}
	if browser() == "" {
		return ErrNoBrowser
	}
	return nil
}

// Film opens a page and does the steps. A step that does not work ends it, and the film shows how far it came.
func (s *Site) Film(ctx context.Context, page, dir string, steps []Step) (*Film, error) {
	if !strings.HasPrefix(page, "/") || strings.ContainsAny(page, " \n\t") {
		return nil, errors.New("the page must be a path that starts with /")
	}
	if err := CanFilm(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	toR, toW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fromR, fromW, err := os.Pipe()
	if err != nil {
		toR.Close()
		toW.Close()
		return nil, err
	}
	defer toW.Close()
	defer fromR.Close()
	cmd := exec.CommandContext(ctx, browser(), "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", "--no-default-browser-check", "--disable-extensions",
		"--disable-background-networking", "--disable-sync", "--mute-audio", "--use-mock-keychain", "--password-store=basic", "--user-data-dir="+filepath.Join(dir, "profile"),
		"--proxy-server=http://"+s.front.Addr().String(), "--proxy-bypass-list=<-loopback>", "--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		fmt.Sprintf("--window-size=%d,%d", filmW, filmH), "--remote-debugging-pipe", "about:blank")
	cmd.ExtraFiles = []*os.File{toR, fromW} // 3 and 4, as the browser expects
	sys.Group(cmd)
	cmd.WaitDelay = 3 * time.Second
	err = cmd.Start()
	toR.Close()
	fromW.Close()
	if err != nil {
		return nil, err
	}
	defer func() { cancel(); cmd.Wait() }()

	f := &Film{Frames: []Frame{}, Steps: []Done{}}
	var mu sync.Mutex
	var start time.Time
	size, loaded := 0, make(chan struct{}, 8)
	c := &cdp{w: toW, wait: map[int]chan reply{}, dead: make(chan struct{})}
	since := func() int { return int(time.Since(start) / time.Millisecond) }
	c.on = func(method string, p json.RawMessage) {
		switch method {
		case "Page.screencastFrame":
			var x struct {
				Data      string
				SessionID int `json:"sessionId"`
			}
			if json.Unmarshal(p, &x) != nil {
				return
			}
			c.send("Page.screencastFrameAck", map[string]any{"sessionId": x.SessionID}, nil)
			mu.Lock()
			defer mu.Unlock()
			at, n := since(), len(f.Frames)
			if n > 0 && at-f.Frames[n-1].At < 90 { // the newer one is worth more than one that nobody would see
				size -= len(f.Frames[n-1].JPG)
				f.Frames, at = f.Frames[:n-1], f.Frames[n-1].At
			}
			if len(f.Frames) < maxFrames && size+len(x.Data) < maxFilm {
				f.Frames = append(f.Frames, Frame{at, x.Data})
				size += len(x.Data)
			}
		case "Page.loadEventFired":
			select {
			case loaded <- struct{}{}:
			default:
			}
		case "Page.javascriptDialogOpening":
			c.send("Page.handleJavaScriptDialog", map[string]any{"accept": true}, nil)
		}
	}
	go c.read(fromR)

	var made struct{ TargetID string }
	if err := c.call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"}, &made); err != nil {
		return nil, err
	}
	var att struct{ SessionID string }
	if err := c.call(ctx, "Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}, &att); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.session = att.SessionID
	c.mu.Unlock()
	start = time.Now()
	for _, x := range []struct {
		m string
		p any
	}{{"Page.enable", nil}, {"Emulation.setDeviceMetricsOverride", map[string]any{"width": filmW, "height": filmH, "deviceScaleFactor": 1, "mobile": false}},
		{"Browser.setDownloadBehavior", map[string]any{"behavior": "deny"}},
		{"Page.startScreencast", map[string]any{"format": "jpeg", "quality": 62, "maxWidth": 960, "maxHeight": 600, "everyNthFrame": 1}}} {
		if err := c.call(ctx, x.m, x.p, nil); err != nil {
			return nil, err
		}
	}
	var nav struct{ ErrorText string }
	if err := c.call(ctx, "Page.navigate", map[string]any{"url": "http://" + siteHost + page}, &nav); err != nil {
		return nil, err
	}
	if nav.ErrorText != "" {
		return nil, errors.New("the page did not open: " + nav.ErrorText)
	}
	rest := func(d time.Duration) {
		select {
		case <-time.After(d):
		case <-ctx.Done():
		case <-c.dead:
		}
	}
	select {
	case <-loaded:
	case <-time.After(15 * time.Second):
	case <-ctx.Done():
	}
	rest(500 * time.Millisecond)

	eval := func(js string, out any) error {
		var w struct{ ExecutionContextID int }
		if err := c.call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": made.TargetID, "worldName": "revlock"}, &w); err != nil {
			return err
		}
		var r struct {
			Result           struct{ Value json.RawMessage }
			ExceptionDetails *struct{ Text string }
		}
		if err := c.call(ctx, "Runtime.evaluate", map[string]any{"expression": js, "contextId": w.ExecutionContextID, "returnByValue": true}, &r); err != nil {
			return err
		}
		if r.ExceptionDetails != nil {
			return errors.New(r.ExceptionDetails.Text)
		}
		if len(r.Result.Value) == 0 {
			return nil
		}
		return json.Unmarshal(r.Result.Value, out)
	}
	quoted := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	see := func(t string) (ok bool) { eval(sees+"("+quoted(t)+")", &ok); return }
	// until tries again for a while: pages load, and moving from one to the next takes the world away for a moment.
	until := func(d time.Duration, ok func() bool) bool {
		for end := time.Now().Add(d); ; {
			if ok() {
				return true
			}
			if time.Now().After(end) || ctx.Err() != nil {
				return false
			}
			rest(200 * time.Millisecond)
		}
	}
	acts := false
	for _, x := range steps {
		acts = acts || x.Do == "click" || x.Do == "type"
	}
	if n := len(steps); n > 0 && acts && steps[n-1].Do == "see" {
		f.Before = see(steps[n-1].Text)
	}
	for _, x := range steps {
		d := Done{Text: x.String(), OK: true}
		switch x.Do {
		case "see":
			if !until(8*time.Second, func() bool { return see(x.Text) }) {
				d.OK, d.Why = false, "This text did not appear within 8 seconds."
			}
		case "wait":
			n, _ := strconv.ParseFloat(strings.TrimSpace(x.Text), 64)
			rest(time.Duration(math.Min(math.Max(n, .2), 10) * float64(time.Second)))
		default:
			var at *struct{ X, Y float64 }
			js := strings.ReplaceAll(find, "TYPE", strconv.FormatBool(x.Do == "type")) + "(" + quoted(x.On) + ")"
			if !until(8*time.Second, func() bool { at = nil; return eval(js, &at) == nil && at != nil }) {
				d.OK, d.Why, f.Lost = false, "Nothing like this is on the page.", true
				break
			}
			d.X, d.Y = at.X/filmW, at.Y/filmH
			rest(250 * time.Millisecond)
			d.At = since()
			if x.Do == "type" {
				err = c.call(ctx, "Input.insertText", map[string]any{"text": x.Text}, nil)
			} else {
				for _, t := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
					m := map[string]any{"type": t, "x": at.X, "y": at.Y}
					if t != "mouseMoved" {
						m["button"], m["clickCount"] = "left", 1
					}
					if err = c.call(ctx, "Input.dispatchMouseEvent", m, nil); err != nil {
						break
					}
				}
			}
			if err != nil {
				d.OK, d.Why = false, err.Error()
			}
			rest(600 * time.Millisecond)
		}
		if d.At == 0 {
			d.At = since()
		}
		f.Steps = append(f.Steps, d)
		if !d.OK {
			break
		}
	}
	if ctx.Err() != nil {
		return nil, errors.New("it took longer than 90 seconds")
	}
	rest(700 * time.Millisecond)
	var pic struct{ Data string }
	if err := c.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &pic); err != nil {
		return nil, err
	}
	if f.Last, err = base64.StdEncoding.DecodeString(pic.Data); err != nil {
		return nil, err
	}
	c.call(ctx, "Page.stopScreencast", nil, nil)
	mu.Lock()
	defer mu.Unlock()
	f.Length = since()
	if len(f.Frames) == 0 {
		return nil, errors.New("the browser recorded nothing")
	}
	return f, nil
}
