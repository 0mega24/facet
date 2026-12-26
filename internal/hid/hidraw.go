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

// ErrNone means that no deck is plugged in.
var ErrNone = errors.New("no Stream Deck found")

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
