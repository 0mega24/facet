// Package fakedeck is a Stream Deck without the hardware. It decodes the reports that a real one gets, keeps the
// picture of every key, and sends the reports of a hand that presses. It works in this process or, through
// /dev/uhid, as a USB device that the kernel shows to every program.
package fakedeck

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"sync"

	"github.com/0mega24/facet/internal/hid"
)

// Deck is the state of the fake device.
type Deck struct {
	Model hid.Model

	mu         sync.Mutex
	keys       []*image.RGBA
	strip      *image.RGBA
	partial    map[int][]byte // chunks of a picture that is not complete, by key; -1 is the strip
	brightness int
	pictures   int // how many arrived
	down       []byte
	dials      []byte
	fault      error

	input  chan []byte
	closed chan struct{}
	once   sync.Once
}

// New makes a dark deck.
func New(m *hid.Model) *Deck {
	d := &Deck{
		Model: *m, keys: make([]*image.RGBA, m.Keys()), partial: map[int][]byte{}, brightness: 100,
		down: make([]byte, m.Keys()), dials: make([]byte, m.Dials),
		input: make(chan []byte, 64), closed: make(chan struct{}),
	}
	for i := range d.keys {
		d.keys[i] = image.NewRGBA(image.Rect(0, 0, m.Key, m.Key))
	}
	d.strip = image.NewRGBA(image.Rect(0, 0, m.StripW, m.StripH))
	return d
}

// Read gives the next input report.
func (d *Deck) Read(p []byte) (int, error) {
	select {
	case report := <-d.input:
		return copy(p, report), nil
	case <-d.closed:
		return 0, io.EOF
	}
}

// Close unplugs it.
func (d *Deck) Close() error {
	d.once.Do(func() { close(d.closed) })
	return nil
}

