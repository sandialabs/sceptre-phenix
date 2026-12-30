// Package vncaudio captures the sound of a running VM and sends it to listeners as Opus packets. QEMU gives the sound
// over the audio extension of VNC, so a capture is a VNC client that asks for sound and for no screen.
//
// A [Manager] keeps one capture and one encoder for each VM, only while the VM has a listener and for a short grace
// period after the last one leaves. A capture that ends for any reason closes the channel of each listener, and the
// next [Manager.Listen] connects again.
package vncaudio
