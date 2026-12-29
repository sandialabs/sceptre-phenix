package forward

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gorilla/mux"

	"phenix/util/plog"
	"phenix/web/util"
	"phenix/web/weberror"
)

// tunnelerDir holds the phenix-tunneler builds offered for download, relative
// to the directory phenix runs in.
const tunnelerDir = "downloads/tunneler"

// installScriptPrefix starts the name of each script that installs a build
// (scripts/install-tunneler.sh and .ps1). The scripts are in tunnelerDir too.
const installScriptPrefix = "install-tunneler."

// ListTunnelers - GET /downloads/tunneler.
//
// Lists the builds installed in the downloads directory (none without one), including links to files elsewhere; an
// install script, a broken link or a link to a directory is left out.
func ListTunnelers(w http.ResponseWriter, _ *http.Request) error {
	entries, err := os.ReadDir(tunnelerDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		plog.Error(plog.TypeSystem, "listing tunneler downloads", "err", err)

		return weberror.New(http.StatusInternalServerError, "unable to list tunneler downloads")
	}

	names := []string{}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), installScriptPrefix) {
			continue
		}

		// only what GetTunneler serves
		if !strings.HasPrefix(entry.Name(), ".") && isBuild(filepath.Join(tunnelerDir, entry.Name())) {
			names = append(names, entry.Name())
		}
	}

	sort.Strings(names)

	body, _ := json.Marshal(map[string][]string{"files": names})

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)

	return nil
}

// isBuild reports whether path is, or links to, a regular file.
func isBuild(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.Mode().IsRegular()
}

// GetTunneler - GET /downloads/tunneler/{name}.
//
// Serves a build or an install script.
func GetTunneler(w http.ResponseWriter, r *http.Request) error {
	name := mux.Vars(r)["name"]

	// a name directly in the downloads directory, and not a hidden file
	if name == "" || filepath.Base(name) != name || name[0] == '.' {
		return weberror.New(http.StatusBadRequest, "invalid tunneler name")
	}

	path := filepath.Join(tunnelerDir, name)

	_, err := util.ServeDownload(w, r, util.Download{
		Path:        path,
		Name:        name,
		ContentType: "application/octet-stream",
		MaxSize:     0,
	})

	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, util.ErrNotRegular):
		return weberror.New(http.StatusNotFound, "tunneler "+name+" is not installed on this server")
	default:
		plog.Error(plog.TypeSystem, "opening tunneler for download", "name", name, "err", err)

		return weberror.New(http.StatusInternalServerError, "unable to open tunneler "+name)
	}

	return nil
}
