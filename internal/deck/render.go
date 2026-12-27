package deck

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/0mega24/facet/internal/config"
	"github.com/0mega24/facet/internal/draw"
	"github.com/0mega24/facet/internal/source"
)

// place is one key of the device, with what stands on it now.
type place struct {
	config.Cell
	look config.Look
	item any
	gray bool
}

func (p *place) readout() bool {
	return p.Key.Type == "readout" || p.Key.Type == "graph" || p.Key.Type == "progress" || p.look.Look == "readout" || p.look.Look == "big"
}

// lay gives the keys of the device: the left column, the page, and what a larger deck has room for.
func (a *App) lay() []place {
	m := &a.dev.Model
	page := a.cfg.Pages[a.current()]
	out := make([]place, m.Keys())
	put := func(x, y int, c config.Cell) {
		if x < m.Cols && y >= 0 && y < m.Rows {
			out[y*m.Cols+x] = a.fill(c)
		}
	}
	left := 1
	if m.Cols == config.PageCols {
		left = 0 // its dials do the work of the column
		a.scroll = min(a.scroll, config.PageRows-m.Rows)
	} else {
		a.scroll = 0
		for y, c := range page.Side {
			put(0, y, c)
		}
	}
	for y, row := range page.Cells {
		for x, c := range row {
			put(left+x, y-a.scroll, c)
		}
	}
	if a.current() == config.Home {
		free := func(y int) bool {
			return y < len(page.Cells) && page.Cells[y][config.PageCols-1].Key == nil
		}
		y := 0
		for _, k := range a.guests() {
			for !free(y) && y < config.PageRows {
				y++
			}
			put(left+config.PageCols-1, y-a.scroll, config.Cell{Name: "guest", Key: k, Of: 1})
			y++
		}
	}
	if m.Cols > left+config.PageCols && !a.locked() && page.Picture == "" {
		if side := a.cfg.Pages[a.cfg.Deck.Side]; side != nil {
			for y, row := range side.Cells {
				for x, c := range row {
					put(left+config.PageCols+x, y, c)
				}
			}
		}
		for x, c := range a.cfg.Bottom() {
			put(left+x, config.PageRows, c)
		}
	}
	return out
}

// guests are the things that run now, at most two.
func (a *App) guests() (all []*config.Key) {
	names := []string{}
	for name, k := range a.cfg.Keys {
		if k.IfGuest.True(a.store) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		all = append(all, a.cfg.Keys[name])
	}
	for _, p := range a.puts {
		all = append(all, p.key)
	}
	return all[:min(len(all), 2)]
}

// fill finds the item of a cell and the state of its key.
func (a *App) fill(c config.Cell) place {
	p := place{Cell: c}
	if c.Key == nil {
		return p
	}
	if c.Key.From != "" {
		list, _ := a.store.Value(c.Key.From).([]any)
		if c.Part >= len(list) {
			return place{}
		}
		p.item = list[c.Part]
	}
	v := scope{store: a.store, item: p.item}
	if c.Key.Type == "graph" && v.Value(c.Key.Value) == nil {
		return place{} // no such card
	}
	p.look = c.Key.Look
	changed := false
	for i := range c.Key.States {
		if s := &c.Key.States[i]; s.If.True(v) {
			p.look, changed = p.look.With(&s.Look), true
			break
		}
	}
	if !changed && c.Key.IfOn.True(v) {
		p.look.Look = "on"
	}
	if p.gray = c.Key.Needs != "" && !c.Key.IfNeeds.True(v); p.gray && p.readout() {
		return place{} // nothing to tell
	}
	return p
}

