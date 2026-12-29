package rbac

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/activeshadow/structs"

	"phenix/api/config"
	"phenix/store"
	v1 "phenix/types/version/v1"
)

const experimentFilesResource = "experiments/files"
const jobsResource = "jobs"
const experimentFilesCreateVerb = "create"
const experimentFilesDeleteVerb = "delete"
const experimentAdminRole = "Experiment Admin"
const experimentUserRole = "Experiment User"

// EnsureExperimentFilesCreatePermission lets existing Experiment Admin and
// Experiment User roles, and users with them, upload experiment files.
func EnsureExperimentFilesCreatePermission() error {
	return ensurePermission(experimentFilesResource, []string{experimentFilesCreateVerb}, experimentFilesRole)
}

// EnsureExperimentFilesDeletePermission lets existing Experiment Admin roles,
// and users with them, delete experiment files, as the default Experiment Admin
// role does. Experiment User and viewer roles are left without it.
func EnsureExperimentFilesDeletePermission() error {
	return ensurePermission(experimentFilesResource, []string{experimentFilesDeleteVerb}, experimentFilesDeleteRole)
}

// EnsureJobsPermission lets existing Experiment Admin roles, and users with
// them, see, cancel and dismiss the background jobs of their experiments that
// other users started, as the default Experiment Admin role does.
func EnsureJobsPermission() error {
	return ensurePermission(jobsResource, []string{"list", "get", "update", "delete"}, experimentFilesDeleteRole)
}

// vlansResource is the resource of the cluster's VLAN view.
const vlansResource = "vlans"

// EnsureVLANsPermission lets existing Experiment Admin, Experiment User and
// Experiment Viewer roles, and users with them, list and get the VLANs of
// their experiments, as the default roles do.
func EnsureVLANsPermission() error {
	return ensurePermission(vlansResource, []string{"list", "get"}, experimentRole)
}

// experimentRole returns true for the built-in experiment roles.
func experimentRole(name string) bool {
	return name == experimentAdminRole || name == experimentUserRole || name == experimentViewerRole
}

// captureSubnetResource is the resource of starting (create) and stopping
// (delete) the captures of a subnet.
const captureSubnetResource = "exp/captureSubnet"

// EnsureCaptureSubnetStopPermission grants the delete verb to the stored roles,
// and users' roles, that may start subnet captures, so they may stop them too.
func EnsureCaptureSubnetStopPermission() error {
	return updateRoles(addCaptureSubnetStop)
}

// addCaptureSubnetStop lets the role stop subnet captures on each name that it
// may start them on, and reports whether it changed the role.
func addCaptureSubnetStop(role *v1.RoleSpec) bool {
	return addCompanion(role, captureSubnetResource, "create", captureSubnetResource, "delete")
}

// The resources of saving a VM screenshot (create) and of creating a VM
// snapshot (create).
const (
	screenshotResource = "vms/screenshot"
	snapshotsResource  = "vms/snapshots"
)

// EnsureVMScreenshotPermission grants vms/screenshot create to the stored
// roles, and users' roles, that may create VM snapshots, on the same names, as
// the default roles have it.
func EnsureVMScreenshotPermission() error {
	return updateRoles(addScreenshotCreate)
}

// addScreenshotCreate lets the role save VM screenshots on each name that it
// may create VM snapshots on, and reports whether it changed the role.
func addScreenshotCreate(role *v1.RoleSpec) bool {
	return addCompanion(role, snapshotsResource, "create", screenshotResource, "create")
}

// The resources of recording a VM's VNC console and of replaying into it, and
// the two that a role must have to gain them: starting packet captures (create)
// and opening the console (get).
const (
	recordingsResource = "vms/recordings"
	playbackResource   = "vms/playback"
	capturesResource   = "vms/captures"
	vncResource        = "vms/vnc"
)

// EnsureVNCRecordingPermission lets the stored roles, and users' roles, that
// may start packet captures and open the console record and replay it, on the
// same names, as the default Experiment User role does.
func EnsureVNCRecordingPermission() error {
	return updateRoles(addVNCRecording)
}

