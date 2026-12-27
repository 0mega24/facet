package deck

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/0mega24/facet/internal/config"
	"github.com/0mega24/facet/internal/draw"
	"github.com/0mega24/facet/internal/hid"
	"github.com/0mega24/facet/internal/source"
)

// press is a finger on a key. What the key does was read when it went down, so a change of the page changes nothing.
type press struct {
	place
	since       time.Time
	action      string // on release, or at once without a hold
	hold        string
	done        bool
	glides      bool
	last        time.Time // the last step of a glide or repeat
	swallow     bool      // it only woke the deck
	repeat      string
	repeatAfter time.Duration
}

func (a *App) event(e hid.Event, now time.Time) {
	a.touched = now
	if a.asleep(now) || a.saving {
		if e.Kind != hid.Key || e.Down {
			a.lit = now.Add(wakeTime)
		}
		if e.Kind == hid.Key && e.Down {
			a.pressed[e.Index] = &press{swallow: true}
		}
		return
	}
	if now.Before(a.lit) {
		a.lit = now.Add(wakeTime)
	}
	switch e.Kind {
	case hid.Key:
		if e.Down {
			a.down(e.Index, now)
		} else {
			a.up(e.Index, now)
		}
	case hid.Dial:
		a.turn(e.Index, e.Turn, now)
	case hid.DialPress:
		if e.Down && e.Index < len(a.cfg.Deck.Dials) {
			if d := &a.cfg.Deck.Dials[e.Index]; d.Key != "" || !a.locked() {
				a.do(-1, d.Press, scope{store: a.store})
			}
		}
	case hid.Touch: // the strip only shows
	}
}

func (a *App) down(i int, now time.Time) {
	if i >= len(a.places) || a.teach.lit && a.teach.key != i {
		return
	}
	if on := &a.places[i]; on.Key == nil || on.readout() {
		if a.cfg.Pages[a.current()].Picture != "" && !a.locked() {
			a.show(config.Home, false)
			return
		}
		if on.Key == nil {
			return
		}
	}
	p := &press{place: a.places[i], since: now, last: now}
	a.pressed[i] = p
	if p.gray {
		return
	}
	switch p.Key.Type {
	case "slider":
		p.glides = true
		a.slide(&p.place, a.level(&p.place, now)+p.Key.Max/100*p.step(), now)
		return
	case "fader":
		step := -5.0
		if p.Up {
			step = 5
		}
		a.slide(&p.place, a.level(&p.place, now)+step, now)
		return
	}
	p.hold = p.look.Hold
	if !p.readout() {
		p.action = p.look.Press
	}
	if p.Key.Repeat {
		p.repeat, p.repeatAfter, p.hold = p.action, 2*repeatRate+glideAfter, ""
	}
	if p.hold == "" {
		a.act(i, p, p.action, false)
		p.action = ""
	}
}

func (a *App) up(i int, now time.Time) {
	p := a.pressed[i]
	delete(a.pressed, i)
	if p == nil || p.swallow || p.done {
		return
	}
	if p.glides {
		a.teach.pressed(i, "tap")
		return
	}
	if p.hold != "" && now.Sub(p.since) >= holdTime { // a busy machine was too late to see it
		a.act(i, p, p.hold, true)
	} else if p.action != "" {
		a.act(i, p, p.action, false)
	}
}

func (a *App) act(i int, p *press, action string, held bool) {
	kind := "tap"
	if held {
		kind = "hold"
	}
	a.teach.pressed(i, kind)
	a.do(i, action, scope{store: a.store, item: p.item})
}

// advance moves everything that depends on time. It says how long nothing will change by itself.
func (a *App) advance(now time.Time) time.Duration {
	next := time.Second
	soon := func(d time.Duration) { next = min(next, max(d, time.Millisecond)) }
	for _, wait := range []time.Duration{a.follow(now), a.rest(now)} {
		if wait > 0 {
			soon(wait)
		}
	}
	if now.Sub(a.fadeStart) < fadeTime {
		soon(frame)
	}
	for i, e := range a.edges {
		if now.After(e.until) {
			delete(a.edges, i)
		} else {
			soon(e.until.Sub(now))
		}
	}
	for id, l := range a.levels {
		if now.After(l.until) {
			delete(a.levels, id)
		} else {
			soon(l.until.Sub(now))
		}
	}
	for i, p := range a.pressed {
		held := now.Sub(p.since)
		switch {
		case p.swallow || p.done || p.gray || p.Key == nil:
		case p.glides:
			if held >= glideAfter {
				a.glide(p, now)
			}
			soon(frame)
		case p.Key.Type == "fader":
			if held >= holdTime && now.Sub(p.last) >= repeatRate {
				p.last = now
				step := -2.0
				if p.Up {
					step = 2
				}
				a.slide(&p.place, a.level(&p.place, now)+step, now)
			}
			soon(frame)
		case p.repeat != "":
			if held >= p.repeatAfter && now.Sub(p.last) >= repeatRate {
				p.last = now
				a.do(i, p.repeat, scope{store: a.store, item: p.item})
			}
			soon(frame)
		case p.hold != "":
			if held >= holdTime {
				p.done = true
				a.act(i, p, p.hold, true)
			}
			soon(frame)
		}
	}
	return next
}

