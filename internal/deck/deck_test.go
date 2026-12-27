package deck_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/0mega24/facet/internal/deck"
	"github.com/0mega24/facet/internal/fakedeck"
	"github.com/0mega24/facet/internal/hid"
)

// The desk of the tests is a program as a user would write one: it prints what the test tells, and keeps what it hears.
const pages = `
[desktop]
source = "desk"
ignore = ["browser"]

[theme]
from = "desk.colors"
picture = "{desk.tint}"

[deck]
left = ["home", "mic", "inbox"]
saver = "wall"

[sources.desk]
run = "cat values & exec cat >> said"
[sources.audio]
off = true
[sources.media]
off = true
[sources.games]
off = true
[sources.obs]
off = true
[sources.vesktop]
off = true
[sources.system]
off = true

[pages.home]
title = "Home"
rows = [["@tools", "@levels"], ["tap-hold", "fails"]]
[pages.tools]
title = "Tools"
icon = "wrench"
rows = [["agent:3"]]
[pages.wall]
title = "Wall"
picture = "{desk.wallpaper}"
rows = [[], [], ["hour"]]
[pages.levels]
title = "Levels"
icon = "volume-2"
rows = [["level:4"], ["fader:2"], ["fader:2"]]
[pages.song]
title = "Song"
art = "{desk.wallpaper}"
icon = "music"
rows = [["song:3"], ["song-play", "", "", "song-copy"], ["song-time:3"]]
[pages.paint]
title = "Paint"
follow = ["krita"]
rows = [["tap-hold"]]
[pages.play]
title = "Play"
follow = ["game"]
when = "desk.fullscreen"
brightness = 50
rows = [["tap-hold"]]

[keys.mic]
icon = "mic"
label = "Mic"
press = "send desk mic"
states = [{ when = "desk.muted", icon = "mic-off", label = "Muted", look = "red" }]
[keys.inbox]
icon = "inbox"
label = "Inbox"
states = [{ when = "desk.waiting", look = "yellow", badge = "{desk.waiting}" }]
[keys.tap-hold]
icon = "camera"
label = "Shot"
press = "send desk tapped"
hold = "send desk held"
[keys.fails]
icon = "camera"
label = "Fails"
press = "run exit 3"
[keys.agent]
from = "desk.agents"
icon = "bot"
label = "{item.name}"
press = "send desk go {item.name}"
[keys.level]
type = "slider"
label = "Level"
value = "desk.level"
set = "send desk level {to}"
[keys.song]
type = "readout"
value = "{desk.title}"
label = "{desk.artist}"
on = "desk.playing"
[keys.song-play]
icon = "play"
label = "Play"
press = "send desk play"
[keys.song-copy]
icon = "copy"
label = "Copy"
tint = "{desk.wallpaper}"
press = "send desk copy"
confirm = true
[keys.song-time]
type = "progress"
level = "desk.position"
whole = "desk.length"
on = "desk.playing"
[keys.fader]
type = "fader"
from = "desk.apps"
icon = "music"
label = "{item.name}"
value = "item.level"
set = "send desk app {to} {item.name}"
`

var (
	black  = color.RGBA{0, 0, 0, 255}
	raised = color.RGBA{0x30, 0x30, 0x30, 255}
	accent = color.RGBA{0x20, 0xc0, 0x40, 255}
	red    = color.RGBA{0xc9, 0x18, 0x4a, 255}
	yellow = color.RGBA{0xf0, 0xe0, 0x20, 255}
)

const colors = `"colors": {"raised": "#303030", "accent": "#20c040", "yellow": "#f0e020"}`

type bench struct {
	*testing.T
	dir    string
	values *os.File

	mu   sync.Mutex
	fake *fakedeck.Deck // nil while it is unplugged
}