// Write takes one output report, as strict as the documentation.
func (d *Deck) Write(report []byte) (int, error) {
	select {
	case <-d.closed:
		return 0, io.ErrClosedPipe
	default:
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.output(report); err != nil {
		d.fault = errors.Join(d.fault, err)
		return 0, err
	}
	return len(report), nil
}

func (d *Deck) output(r []byte) error {
	if len(r) != hid.OutputSize || r[0] != 0x02 {
		return fmt.Errorf("output report of %d bytes with ID %#x", len(r), r[0])
	}
	u16 := func(at int) int { return int(binary.LittleEndian.Uint16(r[at:])) }
	switch r[1] {
	case 0x07:
		return d.chunk(int(r[2]), r[3], u16(6), u16(4), r[8:], image.Point{})
	case 0x0c:
		return d.chunk(-1, r[10], u16(11), u16(13), r[16:], image.Pt(u16(2), u16(4)))
	}
	return fmt.Errorf("unknown output command %#x", r[1])
}

func (d *Deck) chunk(key int, last byte, index, size int, data []byte, at image.Point) error {
	if key >= len(d.keys) || size > len(data) {
		return fmt.Errorf("key %d, chunk of %d bytes", key, size)
	}
	if want := len(d.partial[key]) / len(data); index != want {
		return fmt.Errorf("key %d: chunk %d, want %d", key, index, want)
	}
	d.partial[key] = append(d.partial[key], data[:size]...)
	if last == 0 {
		return nil
	}
	picture, err := jpeg.Decode(bytes.NewReader(d.partial[key]))
	delete(d.partial, key)
	if err != nil {
		return fmt.Errorf("key %d: %w", key, err)
	}
	b := picture.Bounds()
	if key < 0 {
		draw.Draw(d.strip, b.Add(at), picture, b.Min, draw.Src)
	} else {
		if b.Dx() != d.Model.Key || b.Dy() != d.Model.Key {
			return fmt.Errorf("key %d: picture of %d x %d", key, b.Dx(), b.Dy())
		}
		d.keys[key] = d.seen(picture)
	}
	d.pictures++
	return nil
}

// seen is the picture as an eye sees it: the deck turns it.
func (d *Deck) seen(in image.Image) *image.RGBA {
	b := in.Bounds()
	out := image.NewRGBA(b)
	for y := range b.Dy() {
		for x := range b.Dx() {
			to := image.Pt(x, y)
			if d.Model.Turned {
				to = image.Pt(b.Dx()-1-x, b.Dy()-1-y)
			}
			out.Set(to.X, to.Y, in.At(x, y))
		}
	}
	return out
}

// SendFeature takes one feature report.
func (d *Deck) SendFeature(r []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(r) != hid.FeatureSize || r[0] != 0x03 {
		return fmt.Errorf("feature report of %d bytes with ID %#x", len(r), r[0])
	}
	if r[1] == 0x08 {
		d.brightness = int(r[2])
	}
	return nil
}

// Press puts a finger on a key, or takes it away.
func (d *Deck) Press(key int, down bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if key < 0 || key >= len(d.down) {
		return fmt.Errorf("there is no key %d", key)
	}
	d.down[key] = flag(down)
	d.report(0x00, d.down)
	return nil
}

// Turn turns a dial by some steps.
func (d *Deck) Turn(dial, steps int) error {
	if dial < 0 || dial >= d.Model.Dials {
		return fmt.Errorf("there is no dial %d", dial)
	}
	body := make([]byte, 1+d.Model.Dials)
	body[0], body[1+dial] = 1, byte(int8(steps))
	d.report(0x03, body)
	return nil
}

// PressDial presses a dial, or lets it go.
func (d *Deck) PressDial(dial int, down bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if dial < 0 || dial >= len(d.dials) {
		return fmt.Errorf("there is no dial %d", dial)
	}
	d.dials[dial] = flag(down)
	d.report(0x03, append([]byte{0}, d.dials...))
	return nil
}

func flag(on bool) byte {
	if on {
		return 1
	}
	return 0
}

func (d *Deck) report(command byte, body []byte) {
	r := make([]byte, hid.InputSize)
	r[0], r[1] = 0x01, command
	binary.LittleEndian.PutUint16(r[2:], uint16(len(body)))
	copy(r[4:], body)
	d.input <- r
}

// State is what a test asks for.
type State struct {
	Brightness int
	Pictures   int
	Fault      string `json:",omitempty"`
}

// State says how the deck is. Fault is every report that a real deck would not understand.
func (d *Deck) State() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := State{Brightness: d.brightness, Pictures: d.pictures}
	if d.fault != nil {
		s.Fault = d.fault.Error()
	}
	return s
}

// KeyPicture is the picture on a key now.
func (d *Deck) KeyPicture(key int) *image.RGBA {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.keys[key]
}

// Picture is the whole deck, with the gaps between the keys, at the brightness that is set.
func (d *Deck) Picture() *image.RGBA {
	d.mu.Lock()
	defer d.mu.Unlock()
	m, gap := d.Model, d.Model.Key/4
	w, h := m.Cols*(m.Key+gap)+gap, m.Rows*(m.Key+gap)+gap
	left := gap
	if m.StripH > 0 {
		h += m.StripH + gap
		wide := m.StripW + 2*gap
		left += (wide - w) / 2
		w = wide
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	body := color.RGBA{0x2b, 0x2b, 0x2e, 0xff}
	draw.Draw(out, out.Bounds(), image.NewUniform(body), image.Point{}, draw.Src)
	light := image.NewUniform(color.Alpha{uint8(255 * d.brightness / 100)})
	put := func(at image.Point, picture *image.RGBA) {
		to := picture.Bounds().Add(at)
		draw.Draw(out, to, image.Black, image.Point{}, draw.Src)
		draw.DrawMask(out, to, picture, image.Point{}, light, image.Point{}, draw.Over)
	}
	for i, picture := range d.keys {
		put(image.Pt(left+i%m.Cols*(m.Key+gap), gap+i/m.Cols*(m.Key+gap)), picture)
	}
	if m.StripH > 0 {
		put(image.Pt(gap, gap+m.Rows*(m.Key+gap)), d.strip)
	}
	return out
}