func (a *App) tile(index int, p *place, now time.Time) draw.Tile {
	if p.Key == nil {
		t := draw.Tile{Behind: a.behind(index, now), Over: a.over(index, now)}
		if a.cfg.Theme.Picture != "" {
			t.Under = a.place(a.cfg.Theme.Picture, index, now)
		}
		return t
	}
	v := scope{store: a.store, item: p.item}
	say := func(text string) string { return config.Fill(text, v, nil) }
	t := draw.Tile{
		Icon: say(p.look.Icon), Label: say(p.look.Label), Badge: say(p.look.Badge), Picture: say(p.look.Picture),
		Tint: say(p.look.Tint),
		Big:  p.look.Look == "big",
	}
	t.Look = map[string]draw.Look{
		"": draw.Button, "button": draw.Button, "place": draw.Place, "on": draw.On, "yellow": draw.Yellow, "red": draw.Red,
		"gray": draw.Gray, "readout": draw.Readout, "big": draw.Readout,
	}[p.look.Look]
	if p.readout() {
		t.Look = draw.Readout
		t.Behind = a.behind(index, now)
	}
	if p.gray {
		t.Look = draw.Gray
	}
	if a.cfg.Theme.Picture != "" {
		t.Under = a.place(a.cfg.Theme.Picture, index, now)
	}
	t.Over = a.over(index, now)
	if t.Badge == "0" {
		t.Badge = ""
	}
	if len(t.Badge) > 2 {
		t.Badge = "99"
	}
	switch p.Key.Type {
	case "slider":
		at := a.level(p, now)
		t.Shape, t.First, t.Last = draw.Across, p.Part == 0, p.Part == p.Of-1
		t.Fill = part(at/p.Key.Max, p.Part, p.Of)
		t.Value = percent(at)
		if !t.First {
			t.Label = ""
		}
		switch p.Part { // the two in the middle say what a press does
		case p.Of/2 - 1:
			t.Icon = "minus"
		case p.Of / 2:
			t.Icon = "plus"
		}
	case "fader":
		at := a.level(p, now)
		t.Shape, t.First, t.Value = draw.Up, p.Up, percent(at)
		half := 0
		if p.Up {
			half = 1
		}
		t.Fill = part(at/p.Key.Max, half, 2)
	case "graph":
		if p.Part == 0 {
			n, ok := config.Number(v.Value(p.Key.Value))
			t.Value = "-"
			if ok {
				t.Value = percent(n)
			}
			break
		}
		t = draw.Tile{Look: draw.Readout, Shape: draw.Graph, Behind: t.Behind, Under: t.Under}
		h := a.history[p.Key.Value]
		end := len(h) - draw.Samples*(p.Of-1-p.Part)
		for i := range t.Graph {
			if at := end - draw.Samples + i; at >= 0 && at < len(h) {
				t.Graph[i] = h[at]
			}
		}
	case "progress":
		at, _ := config.Number(v.Value(p.Key.Level))
		whole, _ := config.Number(v.Value(p.Key.Whole))
		on := p.look.Look == "on"
		if on {
			a.hear = say(p.Key.Hear)
		}
		at, t.Dance = a.play(p.Key.Level, at, on, now)
		t.Bars = a.plays[p.Key.Level].bars
		t.Shape, t.Fill, t.Part, t.Of = draw.Progress, at/max(whole, 1), p.Part, p.Of
		t.Value = say(p.look.Value)
	default:
		t.Value = say(p.look.Value)
		if p.Key.From == "" {
			t.Part, t.Of = p.Part, p.Of
		}
		if t.Of > 1 {
			text := t.Value + "\n" + t.Label
			r := a.texts[p.Name]
			if r.text != text {
				r = running{text: text}
			}
			if r.on {
				r.ran += now.Sub(r.at)
			}
			r.on, r.at = p.Key.On == "" || p.Key.IfOn.True(v), now
			a.texts[p.Name] = r
			if a.painter.Runs(t.Value, t.Label) {
				a.moving = a.moving || r.on
				t.Run = r.ran.Seconds()
			}
		}
	}
	if h := a.pressed[index]; h != nil && h.hold != "" && !h.done {
		t.Hold = math.Round(20*float64(now.Sub(h.since))/float64(holdTime)) / 20
	}
	if e, ok := a.edges[index]; ok && now.Before(e.until) {
		t.Edge = e.kind
	}
	if a.teach.lit && a.teach.key == index {
		t.Edge = draw.Lit
	}
	return t
}

