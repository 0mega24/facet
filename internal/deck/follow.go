package deck

import (
	"path"
	"slices"
	"strings"
	"time"

	"github.com/0mega24/facet/internal/config"
)

// follow opens the page of the focused app. It says when it wants to look again, or 0.
func (a *App) follow(now time.Time) time.Duration {
	app, _ := a.desktop("app").(string)
	full := a.desktop("fullscreen") == true
	if a.locked() || a.desktop("private") == true || matches(a.cfg.Desktop.Ignore, app) {
		return 0
	}
	key := app
	if full {
		key += "\nfull"
	}
	if key != a.app {
		a.app, a.appSince, a.appDone = key, now, false
	}
	if a.appDone {
		return 0
	}
	if wait := followWait - now.Sub(a.appSince); wait > 0 {
		return wait
	}
	a.appDone = true
	if a.byHand {
		return 0
	}
	if next := a.pageOf(app); next != a.page {
		a.show(next, false)
	}
	return 0
}

func (a *App) pageOf(app string) string {
	names := make([]string, 0, len(a.cfg.Pages))
	for name, p := range a.cfg.Pages {
		if matches(p.Follow, app) && (p.When == "" || p.If.True(a.store)) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return config.Home
	}
	return slices.Min(names)
}

func matches(patterns []string, app string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { ok, _ := path.Match(strings.ToLower(p), strings.ToLower(app)); return ok })
}
