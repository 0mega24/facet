package hid

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

// ErrNone means that no deck is plugged in. With ErrTaken there is one, but a program that goes around the kernel, such
// as deckmaster, has it. The kernel does not always get it back when that program ends.
var (
	ErrNone  = errors.New("no Stream Deck found")
	ErrTaken = errors.New("another program has the Stream Deck: end it, then unplug the deck and plug it in again")
)

// Open opens the first deck that is plugged in.
func Open() (*Deck, error) {
	nodes, err := filepath.Glob("/sys/class/hidraw/hidraw*")
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		text, err := os.ReadFile(filepath.Join(node, "device/uevent"))
		if err != nil {
			continue // unplugged a moment ago
		}
		m, ok := identify(string(text))
		if !ok {
			continue
		}
		// Not blocking, so that Close ends a read.
		f, err := os.OpenFile("/dev/"+filepath.Base(node), os.O_RDWR|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, fmt.Errorf("open the deck (is there a udev rule for it?): %w", err)
		}
		return New(hidraw{f}, &m), nil
	}
	// Elgato sells more than decks, so the product counts too.
	products, _ := filepath.Glob("/sys/bus/usb/devices/*/idProduct")
	for _, path := range products {
		product, _ := os.ReadFile(path)
		vendor, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "idVendor"))
		if _, ok := identify(fmt.Sprintf("HID_ID=3:%s:%s", strings.TrimSpace(string(vendor)), strings.TrimSpace(string(product)))); ok {
			return nil, ErrTaken
		}
	}
	return nil, ErrNone
}

func identify(uevent string) (Model, bool) {
	for line := range strings.Lines(uevent) {
		var bus, vendor, product uint32
		if _, err := fmt.Sscanf(line, "HID_ID=%x:%x:%x", &bus, &vendor, &product); err != nil || vendor != Vendor {
			continue
		}
		for _, m := range Models() {
			if slices.Contains(m.Products, uint16(product)) {
				return m, true
			}
		}
	}
	return Model{}, false
}

type hidraw struct{ *os.File }

// SendFeature is the ioctl HIDIOCSFEATURE.
func (h hidraw) SendFeature(report []byte) error {
	conn, err := h.SyscallConn()
	if err != nil {
		return err
	}
	request := uintptr(3<<30 | len(report)<<16 | 'H'<<8 | 0x06)
	var errno syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(&report[0])))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return fmt.Errorf("send a feature report: %w", errno)
	}
	return nil
}
