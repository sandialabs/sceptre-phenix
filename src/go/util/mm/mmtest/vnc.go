package mmtest

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/common"
)

const (
	vncHead     = "head"        // the host that answers for the head node
	vncRecord   = "record"      // the command that starts a recording, and the start of the type of its row
	vncPlayback = "playback kb" // the type of the row of a playback

	vncElapsed   = "1m0s"          // the time of a recording that runs
	vncRemaining = "30s remaining" // the time of a playback that runs
)

// vmNameFilter finds the VM name in a command that asks for one VM.
var vmNameFilter = regexp.MustCompile(`\.filter name=(\S+) `)

// VNC is a Handler for the commands of VNC recordings and playbacks. It keeps the entries that the commands start.
type VNC struct {
	Version   string            // the answer to version
	Namespace string            // the namespace of the VMs; a vnc command in another one fails
	VMs       []VNCVM           // the KVM VMs of minimega
	Files     []string          // the files that exist, relative to minimega's files directory, on the head node
	Fail      map[string]string // the error that answers a command that starts with the key

	mu   sync.Mutex // guards rows, and Files once commands arrive
	rows []VNCRow
}

// VNCVM is a KVM VM of VNC.
type VNCVM struct{ Name, Host, State string }

// VNCRow is a row of the vnc listing of Host, such as {"head", "web", "record fb", "FULL", "/phenix/images/a.fb"}.
type VNCRow struct{ Host, Name, Type, Time, File string }

// Rows are the recordings and playbacks that v lists now.
func (v *VNC) Rows() []VNCRow {
	v.mu.Lock()
	defer v.mu.Unlock()

	return slices.Clone(v.rows)
}

// SetRows replaces the recordings and playbacks that v lists.
func (v *VNC) SetRows(rows ...VNCRow) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.rows = slices.Clone(rows)
}

// Handle is the Handler of v.
func (v *VNC) Handle(cmd Command) []*minicli.Response {
	v.mu.Lock()
	defer v.mu.Unlock()

	for prefix, msg := range v.Fail {
		if strings.HasPrefix(cmd.Base, prefix) {
			return []*minicli.Response{Error(vncHead, msg)}
		}
	}

	if pattern, ok := strings.CutPrefix(cmd.Base, "file list "); ok {
		return v.list(pattern)
	}

	if (cmd.Base == "vnc" || strings.HasPrefix(cmd.Base, "vnc ")) && cmd.Namespace != v.Namespace {
		msg := fmt.Sprintf("%s in namespace %q, want %q", cmd.Base, cmd.Namespace, v.Namespace)

		return []*minicli.Response{Error(vncHead, msg)}
	}

	if change, ok := strings.CutPrefix(cmd.Base, "vnc "); ok {
		if msg := v.change(strings.Fields(change)); msg != "" {
			return []*minicli.Response{Error(vncHead, msg)}
		}

		return nil
	}

	switch cmd.Base {
	case "version":
		return []*minicli.Response{Text(vncHead, v.Version)}
	case "vm info":
		return v.info(cmd.Raw)
	case "vnc":
		return v.tables()
	}

	return nil
}

// info answers vm info for the VM that the filter of raw names, with the columns of its console.
func (v *VNC) info(raw string) []*minicli.Response {
	name := vmNameFilter.FindStringSubmatch(raw)
	if name == nil {
		return nil
	}

	for _, vm := range v.VMs {
		if vm.Name == name[1] {
			return []*minicli.Response{Tabular(
				vm.Host, []string{"vnc_port", "vga", "bidirectional-copy-paste", "state"}, []string{"5901", "std", "false", vm.State},
			)}
		}
	}

	return nil
}

// tables answers vnc with one table for each host that runs a VM or has a row.
func (v *VNC) tables() []*minicli.Response {
	var (
		hosts  []string
		tables = make(map[string]*minicli.Response)
	)

	table := func(host string) *minicli.Response {
		if tables[host] == nil {
			hosts = append(hosts, host)
			tables[host] = Tabular(host, []string{"name", "type", "time", "filename"})
		}

		return tables[host]
	}

	for _, vm := range v.VMs {
		table(vm.Host)
	}

	for _, row := range v.rows {
		t := table(row.Host)
		t.Tabular = append(t.Tabular, []string{row.Name, row.Type, row.Time, row.File})
	}

	answer := make([]*minicli.Response, 0, len(hosts))
	for _, host := range hosts {
		answer = append(answer, tables[host])
	}

	return answer
}

// change does the vnc command with args, such as "record fb web exp/files/a.fb", and returns the error of minimega, or
// "". A file that a recording starts then exists.
func (v *VNC) change(args []string) string {
	verb, args := args[0], args[1:]
	kind, rowType, running := "", vncPlayback, vncRemaining

	if args[0] == "fb" || args[0] == "kb" {
		kind, rowType, running = args[0], vncRecord+" "+args[0], vncElapsed
		args = args[1:]
	}

	name := args[0]

	vm := slices.IndexFunc(v.VMs, func(vm VNCVM) bool { return vm.Name == name })
	if vm < 0 {
		return "vm not found: " + name
	}

	row := slices.IndexFunc(v.rows, func(r VNCRow) bool { return r.Name == name && r.Type == rowType })

	switch {
	case verb == vncRecord && row >= 0:
		return fmt.Sprintf("%s recording for %s already running", kind, name)
	case verb == "play" && row >= 0:
		return fmt.Sprintf("kb playback %s already playing", name)
	case verb == vncRecord || verb == "play":
		file := strings.TrimPrefix(args[1], "file:")
		v.rows = append(v.rows, VNCRow{
			Host: v.VMs[vm].Host, Name: name, Type: rowType, Time: running, File: common.PhenixBase + "/images/" + file,
		})

		if verb == vncRecord {
			v.Files = append(slices.Clip(v.Files), file)
		}
	case row < 0 && kind == "":
		return "kb playback not found for " + name
	case row < 0:
		return fmt.Sprintf("%s recording %s not found", kind, name)
	case verb == "stop":
		v.rows = slices.Delete(v.rows, row, row+1)
	case verb == "pause":
		v.rows[row].Time = "PAUSED"
	case verb == "continue":
		v.rows[row].Time = running
	}

	return ""
}

// list answers file list for pattern: a path, or a prefix before a "*", with or without "recursive".
func (v *VNC) list(pattern string) []*minicli.Response {
	prefix := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(pattern, " recursive"), "/"), "*")
	answer := Tabular(vncHead, []string{"dir", "name", "size", "modified"})

	for _, name := range v.Files {
		if strings.HasPrefix(name, prefix) {
			answer.Tabular = append(answer.Tabular, []string{"", name, "2048", "2026-09-29T15:31:12Z"})
		}
	}

	return []*minicli.Response{answer}
}
