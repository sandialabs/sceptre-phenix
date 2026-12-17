package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/hpcloud/tail"

	"phenix/util/plog"
	"phenix/web/broker"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

const (
	DefaultLogDuration = 30 * time.Second
)

// parseLogRange reads the start and end of GET /logs, both RFC 3339 times.
// start is necessary; an empty end is DefaultLogDuration after now. It returns
// a 400 for a time that does not parse.
func parseLogRange(start, end string, now time.Time) (time.Time, time.Time, error) {
	startTime, err := time.Parse(time.RFC3339, start)
	if err != nil {
		plog.Warn(plog.TypeSystem, "Invalid start time provided", "start", start, "error", err)

		return time.Time{}, time.Time{}, weberror.New(
			http.StatusBadRequest, "Missing or invalid start time. Expected RFC3339 format: "+err.Error(),
		)
	}

	endTime := now.Add(DefaultLogDuration)
	if end != "" {
		endTime, err = time.Parse(time.RFC3339, end)
		if err != nil {
			plog.Warn(plog.TypeSystem, "Invalid end time provided", "end", end, "error", err)

			return time.Time{}, time.Time{}, weberror.New(
				http.StatusBadRequest, "Invalid end time. Expected RFC3339 format: "+err.Error(),
			)
		}
	}

	return startTime, endTime, nil
}

// GetLogs handles GET requests for /logs?start=<start>&end=<end>.
func GetLogs(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "GetLogs")

	var (
		ctx     = r.Context()
		role, _ = ctx.Value(middleware.ContextKeyRole).(rbac.Role)
		start   = r.URL.Query().Get("start")
		end     = r.URL.Query().Get("end")
	)

	if !role.Allowed("logs", "get") {
		user, _ := ctx.Value(middleware.ContextKeyUser).(string)
		plog.Warn(
			plog.TypeSecurity,
			"getting logs not allowed",
			"user",
			user,
		)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	startTime, endTime, err := parseLogRange(start, end, time.Now())
	if err != nil {
		return err
	}

	logs, err := plog.GetLogs(startTime, endTime)
	if err != nil {
		plog.Error(plog.TypeSystem, "Error getting logs in handler", "error", err)

		return weberror.New(http.StatusInternalServerError, "error with fetching logs")
	}

	w.Header().Set("Content-Type", "application/json")

	if logs == nil {
		// marshal an empty list, not null, when no logs match
		logs = []plog.LogEntry{}
	}

	body, err := json.Marshal(logs)
	if err != nil {
		plog.Error(plog.TypeSystem, "error marshaling loglist", "error", err)

		return weberror.New(http.StatusInternalServerError, "error with converting logs to protobuf")
	}

	_, _ = w.Write(body)

	return nil
}

var (
	mmLogRegex = regexp.MustCompile(
		`\A(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})\s* (DEBUG|INFO|WARN|ERROR|FATAL)\s+(\S+?): (.*)\z`,
	)
	mmMeshRegex = regexp.MustCompile(`\A\[node: (\S+)\] (.*)\z`)
	mmVMRegex   = regexp.MustCompile(`\bvm[ =:]+([^\s,;]+)`)
	mmNSRegex   = regexp.MustCompile(`\bnamespace[ =:]+([^\s,;]+)`)
)

// mmLogEntry is one parsed line of the minimega log file. Level is the raw
// level text. A continuation is a line that is neither text nor JSON log
// output: Msg is the whole line.
type mmLogEntry struct {
	Continuation                      bool
	Time, Level, Component, Node, Msg string
	VM, NS                            string
}

// parseMMLogLine parses one minimega log line, text or JSON.
func parseMMLogLine(line string) mmLogEntry { return parseMMLogDepth(line, 0) }

// mmMaxMeshDepth caps how many nested "[node: X]" wrappers are unwrapped.
const mmMaxMeshDepth = 4

