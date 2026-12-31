package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/gorilla/mux"

	"phenix/util/common"
	"phenix/util/plog"
	"phenix/web/audit"
	"phenix/web/broker"
	"phenix/web/forward"
	"phenix/web/idempotency"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/scorch"
	"phenix/web/weberror"
)

type route struct {
	path    string
	handler http.Handler
	methods []string
}

const (
	resourceUsers = "users"
	verbGet       = "get"
	verbPatch     = "patch"
)

var o serverOptions //nolint:gochecknoglobals // global options

// ConfigureUsers creates each missing default user (name:password:role[:resource...])
// with its role. It skips an entry without a role and joins the errors.
func ConfigureUsers(users []string) error {
	setUserRole := func(user *rbac.User, rname string, resources ...string) {
		if role, err := rbac.RoleFromConfig(rname); err == nil {
			_ = role.SetResourceNames(resources...)

			// allow user to get their own user details
			role.AddPolicy(
				[]string{resourceUsers},
				[]string{user.Username()},
				[]string{verbGet},
			)

			_ = user.SetRole(role)
		} else {
			plog.Error(
				plog.TypeSecurity,
				"getting role for user",
				"user",
				user.Username(),
				"role",
				rname,
				"err",
				err,
			)
		}
	}

	var errs []error

	for position, u := range users {
		entry, err := ParseDefaultUser(position+1, u)
		if err != nil {
			plog.Error(plog.TypeSecurity, "skipping default user without a role", "position", position+1, "user", entry.Name)

			errs = append(errs, err)

			continue
		}

		uname := entry.Name
		pword := entry.Password
		rname := entry.Role

		// User already exists.
		// Confirm existing user has specified role and update if necessary.
		if user, err := rbac.GetUser(uname); err == nil {
			if user.RoleName() != rname {
				plog.Info(
					plog.TypeSecurity,
					"updating role for existing user",
					"user",
					user.Username(),
					"old",
					user.RoleName(),
					"new",
					rname,
				)

				setUserRole(user, rname, entry.Resources...)
			}

			continue
		}

		// do not store a user whose role does not exist
		if _, err := rbac.RoleFromConfig(rname); err != nil {
			plog.Error(plog.TypeSecurity, "skipping default user with unknown role", "user", uname, "role", rname)

			continue
		}

		plog.Info(plog.TypeSecurity, "creating default user", "user", uname, "role", rname)

		user, err := rbac.NewUser(uname, pword, "", "")
		if errors.Is(err, rbac.ErrUserExists) {
			// Created since it was looked up, by another phenix sharing the
			// store, say. It is left as it is.
			plog.Info(plog.TypeSecurity, "default user already exists", "user", uname)

			continue
		} else if err != nil {
			plog.Error(plog.TypeSecurity, "creating default user", "user", uname, "err", err)

			errs = append(errs, err)

			continue
		}

		setUserRole(user, rname, entry.Resources...)
	}

	return errors.Join(errs...)
}

// Start runs the UI server until ctx is done, then shuts it down within the
// shutdown grace period and returns nil. It returns early if a server fails.
// It opens its listeners before it changes users, experiments, jobs or
// capture spools, so that it stops first when its ports are in use.
func Start(ctx context.Context, opts ...ServerOption) error {
	o = newServerOptions(opts...)

	if o.shutdownGrace < 0 {
		return fmt.Errorf("invalid ui.shutdown-grace-period %s: it must not be negative", o.shutdownGrace)
	}

	if o.netflowMaxSize < 0 {
		return fmt.Errorf("invalid ui.netflow.max-size %d bytes: it must not be negative", o.netflowMaxSize)
	}

	if o.captureMaxSize < 0 {
		return fmt.Errorf("invalid ui.captures.max-size %d MiB: it must not be negative", o.captureMaxSize)
	}

	if o.recordingMaxSize < 0 {
		return fmt.Errorf("invalid ui.recordings.max-size %d MiB: it must not be negative", o.recordingMaxSize)
	}

	fileServerEndpoint, err := NormalizeFileServerEndpoint(o.fileServerEndpoint)
	if err != nil {
		return fmt.Errorf("invalid ui.file-server-endpoint: %w", err)
	}

	if fileServerEndpoint != "" {
		o.features[FeatureFileServer] = true
	}

	if err := o.checkFeatures(); err != nil {
		return err
	}

	var assets http.FileSystem

	if o.unbundled {
		assets = http.Dir("web/public")

		plog.Info(plog.TypeSystem, "serving unbundled assets")
	} else {
		var err error
		assets, err = GetAssets()
		if err != nil {
			return err
		}
	}

	// the uptime check of the router reads the start time
	markStarted()

	// background loops run until shutdown, not until ctx is done
	background, stopBackground := context.WithCancel(context.WithoutCancel(ctx))

	router, err := newRouter(assets, withBuilderSweep(background, builderSweepEvery))
	if err != nil {
		stopBackground()

		return err
	}

	server := &uiServer{grace: o.shutdownGrace, servers: nil, socket: "", stopBackground: stopBackground}

	if err := server.listen(ctx, fileServerEndpoint, router); err != nil {
		server.closeListeners()

		return err
	}

	o.startCaptureSupport(background)

	_ = ConfigureUsers(o.users)

	recoverExperiments()

	plog.Info(plog.TypeSystem, "starting websockets broker")

	go broker.Start(background)

	plog.Info(plog.TypeSystem, "starting background job registry")

	ConfigureJobs()

	removeStaleCaptureSpools()

	plog.Info(plog.TypeSystem, "starting scorch processors")

	scorch.Start(background, o.basePath)

	plog.Info(plog.TypeSystem, "starting log publisher")

	go SyncMinimegaLogs(background, o.minimegaLogs)

	plog.Info(plog.TypeSystem, "starting disk image watcher")

	WatchDisks(background)

	plog.Info(plog.TypeSystem, "using base path", "path", o.basePath)
	plog.Info(plog.TypeSystem, "using JWT lifetime", "lifetime", o.jwtLifetime)

	return server.run(ctx)
}

