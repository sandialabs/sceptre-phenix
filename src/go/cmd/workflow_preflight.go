package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"phenix/api/workflow"
	"phenix/store"
	"phenix/types/setfield"
	"phenix/util/envsubst"
	"phenix/util/plog"
)

// sourceOptions say which topology directory a workflow command reads, and
// with which variables. The fields are those of the same name in applyOptions.
type sourceOptions struct {
	Name           string
	Config         string
	ConfigExplicit bool
	TopologiesBase string
	Env            []string
	EnvFiles       []string
	Environ        []string
	Sets           []setfield.Set
}

// workflowSource is a resolved topology directory: its branch name, its
// inputs, each "" when the directory lacks it, and its variables.
type workflowSource struct {
	dir      string
	name     string
	injects  string
	configs  string
	wfConfig string
	vars     *envsubst.Set
}

// resolveWorkflowSource resolves the topology directory, the branch name and
// the workflow config, finds which inputs the directory holds, and reads the
// variable sources. It contacts nothing.
func resolveWorkflowSource(opts sourceOptions, arg string) (workflowSource, error) {
	dir, err := resolveTopologyDir(arg, opts.TopologiesBase)
	if err != nil {
		return workflowSource{}, err
	}

	name := opts.Name
	if name == "" {
		name = filepath.Base(dir)
	}

	if err := workflow.ValidateName(name); err != nil {
		return workflowSource{}, fmt.Errorf("choose a valid branch name with -b: %w", err)
	}

	// Staged under such a name, the injects would make their base look like
	// a topology directory.
	if isMarkerName(name) {
		return workflowSource{}, fmt.Errorf("the name %q is reserved; pass another with -b", name)
	}

	wfConfig, err := resolveWorkflowConfig(dir, opts.Config, opts.ConfigExplicit)
	if err != nil {
		return workflowSource{}, err
	}

	if wfConfig == "" {
		warnIgnoredWorkflowConfigs(dir)
	}

	// The walk of the configs would not follow the link, so no config would
	// be deployed.
	configs := filepath.Join(dir, configsDirName)
	if info, err := os.Lstat(configs); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return workflowSource{}, fmt.Errorf("%s is a symbolic link; a symlinked configs directory is not supported", configs)
	}

	// Only -b sets the branch name, and the server fills it in.
	vars, err := newVarSet(envsubst.Options{
		Flags:          opts.Env,
		EnvFiles:       opts.EnvFiles,
		DefaultEnvFile: filepath.Join(dir, defaultEnvFileName),
		Environ:        opts.Environ,
		Reserved:       store.BranchNameVar,
	}, "step", stepPreflight)
	if err != nil {
		return workflowSource{}, err
	}

	return workflowSource{
		dir:      dir,
		name:     name,
		injects:  existingDir(filepath.Join(dir, injectsDirName)),
		configs:  existingDir(configs),
		wfConfig: wfConfig,
		vars:     vars,
	}, nil
}

// newApplyRun resolves the topology directory of arg, as
// [resolveWorkflowSource] does. It contacts nothing.
func newApplyRun(opts applyOptions, arg string) (*applyRun, error) {
	started := opts.Now()

	src, err := resolveWorkflowSource(sourceOptions{
		Name:           opts.Name,
		Config:         opts.Config,
		ConfigExplicit: opts.ConfigExplicit,
		TopologiesBase: opts.TopologiesBase,
		Env:            opts.Env,
		EnvFiles:       opts.EnvFiles,
		Environ:        opts.Environ,
		Sets:           opts.Sets,
	}, arg)
	if err != nil {
		return nil, err
	}

	dir, name := src.dir, src.name

	run := &applyRun{
		opts:     opts,
		client:   newWorkflowClient(opts.Socket).withVariables(src.vars.Values()),
		started:  started,
		dir:      dir,
		name:     name,
		injects:  src.injects,
		configs:  src.configs,
		wfConfig: src.wfConfig,
		vars:     src.vars,
		staged:   false,
		upserted: 0,
	}

	if run.injects == "" && run.configs == "" && run.wfConfig == "" {
		return nil, fmt.Errorf(
			"nothing to apply: %s has no %s/, %s/, %s or %s",
			dir, injectsDirName, configsDirName, workflowConfigName, legacyWorkflowConfig,
		)
	}

	plog.Info(plog.TypeSystem, "applying workflow", "step", stepPreflight, "dir", dir, "name", name)

	return run, nil
}

