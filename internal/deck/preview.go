package deck

import (
	"maps"
	"slices"
	"time"

	"github.com/0mega24/facet/internal/config"
	"github.com/0mega24/facet/internal/draw"
)

// Pretend shows these values and no others.
func (a *App) Pretend(values map[string]map[string]any) {
	for name, v := range values {
		for _, key := range []string{"listener_since", "since"} {
			if since, ok := v[key].(float64); ok && since < 0 { // seconds ago
				v[key] = float64(time.Now().Unix()) + since
			}
		}
		a.store.update(name, v)
	}
	for _, k := range a.cfg.Keys { // a graph needs a past
		if k.Type == "graph" {
			v, _ := config.Number(a.store.Value(k.Value))
			for i := range draw.Samples * 3 {
				wave := v + v/4*float64((i*i*7+i*13)%11-5)/5
				a.history[k.Value] = append(a.history[k.Value], uint8(min(max(wave, 0), 100)))
			}
		}
	}
	a.recolor(time.Now())
	a.from = a.to
}

// Collect takes the values of the sources for some time.
func (a *App) Collect(wait time.Duration) {
	a.start()
	second := time.NewTicker(time.Second)
	defer second.Stop()
	for end := time.After(wait); ; {
		select {
		case u := <-a.set.Updates:
			a.news(u)
		case <-second.C:
			a.second(time.Now())
		case <-end:
			a.from = a.to
			return
		}
	}
}

// PageNames gives the names of the pages.
func (a *App) PageNames() []string { return slices.Sorted(maps.Keys(a.cfg.Pages)) }

// DrawPage shows a page on the deck, at full light.
func (a *App) DrawPage(name string) {
	if a.dev == nil {
		a.connect()
	}
	if desk := a.cfg.Desktop.Source; desk != "" {
		a.store.update(desk, map[string]any{"locked": name == config.Locked, "awake": true})
	}
	a.show(name, true)
	a.render(time.Now())
	a.render(time.Now().Add(time.Second)) // the page is a value too, and a progress has its full wave
	_ = a.dev.SetBrightness(100)
}
