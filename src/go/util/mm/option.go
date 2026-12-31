package mm

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultC2Timeout = 5 * time.Minute
	// DefaultC2AppearGrace is how long a command can take to show in
	// `cc commands` on the host that has the VM's client.
	DefaultC2AppearGrace = 30 * time.Second
	// DefaultC2ClientGrace is how long the VM's C2 client can be absent from
	// `cc clients` while a command waits for its response.
	DefaultC2ClientGrace = 90 * time.Second
)

type Option func(*options)

type options struct {
	ctx context.Context //nolint:containedctx // carried to the commands an option set runs
	// onShared sends the reads of the call on the shared connection, in order with its writes
	onShared bool

	ns     string
	vm     string
	cpu    int
	mem    int
	disk   string
	bridge string

	tags map[string]string

	injectPart int
	injects    []string
	deletions  []string
	osType     string

	connectIface int
	connectVLAN  string

	captureIface    int
	captureIfaceSet bool
	captureFile     string
	captures        []Capture
	capturesKnown   bool

	// experiment captures and the options of a capture start
	captureVLANs   []string
	captureFilter  string
	captureSnaplen int
	captureFormat  string
	captureMaxSize int64 // MiB
	captureID      string
	mirrorHosts    []string

	// VNC recordings and playbacks
	recordingKind    string
	recordingFile    string
	recordingHost    string
	recordingMaxSize int64 // MiB

	screenshotSize string

	// tunnels
	srcPort int
	dstPort int
	dstHost string
}

// readOnShared sends the reads of a call on the shared connection, for a call
// whose next command changes what it read.
func readOnShared() Option {
	return func(o *options) { o.onShared = true }
}