// TestMain keeps the programs and logins of the person who runs the tests out of them.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "facet")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "DBUS_SESSION_BUS_ADDRESS"} {
		_ = os.Setenv(name, dir)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func start(t *testing.T, model, first string) *bench {
	t.Helper()
	b := &bench{T: t, dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(b.dir, "config.toml"), []byte(pages), 0o600); err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(b.dir, "values")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if b.values, err = os.OpenFile(pipe, os.O_RDWR, 0); err != nil {
		t.Fatal(err)
	}
	b.plug(model)
	ctx, stop := context.WithCancel(context.Background())
	app, err := deck.New(ctx, filepath.Join(b.dir, "config.toml"), func() (*hid.Deck, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.fake == nil {
			return nil, hid.ErrNone
		}
		return hid.New(b.fake, &b.fake.Model), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Listen(ctx, b.socket()); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { app.Run(ctx); close(ended) }()
	t.Cleanup(func() {
		if f := b.deck(); f != nil && f.State().Fault != "" {
			t.Errorf("a report that a deck does not understand: %s", f.State().Fault)
		}
		stop()
		<-ended
		_ = b.values.Close()
	})
	if first != "" {
		b.tell(first)
	}
	return b
}

func (b *bench) socket() string { return filepath.Join(b.dir, "s") }

func (b *bench) deck() *fakedeck.Deck {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.fake
}

func (b *bench) plug(model string) {
	m, ok := hid.ModelNamed(model)
	if !ok {
		b.Fatalf("no model %s", model)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fake = fakedeck.New(&m)
}

func (b *bench) unplug() {
	b.mu.Lock()
	defer b.mu.Unlock()
	_ = b.fake.Close()
	b.fake = nil
}

func (b *bench) tell(json string) {
	b.Helper()
	if _, err := fmt.Fprintln(b.values, json); err != nil {
		b.Fatal(err)
	}
}

func (b *bench) until(what string, check func() error) {
	b.Helper()
	var err error
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if err = check(); err == nil {
			return
		}
	}
	b.Fatalf("%s: %v", what, err)
}

func (b *bench) tap(key int) { b.hold(key, 20*time.Millisecond) }

func (b *bench) hold(key int, long time.Duration) {
	b.Helper()
	if err := errors.Join(b.deck().Press(key, true), sleep(long), b.deck().Press(key, false)); err != nil {
		b.Fatal(err)
	}
}

func sleep(d time.Duration) error { time.Sleep(d); return nil }

func (b *bench) page(want string) {
	b.Helper()
	b.until("page "+want, func() error {
		answer, err := deck.Ask(b.socket(), &deck.Request{Do: "status"})
		if err == nil && answer.Page != want {
			err = fmt.Errorf("the page is %s", answer.Page)
		}
		return err
	})
}

// key waits until a key has a color at the left, above the words: a wide clock reaches the edge.
func (b *bench) key(index int, want color.RGBA) {
	b.Helper()
	b.until(fmt.Sprintf("key %d", index), func() error {
		return b.is(index, 4, 12, want)
	})
}

func (b *bench) is(index, x, y int, want color.RGBA) error {
	got := b.deck().KeyPicture(index).RGBAAt(x, y)
	for _, part := range [][2]uint8{{got.R, want.R}, {got.G, want.G}, {got.B, want.B}} {
		if d := int(part[0]) - int(part[1]); d > 12 || d < -12 {
			return fmt.Errorf("color %v, want %v", got, want)
		}
	}
	return nil
}

func (b *bench) said() string {
	text, _ := os.ReadFile(filepath.Join(b.dir, "said"))
	return string(text)
}

func (b *bench) hears(want string) {
	b.Helper()
	b.until("the desk hears "+want, func() error {
		if said := b.said(); said != want {
			return fmt.Errorf("it heard %q", said)
		}
		return nil
	})
}

const awake = `{"locked": false, "awake": true, "app": "term", ` + colors + `}`

func TestPagesAndLooks(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	b.key(0, black) // the clock
	b.key(5, raised)
	b.tap(1)
	b.page("tools")
	b.key(0, raised) // Home
	b.key(1, black)
	b.tell(`{"agents": [{"name": "one"}, {"name": "two"}]}`)
	b.key(2, raised)
	b.key(3, black)
	b.tap(2)
	b.hears("go two\n")
	b.tap(0)
	b.page("home")

	if _, err := deck.Ask(b.socket(), &deck.Request{Do: "do", Args: []string{"send desk mic"}}); err != nil {
		t.Error(err)
	}
	b.hears("go two\nmic\n")
	b.tell(`{"muted": true, "waiting": 2}`)
	b.key(5, red)
	b.key(10, yellow)
	b.tell(`{"muted": false, "waiting": 0, "colors": {"raised": "#a0a0a0"}}`)
	b.key(5, color.RGBA{0xa0, 0xa0, 0xa0, 255})

	b.tap(7)
	b.until("the edge of a key that fails", func() error { return b.is(7, 1, 36, red) })
}

func TestTapAndHold(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	b.tap(6)
	b.hears("tapped\n")
	b.hold(6, 300*time.Millisecond) // let go too early
	b.hears("tapped\ntapped\n")
	b.hold(6, 1200*time.Millisecond) // a busy machine sees the press late
	b.hears("tapped\ntapped\nheld\n")
}

func TestLevels(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.tell(`{"level": 10, "apps": [{"name": "Web Player", "level": 50}]}`)
	b.page("home")
	b.tap(2)
	b.page("levels")
	b.until("a bar of 10 %", func() error {
		return errors.Join(b.is(1, 20, 47, accent), b.is(1, 50, 47, raised), b.is(2, 36, 47, raised))
	})
	b.tap(3)
	b.hears("level 11\n")
	b.tap(4)
	b.hears("level 11\nlevel 16\n")
	b.tap(2)
	b.hears("level 11\nlevel 16\nlevel 15\n")
	b.until("a bar of 15 %", func() error { return errors.Join(b.is(1, 36, 47, accent), b.is(1, 66, 47, raised)) })
	b.tap(6) // the upper half of the fader
	b.hears("level 11\nlevel 16\nlevel 15\napp 55 Web Player\n")
	b.tap(11)
	b.hears("level 11\nlevel 16\nlevel 15\napp 55 Web Player\napp 50 Web Player\n")

	b.tell(`{"level": 50}`)
	time.Sleep(800 * time.Millisecond) // the bar follows its source again
	b.hold(1, 900*time.Millisecond)
	steps := strings.Fields(strings.ReplaceAll(strings.TrimPrefix(b.said(), "level 11\nlevel 16\nlevel 15\napp 55 Web Player\napp 50 Web Player\n"), "level ", ""))
	if len(steps) < 6 || steps[0] != "45" || steps[len(steps)-1] > "38" || steps[len(steps)-1] < "20" {
		t.Errorf("a glide down for 0.6 s = %v, want 45, and small steps to about 28", steps)
	}
	time.Sleep(100 * time.Millisecond)
	if n := strings.Count(b.said(), "\n"); n > 5+len(steps)+1 {
		t.Errorf("the glide went on after the release")
	}
}

func TestSong(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	if _, err := deck.Ask(b.socket(), &deck.Request{Do: "page", Args: []string{"song"}}); err != nil {
		t.Fatal(err)
	}
	b.page("song")
	inked := func(index int) error {
		picture := b.deck().KeyPicture(index)
		for i := range 72 * 72 {
			if picture.RGBAAt(i%72, i/72).G > 150 {
				return nil
			}
		}
		return errors.New("no words")
	}
	b.tell(`{"title": "Short", "artist": "Me", "position": 50, "length": 100}`)
	b.until("a short title in the middle", func() error { return inked(2) })
	if inked(1) == nil || inked(3) == nil {
		t.Error("a short title is on more than one key")
	}
	line := func(index, x int) error { // so small that its color is soft
		if c := b.deck().KeyPicture(index).RGBAAt(x, 65); int(c.G) < int(c.R)+40 {
			return fmt.Errorf("no line at %d of key %d: %v", x, index, c)
		}
		return nil
	}
	b.until("half of the line", func() error { return errors.Join(line(11, 36), line(12, 20)) })
	if line(12, 60) == nil || line(13, 36) == nil {
		t.Error("the line is full too early")
	}
	still := func() bool {
		before := b.deck().State().Pictures
		time.Sleep(300 * time.Millisecond)
		return b.deck().State().Pictures == before
	}
	b.until("nothing moves on a page that waits", func() error {
		if !still() {
			return errors.New("something moves")
		}
		return nil
	})
	b.tell(`{"playing": true}`)
	b.until("bars that dance", func() error {
		if still() {
			return errors.New("nothing moves")
		}
		return nil
	})
	b.tell(`{"title": "A title that is too long for one key"}`)
	b.until("a long title on all keys", func() error { return errors.Join(inked(1), inked(2), inked(3)) })
	time.Sleep(500 * time.Millisecond)
	before := b.deck().KeyPicture(1)
	time.Sleep(300 * time.Millisecond)
	if bytes.Equal(before.Pix, b.deck().KeyPicture(1).Pix) {
		t.Error("the long title does not run")
	}
	b.tell(`{"playing": false}`)
	b.until("a long title that stops with the song", func() error {
		if !still() {
			return errors.New("something moves")
		}
		return nil
	})
	b.tell(fmt.Sprintf(`{"wallpaper": %q}`, b.wall("cover.png", 300, 100, png.Encode)))
	b.key(7, color.RGBA{0, 170, 0, 255}) // the middle of the cover
	b.until("an icon in the color of the cover", func() error {
		picture := b.deck().KeyPicture(9)
		for i := range 72 * 40 {
			if c := picture.RGBAAt(i%72, i/72); c.R > 150 && c.G < 110 {
				return nil
			}
		}
		return errors.New("no red")
	})
	b.tap(9)
	b.hears("copy\n")
	b.until("a check mark", func() error {
		if c := b.deck().KeyPicture(9).RGBAAt(51, 13); c.G < 150 {
			return fmt.Errorf("it is %v", c)
		}
		return nil
	})
}

func TestLock(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", "")
	b.page("locked") // nobody has said that it is open
	b.tell(awake)
	b.page("home")
	b.tell(`{"locked": true, "waiting": 3}`)
	b.page("locked")
	b.key(10, black)
	if _, err := deck.Ask(b.socket(), &deck.Request{Do: "page", Args: []string{"tools"}}); err == nil {
		t.Error("a page opened on a locked screen")
	}
	b.tell(`this is no JSON`) // the desk fails
	time.Sleep(100 * time.Millisecond)
	b.page("locked")
}

// wall writes a picture that is red at the left, green in the middle and blue at the right.
func (b *bench) wall(name string, w, h int, encode func(io.Writer, image.Image) error) string {
	b.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		img.SetRGBA(i%w, i/w, []color.RGBA{{200, 0, 0, 255}, {0, 200, 0, 255}, {0, 0, 200, 255}}[i%w*3/w])
	}
	path := filepath.Join(b.dir, name)
	f, err := os.Create(path)
	if err == nil {
		err = errors.Join(encode(f, img), f.Close())
	}
	if err != nil {
		b.Fatal(err)
	}
	return path
}

func TestWallpaper(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	open := func() {
		t.Helper()
		if _, err := deck.Ask(b.socket(), &deck.Request{Do: "page", Args: []string{"wall"}}); err != nil {
			t.Fatal(err)
		}
		b.page("wall")
	}
	open()
	b.key(7, accent) // there is no wallpaper to read
	b.tell(fmt.Sprintf(`{"wallpaper": %q}`, b.wall("wide.png", 1800, 300, png.Encode)))
	left, middle, right := color.RGBA{200, 0, 0, 255}, color.RGBA{0, 200, 0, 255}, color.RGBA{0, 0, 200, 255}
	b.key(7, middle)
	b.key(0, middle) // the picture is wide, so its sides are cut
	b.tell(fmt.Sprintf(`{"wallpaper": %q}`, b.wall("fits.png", 504, 288, png.Encode)))
	b.key(0, left) // also in the left column
	b.key(7, middle)
	b.key(14, right)
	b.until("the picture behind the clock", func() error { return b.is(11, 3, 3, left) }) // no digit of any hour is there
	b.tap(11)
	b.page("home")
	b.hears("")
}

func TestTheme(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	b.key(5, raised) // there is no picture yet
	b.tell(fmt.Sprintf(`{"tint": %q}`, b.wall("tint.png", 504, 288, png.Encode)))
	b.until("the red of its place behind a button", func() error { return b.reddish(5) })
	b.until("and behind an empty key", func() error { return b.reddish(10) })

	b.tell(fmt.Sprintf(`{"tint": %q}`, b.wall("blue.png", 504, 288, func(w io.Writer, _ image.Image) error {
		img := image.NewRGBA(image.Rect(0, 0, 504, 288))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{0, 0, 200, 255}), image.Point{}, draw.Src)
		return png.Encode(w, img)
	})))
	b.until("a color between the two", func() error {
		if c := b.deck().KeyPicture(10).RGBAAt(20, 20); c.R < 50 || c.B < 50 {
			return fmt.Errorf("it is %v", c)
		}
		return nil
	})
	b.until("only the new one", func() error {
		if c := b.deck().KeyPicture(10).RGBAAt(20, 20); c.R > c.B/2 {
			return fmt.Errorf("it is %v", c)
		}
		return nil
	})

	b.tell(`{"colors": {"foreground": "#101010", "background": "#f0f0f0", "raised": "#e0e0e0"}}`)
	b.until("light words on the black of the clock", func() error {
		picture := b.deck().KeyPicture(0)
		for i := range 72 * 72 {
			if picture.RGBAAt(i%72, i/72).G > 200 {
				return nil
			}
		}
		return errors.New("there are none")
	})
}

