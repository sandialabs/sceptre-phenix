package experiment

import (
	"strings"

	"phenix/store"
	"phenix/types"
	ifaces "phenix/types/interfaces"
)

// DisabledAppsAnnotation is the experiment annotation that holds, as a comma
// list, the scenario apps that the user disabled when they created the
// experiment. phenix sets it, removes an app from it when the experiment
// enables the app, and ignores any other change that an update makes to it.
const DisabledAppsAnnotation = "phenix/disabled-apps"

// UserDisabledApps returns the scenario apps that the user disabled when they
// created exp, less those that exp enables. An update that replaces the
// scenario of exp disables them in the new one. The list keeps an app that the
// scenario of exp does not have, because a later scenario can have it.
func UserDisabledApps(exp *types.Experiment) []string {
	return userDisabledApps(exp.Metadata.Annotations, exp.Spec)
}

func userDisabledApps(annotations map[string]string, spec ifaces.ExperimentSpec) []string {
	saved, ok := annotations[DisabledAppsAnnotation]
	if !ok {
		return nil
	}

	var names []string

	for name := range strings.SplitSeq(saved, ",") {
		if app := spec.Scenario().App(name); app == nil || app.Disabled() {
			names = append(names, name)
		}
	}

	return names
}

// dropEnabledApps removes the apps that spec enables from
// [DisabledAppsAnnotation] of c, and the annotation when no app is left.
func dropEnabledApps(c *store.Config, spec ifaces.ExperimentSpec) {
	names := userDisabledApps(c.Metadata.Annotations, spec)
	if len(names) == 0 {
		delete(c.Metadata.Annotations, DisabledAppsAnnotation)

		return
	}

	c.Metadata.Annotations[DisabledAppsAnnotation] = strings.Join(names, ",")
}