// listen opens the listeners of the file server, the main server and the Unix
// socket, as the options ask for them. It opens the main server before it
// removes an old socket file, so that it does not remove the socket of a
// phenix ui that runs on the same port.
func (s *uiServer) listen(ctx context.Context, fileServerEndpoint string, router http.Handler) error {
	lc := &net.ListenConfig{} //nolint:exhaustruct // defaults

	// a signal during startup shuts the server down once it runs
	ctx = context.WithoutCancel(ctx)

	if fileServerEndpoint != "" {
		plog.Info(plog.TypeSystem, "starting file server", "endpoint", fileServerEndpoint)

		ln, err := lc.Listen(ctx, "tcp", fileServerEndpoint)
		if err != nil {
			return fmt.Errorf("listening for the file server: %w", err)
		}

		s.servers = append(s.servers, servedHTTP{
			name:  "file server",
			srv:   newFileServer(fileServerEndpoint, o.jwtKey, o.proxyAuthHeader),
			ln:    ln,
			serve: (*http.Server).Serve,
		})
	}

	plog.Info(plog.TypeSecurity, "starting server", "tls_enabled", o.tlsEnabled())

	primary := servedHTTP{name: "HTTP server", srv: newHTTPServer(o.endpoint, router), ln: nil, serve: (*http.Server).Serve}

	if o.tlsEnabled() {
		plog.Info(plog.TypeSystem, "starting HTTPS server", "endpoint", o.endpoint)

		primary.name = "HTTPS server"
		primary.serve = func(srv *http.Server, ln net.Listener) error {
			return srv.ServeTLS(ln, o.tlsCrtPath, o.tlsKeyPath)
		}
	} else {
		plog.Info(plog.TypeSystem, "Starting HTTP server", "endpoint", o.endpoint)
	}

	// as ListenAndServe does
	addr := o.endpoint
	if addr == "" {
		addr = ":http"

		if o.tlsEnabled() {
			addr = ":https"
		}
	}

	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", addr, err)
	}

	primary.ln = ln
	s.servers = append(s.servers, primary)

	if common.UnixSocket != "" {
		_ = os.Remove(common.UnixSocket)

		plog.Info(plog.TypeSystem, "starting Unix socket server", "path", common.UnixSocket)

		ln, err := lc.Listen(ctx, "unix", common.UnixSocket)
		if err != nil {
			return fmt.Errorf("listening on the Unix socket: %w", err)
		}

		s.socket = common.UnixSocket
		s.servers = append(s.servers, servedHTTP{
			name:  "Unix socket server",
			srv:   newHTTPServer("", newSocketRouter()),
			ln:    ln,
			serve: (*http.Server).Serve,
		})

		if o.unixSocketGID != -1 {
			plog.Info(plog.TypeSystem, "setting Unix socket group permissions", "gid", o.unixSocketGID)

			if err := os.Chown(common.UnixSocket, -1, o.unixSocketGID); err != nil {
				return err
			}

			if err := os.Chmod(common.UnixSocket, 0o770); err != nil { //nolint:gosec // G302 the group may use the socket
				return err
			}
		}
	}

	return nil
}

