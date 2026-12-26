// Package hid talks to an Elgato Stream Deck through Linux hidraw, without cgo.
// The reports are those of https://docs.elgato.com/streamdeck/hid/general.
package hid

// Vendor is Elgato's USB vendor ID.
const Vendor = 0x0fd9

// Model is what the program must know of one kind of deck.
type Model struct {
	Name           string
	Products       []uint16
	Cols, Rows     int
	Key            int  // the width and height of a key's picture
	Gap            int  // what the frame hides between two keys, in the same pixels
	Turned         bool // its pictures are upside down
	Dials          int
	StripW, StripH int
}

// Keys is the number of keys.
func (m *Model) Keys() int { return m.Cols * m.Rows }

// Models are the decks that speak this protocol. The first one is the default of the simulator.
func Models() []Model {
	return []Model{
		{Name: "mk2", Products: []uint16{0x0080, 0x006d, 0x00a5, 0x00b9}, Cols: 5, Rows: 3, Key: 72, Gap: 36, Turned: true},
		{Name: "xl", Products: []uint16{0x006c, 0x008f, 0x00ba}, Cols: 8, Rows: 4, Key: 96, Gap: 36, Turned: true},
		{Name: "plus", Products: []uint16{0x0084}, Cols: 4, Rows: 2, Key: 120, Gap: 36, Dials: 4, StripW: 800, StripH: 100},
	}
}

// ModelNamed finds a model by its name.
func ModelNamed(name string) (Model, bool) {
	for _, m := range Models() {
		if m.Name == name {
			return m, true
		}
	}
	return Model{}, false
}
