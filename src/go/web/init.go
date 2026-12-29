package web

import (
	"errors"
	"fmt"

	"phenix/web/rbac"
)

func Init() error {
	// To avoid users having to manually edit their "global-admin" role config to
	// handle resource names with forward slashes in the name (needed for
	// protecting config resources), we ensure it's been updated here at runtime.
	admin, err := rbac.RoleFromConfig("global-admin")
	if err != nil {
		return fmt.Errorf("getting global-admin role on startup: %w", err)
	}

	if err := admin.AddResourceName("*/*"); err != nil {
		if !errors.Is(err, rbac.ErrResourceNameExists) {
			return fmt.Errorf("ensuring */* resource name for global-admin role: %w", err)
		}
	}

	if err := admin.Save(); err != nil {
		return fmt.Errorf("saving updated global-admin role: %w", err)
	}

	if err := rbac.EnsureExperimentFilesCreatePermission(); err != nil {
		return fmt.Errorf("ensuring experiment file upload permissions: %w", err)
	}

	if err := rbac.EnsureExperimentFilesDeletePermission(); err != nil {
		return fmt.Errorf("adding the permission to delete experiment files: %w", err)
	}

	if err := rbac.EnsureJobsPermission(); err != nil {
		return fmt.Errorf("adding the job permissions: %w", err)
	}

	if err := rbac.EnsureVLANsPermission(); err != nil {
		return fmt.Errorf("adding the VLAN permissions: %w", err)
	}

	if err := rbac.EnsureCaptureSubnetStopPermission(); err != nil {
		return fmt.Errorf("adding the permission to stop subnet captures: %w", err)
	}

	if err := rbac.EnsureVMScreenshotPermission(); err != nil {
		return fmt.Errorf("adding the permission to save VM screenshots: %w", err)
	}

	if err := rbac.EnsureVNCRecordingPermission(); err != nil {
		return fmt.Errorf("adding the permissions to record and replay VNC consoles: %w", err)
	}

	if err := rbac.DropNullResourceNames(); err != nil {
		return fmt.Errorf("dropping null resource names: %w", err)
	}

	if err := rbac.EnsureExperimentViewerMountScope(); err != nil {
		return fmt.Errorf("limiting the mount permissions of the Experiment Viewer role: %w", err)
	}

	if err := rbac.EnsureBuilderRolePermissions(); err != nil {
		return fmt.Errorf("ensuring the Builder role and its permission: %w", err)
	}

	return nil
}
