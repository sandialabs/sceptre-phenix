package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"gopkg.in/yaml.v3"

	"phenix/api/config"
	"phenix/api/experiment"
	"phenix/api/workflow"
	"phenix/store"
	"phenix/types/setfield"
	"phenix/util/envsubst"
	"phenix/web/audit"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// parseDryRun reports whether the dryRun query parameter asks for a dry run.
// A bare dryRun is refused rather than taken as a real request.
func parseDryRun(q url.Values) (bool, error) {
	return parseBoolQuery(q, "dryRun")
}

// readConfigRequest reads a configs request in the multipart format for
// branch. It returns the Content-Type of the config part, the config text
// with the request variables filled in and ${BRANCH_NAME} as written, and the
// sets of the request.
func readConfigRequest(r *http.Request, branch string) (string, []byte, *workflowVars, []string, error) {
	req, err := readMultipartConfig(r)
	if err != nil {
		return "", nil, nil, nil, err
	}

	vars := newWorkflowVars(branch, req.vars)

	src, err := vars.fill(req.text, requestConfigFile, nil)
	if err != nil {
		return "", nil, nil, nil, fillError(err, requestConfigFile)
	}

	return req.contentType, src, vars, req.sets, nil
}

// setFields sets in cfg the fields that sets, the sets part of the request,
// name. Each is [Kind/name:]spec.path=value, as [setfield.Parse]
// reads it. The routes call it after the variables are filled in and before
// the checks.
func setFields(sets []string, cfg *store.Config) error {
	parsed, err := setfield.Parse(sets)
	if err == nil {
		_, err = setfield.Apply([]*store.Config{cfg}, parsed)
	}

	if err != nil {
		return weberror.NewWebError(err, "unable to set a field of %s", cfg.FullName())
	}

	return nil
}

// setWorkflowFields is [setFields] for the workflow config doc.
func setWorkflowFields(sets []string, doc map[string]any) error {
	return setFields(sets, setfield.ConfigOf(doc))
}

// configName returns the "<kind>/<name>" of a JSON or YAML config body without
// reading the server's environment: ${BRANCH_NAME} becomes branch and each
// other placeholder a distinct number, so a parse error quotes only the body.
func configName(body []byte, typ, branch string) (string, error) {
	var n int

	src := envsubst.Replace(body, func(tok envsubst.Token) ([]byte, bool) {
		switch {
		case tok.Name != store.BranchNameVar:
			n++

			return []byte(strconv.Itoa(n)), true
		case tok.Escaped:
			return tok.Literal(), true
		default:
			return []byte(branch), true
		}
	})

	var head struct {
		Kind     string `json:"kind"     yaml:"kind"`
		Metadata struct {
			Name string `json:"name" yaml:"name"`
		} `json:"metadata" yaml:"metadata"`
	}

	var err error
	if typ == mimeJSON {
		err = json.Unmarshal(src, &head)
	} else {
		err = yaml.Unmarshal(src, &head)
	}

	if err != nil {
		return "", fmt.Errorf("%w: %w", store.ErrInvalidFormat, err)
	}

	return fmt.Sprintf("%s/%s", head.Kind, head.Metadata.Name), nil
}

// authorizeConfigWrite reports whether the config name exists, once role may
// update it if it does or create it if it does not. extra holds the audit
// fields of a refusal.
func authorizeConfigWrite(r *http.Request, role rbac.Role, name string, extra []any) (bool, error) {
	// NewConfig rejects a kind the store does not hold, such as Workflow, and
	// a name containing a slash; its nil result would make store.Get panic.
	tester, err := store.NewConfig(name)
	if err != nil {
		return false, weberror.NewWebError(err, "invalid config %s", name)
	}

	exists := true

	if err := store.Get(tester); err != nil {
		if !errors.Is(err, store.ErrNotExist) {
			err := weberror.NewWebError(err, "checking store for config")

			return false, err.SetStatus(http.StatusInternalServerError)
		}

		exists = false
	}

	verb, action, audited := actionUpdate, "updating", audit.ConfigUpdate
	if !exists {
		verb, action, audited = actionCreate, "creating", audit.ConfigCreate
	}

	if !role.Allowed("configs", verb, name) {
		user := middleware.UserFromContext(r.Context())
		audit.Denied(r, audited, action+" config not allowed",
			audit.Fields{Config: name, Extra: extra})

		err := weberror.NewWebError(
			nil,
			"%s config %s not allowed for %s",
			action,
			name,
			user,
		)

		return false, err.SetStatus(http.StatusForbidden)
	}

	return exists, nil
}

// checkConfig runs the checks a dry run and a real upsert share: the schema,
// then, for a Topology, the node checks an experiment would fail on.
func checkConfig(cfg *store.Config) error {
	if err := config.Validate(cfg); err != nil {
		return err
	}

	return workflow.CheckConfig(*cfg)
}

// updateOrValidate checks cfg and, unless dryRun is true, replaces the stored
// config name with it through [config.Update].
func updateOrValidate(name string, cfg *store.Config, dryRun bool) error {
	if err := checkConfig(cfg); err != nil {
		return err
	}

	if dryRun {
		return nil
	}

	cfg.FilesRoot = experiment.BaseDirRoot()

	return config.Update(name, cfg)
}

// createOrValidate checks cfg and, unless dryRun is true, stores it through
// [config.Create] and returns the stored config.
func createOrValidate(cfg *store.Config, dryRun bool) (*store.Config, error) {
	if err := checkConfig(cfg); err != nil {
		return cfg, err
	}

	if dryRun {
		return cfg, nil
	}

	cfg.FilesRoot = experiment.BaseDirRoot()

	return config.Create(config.CreateFromConfig(cfg), config.CreateWithValidation())
}

// writeConfigDryRun writes the 200 response to a config dry run: what the
// upsert would do, cfg's expanded kind and name, its pending ref, and the used
// variables and the variable warnings of vars.
func writeConfigDryRun(w http.ResponseWriter, exists bool, cfg *store.Config, vars *workflowVars) {
	action := workflow.ActionCreate
	if exists {
		action = workflow.ActionUpdate
	}

	// No HTML escaping, so the "&" in a pending ref can be copied from the raw
	// body. A ConfigResult holds only strings, a bool and lists of strings, so
	// encoding it cannot fail; TrimSpace drops the newline Encode appends.
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(workflow.ConfigResult{
		Action:    action,
		Kind:      cfg.Kind,
		Name:      cfg.Metadata.Name,
		DryRun:    true,
		Pending:   workflow.PendingRef(*cfg),
		Variables: vars.usedNames(),
		Warnings:  vars.warningTexts(),
	})

	w.Header().Set("Content-Type", mimeJSON)
	_, _ = w.Write(bytes.TrimSpace(buf.Bytes()))
}
