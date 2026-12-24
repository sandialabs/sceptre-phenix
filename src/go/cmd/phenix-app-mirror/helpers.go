package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mitchellh/mapstructure"

	"phenix/store"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/types/version"
)

const (
	dirPerms     = 0o750
	logFilePerms = 0o644
)

func isDryRun() bool {
	val, ok := os.LookupEnv("PHENIX_DRYRUN")
	if !ok {
		// default to not a dry run if env variable is not present
		return false
	}

	dryrun, err := strconv.ParseBool(val)
	if err != nil {
		// default to not a dry run if value is not a valid boolean
		return false
	}

	return dryrun
}

func decodeExperiment(body []byte) (*types.Experiment, error) {
	var mapper map[string]any

	err := json.Unmarshal(body, &mapper)
	if err != nil {
		return nil, fmt.Errorf("unable to parse JSON: %w", err)
	}

	var md store.ConfigMetadata

	//nolint:musttag // mapstructure matches the untagged field names case-insensitively
	err = mapstructure.Decode(mapper["metadata"], &md)
	if err != nil {
		return nil, fmt.Errorf("decoding experiment metadata: %w", err)
	}

	iface, err := version.GetVersionedSpecForKind("Experiment", "v1")
	if err != nil {
		return nil, fmt.Errorf("getting versioned spec for experiment: %w", err)
	}

	err = mapstructure.Decode(mapper["spec"], &iface)
	if err != nil {
		return nil, fmt.Errorf("decoding versioned spec: %w", err)
	}

	spec, ok := iface.(ifaces.ExperimentSpec)
	if !ok {
		return nil, errors.New("invalid experiment spec")
	}

	iface, err = version.GetVersionedStatusForKind("Experiment", "v1")
	if err != nil {
		return nil, fmt.Errorf("getting versioned status for experiment: %w", err)
	}

	err = mapstructure.Decode(mapper["status"], &iface)
	if err != nil {
		return nil, fmt.Errorf("decoding versioned status: %w", err)
	}

	status, ok := iface.(ifaces.ExperimentStatus)
	if !ok {
		return nil, errors.New("invalid experiment status")
	}

	return &types.Experiment{Metadata: md, Spec: spec, Status: status, Hosts: nil, VMs: nil}, nil
}

func setupLogging() {
	var (
		output = os.Stderr
		level  = slog.LevelInfo
	)

	if fname := os.Getenv("PHENIX_LOG_FILE"); fname == "stderr" {
		output = os.Stderr
	} else if fname != "" {
		f, err := os.OpenFile( //nolint:gosec // G703 phenix names the log file
			fname,
			os.O_APPEND|os.O_CREATE|os.O_WRONLY,
			logFilePerms,
		)
		if err == nil {
			output = f
		} else {
			fmt.Fprintf(os.Stderr, "cannot open PHENIX_LOG_FILE for writing file=%s\n", fname)
		}
	}

	if lname := os.Getenv("PHENIX_LOG_LEVEL"); lname != "" {
		err := level.UnmarshalText([]byte(strings.ToUpper(os.Getenv("PHENIX_LOG_LEVEL"))))
		if err != nil {
			fmt.Fprintf(
				os.Stderr,
				"unable to parse PHENIX_LOG_LEVEL. Expected one of: DEBUG, INFO, WARN, ERROR level=%s\n",
				os.Getenv("PHENIX_LOG_LEVEL"),
			)
		}
	}

	handlerOpts := &slog.HandlerOptions{
		Level:     level,
		AddSource: true,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				if t, ok := a.Value.Any().(time.Time); ok {
					a.Value = slog.StringValue(t.Format("2006-01-02 15:04:05.000"))
				}
			}

			return a
		},
	}

	var logger *slog.Logger
	if os.Getenv("PHENIX_LOG_FILE") == "stderr" || os.Getenv("PHENIX_LOG_FILE") != "" {
		logger = slog.New(slog.NewJSONHandler(output, handlerOpts))
	} else {
		logger = slog.New(slog.NewTextHandler(output, handlerOpts))
	}

	slog.SetDefault(logger)
}

func extractVersion(md map[string]any) string {
	val, ok := md["version"]
	if ok {
		version, typeOk := val.(string)
		if typeOk {
			return version
		}
	}

	return "v0"
}

func extractMirrorApp(scenario ifaces.ScenarioSpec) ifaces.ScenarioApp {
	if scenario == nil || scenario.Apps() == nil {
		return nil
	}

	for _, app := range scenario.Apps() {
		if app.Name() == "mirror" {
			return app
		}
	}

	return nil
}

func restoreAsset(templates embed.FS, path, name string) error {
	data, err := templates.ReadFile(name)
	if err != nil {
		return fmt.Errorf("reading asset %q: %w", name, err)
	}

	file, err := templates.Open(name)
	if err != nil {
		return fmt.Errorf("opening asset %q: %w", name, err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("statting asset %q: %w", name, err)
	}

	err = os.MkdirAll(filepath.Dir(path), os.FileMode(dirPerms)) //nolint:gosec // G703 the experiment's startup folder
	if err != nil {
		return fmt.Errorf("creating directory for %q: %w", path, err)
	}

	// the mode of the embedded file is read-only, so a file from an earlier start must go first; a directory stays
	if old, err := os.Lstat(path); err == nil && !old.IsDir() { //nolint:gosec // G703 the experiment's startup folder
		err = os.Remove(path) //nolint:gosec // G703 the experiment's startup folder
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing file %q: %w", path, err)
		}
	}

	err = os.WriteFile(path, data, info.Mode()) //nolint:gosec // G703 the experiment's startup folder
	if err != nil {
		return fmt.Errorf("writing file %q: %w", path, err)
	}

	err = os.Chtimes(path, info.ModTime(), info.ModTime())
	if err != nil {
		return fmt.Errorf("setting times for %q: %w", path, err)
	}

	return nil
}
