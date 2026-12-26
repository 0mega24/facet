package fakedeck

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"github.com/0mega24/facet/internal/hid"
)

// The events of linux/uhid.h that count here.
const (
	uhidOutput         = 6
	uhidGetReport      = 9
	uhidGetReportReply = 10
	uhidCreate2        = 11
	uhidInput2         = 12
	uhidSetReport      = 13
	uhidSetReportReply = 14

	uhidData = 4096 // room for a report in an event
)

// descriptor says which reports there are: 1 in, 2 out and 3 feature, all of bytes without a meaning.
var descriptor = []byte{
	0x06, 0x00, 0xff, 0x09, 0x01, 0xa1, 0x01, 0x15, 0x00, 0x26, 0xff, 0x00, 0x75, 0x08,
	0x85, 0x01, 0x96, 0xff, 0x01, 0x09, 0x01, 0x81, 0x02,
	0x85, 0x02, 0x96, 0xff, 0x03, 0x09, 0x01, 0x91, 0x02,
	0x85, 0x03, 0x95, 0x1f, 0x09, 0x01, 0xb1, 0x02,
	0xc0,
}

// Plug shows the deck to the kernel until it is closed. It needs root and the module uhid.
func (d *Deck) Plug() error {
	f, err := os.OpenFile("/dev/uhid", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	create := struct {
		Type                              uint32
		Name                              [128]byte
		Phys, Uniq                        [64]byte
		Size, Bus                         uint16
		Vendor, Product, Version, Country uint32
		Descriptor                        [uhidData]byte
	}{
		Type: uhidCreate2, Size: uint16(len(descriptor)), Bus: 3,
		Vendor: hid.Vendor, Product: uint32(d.Model.Products[0]),
	}
	copy(create.Name[:], "Fake Stream Deck "+d.Model.Name)
	copy(create.Uniq[:], "FAKE")
	copy(create.Descriptor[:], descriptor)
	if err := emit(f, create); err != nil {
		return errors.Join(fmt.Errorf("create the device: %w", err), f.Close())
	}
	go func() {
		for {
			select {
			case report := <-d.input:
				event := struct {
					Type uint32
					Size uint16
					Data [uhidData]byte
				}{Type: uhidInput2, Size: uint16(len(report))}
				copy(event.Data[:], report)
				if emit(f, event) != nil {
					return
				}
			case <-d.closed:
				_ = f.Close() // the kernel takes the device away
				return
			}
		}
	}()
	go d.serve(f)
	return nil
}

// serve takes what programs write to the device. Faults stay in State.
func (d *Deck) serve(f *os.File) {
	// The kernel holds 32 events and drops the rest, where a real deck makes the writer wait. So read ahead of the work.
	events := make(chan []byte, 4096)
	go func() {
		defer close(events)
		for {
			event := make([]byte, 4+uhidData+512)
			if _, err := f.Read(event); err != nil {
				return
			}
			events <- event
		}
	}()
	for event := range events {
		switch body := event[4:]; binary.NativeEndian.Uint32(event) {
		case uhidOutput:
			size := min(binary.NativeEndian.Uint16(body[uhidData:]), uhidData)
			_, _ = d.Write(body[:size])
		case uhidSetReport:
			size := min(binary.NativeEndian.Uint16(body[6:]), uhidData)
			var failed uint16
			if err := d.SendFeature(body[8 : 8+size]); err != nil {
				failed = 5
			}
			_ = emit(f, struct {
				Type, ID uint32
				Err      uint16
			}{uhidSetReportReply, binary.NativeEndian.Uint32(body), failed})
		case uhidGetReport:
			_ = emit(f, struct {
				Type, ID  uint32
				Err, Size uint16
				Data      [uhidData]byte
			}{Type: uhidGetReportReply, ID: binary.NativeEndian.Uint32(body), Err: 5})
		}
	}
}

func emit(f *os.File, event any) error {
	var out bytes.Buffer
	if err := binary.Write(&out, binary.NativeEndian, event); err != nil {
		return err
	}
	_, err := f.Write(out.Bytes())
	return err
}
