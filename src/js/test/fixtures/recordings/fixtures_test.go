// Makes the recordings in this folder with the recorder of minimega. See
// README.md.
package vnc

import (
	"encoding/binary"
	"io"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// rgb is a color as 0xRRGGBB, which is also a pixel in clientFormat.
type rgb = uint32

const (
	blue  rgb = 0x205080
	red   rgb = 0xc02020
	green rgb = 0x20c040
	gray  rgb = 0x404040
	white rgb = 0xf0f0f0
)

// screen is a small RFB 3.3 server that answers as QEMU does: a request for
// the full screen at once, and an incremental one when something changed.
type screen struct {
	mu      sync.Mutex
	conn    net.Conn
	w, h    int
	px      []rgb
	dirty   [][4]int
	waiting bool   // an incremental request has no answer yet
	half    bool   // send only the first half of the next update
	split   bool   // send the next update in two parts, cut in its header
	before  []byte // messages to send before the next update
}

func newScreen(w, h int, c rgb) *screen {
	s := &screen{}
	s.size(w, h, c)
	return s
}

func (s *screen) size(w, h int, c rgb) {
	s.w, s.h, s.px, s.dirty = w, h, make([]rgb, w*h), nil
	s.fill(0, 0, w, h, c)
}

func (s *screen) fill(x, y, w, h int, c rgb) {
	for i := y; i < y+h; i++ {
		for j := x; j < x+w; j++ {
			s.px[i*s.w+j] = c
		}
	}
}

func (s *screen) raw(b []byte, r [4]int) []byte {
	b = header(b, r[0], r[1], r[2], r[3], RawEncoding)
	for y := r[1]; y < r[1]+r[3]; y++ {
		for x := r[0]; x < r[0]+r[2]; x++ {
			b = binary.LittleEndian.AppendUint32(b, s.px[y*s.w+x])
		}
	}
	return b
}

func header(b []byte, x, y, w, h int, enc int32) []byte {
	for _, v := range []int{x, y, w, h} {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return binary.BigEndian.AppendUint32(b, uint32(enc))
}

func update(rects int) []byte { return []byte{TypeFramebufferUpdate, 0, 0, byte(rects)} }

// draw fills each rectangle and sends them in one update.
func (s *screen) draw(c []rgb, rects ...[4]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range rects {
		s.fill(r[0], r[1], r[2], r[3], c[i])
	}
	s.dirty = append(s.dirty, rects...)
	s.flush()
}

func (s *screen) noise(x, y, w, h int, rnd *rand.Rand) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := y; i < y+h; i++ {
		for j := x; j < x+w; j++ {
			s.px[i*s.w+j] = rnd.Uint32() & 0xffffff
		}
	}
	s.dirty = append(s.dirty, [4]int{x, y, w, h})
	s.flush()
}

// resize sends the new size at once, as QEMU does.
func (s *screen) resize(w, h int, c rgb) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.size(w, h, c)
	s.send(header(update(1), 0, 0, w, h, DesktopSizePseudoEncoding))
}

func (s *screen) set(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *screen) flush() {
	if !s.waiting || len(s.dirty) == 0 {
		return
	}
	b := update(len(s.dirty))
	for _, r := range s.dirty {
		b = s.raw(b, r)
	}
	s.dirty, s.waiting = nil, false
	s.send(b)
}

func (s *screen) send(b []byte) {
	if len(s.before) > 0 {
		s.conn.Write(s.before)
		s.before = nil
	}
	switch {
	case s.half:
		b = b[:len(b)/2]
	case s.split:
		s.split = false
		s.conn.Write(b[:7])
		time.Sleep(30 * time.Millisecond)
		b = b[7:]
	}
	s.conn.Write(b)
}

func (s *screen) request(incremental bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.half && s.waiting {
		return
	}
	if incremental || s.half {
		s.waiting = true
	}
	if incremental {
		s.flush()
		return
	}
	s.dirty = nil
	s.send(s.raw(update(1), [4]int{0, 0, s.w, s.h}))
}

func (s *screen) serve(c net.Conn) error {
	defer c.Close()
	io.WriteString(c, "RFB 003.003\n")
	if _, err := io.ReadFull(c, make([]byte, 12)); err != nil {
		return err
	}
	c.Write([]byte{0, 0, 0, 1})
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		return err
	}
	binary.Write(c, binary.BigEndian, struct {
		W, H uint16
		PF   PixelFormat
		N    uint32
	}{uint16(s.w), uint16(s.h), clientFormat, 0})

	first := true
	for {
		m, err := ReadClientMessage(c)
		if err != nil {
			return err
		}
		if req, ok := m.(*FramebufferUpdateRequest); ok {
			if first {
				s.set(func() { s.conn = c })
				first = false
			}
			s.request(req.Incremental != 0)
		}
	}
}