// warnIgnoredWorkflowConfigs warns about a file named like a workflow config
// that is not read as one without -c, such as phenix.yaml. Without the
// warning, a run logged at the warn level would read as a deploy.
func warnIgnoredWorkflowConfigs(dir string) {
	for _, name := range []string{"phenix.yaml", ".phenix.yaml"} {
		if !isRegularFile(filepath.Join(dir, name)) {
			continue
		}

		plog.Warn(
			plog.TypeSystem, "ignoring a possible workflow config",
			"step", stepPreflight, "dir", dir, "file", name, "hint", "rename it to "+workflowConfigName+", or pass -c "+name,
		)
	}
}

// preflight checks the server and parses every config and the workflow
// config. It changes nothing and leaves every check of what the files say to
// the server. It also runs the staging guards, so that a dry run refuses what
// staging would refuse.
func (r *applyRun) preflight(ctx context.Context) (preflightResult, error) {
	injectsBase, err := r.checkServer(ctx)
	if err != nil {
		return preflightResult{}, err
	}

	if r.injects != "" {
		// Staged, such an entry would make the staged tree look like a
		// topology directory, which checkDestination then refuses to replace.
		if entry := injectsMarkerEntry(r.injects, r.opts.FollowInjectSymlinks); entry != "" {
			return preflightResult{}, fmt.Errorf(
				"%s holds %s, a name that marks a topology directory; rename it or move it deeper", r.injects, entry,
			)
		}

		// stage looks again, since the destination can change while the dry
		// runs are under way.
		cwd, _ := os.Getwd()

		if err := r.checkDestination(injectsBase, filepath.Join(injectsBase, r.name), cwd); err != nil {
			return preflightResult{}, err
		}
	}

	var paths []string

	if r.configs != "" {
		if paths, err = configPaths(r.configs); err != nil {
			return preflightResult{}, fmt.Errorf("checking configs: %w", err)
		}
	}

	if len(paths) == 0 && r.injects == "" && r.wfConfig == "" {
		return preflightResult{}, fmt.Errorf(
			"nothing to apply: %s has no %s/, %s or %s, and %s/ holds no .json, .yaml or .yml file that is not hidden",
			r.dir, injectsDirName, workflowConfigName, legacyWorkflowConfig, configsDirName,
		)
	}

	// The server reads the topology files that the configs include, so the
	// apply dry run can use a -e variable that no local file uses.
	configs, wfConfig, unused, err := loadWorkflowFilesDeferUnused(r.dir, paths, r.wfConfig, r.vars, r.wfConfig != "")
	if err != nil {
		return preflightResult{}, err
	}

	for _, cfg := range configs {
		plog.Info(plog.TypeSystem, "config parsed", "step", stepPreflight, "file", r.rel(cfg.Path), "kind", cfg.Kind)
	}

	if wfConfig != nil {
		plog.Info(plog.TypeSystem, "workflow config parsed", "step", stepPreflight, "file", r.rel(wfConfig.Path), "kind", wfConfig.Kind)
	}

	files := make([]*configFile, 0, len(configs)+1)
	for i := range configs {
		files = append(files, &configs[i])
	}

	if wfConfig != nil {
		files = append(files, wfConfig)
	}

	if _, err := setFileFields(files, r.name, r.opts.Sets); err != nil {
		return preflightResult{}, err
	}

	return preflightResult{injectsBase: injectsBase, configs: configs, wfConfig: wfConfig, unused: unused}, nil
}