func NewOptions(opts ...Option) options {
	o := options{ctx: context.Background(), injectPart: 1} //nolint:exhaustruct // partial initialization

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

// Context gives up a call's commands still waiting for the shared connection once ctx is done (see
// mmcli.RunContext), returning ctx's error. A call making several changes checks ctx only until its
// first change is sent, so it is never left half done.
func Context(ctx context.Context) Option {
	return func(o *options) {
		o.ctx = ctx
	}
}

// ContextOf returns the context that opts give a call (see Context). Only tests use it, to check the context that phenix
// gives an MM.
func ContextOf(opts ...Option) context.Context {
	return NewOptions(opts...).ctx
}

func NS(n string) Option {
	return func(o *options) {
		o.ns = n
	}
}

func VMName(v string) Option {
	return func(o *options) {
		o.vm = v
	}
}

func CPU(c int) Option {
	return func(o *options) {
		o.cpu = c
	}
}

func Mem(m int) Option {
	return func(o *options) {
		o.mem = m
	}
}

func Disk(d string) Option {
	return func(o *options) {
		o.disk = d
	}
}

func Bridge(b string) Option {
	return func(o *options) {
		o.bridge = b
	}
}

func Tags(t map[string]string) Option {
	return func(o *options) {
		o.tags = t
	}
}

func InjectPartition(p int) Option {
	return func(o *options) {
		o.injectPart = p
	}
}

func Injects(i ...string) Option {
	return func(o *options) {
		o.injects = i
	}
}

func Deletions(d ...string) Option {
	return func(o *options) {
		o.deletions = d
	}
}

// OSType sets the OS type of the VM's disk, which decides how files are
// injected into it.
func OSType(t string) Option {
	return func(o *options) {
		o.osType = t
	}
}

func ConnectInterface(i int) Option {
	return func(o *options) {
		o.connectIface = i
	}
}

func ConnectVLAN(v string) Option {
	return func(o *options) {
		o.connectVLAN = v
	}
}

func CaptureInterface(i int) Option {
	return func(o *options) {
		o.captureIface = i
		o.captureIfaceSet = true
	}
}

func CaptureFile(f string) Option {
	return func(o *options) {
		o.captureFile = f
	}
}

// KnownCaptures gives the VM's captures as the caller already listed them, so
// StopVMCapture does not list them again.
func KnownCaptures(c []Capture) Option {
	return func(o *options) {
		o.captures = c
		o.capturesKnown = true
	}
}

// CaptureVLANs limits an experiment capture to the VLANs with these aliases; none captures every VLAN.
func CaptureVLANs(v []string) Option {
	return func(o *options) {
		o.captureVLANs = v
	}
}

// CaptureFilter gives an experiment capture a BPF filter.
func CaptureFilter(f string) Option {
	return func(o *options) {
		o.captureFilter = f
	}
}

// CaptureSnaplen sets how many bytes of each frame an experiment capture keeps; 0 keeps minimega's default.
func CaptureSnaplen(n int) Option {
	return func(o *options) {
		o.captureSnaplen = n
	}
}

// CaptureFormat sets the file format of a capture, pcapng or pcap, with minimega 3.4.0 or later.
func CaptureFormat(f string) Option {
	return func(o *options) {
		o.captureFormat = f
	}
}

// CaptureMaxSize sets the most MiB a capture file gets, with minimega 3.4.0 or later; 0 sets no limit.
func CaptureMaxSize(mib int64) Option {
	return func(o *options) {
		o.captureMaxSize = mib
	}
}

// CaptureID names an experiment capture by the ID minimega gave it.
func CaptureID(id string) Option {
	return func(o *options) {
		o.captureID = id
	}
}

// MirrorHosts names the hosts whose Open vSwitch mirrors GetBridgeMirrors lists.
func MirrorHosts(h []string) Option {
	return func(o *options) {
		o.mirrorHosts = h
	}
}

// RecordingKind sets the kind of a VNC recording: RecordingScreen or RecordingKeyboard.
func RecordingKind(k string) Option {
	return func(o *options) {
		o.recordingKind = k
	}
}

// RecordingFile sets the file of a VNC recording or playback, relative to minimega's files directory.
func RecordingFile(f string) Option {
	return func(o *options) {
		o.recordingFile = f
	}
}

// RecordingHost names the host of the VM, on which StartVNCRecording first makes the folder of the file. Without it,
// the folder must exist.
func RecordingHost(h string) Option {
	return func(o *options) {
		o.recordingHost = h
	}
}

// RecordingMaxSize sets the most MiB a screen recording gets, with a minimega that can limit it (see
// MinRecordingPauseVersion); 0 sets no limit.
func RecordingMaxSize(mib int64) Option {
	return func(o *options) {
		o.recordingMaxSize = mib
	}
}

func ScreenshotSize(s string) Option {
	return func(o *options) {
		o.screenshotSize = s
	}
}

func TunnelSourcePort(p int) Option {
	return func(o *options) {
		o.srcPort = p
	}
}

func TunnelDestinationPort(p int) Option {
	return func(o *options) {
		o.dstPort = p
	}
}

func TunnelDestinationHost(h string) Option {
	return func(o *options) {
		o.dstHost = h
	}
}

type C2Option func(*c2Options)

type C2ResponseType string

const (
	C2ResponseBoth   C2ResponseType = ""
	C2ResponseStdout C2ResponseType = "stdout"
	C2ResponseStderr C2ResponseType = "stderr"
)

type c2Options struct {
	ctx context.Context

	ns string
	vm string

	command   string
	commandID string

	testConn string
	sendFile string
	recvFile string

	mount *bool

	timeout     time.Duration
	appearGrace time.Duration
	clientGrace time.Duration
	wait        bool

	skipActiveClientCheck bool

	responseType C2ResponseType
	idByUUID     bool
}

func NewC2Options(opts ...C2Option) c2Options {
	o := c2Options{ //nolint:exhaustruct // partial initialization
		ctx:         context.Background(),
		timeout:     DefaultC2Timeout,
		appearGrace: DefaultC2AppearGrace,
		clientGrace: DefaultC2ClientGrace,
	}

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

func C2Context(c context.Context) C2Option {
	return func(o *c2Options) {
		o.ctx = c
	}
}

func C2NS(n string) C2Option {
	return func(o *c2Options) {
		o.ns = n
	}
}

func C2VM(v string) C2Option {
	return func(o *c2Options) {
		o.vm = v
	}
}

func C2Command(c string) C2Option {
	return func(o *c2Options) {
		o.command = c
	}
}

func C2CommandID(i string) C2Option {
	return func(o *c2Options) {
		o.commandID = i
	}
}

func C2TestConn(t string) C2Option {
	return func(o *c2Options) {
		o.testConn = t
	}
}

func C2SendFile(f string) C2Option {
	return func(o *c2Options) {
		o.sendFile = f
	}
}

func C2Mount() C2Option {
	return func(o *c2Options) {
		t := true
		o.mount = &t
	}
}

func C2Unmount() C2Option {
	return func(o *c2Options) {
		f := false
		o.mount = &f
	}
}

func C2Timeout(d time.Duration) C2Option {
	return func(o *c2Options) {
		o.timeout = d
	}
}

// C2AppearGrace sets how long a command can take to show on the host that has
// the VM's client, before the wait for its response fails. Zero disables it.
func C2AppearGrace(d time.Duration) C2Option {
	return func(o *c2Options) {
		o.appearGrace = d
	}
}

// C2ClientGrace sets how long the VM's C2 client can be absent while a command
// waits for its response, before the wait fails. Zero disables it.
func C2ClientGrace(d time.Duration) C2Option {
	return func(o *c2Options) {
		o.clientGrace = d
	}
}

func C2Wait() C2Option {
	return func(o *c2Options) {
		o.wait = true
	}
}

func C2SkipActiveClientCheck(s bool) C2Option {
	return func(o *c2Options) {
		o.skipActiveClientCheck = s
	}
}

func C2ResponseTypeStdout() C2Option {
	return func(o *c2Options) {
		o.responseType = C2ResponseStdout
	}
}

func C2ResponseTypeStderr() C2Option {
	return func(o *c2Options) {
		o.responseType = C2ResponseStderr
	}
}

func C2IDClientsByUUID() C2Option {
	return func(o *c2Options) {
		o.idByUUID = true
	}
}

type TapOption func(*tapOptions)

type tapOptions struct {
	ns     string
	name   string
	host   string
	bridge string
	vlan   string
	netns  string
	ip     string

	untap bool
}

func NewTapOptions(opts ...TapOption) tapOptions {
	var o tapOptions

	for _, opt := range opts {
		opt(&o)
	}

	if o.host == "" {
		o.host = Headnode()
	}

	if o.bridge == "" {
		o.bridge = "phenix"
	}

	if !strings.Contains(o.vlan, "//") && o.ns != "" {
		o.vlan = fmt.Sprintf("%s//%s", o.ns, o.vlan)
	}

	return o
}

func TapNS(n string) TapOption {
	return func(o *tapOptions) {
		o.ns = n
	}
}

func TapName(n string) TapOption {
	return func(o *tapOptions) {
		o.name = n
	}
}

func TapHost(h string) TapOption {
	return func(o *tapOptions) {
		o.host = h
	}
}

func TapBridge(b string) TapOption {
	return func(o *tapOptions) {
		o.bridge = b
	}
}

func TapVLANAlias(v string) TapOption {
	return func(o *tapOptions) {
		o.vlan = v
	}
}

func TapNetNS(n string) TapOption {
	return func(o *tapOptions) {
		o.netns = n
	}
}

func TapIP(i string) TapOption {
	return func(o *tapOptions) {
		o.ip = i
	}
}

func TapDelete() TapOption {
	return func(o *tapOptions) {
		o.untap = true
	}
}