// step is what a tap does to a slider in percent: the left half lowers it, and the outer keys do more.
func (p *press) step() float64 {
	switch {
	case p.Part == 0:
		return -5
	case p.Part == p.Of-1:
		return 5
	case p.Part*2 < p.Of:
		return -1
	}
	return 1
}

// glide moves a slider while the key is held: about six taps a second.
func (a *App) glide(p *press, now time.Time) {
	passed := now.Sub(p.last)
	if passed < frame*2 { // the source needs time for each step
		return
	}
	passed = min(passed, 4*frame)
	p.last = now
	at := a.level(&p.place, now)
	to := min(max(at+p.Key.Max/100*5.6*passed.Seconds()*p.step(), 0), p.Key.Max)
	if to != at {
		a.slide(&p.place, to, now)
	}
}

func (a *App) slide(p *place, to float64, now time.Time) {
	to = min(max(to, 0), p.Key.Max)
	a.levels[a.levelID(p)] = level{to, now.Add(700 * time.Millisecond)}
	a.do(-1, p.Key.Set, scope{store: a.store, item: p.item, to: to})
}

func (a *App) turn(dial, steps int, now time.Time) {
	if dial >= len(a.cfg.Deck.Dials) {
		return
	}
	d := &a.cfg.Deck.Dials[dial]
	switch {
	case d.Key != "":
		p := a.fill(config.Cell{Name: d.Key, Key: a.cfg.Keys[d.Key], Of: 1})
		a.slide(&p, a.level(&p, now)+float64(2*steps), now)
	case a.locked():
	case d.Turn == "pages":
		all := a.order()
		at := max(slices.Index(all, a.page), 0) + steps
		a.show(all[(at%len(all)+len(all))%len(all)], true)
	case d.Turn == "rows":
		a.scroll = min(max(a.scroll+steps, 0), config.PageRows-1)
	}
}

// do runs an action. key is where its result shows, or -1.
func (a *App) do(key int, action string, v scope) {
	verb, rest, _ := strings.Cut(action, " ")
	started, page := time.Now(), a.page
	done := func(err error) {
		r := result{key, page, time.Since(started), err}
		go func() { a.results <- r }()
	}
	switch verb {
	case "page":
		if name := config.Fill(rest, v, nil); a.cfg.Pages[name] != nil && !a.locked() {
			a.show(name, true)
		}
	case "send":
		name, words, _ := strings.Cut(config.Fill(rest, v, nil), " ")
		a.set.Send(name, source.Command{Words: strings.Fields(words), Done: done})
	case "app":
		id, run, _ := strings.Cut(rest, " ")
		id, run = config.Fill(id, v, nil), config.Fill(run, v, config.Quote)
		if a.cfg.Desktop.Source == "" {
			done(source.Spawn(context.Background(), run))
			return
		}
		a.set.Send(a.cfg.Desktop.Source, source.Command{Words: []string{"app", id, run}, Done: done})
	case "run":
		go func() { done(run(exec.Command("sh", "-c", config.Fill(rest, v, config.Quote)))) }()
	case "keys":
		go func() { done(run(exec.Command("wtype", typed(config.Fill(rest, v, nil))...))) }()
	}
}

// typed turns "ctrl+shift+z" into the arguments of wtype. A space is the next chord.
func typed(chords string) (args []string) {
	for chord := range strings.FieldsSeq(chords) {
		parts := strings.Split(chord, "+")
		mods, key := parts[:len(parts)-1], parts[len(parts)-1]
		for _, m := range mods {
			args = append(args, "-M", m)
		}
		args = append(args, "-k", key)
		for _, m := range slices.Backward(mods) {
			args = append(args, "-m", m)
		}
	}
	return args
}

func (a *App) result(r *result) {
	if r.err != nil {
		log.Printf("a key failed: %v", r.err)
	}
	if r.key < 0 || r.page != a.page {
		return
	}
	switch {
	case r.err != nil:
		a.edges[r.key] = edge{draw.Failed, time.Now().Add(failedTime)}
	case a.places[r.key].Key != nil && a.places[r.key].Key.Confirm, r.took > 500*time.Millisecond && r.took < time.Minute: // a longer one was a program, not an action
		a.edges[r.key] = edge{draw.Done, time.Now().Add(doneTime)}
	}
}

// run waits for a program that may live longer than facet: a pipe to a program that is gone would kill it.
func run(c *exec.Cmd) error {
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	complaint, err := os.CreateTemp("", "facet")
	if err != nil {
		return err
	}
	defer complaint.Close()
	if err := os.Remove(complaint.Name()); err != nil {
		return err
	}
	c.Stderr = complaint
	if err := c.Run(); err != nil {
		text := make([]byte, 200)
		n, _ := complaint.ReadAt(text, 0)
		return fmt.Errorf("%s: %w: %s", strings.Join(c.Args, " "), err, strings.TrimSpace(string(text[:n])))
	}
	return nil
}
