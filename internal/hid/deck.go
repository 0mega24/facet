package hid

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
)

// Sizes of the reports, with the report ID.
const (
	OutputSize  = 1024
	InputSize   = 512
	FeatureSize = 32
)

// Transport moves reports: hidraw, or the fake deck in this process.
type Transport interface {
	io.ReadWriteCloser
	SendFeature(report []byte) error
}

// Event is one thing that a hand did.
type Event struct {
	Kind  Kind
	Index int
	Down  bool // Key and DialPress
	Turn  int  // Dial: steps, positive is clockwise
}

// Kind is the kind of an Event.
type Kind int

// The kinds of events.
const (
	Key Kind = iota
	Dial
	DialPress
	Touch // Index is the quarter of the strip
)

// Deck is an open Stream Deck.
type Deck struct {
	Model  Model
	Events <-chan Event // closed when the deck is gone
	t      Transport
}

// New starts to read events from a transport.
func New(t Transport, m *Model) *Deck {
	events := make(chan Event, 64)
	d := &Deck{Model: *m, Events: events, t: t}
	go d.read(events)
	return d
}

// Close lets go of the deck.
func (d *Deck) Close() error { return d.t.Close() }

// SetBrightness sets the light of the screen, 0 to 100.
func (d *Deck) SetBrightness(percent int) error {
	return d.feature(0x08, byte(min(max(percent, 0), 100)))
}

// ShowLogo gives the deck its boot picture back.
func (d *Deck) ShowLogo() error { return d.feature(0x02) }

func (d *Deck) feature(command ...byte) error {
	report := make([]byte, FeatureSize)
	report[0] = 0x03
	copy(report[1:], command)
	return d.t.SendFeature(report)
}

// SetKey shows a picture on a key.
func (d *Deck) SetKey(index int, picture *image.RGBA) error {
	if d.Model.Turned {
		picture = turn(picture)
	}
	data, err := encode(picture)
	if err != nil {
		return err
	}
	return d.send(data, 8, func(report []byte, chunk, size int, last byte) {
		report[1], report[2], report[3] = 0x07, byte(index), last
		binary.LittleEndian.PutUint16(report[4:], uint16(size))
		binary.LittleEndian.PutUint16(report[6:], uint16(chunk))
	})
}

// SetStrip shows a picture on the touch strip, from x on.
func (d *Deck) SetStrip(x int, picture *image.RGBA) error {
	data, err := encode(picture)
	if err != nil {
		return err
	}
	b := picture.Bounds()
	return d.send(data, 16, func(report []byte, chunk, size int, last byte) {
		report[1] = 0x0c
		for i, v := range []int{x, 0, b.Dx(), b.Dy()} {
			binary.LittleEndian.PutUint16(report[2+2*i:], uint16(v))
		}
		report[10] = last
		binary.LittleEndian.PutUint16(report[11:], uint16(chunk))
		binary.LittleEndian.PutUint16(report[13:], uint16(size))
	})
}

func (d *Deck) send(data []byte, header int, head func(report []byte, chunk, size int, last byte)) error {
	report := make([]byte, OutputSize)
	for chunk := 0; ; chunk++ {
		clear(report)
		report[0] = 0x02
		size := copy(report[header:], data)
		data = data[size:]
		var last byte
		if len(data) == 0 {
			last = 1
		}
		head(report, chunk, size, last)
		if _, err := d.t.Write(report); err != nil {
			return fmt.Errorf("write to the deck: %w", err)
		}
		if last == 1 {
			return nil
		}
	}
}

func (d *Deck) read(events chan<- Event) {
	defer close(events)
	report := make([]byte, InputSize)
	down := make([]bool, d.Model.Keys())
	dialDown := make([]bool, d.Model.Dials)
	for {
		n, err := d.t.Read(report)
		if err != nil {
			return
		}
		if n < 4 || report[0] != 0x01 {
			continue
		}
		body := report[4:n]
		switch report[1] {
		case 0x00:
			changes(events, Key, body, down)
		case 0x02:
			if len(body) >= 4 && d.Model.StripW > 0 {
				x := int(binary.LittleEndian.Uint16(body[2:]))
				events <- Event{Kind: Touch, Index: min(x*4/d.Model.StripW, 3)}
			}
		case 0x03:
			if len(body) < 1+d.Model.Dials {
				continue
			}
			if body[0] == 0 {
				changes(events, DialPress, body[1:], dialDown)
				continue
			}
			for i, v := range body[1 : 1+d.Model.Dials] {
				if v != 0 {
					events <- Event{Kind: Dial, Index: i, Turn: int(int8(v))}
				}
			}
		}
	}
}

// changes sends the keys that are not as before: a report holds the state of all of them.
func changes(events chan<- Event, kind Kind, now []byte, before []bool) {
	for i := range min(len(now), len(before)) {
		if is := now[i] != 0; is != before[i] {
			before[i] = is
			events <- Event{Kind: kind, Index: i, Down: is}
		}
	}
}

func encode(picture *image.RGBA) ([]byte, error) {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, picture, &jpeg.Options{Quality: 95}); err != nil {
		return nil, fmt.Errorf("encode a picture: %w", err)
	}
	return out.Bytes(), nil
}

// turn rotates a picture by 180 degrees.
func turn(in *image.RGBA) *image.RGBA {
	b := in.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			out.SetRGBA(b.Dx()-1-x, b.Dy()-1-y, in.RGBAAt(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}