func parseMMLogDepth(line string, depth int) mmLogEntry {
	if strings.HasPrefix(line, "{") {
		var m map[string]any

		if json.Unmarshal([]byte(line), &m) == nil {
			_, hasMsg := m["msg"].(string)
			_, hasLevel := m["level"].(string)

			if hasMsg && hasLevel {
				return parseMMLogJSON(m)
			}
		}
	}

	parts := mmLogRegex.FindStringSubmatch(line)
	if parts == nil {
		return mmLogEntry{Continuation: true, Msg: line}
	}

	e := mmLogEntry{Time: parts[1], Level: parts[2], Component: mmComponent(parts[3]), Msg: parts[4]}

	// a node forwards its log lines over the mesh as "[node: X] <full line>"
	if m := mmMeshRegex.FindStringSubmatch(e.Msg); m != nil && depth < mmMaxMeshDepth {
		inner := parseMMLogDepth(m[2], depth+1)
		if inner.Continuation {
			inner = e
			inner.Msg = m[2]
		}

		if inner.Node == "" {
			inner.Node = m[1]
		}

		e = inner
	}

	if !e.Continuation {
		if m := mmVMRegex.FindStringSubmatch(e.Msg); m != nil && e.VM == "" {
			e.VM = m[1]
		}

		if m := mmNSRegex.FindStringSubmatch(e.Msg); m != nil && e.NS == "" {
			e.NS = m[1]
		}
	}

	return e
}

func parseMMLogJSON(m map[string]any) mmLogEntry {
	take := func(keys ...string) string {
		var v string

		for _, k := range keys {
			if s, ok := m[k].(string); ok {
				v = s
			}
		}

		return v
	}

	// an explicit component key wins over the src file name
	component := take("component")
	if component == "" {
		component = mmComponent(take("src"))
	}

	return mmLogEntry{
		Time: take("time"), Level: take("level"), Msg: take("msg"), Component: component,
		VM: take("vm"), NS: take("namespace", "ns"), Node: take("node"),
	}
}

// mmComponent is the base name of a source path, without ".go" or ":line".
func mmComponent(src string) string {
	if src == "" {
		return ""
	}

	c := path.Base(src)
	c, _, _ = strings.Cut(c, ":")

	return strings.TrimSuffix(c, ".go")
}

func mmLogLevelConversion(l string) slog.Level {
	switch l {
	case "DEBUG":
		return slog.LevelDebug
	case "INFO":
		return slog.LevelInfo
	case "WARN":
		return slog.LevelWarn
	case "FATAL", "ERROR":
		return slog.LevelError
	default:
		return slog.LevelWarn
	}
}

// SyncMinimegaLogs tails mm log file and writes back as plog entries.
func SyncMinimegaLogs(ctx context.Context, minimega string) {
	if minimega == "" {
		return
	}

	logs := make(chan string)

	tailConfig := tail.Config{ //nolint:exhaustruct // partial initialization
		Follow:   true,
		ReOpen:   true,
		Poll:     true,
		Location: &tail.SeekInfo{Offset: 0, Whence: io.SeekEnd},
	}

	mmLogs, err := tail.TailFile(minimega, tailConfig)
	if err != nil {
		panic("setting up tail for minimega logs: " + err.Error())
	}

	go func() {
		// drains the tail until it stops, so stopping it never blocks
		for l := range mmLogs.Lines {
			select {
			case logs <- l.Text:
			case <-ctx.Done():
			}
		}
	}()

	// used to detect multi-line minimega logs
	var body *mmLogEntry

	for {
		select {
		case <-ctx.Done():
			mmLogs.Kill(nil)

			return
		case log := <-logs:
			if log == "" {
				continue
			}

			e := parseMMLogLine(log)

			switch {
			case !e.Continuation:
				body = &e
			case body != nil:
				body.Msg = log
			default:
				continue
			}

			attrs := []any{}

			// the raw level is kept when the slog level loses it
			mmLevel := body.Level
			switch mmLevel {
			case "DEBUG", "INFO", "WARN", "ERROR":
				mmLevel = ""
			}

			for _, kv := range [][2]string{
				{"mm_level", mmLevel}, {"mm_time", body.Time}, {"mm_component", body.Component}, {"mm_node", body.Node},
				{"mm_vm", body.VM}, {"mm_ns", body.NS},
			} {
				if kv[1] != "" {
					attrs = append(attrs, kv[0], kv[1])
				}
			}

			plog.Log(mmLogLevelConversion(body.Level), plog.TypeMinimega, body.Msg, attrs...)
		}
	}
}

// PublishPhenixLog sends a log record to the clients showing logs. Time is in
// microseconds, as in the REST rows and the log file.
func PublishPhenixLog(ts time.Time, level, logtype, log string, attrs map[string]string) {
	body := &plog.LogEntry{
		Time:      ts.UnixMicro(),
		Timestamp: ts.Format(plog.TimestampFormat),
		Level:     level,
		Type:      logtype,
		Message:   log,
		Attrs:     attrs,
	}

	marshalled, _ := json.Marshal(body)

	broker.BroadcastLog(marshalled)
}
