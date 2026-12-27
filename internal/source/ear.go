package source

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Ear hears what one app plays, and never the mic.
type Ear struct {
	App   string
	Stop  context.CancelFunc
	bands atomic.Pointer[[4]float64]
}

// Listen starts to hear an app, by the name that playerctl or pactl has for it.
func Listen(ctx context.Context, app string) *Ear {
	ctx, stop := context.WithCancel(ctx)
	e := &Ear{App: app, Stop: stop}
	go func() {
		defer stop()
		for ctx.Err() == nil {
			if m, err := readMixer(ctx); err == nil {
				if stream := m.stream(app); stream != nil {
					e.hear(ctx, stream.Index)
				}
			}
			e.bands.Store(nil)
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
			}
		}
	}()
	return e
}

// Bands is how loud it is now from low to high, each 0 to 1 of the loudest of late, or nil when nothing is heard.
func (e *Ear) Bands() *[4]float64 { return e.bands.Load() }

// stream is the one that an app plays now.
func (m *mixer) stream(app string) *device {
	for i := range m.SinkInputs {
		d := &m.SinkInputs[i]
		icon := appIcon(d.app())
		if !d.Corked && (strings.EqualFold(d.app(), app) || strings.HasPrefix(icon, "brand/") && icon == appIcon(app)) {
			return d
		}
	}
	return nil
}

const (
	hearRate   = 11025
	hearWindow = 512 // samples, 46 ms
)

// hear ends when the stream has been silent for some time: a player can have a new one.
func (e *Ear) hear(ctx context.Context, stream int) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	c := command(ctx, "parec", "--monitor-stream="+strconv.Itoa(stream), "--format=s16le", "--channels=1",
		"--rate="+strconv.Itoa(hearRate), "--latency-msec=40", "--client-name="+ownName, "--stream-name="+ownName)
	out, err := c.StdoutPipe()
	if err != nil || c.Start() != nil {
		return
	}
	silent := time.AfterFunc(5*time.Second, stop)
	defer silent.Stop()
	var s spectrum
	var data [2 * hearWindow]byte
	for {
		if _, err := io.ReadFull(out, data[:]); err != nil {
			break
		}
		var sound [hearWindow]float64
		for i := range sound {
			sound[i] = float64(int16(binary.LittleEndian.Uint16(data[2*i:]))) / (1 << 15)
		}
		bands, heard := s.next(&sound)
		if heard {
			silent.Reset(5 * time.Second)
		}
		e.bands.Store(&bands)
	}
	stop()
	_ = c.Wait()
}

// spectrum turns sound into four bars that move softly.
type spectrum struct{ most, bars [4]float64 }

func (s *spectrum) next(sound *[hearWindow]float64) (bars [4]float64, heard bool) {
	edges := [5]int{2, 8, 24, 75, 232} // of 21.5 Hz: about 40, 170, 500, 1600 and 5000 Hz
	for i := range sound {
		sound[i] *= .5 - .5*math.Cos(2*math.Pi*float64(i)/hearWindow)
	}
	loudest := slices.Max(s.most[:])
	for band := range s.bars {
		power := 0.
		for bin := edges[band]; bin < edges[band+1]; bin++ { // Goertzel: one tone at a time
			turn := 2 * math.Cos(2*math.Pi*float64(bin)/hearWindow)
			var a, b float64
			for _, v := range sound {
				a, b = v+turn*a-b, a
			}
			power += a*a + b*b - turn*a*b
		}
		loud := math.Sqrt(power) * 4 / hearWindow
		s.most[band] = max(loud, s.most[band]*.997, loudest*.04) // half in 10 s; a tone also spills a bit into the other bands
		to := 0.
		if loud > .0005 {
			heard = true
			to = math.Pow(loud/s.most[band], 1.5)
		}
		speed := .25
		if to > s.bars[band] {
			speed = .6
		}
		s.bars[band] += speed * (to - s.bars[band])
	}
	return s.bars, heard
}