// checkServer checks that the server answers and supports workflow dry runs,
// variables and, when the command has any, sets, and returns the injects directory to stage into.
func (r *applyRun) checkServer(ctx context.Context) (string, error) {
	if r.opts.Socket == "" {
		return "", errors.New("no phenix unix socket configured; set --unix-socket")
	}

	serverOpts, err := r.client.options(ctx)
	if err != nil {
		return "", r.requestError("reading the phenix server options", err)
	}

	if supported, _ := serverOpts[optionWorkflowDryRun].(bool); !supported {
		return "", fmt.Errorf("the phenix server at %s does not support workflow dry runs; upgrade the phenix server", r.opts.Socket)
	}

	if supported, _ := serverOpts[optionWorkflowVariables].(bool); !supported {
		return "", fmt.Errorf("the phenix server at %s does not support workflow variables: update the server", r.opts.Socket)
	}

	// An older server would ignore the sets and apply the files as written.
	if supported, _ := serverOpts[optionWorkflowSets].(bool); !supported && len(r.opts.Sets) > 0 {
		return "", fmt.Errorf("the phenix server at %s does not support --set: update the server", r.opts.Socket)
	}

	injectsBase := injectsBaseDir(r.opts.InjectsBase, r.opts.InjectsBaseExplicit, serverOpts)

	// A relative directory would be resolved against the working directory.
	serverDir, _ := serverOpts[optionInjectsBase].(string)
	if r.injects != "" && !r.opts.InjectsBaseExplicit && serverDir != "" && !filepath.IsAbs(serverDir) {
		return "", fmt.Errorf("the phenix server reports the relative injects directory %q; pass --base-dir.injects", serverDir)
	}

	plog.Info(plog.TypeSystem, "phenix server ready", "step", stepPreflight, "socket", r.opts.Socket, "injects", injectsBase)

	return injectsBase, nil
}

// resolveTopologyDir returns the absolute topology directory for arg: an
// existing path as is, else a name with no path separator under
// topologiesBase. A trailing separator, which shell completion appends to a
// directory it completes, is ignored, so NAME/ resolves like NAME.
func resolveTopologyDir(arg, topologiesBase string) (string, error) {
	if arg == "" {
		return "", errors.New("the topology directory or name must not be empty")
	}

	arg = trimTrailingSeparators(arg)

	path := arg

	info, err := os.Stat(path)
	if err != nil && topologiesBase != "" && !strings.ContainsRune(arg, filepath.Separator) {
		path = filepath.Join(topologiesBase, arg)

		info, err = os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("topology directory not found: tried %s and %s", arg, path)
		}
	}

	if err != nil {
		return "", fmt.Errorf("topology directory not found: %w", err)
	}

	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", path)
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", path, err)
	}

	return abs, nil
}

// resolveWorkflowConfig returns the path of the workflow config in dir, or ""
// when there is none. An explicit config must exist. Otherwise .phenix.yml is
// the fallback, and having both is an error.
func resolveWorkflowConfig(dir, config string, explicit bool) (string, error) {
	path := config
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}

	if explicit {
		if !isRegularFile(path) {
			return "", fmt.Errorf("workflow config %s does not exist or is not a file", path)
		}

		return path, nil
	}

	legacy := filepath.Join(dir, legacyWorkflowConfig)
	primary, fallback := isRegularFile(path), isRegularFile(legacy)

	switch {
	case primary && fallback:
		return "", fmt.Errorf("both %s and %s exist in %s; remove one or pass -c", filepath.Base(path), legacyWorkflowConfig, dir)
	case primary:
		return path, nil
	case fallback:
		return legacy, nil
	default:
		return "", nil
	}
}

// injectsBaseDir returns where injects are staged: local when
// --base-dir.injects was given on the command line (explicit), else the
// server's setting, else local.
func injectsBaseDir(local string, explicit bool, serverOpts map[string]any) string {
	if explicit {
		return local
	}

	if dir, _ := serverOpts[optionInjectsBase].(string); dir != "" {
		return dir
	}

	return local
}

// trimTrailingSeparators removes the trailing path separators from path. The
// root directory, which is nothing but separators, is returned unchanged.
func trimTrailingSeparators(path string) string {
	trimmed := strings.TrimRight(path, string(filepath.Separator))
	if trimmed == "" {
		return path
	}

	return trimmed
}

// existingDir returns path when it is a directory, else "".
func existingDir(path string) string {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return path
	}

	return ""
}

// isRegularFile reports whether path is a regular file, following symlinks.
func isRegularFile(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.Mode().IsRegular()
}
