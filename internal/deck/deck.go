// Package deck runs the Stream Deck: it joins the config, the values of the sources and the hands on the keys. One
// goroutine owns all of its state.
package deck

import (
	"context"
	"errors"
	"log"
	"os"
	"slices"
	"time"

	"github.com/0mega24/facet/internal/config"
	"github.com/0mega24/facet/internal/draw"
	"github.com/0mega24/facet/internal/hid"
	"github.com/0mega24/facet/internal/source"
)

// Times of the hand and the eye.
const (
	holdTime   = 600 * time.Millisecond
	glideAfter = 300 * time.Millisecond
	repeatRate = 90 * time.Millisecond
	fadeTime   = 600 * time.Millisecond
	wallTime   = 1800 * time.Millisecond // as long as the desktop takes
	followWait = 300 * time.Millisecond
	failedTime = 3 * time.Second
	doneTime   = time.Second
	frame      = 25 * time.Millisecond
	driftRate  = 250 * time.Millisecond
	moveRate   = 50 * time.Millisecond
	danceTime  = 6000 // milliseconds for a round of the bars
)

// wakeTime is how long a press keeps the light and the clock on. The tests have less.
var wakeTime = 10 * time.Second

// App is the running program.
type App struct {
	path     string
	open     func() (*hid.Deck, error)
	set      *source.Set
	requests chan request
	results  chan result

	cfg     *config.Config
	started bool
	stamp   string // of the files of the config
	store   store

	dev      *hid.Deck
	painter  *draw.Painter
	shown    []shown
	strip    []shownZone
	light    int
	complain string // the last fault with the device, to say it once

	page    string
	byHand  bool // the user opened the page, so the focus does not change it
	scroll  int
	places  []place
	pressed map[int]*press
	edges   map[int]edge
	levels  map[string]level
	history map[string][]uint8

	app      string // the focused app that the page follows
	appSince time.Time
	appDone  bool
	lit      time.Time // until then a sleeping deck stays on

	touched time.Time // the page locked stays for wakeTime after it
	saving  bool      // the saver is in its place

	from, to  draw.Palette
	fadeStart time.Time
	walls     map[string]change // by the text of the setting
	texts     map[string]running
	plays     map[string]playing
	hear      string // the app that the page listens to
	ear       *source.Ear
	moving    bool // a picture of the page never stands still
	puts      []put
	teach     teacher
}

// change is a picture that takes the place of another one.
type change struct {
	path, from string
	since      time.Time
}

// running is a text over some keys.
type running struct {
	text string
	on   bool
	ran  time.Duration
	at   time.Time // of ran
}

// playing is a progress between two reports of its source.
type playing struct {
	at     float64
	since  time.Time
	on     bool
	turned time.Time
	bars   [4]float64
}

type shown struct {
	tile    draw.Tile
	palette draw.Palette
	is      bool
}

type shownZone struct {
	zone    draw.Zone
	palette draw.Palette
	is      bool
}

type edge struct {
	kind  draw.Edge
	until time.Time
}

// level is what a slider shows until its source has caught up.
type level struct {
	value float64
	until time.Time
}

type put struct {
	id    string
	key   *config.Key
	until time.Time
}

type result struct {
	key  int
	page string
	took time.Duration
	err  error
}

// New reads the config. open finds the device; it is called again until there is one.
func New(ctx context.Context, path string, open func() (*hid.Deck, error)) (*App, error) {
	a := &App{
		path: path, open: open, set: source.NewSet(ctx),
		requests: make(chan request), results: make(chan result, 16),
		store: store{}, page: config.Home, light: -1, touched: time.Now(),
		pressed: map[int]*press{}, edges: map[int]edge{}, levels: map[string]level{}, history: map[string][]uint8{}, walls: map[string]change{},
		texts: map[string]running{}, plays: map[string]playing{},
	}
	a.stamp = stamp(path)
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if err := a.use(cfg); err != nil {
		return nil, err
	}
	a.from = a.to
	a.store.tellTime(time.Now())
	return a, nil
}

// start starts the sources.
func (a *App) start() {
	a.started = true
	if err := a.set.Use(a.cfg.Sources); err != nil { // the config has checked their names
		panic(err)
	}
}

func (a *App) use(cfg *config.Config) error {
	if a.started {
		if err := a.set.Use(cfg.Sources); err != nil {
			return err
		}
	}
	a.cfg = cfg
	if cfg.Pages[a.page] == nil {
		a.show(config.Home, false)
	}
	a.recolor(time.Now())
	return nil
}

// stamp changes when a file of the config does.
func stamp(path string) (all string) {
	for _, file := range config.Files(path) {
		if info, err := os.Stat(file); err == nil {
			all += file + info.ModTime().String()
		}
	}
	return all
}