// bars are those of the sound, or a dance of their own while nothing is heard.
func (a *App) bars(now time.Time) (bars [4]float64) {
	if a.ear != nil {
		if heard := a.ear.Bands(); heard != nil {
			return *heard
		}
	}
	at := float64(now.UnixMilli()%danceTime) / danceTime
	for i, often := range []float64{3, 4, 2, 5} { // in a round
		bars[i] = .5 + .5*math.Sin(2*math.Pi*(often*at+float64(i)*.3))
	}
	return bars
}

// play is where a progress is now: its source tells that only once a second. It also says how lively it is.
func (a *App) play(path string, at float64, on bool, now time.Time) (float64, float64) {
	l := a.plays[path]
	if l.at != at {
		l.at, l.since = at, now
	}
	if on {
		l.bars = a.bars(now)
	}
	if l.on != on {
		l.on, l.turned = on, now
		if !on {
			l.since = now
		}
	}
	a.plays[path] = l
	lively := min(float64(now.Sub(l.turned))/float64(400*time.Millisecond), 1)
	if !on {
		a.moving = a.moving || lively < 1
		return at, 1 - lively
	}
	a.moving = true
	return at + min(now.Sub(l.since).Seconds(), 2), lively
}

// behind is the part of the page's picture that an empty key or a readout shows. The saver drifts over a
// larger one.
func (a *App) behind(index int, now time.Time) draw.Slice {
	page := a.cfg.Pages[a.current()]
	if page.Picture == "" {
		return draw.Slice{}
	}
	s := a.place(page.Picture, index, now)
	if a.saving {
		at := now.Sub(a.touched).Seconds()
		drift := func(room int, period float64) int {
			return int(math.Round(float64(room) / 2 * (1 + math.Sin(2*math.Pi*at/period))))
		}
		w, h := s.W/4, s.H/4
		s.W, s.H = s.W+w, s.H+h
		s.X, s.Y = s.X+drift(w, 97), s.Y+drift(h, 61)
	}
	return s
}

// place is the part of a picture where a key is, as if the deck were a window. Another picture fades in.
func (a *App) place(picture string, index int, now time.Time) draw.Slice {
	m := &a.dev.Model
	return a.window(picture, m.Cols, m.Rows, index%m.Cols, index/m.Cols, now)
}

// over is the part of the art of the page, which is behind the first three keys of its first three rows.
func (a *App) over(index int, now time.Time) draw.Slice {
	const side = 3
	m := &a.dev.Model
	art := a.cfg.Pages[a.current()].Art
	x, y := index%m.Cols-1, index/m.Cols
	if m.Cols == config.PageCols {
		x++
	}
	if art == "" || x < 0 || x >= side || y >= side || config.Fill(art, a.store, nil) == "" {
		return draw.Slice{}
	}
	return a.window(art, side, side, x, y, now)
}

// window is the part of a picture over some keys where one of them is.
func (a *App) window(picture string, cols, rows, x, y int, now time.Time) draw.Slice {
	m := &a.dev.Model
	step := m.Key + m.Gap
	s := draw.Slice{
		Path: source.Expand(config.Fill(picture, a.store, nil)),
		W:    cols*step - m.Gap, H: rows*step - m.Gap, X: x * step, Y: y * step,
	}
	last := a.walls[picture]
	if s.Path == "" { // the source is away for a moment
		s.Path = last.path
	}
	if last.path != s.Path {
		a.painter.Load(s)
		last = change{path: s.Path, from: last.path, since: time.Now()}
		a.walls[picture] = last
	}
	if t := float64(now.Sub(last.since)) / float64(wallTime); last.from != "" && t < 1 {
		s.From, s.Fade = last.from, smooth(max(t, 0))
	}
	return s
}