func (s *screen) listen(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return ln.Addr().String()
}

// The recorder of minimega 3.4.0 has no size limit and no pause.
type (
	recorderNew interface {
		RecordFB(id, addr, path string, max int64) error
		PauseFB(id string) error
		PauseKB(id string) error
		ContinueFB(id string) error
		ContinueKB(id string) error
	}
	recorderOld interface {
		RecordFB(id, addr, path string) error
	}
)

func check(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func ms(n int) { time.Sleep(time.Duration(n) * time.Millisecond) }

func TestFixtures(t *testing.T) {
	dir := os.Getenv("FIXTURES")
	s := newScreen(64, 48, blue)
	addr := s.listen(t)

	rec := NewRecorder()
	next, isNew := any(rec).(recorderNew)
	name := "3.4.0"
	if isNew {
		name = "3.6.0"
	}
	fb, kb := filepath.Join(dir, name+".fb"), filepath.Join(dir, name+".kb")
	if isNew {
		check(t, next.RecordFB("vm", addr, fb, 0))
	} else {
		check(t, any(rec).(recorderOld).RecordFB("vm", addr, fb))
	}
	check(t, rec.RecordKB("vm", addr, kb))

	key := func(down uint8, sym string) {
		k, err := xStringToKeysym(sym)
		check(t, err)
		rec.Route("vm", &QEMUExtendedKeyEvent{DownFlag: uint16(down), Keysym: k})
		ms(5)
	}
	tap := func(syms ...string) {
		for _, sym := range syms {
			key(1, sym)
			key(0, sym)
		}
	}
	// presses in order and releases in reverse
	chord := func(syms ...string) {
		for _, sym := range syms {
			key(1, sym)
		}
		for i := len(syms) - 1; i >= 0; i-- {
			key(0, syms[i])
		}
	}

	ms(400)
	s.draw([]rgb{red, green}, [4]int{8, 8, 16, 8}, [4]int{40, 30, 10, 6})
	tap("a", "d", "m", "i", "n", "Return")
	rec.Route("vm", &PointerEvent{ButtonMask: 1, XPosition: 12, YPosition: 10})
	rec.Route("vm", &PointerEvent{XPosition: 12, YPosition: 10})
	chord("Shift_L", "P")
	tap("w", "1", "BackSpace", "BackSpace")
	chord("Shift_L", "exclam")
	tap("Return")

	// nothing changes for more than 2 s. A Bell and a ServerCutText come
	// before the next update.
	s.set(func() {
		s.before = append([]byte{TypeBell, TypeServerCutText, 0, 0, 0, 0, 0, 0, 5}, "hello"...)
	})
	ms(2600)

	s.set(func() { s.split = true })
	s.resize(80, 60, gray)
	ms(300)
	chord("Control_L", "Alt_L", "Delete")
	chord("Super_L", "r")
	tap("Super_L")

	if isNew {
		key(1, "Shift_L")
		check(t, next.PauseFB("vm"), next.PauseKB("vm"))
		ms(500)
		s.resize(72, 40, white)
		tap("x") // not in the file
		ms(500)
		check(t, next.ContinueFB("vm"), next.ContinueKB("vm"))
		key(0, "Shift_L")
	} else {
		s.resize(72, 40, white)
	}
	ms(300)
	s.draw([]rgb{red}, [4]int{0, 0, 4, 4})
	tap("l", "s", "Return")
	ms(400)

	if !isNew {
		s.set(func() { s.half, s.waiting = true, false })
		ms(250)
	}
	check(t, rec.StopKB("vm"), rec.StopFB("vm"))
}

// A recording that reaches its size limit.
func TestFixtureFull(t *testing.T) {
	s := newScreen(64, 48, blue)
	addr := s.listen(t)
	rec := NewRecorder()
	next, ok := any(rec).(recorderNew)
	if !ok {
		t.Skip("no size limit")
	}
	check(t, next.RecordFB("vm", addr, filepath.Join(os.Getenv("FIXTURES"), "3.6.0-full.fb"), 1000))

	rnd := rand.New(rand.NewSource(1))
	for i := 0; rec.Info()[0][2] != "FULL"; i++ {
		ms(200)
		s.noise(8*(i%8), 8*(i/8), 8, 8, rnd)
	}
	check(t, rec.StopFB("vm"))
}
