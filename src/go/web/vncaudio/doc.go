// Package vncaudio captures the sound of a running VM and sends it to listeners as Opus packets. QEMU exposes sound
// through the audio extension of VNC, so a capture is a VNC client that asks for sound and no screen.
//
// A [Manager] keeps one capture and one encoder per VM, for as long as the VM has a listener plus a short grace
// period. However a capture ends, it closes each listener's channel, and the next [Manager.Listen] reconnects.
package vncaudio
