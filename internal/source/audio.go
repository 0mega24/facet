package source

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// device is a sink, a source or a stream of pactl.
type device struct {
	Index       int
	Name        string
	Description string
	Mute        bool
	Corked      bool // it waits
	Sink        int
	Source      int
	Volume      map[string]struct {
		Percent string `json:"value_percent"`
	}
	Properties map[string]any
}

func (d *device) level() float64 {
	most := 0.0
	for _, channel := range d.Volume {
		v, _ := strconv.ParseFloat(strings.TrimSuffix(channel.Percent, "%"), 64)
		most = max(most, v)
	}
	return most
}

func (d *device) app() string {
	for _, name := range []string{"application.name", "application.process.binary", "media.name"} {
		if text, _ := d.Properties[name].(string); text != "" {
			return text
		}
	}
	return "Unknown"
}

// ownName is that of the stream of an [Ear], which does not hear the mic.
const ownName = "facet"

type mixer struct {
	Sinks         []device
	Sources       []device
	SinkInputs    []device `json:"sink_inputs"`
	SourceOutputs []device `json:"source_outputs"`

	sink, source string // the default ones
}

func readMixer(ctx context.Context) (*mixer, error) {
	var m mixer
	out, err := output(ctx, "pactl", "--format=json", "list")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(out, &m); err != nil {
		return nil, fmt.Errorf("pactl list: %w", err)
	}
	if out, err = output(ctx, "pactl", "--format=json", "info"); err != nil {
		return nil, err
	}
	var info struct {
		Sink   string `json:"default_sink_name"`
		Source string `json:"default_source_name"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return nil, fmt.Errorf("pactl info: %w", err)
	}
	m.sink, m.source = info.Sink, info.Source
	return &m, nil
}

// audio follows PulseAudio or PipeWire through pactl.
//
// It gives level, muted, output, mic_level, mic_muted, mic, apps (name, level, muted), listener (the app that hears the
// mic), listener_since and deafened. It takes "level N", "mute", "output NAME", "mic-level N", "mic-mute",
// "app-level N NAME", "app-mute NAME" and "deafen NAME".
func audio(ctx context.Context, emit func(map[string]any), commands <-chan Command) error {
	news := make(chan struct{}, 1)
	failed := make(chan error, 1)
	go func() {
		failed <- lines(ctx, command(ctx, "pactl", "subscribe"), nil, func(line []byte) error {
			// pactl list is a client too, so news of clients would never end.
			if !strings.Contains(string(line), " on client ") {
				select {
				case news <- struct{}{}:
				default:
				}
			}
			return nil
		})
	}()
	var state audioState
	refresh := func() error {
		m, err := readMixer(ctx)
		if err == nil {
			emit(state.values(m))
		}
		return err
	}
	if err := refresh(); err != nil {
		return err
	}
	for {
		select {
		case <-news:
			time.Sleep(20 * time.Millisecond) // one change is several lines
			select {
			case <-news:
			default:
			}
			if err := refresh(); err != nil {
				return err
			}
		case c := <-commands:
			c.Done(state.do(ctx, c.Words))
			if err := refresh(); err != nil {
				return err
			}
		case err := <-failed:
			if err == nil {
				err = fmt.Errorf("pactl subscribe ended")
			}
			return err
		case <-ctx.Done():
			return nil
		}
	}
}

type audioState struct {
	deafened string // the app that is silent together with the mic
	micWas   bool
	listener string
	since    int64
}

func (s *audioState) values(m *mixer) map[string]any {
	v := map[string]any{"deafened": s.deafened}
	for _, d := range m.Sinks {
		if d.Name == m.sink {
			v["level"], v["muted"], v["output"] = d.level(), d.Mute, d.Description
		}
	}
	monitors := map[int]bool{}
	for _, d := range m.Sources {
		monitors[d.Index] = d.Properties["device.class"] == "monitor" || strings.HasSuffix(d.Name, ".monitor")
		if d.Name == m.source {
			v["mic_level"], v["mic_muted"], v["mic"] = d.level(), d.Mute, d.Description
		}
	}
	apps := []any{}
	seen := map[string]bool{}
	for _, d := range m.SinkInputs {
		if name := d.app(); !seen[name] {
			seen[name] = true
			apps = append(apps, map[string]any{"name": name, "label": title(name), "icon": appIcon(name), "level": d.level(), "muted": d.Mute})
		}
	}
	slices.SortStableFunc(apps, func(a, b any) int {
		return strings.Compare(a.(map[string]any)["label"].(string), b.(map[string]any)["label"].(string))
	})
	v["apps"] = apps
	listener := ""
	for _, d := range m.SourceOutputs {
		if !monitors[d.Source] && d.app() != ownName {
			listener = title(d.app())
			break
		}
	}
	if listener != s.listener {
		s.listener, s.since = listener, time.Now().Unix()
	}
	v["listener"], v["listener_since"] = s.listener, s.since
	return v
}

func title(name string) string {
	if strings.EqualFold(name, "vesktop") || strings.HasPrefix(name, "WEBRTC") {
		return "Discord"
	}
	if name == "" {
		return name
	}
	if len(name) <= 3 { // VLC, MPV, OBS
		return strings.ToUpper(name)
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// appIcon is the brand of an app that plays sound.
func appIcon(name string) string {
	name = strings.ToLower(title(name))
	for part, icon := range map[string]string{
		"spotify": "brand/spotify", "discord": "brand/discord", "chrom": "brand/googlechrome", "firefox": "brand/firefoxbrowser",
		"steam": "brand/steam", "obs": "brand/obsstudio", "mpv": "play", "vlc": "brand/vlcmediaplayer",
	} {
		if strings.Contains(name, part) {
			return icon
		}
	}
	return "volume-2"
}

func (s *audioState) do(ctx context.Context, words []string) error {
	if len(words) == 0 {
		return fmt.Errorf("audio: no words")
	}
	pactl := func(args ...string) error { _, err := output(ctx, "pactl", args...); return err }
	streams := func(name string, args ...string) error {
		m, err := readMixer(ctx)
		if err != nil {
			return err
		}
		found := false
		for _, d := range m.SinkInputs {
			if strings.EqualFold(d.app(), name) || strings.EqualFold(title(d.app()), name) {
				found = true
				if err := pactl(append([]string{args[0], strconv.Itoa(d.Index)}, args[1:]...)...); err != nil {
					return err
				}
			}
		}
		if !found {
			return fmt.Errorf("%s plays no sound", name)
		}
		return nil
	}
	rest := strings.Join(words[1:], " ")
	switch words[0] {
	case "level", "mic-level":
		level, err := percent(rest)
		if err != nil {
			return err
		}
		if words[0] == "level" {
			return pactl("set-sink-volume", "@DEFAULT_SINK@", level)
		}
		return pactl("set-source-volume", "@DEFAULT_SOURCE@", level)
	case "mute":
		return pactl("set-sink-mute", "@DEFAULT_SINK@", "toggle")
	case "mic-mute":
		return pactl("set-source-mute", "@DEFAULT_SOURCE@", "toggle")
	case "output":
		m, err := readMixer(ctx)
		if err != nil {
			return err
		}
		for _, d := range m.Sinks {
			if strings.Contains(strings.ToLower(d.Description), strings.ToLower(rest)) {
				return pactl("set-default-sink", d.Name)
			}
		}
		return fmt.Errorf("there is no output %q", rest)
	case "app-level":
		if len(words) < 3 {
			return fmt.Errorf("app-level needs a level and a name")
		}
		level, err := percent(words[1])
		if err != nil {
			return err
		}
		return streams(strings.Join(words[2:], " "), "set-sink-input-volume", level)
	case "app-mute":
		return streams(rest, "set-sink-input-mute", "toggle")
	case "deafen":
		return s.deafen(ctx, rest, streams, pactl)
	}
	return fmt.Errorf("audio does not know %q", words[0])
}

// deafen makes the mic and an app silent, and gives the mic back as it was.
func (s *audioState) deafen(ctx context.Context, app string, streams func(string, ...string) error, pactl func(...string) error) error {
	flag := map[bool]string{true: "1", false: "0"}
	if s.deafened != "" {
		app, s.deafened = s.deafened, ""
		if err := pactl("set-source-mute", "@DEFAULT_SOURCE@", flag[s.micWas]); err != nil {
			return err
		}
		return streams(app, "set-sink-input-mute", "0")
	}
	m, err := readMixer(ctx)
	if err != nil {
		return err
	}
	if err := streams(app, "set-sink-input-mute", "1"); err != nil {
		return err
	}
	for _, d := range m.Sources {
		if d.Name == m.source {
			s.micWas = d.Mute
		}
	}
	s.deafened = app
	return pactl("set-source-mute", "@DEFAULT_SOURCE@", "1")
}

func percent(text string) (string, error) {
	v, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(v) {
		return "", fmt.Errorf("%q is no level", text)
	}
	return strconv.Itoa(int(math.Round(min(max(v, 0), 100)))) + "%", nil
}