// addVNCRecording lets the role record and replay the consoles of the VMs that
// it may capture packets of, and reports whether it changed the role. A
// recording holds what the console shows, and a replay types into it, so a role
// that may not open the console on the same names gains nothing.
func addVNCRecording(role *v1.RoleSpec) bool {
	var added []*v1.PolicySpec

	for _, policy := range role.Policies {
		if !grants(policy, capturesResource, "create") {
			continue
		}

		sameNames := func(resource, verb string) func(*v1.PolicySpec) bool {
			return func(p *v1.PolicySpec) bool {
				return grants(p, resource, verb) && slices.Equal(p.ResourceNames, policy.ResourceNames)
			}
		}

		if !slices.ContainsFunc(role.Policies, sameNames(vncResource, "get")) {
			continue
		}

		records := sameNames(recordingsResource, "create")
		if slices.ContainsFunc(role.Policies, records) || slices.ContainsFunc(added, records) {
			continue
		}

		added = append(added, &v1.PolicySpec{
			Resources:     []string{recordingsResource, playbackResource},
			ResourceNames: slices.Clone(policy.ResourceNames),
			Verbs:         []string{"create", "update", "delete"},
		})
	}

	role.Policies = append(role.Policies, added...)

	return len(added) > 0
}

// updateRoles applies change to each stored role and each user's role, and
// saves those that it reports as changed.
func updateRoles(change func(*v1.RoleSpec) bool) error {
	roles, err := GetRoles()
	if err != nil {
		return fmt.Errorf("getting roles: %w", err)
	}

	for _, role := range roles {
		if change(role.Spec) {
			if err := role.Save(); err != nil {
				return fmt.Errorf("saving role %s: %w", role.Spec.Name, err)
			}
		}
	}

	users, err := GetUsers()
	if err != nil {
		return fmt.Errorf("getting users: %w", err)
	}

	for _, user := range users {
		if user.Spec.Role == nil || !change(user.Spec.Role) {
			continue
		}

		user.config.Spec = structs.MapDefaultCase(user.Spec, structs.CASESNAKE)

		if err := user.Save(); err != nil {
			return fmt.Errorf("saving user %s: %w", user.Username(), err)
		}
	}

	return nil
}

// addCompanion gives the role, for each policy that grants verb on resource but
// not toVerb on toResource, a policy that grants toVerb on toResource for the
// same names. A policy covers a resource when one of its resource patterns
// matches it, as Role.Allowed matches them, so "vms/*" counts. It reports
// whether it changed the role.
func addCompanion(role *v1.RoleSpec, resource, verb, toResource, toVerb string) bool {
	var added []*v1.PolicySpec

	grantsTo := func(p *v1.PolicySpec) bool { return grants(p, toResource, toVerb) }

	for _, policy := range role.Policies {
		if !grants(policy, resource, verb) || grantsTo(policy) {
			continue
		}

		same := func(p *v1.PolicySpec) bool {
			return grantsTo(p) && slices.Equal(p.ResourceNames, policy.ResourceNames)
		}

		if slices.ContainsFunc(role.Policies, same) || slices.ContainsFunc(added, same) {
			continue
		}

		added = append(added, &v1.PolicySpec{
			Resources:     []string{toResource},
			ResourceNames: slices.Clone(policy.ResourceNames),
			Verbs:         []string{toVerb},
		})
	}

	role.Policies = append(role.Policies, added...)

	return len(added) > 0
}

// grants reports whether the policy grants verb on resource, for any name.
func grants(policy *v1.PolicySpec, resource, verb string) bool {
	return coversResource(policy, resource) && (slices.Contains(policy.Verbs, verb) || slices.Contains(policy.Verbs, "*"))
}

// coversResource reports whether one of the policy's resource patterns matches
// resource.
func coversResource(policy *v1.PolicySpec, resource string) bool {
	return slices.ContainsFunc(policy.Resources, func(pattern string) bool {
		matched, _ := filepath.Match(pattern, resource)

		return matched
	})
}

const (
	experimentViewerRole = "Experiment Viewer"
	mountResource        = "vms/mount"
)

// EnsureExperimentViewerMountScope scopes the vms/mount policy of users who
// were given the Experiment Viewer role before every unnamed policy was scoped
// on assignment, and so cannot mount their VMs, to the user's VM names.
func EnsureExperimentViewerMountScope() error {
	users, err := GetUsers()
	if err != nil {
		return fmt.Errorf("getting users: %w", err)
	}

	for _, user := range users {
		if user.Spec.Role == nil || user.Spec.Role.Name != experimentViewerRole || !scopeUnnamed(user.Spec.Role, mountResource) {
			continue
		}

		user.config.Spec = structs.MapDefaultCase(user.Spec, structs.CASESNAKE)

		if err := user.Save(); err != nil {
			return fmt.Errorf("saving user %s: %w", user.Username(), err)
		}
	}

	return nil
}