// smooth is slow at both ends.
func smooth(t float64) float64 { return t * t * (3 - 2*t) }

func percent(v float64) string { return fmt.Sprintf("%.0f%%", v) }

// part is how full one of some equal parts of a bar is.
func part(level float64, index, of int) float64 {
	return min(max(level*float64(of)-float64(index), 0), 1)
}

// level is the value of a slider, or where the hand has put it a moment ago.
func (a *App) level(p *place, now time.Time) float64 {
	if l, ok := a.levels[a.levelID(p)]; ok && now.Before(l.until) {
		return l.value
	}
	v, _ := config.Number(scope{store: a.store, item: p.item}.Value(p.Key.Value))
	return v
}

func (a *App) levelID(p *place) string {
	return config.Fill(p.Key.Set, scope{store: a.store, item: p.item}, nil)
}

// render sends the pictures that are not on the deck yet.
func (a *App) render(now time.Time) {
	a.store["deck"] = map[string]any{"page": a.current()}
	if a.dev == nil {
		return
	}
	a.places, a.moving, a.hear = a.lay(), false, ""
	light := a.cfg.Deck.Brightness
	page := a.current()
	if a.locked() {
		page = config.Locked // the saver is as dark
	}
	if part := a.cfg.Pages[page].Brightness; part > 0 {
		light = max(light*part/100, 1)
	}
	if a.asleep(now) {
		light = 0
	}
	palette := a.palette(now)
	fail := func(err error) bool {
		if err != nil {
			a.unplugged(err)
		}
		return err != nil
	}
	if light != a.light {
		if fail(a.dev.SetBrightness(light)) {
			return
		}
		a.light = light
	}
	for i := range a.places {
		next := shown{a.tile(i, &a.places[i], now), palette, true}
		if next == a.shown[i] {
			continue
		}
		if fail(a.dev.SetKey(i, a.painter.Tile(&next.tile, &palette))) {
			return
		}
		a.shown[i] = next
	}
	w := 0
	if a.dev.Model.Dials > 0 {
		w = a.dev.Model.StripW / a.dev.Model.Dials
	}
	for i := range a.strip {
		next := shownZone{a.zone(i, now), palette, true}
		if next == a.strip[i] {
			continue
		}
		if fail(a.dev.SetStrip(i*w, a.painter.Zone(&next.zone, w, a.dev.Model.StripH, &palette))) {
			return
		}
		a.strip[i] = next
	}
}

func (a *App) zone(i int, now time.Time) draw.Zone {
	if i >= len(a.cfg.Deck.Dials) {
		return draw.Zone{}
	}
	d := &a.cfg.Deck.Dials[i]
	switch {
	case d.Key != "":
		p := a.fill(config.Cell{Name: d.Key, Key: a.cfg.Keys[d.Key], Of: 1})
		at := a.level(&p, now)
		title := config.Fill(p.look.Label, a.store, nil)
		if p.look.Look != "gray" {
			title += " " + percent(at)
		}
		return draw.Zone{Title: title, HasLevel: true, Level: min(at/p.Key.Max, 1)}
	case a.locked():
		return draw.Zone{}
	case d.Turn == "pages":
		return draw.Zone{Title: a.cfg.Pages[a.current()].Title, Note: d.Note}
	case d.Turn == "rows":
		return draw.Zone{Title: fmt.Sprintf("Rows %d and %d", a.scroll+1, a.scroll+2), Note: d.Note}
	}
	return draw.Zone{Title: d.Note}
}

// order is the pages in the order of Home, for a dial that turns through them.
func (a *App) order() []string {
	all := []string{config.Home}
	for _, row := range a.cfg.Pages[config.Home].Rows {
		for _, entry := range row {
			if page, ok := strings.CutPrefix(entry, "@"); ok {
				all = append(all, page)
			}
		}
	}
	return all
}
