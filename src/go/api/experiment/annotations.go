package experiment

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"phenix/store"
	ifaces "phenix/types/interfaces"
)

// validateCreateAnnotations checks the experiment and node annotations a new
// experiment is given.
func validateCreateAnnotations(annotations map[string]string, nodeAnnotations map[string]any) error {
	if err := validateAnnotations(annotations); err != nil {
		return err
	}

	return ValidateNodeAnnotations(nodeAnnotations)
}

// validateAnnotations rejects experiment annotations that phenix sets itself.
func validateAnnotations(annotations map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(annotations)) {
		switch {
		case strings.TrimSpace(key) == "":
			return errors.New("experiment annotation keys cannot be empty")
		case key == "topology", key == "scenario", key == VMDefaultsAnnotation, key == DisabledAppsAnnotation:
			return fmt.Errorf("phenix sets experiment annotation %q, so you cannot set it", key)
		}
	}

	return nil
}

// keepStoredAnnotation gives c, a config about to replace c.Stored, the
// annotation key of c.Stored. It removes the annotation from c when c.Stored
// has none or is nil, so that an update cannot add or change it.
func keepStoredAnnotation(c *store.Config, key string) {
	var stored store.Annotations
	if c.Stored != nil {
		stored = c.Stored.Metadata.Annotations
	}

	value, ok := stored[key]
	if !ok {
		delete(c.Metadata.Annotations, key)

		return
	}

	if c.Metadata.Annotations == nil {
		c.Metadata.Annotations = store.Annotations{}
	}

	c.Metadata.Annotations[key] = value
}

// ValidateNodeAnnotations rejects empty keys, null values, and values of the
// wrong type for the annotations the default apps read.
func ValidateNodeAnnotations(annotations map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(annotations)) {
		value := annotations[key]

		switch {
		case strings.TrimSpace(key) == "":
			return errors.New("node annotation keys cannot be empty")
		case value == nil:
			return fmt.Errorf("node annotation %q has no value", key)
		}

		if err := validateDefaultAppAnnotation(key, value); err != nil {
			return err
		}
	}

	return nil
}

func validateDefaultAppAnnotation(key string, value any) error {
	switch key {
	case "phenix/default-apps":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("node annotation %q must be true or false", key)
		}
	case "phenix/startup-autotunnel":
		if !isStringList(value) {
			return fmt.Errorf(
				"node annotation %q must be a list of port forwards, such as [\"8080:80\"]",
				key,
			)
		}
	case "phenix/startup-via-cc":
		if s, ok := value.(string); ok && strings.TrimSpace(s) == "" {
			return fmt.Errorf("node annotation %q must be true or false", key)
		}
	case "vrouter/vyos-password", "vrouter/enable-ssh":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("node annotation %q must be a string", key)
		}
	}

	return nil
}

func isStringList(value any) bool {
	switch list := value.(type) {
	case []string:
		return true
	case []any:
		for _, item := range list {
			if _, ok := item.(string); !ok {
				return false
			}
		}

		return true
	default:
		return false
	}
}

// applyNodeAnnotations adds the annotations to every VM in the topology,
// keeping the value a VM already has for the same key.
func applyNodeAnnotations(topo ifaces.TopologySpec, annotations map[string]any) {
	for _, node := range topo.Nodes() {
		// external nodes are not VMs phenix deploys
		if node.External() {
			continue
		}

		for key, value := range annotations {
			if _, ok := node.GetAnnotation(key); !ok {
				node.AddAnnotation(key, value)
			}
		}
	}
}