// DropNullResourceNames removes the resourceNames: null that roles and users
// saved before an empty list was left out, since the role schema rejects it.
func DropNullResourceNames() error {
	configs, err := store.List("Role", "User")
	if err != nil {
		return fmt.Errorf("getting roles and users: %w", err)
	}

	for i := range configs {
		c := &configs[i]

		policies := c.Spec["policies"]
		if strings.EqualFold(c.Kind, "User") {
			role, _ := c.Spec["rbac"].(map[string]any)
			policies = role["policies"]
		}

		if !dropNullNames(policies) {
			continue
		}

		c.IfRevision = c.Metadata.Revision

		if err := store.Update(c); err != nil {
			return fmt.Errorf("updating %s: %w", c.FullName(), err)
		}
	}

	return nil
}

// dropNullNames removes resourceNames from the stored policies that hold
// null there, and reports whether it removed any.
func dropNullNames(policies any) bool {
	list, _ := policies.([]any)

	var changed bool

	for _, p := range list {
		policy, _ := p.(map[string]any)
		if names, ok := policy["resourceNames"]; ok && names == nil {
			delete(policy, "resourceNames")

			changed = true
		}
	}

	return changed
}

// scopeUnnamed gives the role's policies on resource that name nothing the
// names of its first other policy covering resource, and reports whether it
// changed the role.
func scopeUnnamed(role *v1.RoleSpec, resource string) bool {
	covers := func(p *v1.PolicySpec) bool {
		return len(p.ResourceNames) > 0 && slices.ContainsFunc(p.Resources, func(pattern string) bool {
			matched, _ := filepath.Match(pattern, resource)

			return matched
		})
	}

	i := slices.IndexFunc(role.Policies, covers)
	if i < 0 {
		return false
	}

	var changed bool

	for _, policy := range role.Policies {
		if len(policy.ResourceNames) == 0 && slices.Equal(policy.Resources, []string{resource}) {
			policy.ResourceNames = slices.Clone(role.Policies[i].ResourceNames)
			changed = true
		}
	}

	return changed
}

// ensurePermission adds verbs on resource to the stored roles, and the roles
// of users, that want it. A user's new permission takes the resource names of
// the user's experiments policy.
func ensurePermission(resource string, verbs []string, wants func(role string) bool) error {
	roles, err := GetRoles()
	if err != nil {
		return fmt.Errorf("getting roles: %w", err)
	}

	for _, role := range roles {
		if wants(role.Spec.Name) && ensurePolicy(role.Spec, resource, verbs, nil) {
			if err := role.Save(); err != nil {
				return fmt.Errorf("saving role %s: %w", role.Spec.Name, err)
			}
		}
	}

	users, err := GetUsers()
	if err != nil {
		return fmt.Errorf("getting users: %w", err)
	}

	for _, user := range users {
		if user.Spec.Role == nil || !wants(user.Spec.Role.Name) {
			continue
		}

		if ensurePolicy(user.Spec.Role, resource, verbs, experimentResourceNames(user.Spec.Role)) {
			user.config.Spec = structs.MapDefaultCase(user.Spec, structs.CASESNAKE)

			if err := user.Save(); err != nil {
				return fmt.Errorf("saving user %s: %w", user.Username(), err)
			}
		}
	}

	return nil
}

// experimentFilesRole returns true for roles that should allow experiment file uploads.
func experimentFilesRole(name string) bool {
	return name == experimentAdminRole || name == experimentUserRole
}

// experimentFilesDeleteRole returns true for roles that should allow deleting
// experiment files, and acting on other users' jobs of their experiments.
func experimentFilesDeleteRole(name string) bool {
	return name == experimentAdminRole
}