// Run shows the deck until the context ends.
func (a *App) Run(ctx context.Context) {
	a.start()
	defer a.set.Wait()
	defer func() {
		if a.dev != nil {
			_ = a.dev.ShowLogo() // the deck may be gone already
			_ = a.dev.Close()
		}
	}()
	second := time.NewTicker(time.Second)
	defer second.Stop()
	a.connect()
	for {
		now := time.Now()
		again := a.advance(now)
		a.render(now)
		a.listen(ctx)
		for _, w := range a.walls {
			if w.from != "" && now.Sub(w.since) < wallTime+frame { // the last frame has only the new one
				again = min(again, frame)
			}
		}
		if a.moving && a.light > 0 {
			again = min(again, moveRate)
		}
		var events <-chan hid.Event
		if a.dev != nil {
			events = a.dev.Events
		}
		timer := time.NewTimer(again)
		select {
		case e, ok := <-events:
			if !ok {
				a.unplugged(errors.New("the deck is gone"))
				break
			}
			a.event(e, time.Now())
		case u := <-a.set.Updates:
			a.news(u)
		case r := <-a.results:
			a.result(&r)
		case r := <-a.requests:
			r.answer <- a.answer(&r)
		case <-second.C:
			a.second(time.Now())
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
		timer.Stop()
	}
}

// listen hears the app that the page shows, and only while it shows it.
func (a *App) listen(ctx context.Context) {
	app := a.hear
	if a.dev == nil || a.light <= 0 {
		app = ""
	}
	if a.ear != nil && a.ear.App != app {
		a.ear.Stop()
		a.ear = nil
	}
	if a.ear == nil && app != "" {
		a.ear = source.Listen(ctx, app)
	}
}

func (a *App) connect() {
	dev, err := a.open()
	if err != nil {
		if err.Error() != a.complain {
			a.complain = err.Error()
			log.Print(err)
		}
		return
	}
	painter, err := draw.NewPainter(dev.Model.Key)
	if err != nil { // the fonts are a part of the program
		panic(err)
	}
	log.Printf("found a Stream Deck: %s", dev.Model.Name)
	a.dev, a.painter, a.light, a.complain = dev, painter, -1, ""
	a.shown = make([]shown, dev.Model.Keys())
	a.strip = make([]shownZone, dev.Model.Dials)
}

func (a *App) unplugged(err error) {
	log.Print(err)
	_ = a.dev.Close()
	a.dev = nil
	clear(a.pressed)
}

// second is the work that has time.
func (a *App) second(now time.Time) {
	a.store.tellTime(now)
	for _, k := range a.cfg.Keys {
		if k.Type != "graph" {
			continue
		}
		v, _ := config.Number(a.store.Value(k.Value))
		h := a.history[k.Value]
		h = append(h, uint8(min(max(v*100/k.Max, 0), 100)))
		if extra := len(h) - draw.Samples*(config.PageCols-1); extra > 0 {
			h = h[extra:]
		}
		a.history[k.Value] = h
	}
	a.puts = slices.DeleteFunc(a.puts, func(p put) bool { return !p.until.IsZero() && now.After(p.until) })
	if a.dev == nil {
		a.connect()
	}
	if s := stamp(a.path); s != a.stamp {
		a.stamp = s
		cfg, err := config.Load(a.path)
		if err == nil {
			err = a.use(cfg)
		}
		if err != nil {
			log.Printf("the old pages stay: %v", err)
			return
		}
		log.Print("read the config again")
	}
}

// news takes values, and all that wait with them: one picture for all is enough.
func (a *App) news(u source.Update) {
	for {
		a.store.update(u.Source, u.Values)
		select {
		case u = <-a.set.Updates:
			continue
		default:
		}
		break
	}
	a.recolor(time.Now())
}

func (a *App) recolor(now time.Time) {
	table := map[string]any{}
	for name, value := range a.cfg.Theme.Colors {
		table[name] = value
	}
	if from, ok := a.store.Value(a.cfg.Theme.From).(map[string]any); ok {
		for name, value := range from {
			if table[name] == nil {
				table[name] = value
			}
		}
	} else if a.cfg.Theme.From != "" && a.to != (draw.Palette{}) {
		return // the source is away for a moment: the colors stay
	}
	to, err := draw.DefaultPalette().With(table)
	if err != nil {
		log.Printf("theme: %v", err)
		return
	}
	if to != a.to {
		a.from, a.to, a.fadeStart = a.palette(now), to, now
	}
}

func (a *App) palette(now time.Time) draw.Palette {
	t := float64(now.Sub(a.fadeStart)) / float64(fadeTime)
	if t >= 1 {
		return a.to
	}
	return a.from.Mix(a.to, smooth(t))
}

func (a *App) desktop(field string) any {
	if a.cfg.Desktop.Source == "" {
		return nil
	}
	return a.store.Value(a.cfg.Desktop.Source + "." + field)
}

// locked is also true while nobody can tell: a deck must not show names on a locked screen.
func (a *App) locked() bool {
	return a.cfg.Desktop.Source != "" && a.desktop("locked") != false
}

func (a *App) asleep(now time.Time) bool {
	return a.desktop("awake") == false && now.After(a.lit)
}

// rest puts the saver on a locked deck that nobody touches. It says when it wants to look again, or 0.
func (a *App) rest(now time.Time) time.Duration {
	if a.cfg.Deck.Saver == "" || !a.locked() || a.asleep(now) || len(a.pressed) > 0 {
		a.touched = now
	}
	wait := wakeTime - now.Sub(a.touched)
	a.saving = wait <= 0
	switch {
	case a.saving:
		return driftRate
	case a.touched.Equal(now):
		return 0
	}
	return wait
}

func (a *App) current() string {
	switch {
	case a.locked() && a.saving:
		return a.cfg.Deck.Saver
	case a.locked():
		return config.Locked
	}
	return a.page
}

func (a *App) show(page string, byHand bool) {
	a.page, a.byHand, a.scroll = page, byHand && page != config.Home, 0
	clear(a.edges)
}