func (b *bench) reddish(index int) error {
	if c := b.deck().KeyPicture(index).RGBAAt(20, 20); int(c.R) < int(c.B)+25 {
		return fmt.Errorf("it is %v", c)
	}
	return nil
}

func TestSaver(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.tell(fmt.Sprintf(`{"wallpaper": %q}`, b.wall("fits.png", 504, 288, png.Encode)))
	b.page("home")
	b.tell(`{"locked": true}`)
	b.page("locked")
	time.Sleep(time.Second) // the clock stays for 2
	b.page("locked")
	b.page("wall")
	b.key(7, color.RGBA{0, 200, 0, 255})
	moved := b.deck().State().Pictures
	b.until("the picture drifts", func() error {
		if b.deck().State().Pictures == moved {
			return errors.New("nothing was sent")
		}
		return nil
	})
	b.tap(6)
	b.page("locked")
	b.hears("") // it only woke
	b.tell(`{"locked": false}`)
	b.page("home")
}

func TestSleep(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	light := func(want int) {
		t.Helper()
		b.until("the light", func() error {
			if got := b.deck().State().Brightness; got != want {
				return fmt.Errorf("it is %d, want %d", got, want)
			}
			return nil
		})
	}
	light(70)
	b.tell(`{"locked": true}`)
	light(17) // a quarter
	b.tell(`{"locked": false}`)
	light(70)
	b.tell(`{"awake": false}`)
	light(0)
	b.tap(5)
	light(70)
	b.hears("") // it only woke
	b.tap(5)
	b.hears("mic\n")
	b.tell(`{"awake": true, "app": "game", "fullscreen": true}`)
	b.page("play")
	light(35)
}