// ensurePolicy ensures the role can take verbs on resource for the given
// names.
func ensurePolicy(role *v1.RoleSpec, resource string, verbs, names []string) bool {
	for _, policy := range role.Policies {
		if !slices.Contains(policy.Resources, resource) {
			continue
		}

		var changed bool

		for _, verb := range verbs {
			if !slices.Contains(policy.Verbs, verb) {
				policy.Verbs = append(policy.Verbs, verb)
				changed = true
			}
		}

		for _, name := range names {
			if !slices.Contains(policy.ResourceNames, name) {
				policy.ResourceNames = append(policy.ResourceNames, name)
				changed = true
			}
		}

		return changed
	}

	role.Policies = append(
		role.Policies,
		&v1.PolicySpec{Resources: []string{resource}, ResourceNames: names, Verbs: slices.Clone(verbs)},
	)

	return true
}

// experimentResourceNames returns resource names from the existing experiments policy.
func experimentResourceNames(role *v1.RoleSpec) []string {
	for _, policy := range role.Policies {
		if slices.Contains(policy.Resources, "experiments") {
			return slices.Clone(policy.ResourceNames)
		}
	}

	return nil
}

// The built-in Builder role (api/config/default/builder.yml), and the
// permission of it that [EnsureBuilderRolePermissions] makes sure a role of
// that name holds: the one permission to use the Builder, which reads and
// changes every draft, template, icon and layer set.
const (
	builderRoleConfig = "builder"
	builderRoleName   = "Builder"
	builderResource   = "builder"
	builderUseVerb    = "use"
)

// EnsureBuilderRolePermissions makes sure the store holds the built-in Builder role and that it can use the Builder.
// It runs at every start, because the default configs exist only on a new store. It writes nothing when the role is unchanged.
func EnsureBuilderRolePermissions() error {
	roles, err := GetRoles()
	if err != nil {
		return fmt.Errorf("getting roles: %w", err)
	}

	// Users hold a copy of their role, by its role name.
	names := map[string]bool{builderRoleName: true}
	found := false

	for _, role := range roles {
		if role.config.Metadata.Name != builderRoleConfig && role.Spec.Name != builderRoleName {
			continue
		}

		found = true
		names[role.Spec.Name] = true

		if err := role.ensureBuilderUse(); err != nil {
			return err
		}
	}

	if !found {
		if _, err := config.CreateDefault("Role", builderRoleConfig); err != nil {
			return fmt.Errorf("creating the %s role: %w", builderRoleName, err)
		}
	}

	users, err := GetUsers()
	if err != nil {
		return fmt.Errorf("getting users: %w", err)
	}

	for _, user := range users {
		if user.Spec.Role == nil || !names[user.Spec.Role.Name] || builderAllowsUse(user.Spec.Role) {
			continue
		}

		err := user.update(func(spec *v1.UserSpec) {
			if spec.Role != nil && !builderAllowsUse(spec.Role) {
				spec.Role.Policies = append(spec.Role.Policies, builderUsePolicy())
			}
		})
		if err != nil {
			return fmt.Errorf("saving user %s: %w", user.Username(), err)
		}
	}

	return nil
}

// ensureBuilderUse adds to the role a policy for "use" on "builder" when it
// does not allow it already. The policy is added to the stored spec as it
// is, so the role's other policies are written back exactly as they were.
func (r *Role) ensureBuilderUse() error {
	if builderAllowsUse(r.Spec) {
		return nil
	}

	r.Spec.Policies = append(r.Spec.Policies, builderUsePolicy())
	r.mappedPolicies = nil

	// The store decodes a list of policies as a list of values. A spec of
	// any other shape is written back from the policies as decoded instead.
	policies, ok := r.config.Spec["policies"].([]any)
	if r.config.Spec == nil || (!ok && r.config.Spec["policies"] != nil) {
		return r.Save()
	}

	r.config.Spec["policies"] = append(policies, map[string]any{
		"resources": []any{builderResource}, "verbs": []any{builderUseVerb},
	})

	if err := store.Update(r.config); err != nil {
		return fmt.Errorf("saving role %s: %w", r.Spec.Name, err)
	}

	return nil
}

// builderAllowsUse reports whether a policy of the role, any policy, allows
// "use" on "builder".
func builderAllowsUse(spec *v1.RoleSpec) bool {
	role := Role{Spec: spec} //nolint:exhaustruct // a role to check

	return role.Allowed(builderResource, builderUseVerb)
}

// builderUsePolicy returns the policy that allows "use" on "builder". It
// names no resource, because the permission is not about one item.
func builderUsePolicy() *v1.PolicySpec {
	return &v1.PolicySpec{Resources: []string{builderResource}, ResourceNames: nil, Verbs: []string{builderUseVerb}}
}