// newRouter routes the UI's pages and assets, and the REST API behind its
// middleware, as the server options say. builderOpts configure the Builder API.
//
//nolint:funlen,maintidx // the route table
func newRouter(assets http.FileSystem, builderOpts ...builderOption) (*mux.Router, error) {
	router := mux.NewRouter().StrictSlash(true)

	if o.featured(FeatureTunnelerDownload) {
		plog.Info(plog.TypeSystem, "Serving phēnix tunneler downloads")
		router.Handle("/downloads/tunneler", weberror.ErrorHandler(forward.ListTunnelers)).Methods("GET")
		router.Handle("/downloads/tunneler/{name}", weberror.ErrorHandler(forward.GetTunneler)).Methods("GET", "HEAD")
	}

	// capture grants are the credentials of these routes (see capability.go)
	grants := grantChecker{jwtKey: o.jwtKey, proxyAuthHeader: o.proxyAuthHeader}

	// streams a capture into a command outside the browser, with or without
	// WebShark, under the /webshark/ that proxies already pass on
	router.Handle("/webshark/streams/{token}", weberror.ErrorHandler(grants.GetCaptureStreamByToken)).Methods("GET")

	if o.featured(FeatureWebShark) {
		plog.Info(plog.TypeSystem, "Serving WebShark", "dir", o.websharkDir)
		router.HandleFunc("/webshark/json", grants.GetWebSharkJSON).Methods("GET")
		router.HandleFunc("/webshark/captures/{name}", grants.GetWebSharkCaptureFile).Methods("GET", "HEAD")
		router.HandleFunc("/webshark/watch", grants.GetWebSharkWatch).Methods("GET")
		router.PathPrefix("/webshark/").Handler(WebSharkHandler(o.websharkDir, o.basePath))
	} else {
		// rather than the phēnix UI, which would load itself in its own frame
		router.PathPrefix("/webshark/").Handler(
			http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				weberror.Error(w, "WebShark is not installed on this phēnix server", http.StatusNotFound)
			}),
		)
	}

	// a method a route does not take gets the JSON Error and Allow, as under /api/v1
	router.MethodNotAllowedHandler = methodNotAllowedFor(router)

	router.HandleFunc("/features", GetFeatures).Methods("GET")
	router.HandleFunc("/version", GetVersion).Methods("GET")

	// Health endpoints sit outside /api/v1, and so outside its auth,
	// compression and request logging: probes need no credentials, and only
	// their output fields depend on the request's.
	probes := newHealthHandlers()
	router.Handle("/healthz", probes.live).Methods("GET", "HEAD")
	router.Handle("/readyz", probes.ready).Methods("GET", "HEAD")

	plog.Info(plog.TypeSystem, "setting up assets")

	router.Handle(openAPIPath, OpenAPISpecHandler(assets)).Methods("GET", "HEAD")
	router.PathPrefix("/docs/").Handler(
		StaticHandler(assets, false),
	)

	router.PathPrefix("/assets/").Handler(
		builderAssetHandler(assets, StaticHandler(assets, true)),
	)

	router.Handle("/favicon.ico", StaticHandler(assets, false))

	pages := pageHandler(assets)

	router.NotFoundHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plog.Warn(
			plog.TypeSystem,
			"Unknown route requested",
			"route",
			middleware.RedactURI(r.RequestURI),
			"method",
			r.Method,
		)

		// index.html names the current build's hashed chunks, so browsers must
		// revalidate it rather than reuse a stale copy
		w.Header().Set("Cache-Control", "no-cache")

		pages.ServeHTTP(w, r)
	})

	api := router.PathPrefix("/api/v1").Subrouter()

	// the routes that start a background job honor Idempotency-Key
	idempotent := idempotency.New(idempotency.DefaultTTL, idempotency.DefaultMaxEntries, idempotency.DefaultMaxBytes)

	// The router's NotFoundHandler serves the SPA index, so an API client would get 200 HTML.
	// A route behind a disabled feature flag would then also look enabled.
	api.NotFoundHandler = apiNotFoundHandler()
	api.MethodNotAllowedHandler = methodNotAllowedFor(api)

	// The Builder routes are registered before the generic schema routes
	// so /schemas/builder/v1 is matched by the builder schema handler rather
	// than by /schemas/{kind}/{version}.
	if err := registerBuilderRoutes(api, builderOpts...); err != nil {
		return nil, fmt.Errorf("configuring Builder API: %w", err)
	}

	// API routes take OPTIONS, which AnswerOptions answers with 204 and Allow
	api.Handle("/configs", weberror.ErrorHandler(GetConfigs)).Methods("GET", "OPTIONS")
	api.Handle("/configs", weberror.ErrorHandler(CreateConfig)).Methods("POST", "OPTIONS")
	api.Handle("/configs/{kind}/{name}", weberror.ErrorHandler(GetConfig)).Methods("GET", "OPTIONS")
	api.Handle("/configs/{kind}/{name}", weberror.ErrorHandler(UpdateConfig)).
		Methods("PUT", "OPTIONS")
	api.Handle("/configs/{kind}/{name}", weberror.ErrorHandler(DeleteConfig)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/configs/download", weberror.ErrorHandler(DownloadConfigs)).
		Methods("POST", "OPTIONS")
	api.Handle("/schemas/{version}", weberror.ErrorHandler(GetSchemaSpec)).Methods("GET", "OPTIONS")
	api.Handle("/schemas/{kind}/{version}", weberror.ErrorHandler(GetSchema)).
		Methods("GET", "OPTIONS")

	api.Handle("/experiments", weberror.ErrorHandler(GetExperiments)).Methods("GET", "OPTIONS")
	api.Handle("/experiments", weberror.ErrorHandler(CreateExperiment)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}", weberror.ErrorHandler(GetExperiment)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}", weberror.ErrorHandler(UpdateExperiment)).
		Methods("PATCH", "OPTIONS")
	api.Handle("/experiments/{name}", weberror.ErrorHandler(DeleteExperiment)).Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{name}/apps", weberror.ErrorHandler(GetExperimentApps)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/apps/input", weberror.ErrorHandler(GetExperimentAppsInput)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/schedule/input", weberror.ErrorHandler(GetExperimentSchedulerInput)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/scorch/components/{cmp}/input", weberror.ErrorHandler(GetExperimentScorchComponentInput)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/start", weberror.ErrorHandler(StartExperiment)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}/stop", weberror.ErrorHandler(StopExperiment)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}/restart", weberror.ErrorHandler(RestartExperiment)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/netflow/ws", weberror.ErrorHandler(GetNetflowWebSocket)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/topology", weberror.ErrorHandler(GetExperimentTopology)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/topology/search", weberror.ErrorHandler(SearchExperimentTopology)).
		Methods("GET", "OPTIONS")
	// canceling triggered apps is a socket route
	api.Handle("/experiments/{name}/trigger", weberror.ErrorHandler(TriggerExperimentApps)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}/schedule", weberror.ErrorHandler(GetExperimentSchedule)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/schedule", weberror.ErrorHandler(ScheduleExperiment)).Methods("POST", "OPTIONS")
	api.Handle("/schedulers", weberror.ErrorHandler(GetSchedulers)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/captures", weberror.ErrorHandler(GetExperimentCaptures)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/captures", weberror.ErrorHandler(StartExperimentCapture)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}/captures/{id}", weberror.ErrorHandler(GetExperimentCapture)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/captures/{id}", weberror.ErrorHandler(StopExperimentCapture)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{name}/captures/{id}/stream", weberror.ErrorHandler(GetExperimentCaptureStream)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/captureSubnet", weberror.ErrorHandler(StartCaptureSubnet)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/stopCaptureSubnet", weberror.ErrorHandler(StopCaptureSubnet)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/captureVlan", weberror.ErrorHandler(StartCaptureVLAN)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/stopCaptureVlan", weberror.ErrorHandler(StopCaptureVLAN)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/webshark", weberror.ErrorHandler(CreateWebSharkCapture)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/captureTokens", weberror.ErrorHandler(CreateCaptureToken)).Methods("POST", "OPTIONS")
	api.HandleFunc("/experiments/{exp}/captureTokens", ListCaptureTokens).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/captureTokens/{id}", weberror.ErrorHandler(DeleteCaptureToken)).Methods("DELETE", "OPTIONS")

	api.Handle("/experiments/{name}/files", weberror.ErrorHandler(GetExperimentFiles)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/files/download", weberror.ErrorHandler(DownloadExperimentFiles)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}/files/archive", idempotent.Wrap(weberror.ErrorHandler(ArchiveExperimentFiles))).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}/files/delete", weberror.ErrorHandler(DeleteExperimentFiles)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{name}/files/{filename}", weberror.ErrorHandler(GetExperimentFile)).
		Methods("GET", "HEAD", "OPTIONS")
	api.Handle("/experiments/{name}/files/{filename}/checksum", weberror.ErrorHandler(GetExperimentFileChecksum)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/files/{filename}", weberror.ErrorHandler(DeleteExperimentFile)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/recordings", weberror.ErrorHandler(GetExperimentRecordings)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/recordings", weberror.ErrorHandler(UploadRecordings)).Methods("POST", "OPTIONS")
	scorch.RegisterRoutes(api)
	api.Handle("/experiments/{name}/soh", weberror.ErrorHandler(GetExperimentSoH)).Methods("GET", "OPTIONS")
	api.Handle("/soh", weberror.ErrorHandler(GetSoHSummary)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms", weberror.ErrorHandler(GetVMs)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms", weberror.ErrorHandler(UpdateVMs)).Methods("PATCH", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/actions", idempotent.Wrap(weberror.ErrorHandler(RunVMActions))).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/resetSettings", weberror.ErrorHandler(ResetVMSettings)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}", weberror.ErrorHandler(GetVM)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}", weberror.ErrorHandler(UpdateVM)).Methods("PATCH", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}", weberror.ErrorHandler(DeleteVM)).Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/reset", weberror.ErrorHandler(ResetVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/restart", weberror.ErrorHandler(RestartVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/start", weberror.ErrorHandler(StartVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/stop", weberror.ErrorHandler(StopVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/shutdown", weberror.ErrorHandler(ShutdownVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/redeploy", weberror.ErrorHandler(RedeployVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/qos", weberror.ErrorHandler(GetVMQoS)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/interfaces/{iface}/qos", weberror.ErrorHandler(SetVMInterfaceQoS)).
		Methods("PUT", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/interfaces/{iface}/qos", weberror.ErrorHandler(ClearVMInterfaceQoS)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/cdrom", weberror.ErrorHandler(ChangeOpticalDisc)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/cdrom", weberror.ErrorHandler(EjectOpticalDisc)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/screenshot.png", weberror.ErrorHandler(GetScreenshot)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/screenshots", weberror.ErrorHandler(SaveScreenshot)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/vnc", weberror.ErrorHandler(GetVNC)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/vnc/ws", weberror.ErrorHandler(GetVNCWebSocket)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/recordings", weberror.ErrorHandler(GetVMRecordings)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/recordings", weberror.ErrorHandler(StartVMRecording)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/recordings", weberror.ErrorHandler(UpdateVMRecording)).
		Methods("PATCH", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/recordings", weberror.ErrorHandler(StopVMRecording)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/playback", weberror.ErrorHandler(StartVMPlayback)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/playback", weberror.ErrorHandler(UpdateVMPlayback)).
		Methods("PATCH", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/playback", weberror.ErrorHandler(StopVMPlayback)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/captures", weberror.ErrorHandler(GetVMCaptures)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/captures", weberror.ErrorHandler(StartVMCapture)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/captures", weberror.ErrorHandler(StopVMCaptures)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/captures/{iface}/stream", weberror.ErrorHandler(GetVMCaptureStream)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/snapshots", weberror.ErrorHandler(GetVMSnapshots)).
		Methods("GET", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/snapshots", weberror.ErrorHandler(SnapshotVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/snapshots/{snapshot}", weberror.ErrorHandler(RestoreVM)).
		Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/snapshots/{snapshot}", weberror.ErrorHandler(DeleteVMSnapshot)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/commit", weberror.ErrorHandler(CommitVM)).Methods("POST", "OPTIONS")
	api.Handle("/experiments/{exp}/vms/{name}/memorySnapshot", weberror.ErrorHandler(CreateVMMemorySnapshot)).
		Methods("POST", "OPTIONS")

	// listing, creating and deleting port forwards are socket routes
	api.Handle("/experiments/{exp}/vms/{name}/forwards/{host}/{port}/ws", weberror.ErrorHandler(forward.GetPortForwardWebSocket)).
		Methods("GET", "OPTIONS")

	if o.featured(FeatureVMMount) {
		api.Handle("/experiments/{exp}/vms/{name}/mount", weberror.ErrorHandler(MountVM)).Methods("POST", "OPTIONS")
		api.Handle("/experiments/{exp}/vms/{name}/unmount", weberror.ErrorHandler(UnmountVM)).
			Methods("DELETE", "OPTIONS")
		api.Handle("/experiments/{exp}/vms/{name}/files", weberror.ErrorHandler(GetMountFiles)).
			Methods("GET", "OPTIONS").
			Queries("path", "{path}")
		api.Handle("/experiments/{exp}/vms/{name}/files/download", weberror.ErrorHandler(DownloadMountFile)).
			Methods("GET", "HEAD", "OPTIONS").
			Queries("path", "{path}")
		api.Handle("/experiments/{exp}/vms/{name}/files/upload", weberror.ErrorHandler(UploadMountFile)).
			Methods("PUT", "OPTIONS").
			Queries("path", "{path}")
		api.Handle("/experiments/{exp}/vms/{name}/files/copy", weberror.ErrorHandler(CopyExperimentFileToMount)).
			Methods("POST", "OPTIONS")
	}

	api.Handle("/disks", weberror.ErrorHandler(GetDisks)).Methods("GET", "OPTIONS")
	// the disk handlers read their query parameters and answer 400 for a missing one
	api.Handle("/disks/snapshot", weberror.ErrorHandler(SnapshotDisk)).Methods("POST", "OPTIONS")
	api.Handle("/disks/rebase", weberror.ErrorHandler(RebaseDisk)).Methods("POST", "OPTIONS")
	api.Handle("/disks/resize", weberror.ErrorHandler(ResizeDisk)).Methods("POST", "OPTIONS")
	api.Handle("/disks/commit", weberror.ErrorHandler(CommitDisk)).Methods("POST", "OPTIONS")
	api.Handle("/disks/clone", weberror.ErrorHandler(CloneDisk)).Methods("POST", "OPTIONS")
	api.Handle("/disks/clone/jobs", idempotent.Wrap(weberror.ErrorHandler(CloneDiskJob))).Methods("POST", "OPTIONS")
	api.Handle("/disks", weberror.ErrorHandler(DeleteDisk)).Methods("DELETE", "OPTIONS")
	api.Handle("/disks/rename", weberror.ErrorHandler(RenameDisk)).Methods("POST", "OPTIONS")
	api.Handle("/disks", weberror.ErrorHandler(UploadDisk)).Methods("POST", "OPTIONS")
	api.Handle("/disks/download", weberror.ErrorHandler(DownloadDisk)).Methods("GET", "HEAD", "OPTIONS")
	api.Handle("/disks/checksum", weberror.ErrorHandler(GetDiskChecksum)).Methods("GET", "OPTIONS")
	api.Handle("/disks/details", weberror.ErrorHandler(GetDiskDetails)).Methods("GET", "OPTIONS")

	api.Handle("/vms", weberror.ErrorHandler(GetAllVMs)).Methods("GET", "OPTIONS")
	api.Handle("/applications", weberror.ErrorHandler(GetApplications)).Methods("GET", "OPTIONS")
	api.Handle("/topologies", weberror.ErrorHandler(GetTopologies)).Methods("GET", "OPTIONS")
	api.Handle("/topologies/{topo}/launchable-vm-names", weberror.ErrorHandler(GetTopologyLaunchableVMNames)).
		Methods("GET", "OPTIONS")
	api.Handle("/topologies/{topo}/network-segments", weberror.ErrorHandler(GetTopologyNetworkSegments)).
		Methods("GET", "OPTIONS")
	api.Handle("/topologies/{topo}/scenarios", weberror.ErrorHandler(GetScenarios)).Methods("GET", "OPTIONS")
	api.Handle("/hosts", weberror.ErrorHandler(GetClusterHosts)).Methods("GET", "OPTIONS")
	// the literal VLAN paths come before /vlans/{id}, which would match them too
	api.Handle("/vlans", weberror.ErrorHandler(GetVLANs)).Methods("GET", "OPTIONS")
	api.Handle("/vlans/free", weberror.ErrorHandler(FindFreeVLANs)).Methods("GET", "OPTIONS")
	api.Handle("/vlans/check", weberror.ErrorHandler(CheckVLANs)).Methods("POST", "OPTIONS")
	api.Handle("/vlans/blacklist", weberror.ErrorHandler(GetVLANBlacklist)).Methods("GET", "OPTIONS")
	api.Handle("/vlans/blacklist/{id}", weberror.ErrorHandler(AddVLANBlacklist)).Methods("PUT", "OPTIONS")
	api.Handle("/vlans/blacklist/{id}", weberror.ErrorHandler(RemoveVLANBlacklist)).Methods("DELETE", "OPTIONS")
	api.Handle("/vlans/allocations/{namespace}", weberror.ErrorHandler(ReleaseVLANAllocations)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/vlans/{id}", weberror.ErrorHandler(GetVLAN)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/vlans", weberror.ErrorHandler(GetExperimentVLANs)).Methods("GET", "OPTIONS")
	api.Handle("/experiments/{name}/vlans/aliases/{alias}", weberror.ErrorHandler(PinExperimentVLANAlias)).
		Methods("PUT", "OPTIONS")
	api.Handle("/experiments/{name}/vlans/aliases/{alias}", weberror.ErrorHandler(UnpinExperimentVLANAlias)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{name}/vlans/range", weberror.ErrorHandler(SetExperimentVLANRange)).
		Methods("PUT", "OPTIONS")
	api.Handle("/experiments/{name}/vlans/range", weberror.ErrorHandler(ClearExperimentVLANRange)).
		Methods("DELETE", "OPTIONS")
	api.Handle("/experiments/{name}/vlans/pin-live", weberror.ErrorHandler(PinExperimentLiveVLANs)).
		Methods("POST", "OPTIONS")
	// changing users and roles and creating tokens are socket routes
	api.Handle("/users", weberror.ErrorHandler(GetUsers)).Methods("GET", "OPTIONS")
	api.Handle("/users/{username}", weberror.ErrorHandler(GetUser)).Methods("GET", "OPTIONS")
	api.Handle("/roles", weberror.ErrorHandler(GetRoles)).Methods("GET", "OPTIONS")
	api.Handle("/roles/{name}", weberror.ErrorHandler(GetRole)).Methods("GET", "OPTIONS")
	api.Handle("/signup", weberror.ErrorHandler(Signup)).Methods("POST", "OPTIONS")
	api.Handle("/login", weberror.ErrorHandler(Login)).Methods("GET", "POST", "OPTIONS")
	api.Handle("/logout", weberror.ErrorHandler(Logout)).Methods("POST", "OPTIONS")
	api.HandleFunc("/ws", broker.ServeWS).Methods("GET")
	api.Handle("/console", weberror.ErrorHandler(CreateConsole)).Methods("POST", "OPTIONS")
	api.Handle("/console/{pid}", weberror.ErrorHandler(GetConsole)).Methods("GET", "OPTIONS")
	api.Handle("/console/{pid}", weberror.ErrorHandler(DeleteConsole)).Methods("DELETE", "OPTIONS")
	api.Handle("/console/{pid}/ws", weberror.ErrorHandler(WsConsole)).Methods("GET", "OPTIONS")
	api.Handle("/console/{pid}/size", weberror.ErrorHandler(ResizeConsole)).
		Methods("POST", "OPTIONS").
		Queries("cols", "{cols:[0-9]+}", "rows", "{rows:[0-9]+}")

	// background jobs; listing, reading and canceling them are socket routes
	api.Handle("/jobs/{id}", weberror.ErrorHandler(DeleteJob)).Methods("DELETE", "OPTIONS")
	api.Handle("/jobs/{id}/artifact", weberror.ErrorHandler(GetJobArtifact)).Methods("GET", "HEAD", "OPTIONS")

	webSettings := newSettingsRoutes(o.runtimeSettings)
	api.Handle("/settings", weberror.ErrorHandler(webSettings.GetSettings)).Methods("GET", "OPTIONS")
	api.Handle("/settings", weberror.ErrorHandler(webSettings.SetSettings)).Methods("POST", "OPTIONS")
	api.Handle("/settings/password", weberror.ErrorHandler(GetPasswordRequirements)).Methods("GET", "OPTIONS")
	api.Handle("/settings/timeout", weberror.ErrorHandler(GetTimeoutSettings)).Methods("GET", "OPTIONS")

	// bulk config deletes, RBAC permissions, minimega commands and runtime settings, as the CLI has them
	api.Handle("/configs/delete", weberror.ErrorHandler(DeleteConfigs)).Methods("POST", "OPTIONS")
	api.Handle("/permissions", weberror.ErrorHandler(GetPermissions)).Methods("GET", "OPTIONS")
	api.Handle("/minimega/commands", weberror.ErrorHandler(RunMinimegaCommand)).Methods("POST", "OPTIONS")

	settings := newRuntimeSettingsRoutes(o.runtimeSettings)
	api.Handle("/runtimeSettings", weberror.ErrorHandler(settings.GetRuntimeSettings)).Methods("GET", "OPTIONS")
	api.Handle("/runtimeSettings/{key}", weberror.ErrorHandler(settings.GetRuntimeSetting)).Methods("GET", "OPTIONS")
	api.Handle("/runtimeSettings/{key}", weberror.ErrorHandler(settings.SetRuntimeSetting)).Methods("PUT", "OPTIONS")
	api.Handle("/runtimeSettings/{key}", weberror.ErrorHandler(settings.UnsetRuntimeSetting)).
		Methods("DELETE", "OPTIONS")

	// with OPTIONS, as every API route takes it
	for _, r := range socketRoutes() {
		api.Handle(r.path, r.handler).Methods(append(r.methods, "OPTIONS")...)
	}

	// outermost, so the other middleware (full logging in particular) sees the
	// uncompressed response
	api.Use(CompressResponses)

	api.Use(middleware.AnswerOptions(func(r *http.Request) []string { return allowedMethods(api, r) }))

	api.Use(middleware.Auth(o.jwtKey, o.proxyAuthHeader, middleware.OnRefusal(audit.TokenRefused)))
	// after Auth, so a refused request takes no sequence number
	api.Use(middleware.Freshness)
	api.Use(middleware.Version)

	switch o.logMiddleware {
	case "full":
		plog.Info(plog.TypeSystem, "full HTTP logging is enabled")
		api.Use(middleware.LogFull)
	case "requests":
		plog.Info(plog.TypeSystem, "requests-only HTTP logging is enabled")
		api.Use(middleware.LogRequests)
	}

	return router, nil
}

// apiLocation returns the absolute path of the API resource at p, relative to
// /api/v1/, as a client behind the proxy reaches it: o.basePath is the prefix
// the UI is served behind, normalized to start and end with "/" (a test may
// set it unnormalized).
func apiLocation(p string) string {
	base := o.basePath
	if !strings.HasPrefix(base, "/") {
		base = "/" + base
	}

	if !strings.HasSuffix(base, "/") {
		base += "/"
	}

	return base + "api/v1/" + p
}

// newSocketRouter routes the API routes the Unix socket serves, to every
// local client as global-admin, since the socket's file permissions are its
// access control.
func newSocketRouter() *mux.Router {
	var (
		router = mux.NewRouter().StrictSlash(true)
		api    = router.PathPrefix("/api/v1").Subrouter()
	)

	addRoutesToRouter(api, socketRoutes()...)

	api.MethodNotAllowedHandler = methodNotAllowedFor(api)

	api.Use(middleware.UnixSocket)
	api.Use(middleware.NoAuth)
	api.Use(middleware.Freshness)
	api.Use(middleware.Version)

	return router
}

// socketRoutes are the API routes the Unix socket serves as well.
func socketRoutes() []route {
	routes := []route{
		{"/workflow/apply/{branch}", weberror.ErrorHandler(ApplyWorkflow), []string{"POST"}},
		{"/workflow/apply/{branch}", weberror.ErrorHandler(DeleteWorkflow), []string{"DELETE"}},
		{
			"/workflow/configs/{branch}",
			weberror.ErrorHandler(WorkflowUpsertConfig),
			[]string{"POST"},
		},
		{"/options", weberror.ErrorHandler(GetOptions), []string{"GET"}},
		{"/jobs", weberror.ErrorHandler(GetJobs), []string{"GET"}},
		{"/jobs/{id}", weberror.ErrorHandler(GetJob), []string{"GET"}},
		{"/jobs/{id}/cancel", weberror.ErrorHandler(CancelJob), []string{"POST"}},
		// for phenix experiment trigger --cancel
		{"/experiments/{name}/trigger", weberror.ErrorHandler(CancelTriggeredExperimentApps), []string{"DELETE"}},
		{"/experiments/{exp}/netflow", weberror.ErrorHandler(GetNetflow), []string{"GET"}},
		{"/experiments/{exp}/netflow", weberror.ErrorHandler(StartNetflow), []string{"POST"}},
		{"/experiments/{exp}/netflow", weberror.ErrorHandler(StopNetflow), []string{"DELETE"}},
		{"/experiments/{exp}/netflow/captures", weberror.ErrorHandler(GetNetflowCaptures), []string{"GET"}},
		{
			"/experiments/{exp}/netflow/captures/{id}",
			weberror.ErrorHandler(DownloadNetflowCapture),
			[]string{"GET", "HEAD"},
		},
		{"/logs", weberror.ErrorHandler(GetLogs), []string{"GET"}},
		{"/logs/files", weberror.ErrorHandler(GetLogFiles), []string{"GET"}},
		{"/logs/files/{name}", weberror.ErrorHandler(DownloadLogFile), []string{"GET", "HEAD"}},
		// the server holds the port forwards, and its websockets and capture
		// grants follow the changes of users and roles
		{"/experiments/{exp}/vms/{name}/forwards", weberror.ErrorHandler(forward.GetPortForwards), []string{"GET"}},
		{"/experiments/{exp}/vms/{name}/forwards", weberror.ErrorHandler(forward.CreatePortForward), []string{"POST"}},
		{"/experiments/{exp}/vms/{name}/forwards", weberror.ErrorHandler(forward.DeletePortForward), []string{"DELETE"}},
		{"/users", weberror.ErrorHandler(CreateUser), []string{"POST"}},
		{"/users/{username}", weberror.ErrorHandler(UpdateUser), []string{"PATCH"}},
		{"/users/{username}", weberror.ErrorHandler(DeleteUser), []string{"DELETE"}},
		{"/users/{username}/tokens", weberror.ErrorHandler(CreateUserToken), []string{"POST"}},
		{"/roles", weberror.ErrorHandler(CreateRole), []string{"POST"}},
		{"/roles/{name}", weberror.ErrorHandler(UpdateRole), []string{"PATCH"}},
		{"/roles/{name}", weberror.ErrorHandler(DeleteRole), []string{"DELETE"}},
	}

	// for phenix experiment scorch
	return slices.Concat(routes, scorchSocketRoutes())
}

// scorchSocketRoutes are the SCORCH routes the Unix socket serves as well.
func scorchSocketRoutes() []route {
	scorchRoutes := scorch.SocketRoutes()
	routes := make([]route, 0, len(scorchRoutes))

	for _, r := range scorchRoutes {
		routes = append(routes, route{r.Path, r.Handler, r.Methods})
	}

	return routes
}

// methodNotAllowed answers a request for an API path that does not take its
// method, with the JSON Error rather than gorilla's empty 405.
func methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	weberror.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// methodNotAllowedFor answers as methodNotAllowed does, with an Allow header
// that names the methods router has a route for at the request's path.
func methodNotAllowedFor(router *mux.Router) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if allowed := allowedMethods(router, r); len(allowed) > 0 {
			w.Header().Set("Allow", strings.Join(allowed, ", "))
		}

		methodNotAllowed(w, r)
	}
}

// allowedMethods returns the methods router has a route for at the path of r,
// in the order Allow names them.
func allowedMethods(router *mux.Router, r *http.Request) []string {
	methods := []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions,
	}
	allowed := make([]string, 0, len(methods))

	for _, method := range methods {
		probe := r.Clone(r.Context())
		probe.Method = method

		var match mux.RouteMatch

		if router.Match(probe, &match) && match.MatchErr == nil {
			allowed = append(allowed, method)
		}
	}

	return allowed
}

func addRoutesToRouter(router *mux.Router, routes ...route) {
	for _, r := range routes {
		router.Handle(r.path, r.handler).Methods(r.methods...)
	}
}

// apiNotFoundHandler answers 404 to an API request that matches no route, and never serves the SPA index.
// Router middleware, including authentication, does not run here, so it must disclose nothing the path does not.
func apiNotFoundHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plog.Warn(
			plog.TypeSystem, "Unknown API route requested", "route", middleware.RedactURI(r.RequestURI), "method", r.Method,
		)
		weberror.Error(w, "no API route matches this request", http.StatusNotFound)
	})
}