func TestFollow(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	b.tell(`{"app": "krita"}`)
	b.page("paint")
	b.tell(`{"app": "browser"}`) // changes nothing
	time.Sleep(400 * time.Millisecond)
	b.page("paint")
	b.tell(`{"app": "secret", "private": true}`)
	time.Sleep(400 * time.Millisecond)
	b.page("paint")
	b.tell(`{"app": "game", "private": false}`) // not in full screen
	b.page("home")
	b.tap(1)
	b.page("tools")
	b.tell(`{"app": "krita"}`)
	time.Sleep(400 * time.Millisecond)
	b.page("tools") // the hand counts for more
	b.tap(0)
	time.Sleep(400 * time.Millisecond)
	b.page("home")
}

func TestReload(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(b.dir, "config.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Replace(pages, `"tap-hold", "fails"`, `"tap-hod"`, 1))
	time.Sleep(1100 * time.Millisecond)
	b.key(7, raised) // the old page
	write(strings.Replace(pages, `"tap-hold", "fails"`, `"tap-hold"`, 1))
	b.key(7, black)
}

func TestUnplug(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.key(5, raised)
	b.unplug()
	time.Sleep(50 * time.Millisecond)
	b.plug("mk2")
	b.key(5, raised)
	b.tap(5)
	b.hears("mic\n")
}

func TestGuest(t *testing.T) {
	t.Parallel()
	b := start(t, "mk2", awake)
	b.page("home")
	request := deck.Request{Do: "put", Args: []string{"build", "300ms"}, Key: guest()}
	if _, err := deck.Ask(b.socket(), &request); err != nil {
		t.Fatal(err)
	}
	b.key(4, accent)
	b.key(4, black)
	request.Key.Icon = "nope"
	if _, err := deck.Ask(b.socket(), &request); err == nil {
		t.Error("a guest with an unknown icon came in")
	}
}

func TestOtherModels(t *testing.T) {
	t.Parallel()
	xl := start(t, "xl", awake)
	xl.page("home")
	xl.key(8, raised) // Mic, in a row of 8 keys
	xl.tap(1)
	xl.page("tools")
	plus := start(t, "plus", awake)
	plus.page("home")
	if err := plus.deck().Turn(0, 1); err != nil {
		t.Fatal(err)
	}
	plus.page("tools")
	if err := errors.Join(plus.deck().PressDial(0, true), plus.deck().PressDial(0, false)); err != nil {
		t.Fatal(err)
	}
	plus.page("home")
}
