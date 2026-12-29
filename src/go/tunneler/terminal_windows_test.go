package main

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// typeInTerminal puts text in the input of the console of this process, as if a
// user types it, and gives that input. A process with no console gets one.
func typeInTerminal(t *testing.T, text string) *os.File {
	t.Helper()

	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	_, _, _ = kernel32.NewProc("AllocConsole").Call()

	console, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("opening the console input: %v", err)
	}

	t.Cleanup(func() {
		// else the shell that started the test gets the input that nothing read
		_ = windows.FlushConsoleInputBuffer(windows.Handle(console.Fd()))
		_ = console.Close()
	})

	// INPUT_RECORD with a KEY_EVENT_RECORD
	type keyEvent struct {
		eventType  uint16
		_          uint16
		keyDown    int32
		repeat     uint16
		virtualKey uint16
		scanCode   uint16
		char       uint16
		control    uint32
	}

	var events []keyEvent
	for _, char := range text {
		events = append(events, keyEvent{eventType: 1, keyDown: 1, repeat: 1, char: uint16(char)})
	}

	var written uint32

	ok, _, err := kernel32.NewProc("WriteConsoleInputW").Call(console.Fd(),
		uintptr(unsafe.Pointer(&events[0])), uintptr(len(events)), uintptr(unsafe.Pointer(&written)))
	if ok == 0 || int(written) != len(events) {
		t.Fatalf("WriteConsoleInputW() wrote %d of %d events: %v", written, len(events), err)
	}

	return console
}
