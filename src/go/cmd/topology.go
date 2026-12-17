package cmd

import (
	"fmt"
	"io"
	"strconv"

	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"

	"phenix/api/config"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util"
)

func newTopologyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "topology",
		Short: "Show what phenix derives from a stored topology",
		Long: `Show what phenix derives from a stored topology

  The commands read the Topology config from the phenix store, as
  phenix config get does, and do not need phenix ui to run. Use phenix config
  to create, edit, and delete topologies.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(newTopologyLaunchableVMNamesCmd(), newTopologyNetworkSegmentsCmd())

	return cmd
}

func newTopologyLaunchableVMNamesCmd() *cobra.Command {
	var out *outputFlag

	cmd := &cobra.Command{
		Use:   "launchable-vm-names <topology name>",
		Short: "Display a table of the VMs that phenix launches for a topology",
		Long: `Display a table of the VMs that phenix launches for a topology

  Lists the general.hostname of each node that phenix launches in minimega,
  in topology order. These are the minimega VM names of an experiment of the
  topology. External nodes and nodes marked general.do_not_boot are left
  out. -o json and -o yaml print the body of
  GET /topologies/{topo}/launchable-vm-names.`,
		Example: `
  phenix topology launchable-vm-names water-plant
  phenix topology launchable-vm-names water-plant -o json`,
		Args:              argsWithUsage(cobra.ExactArgs(1)),
		ValidArgsFunction: completeArgs(completeConfigNamesOf("Topology")),
		RunE: func(cmd *cobra.Command, args []string) error {
			topology, err := storedTopology(args[0])
			if err != nil {
				return err
			}

			names := nonNil(topology.LaunchableVMNames())
			body := map[string][]string{"vm_names": names}

			return out.printAPI(cmd, body, outputViews{
				formatTable: func(w io.Writer) error {
					if len(names) == 0 {
						fmt.Fprintln(w, "No launchable VMs")

						return nil
					}

					table := tablewriter.NewWriter(w)
					table.SetAutoWrapText(false)
					table.SetHeader([]string{"VM Name"})

					for _, name := range names {
						table.Append([]string{name})
					}

					table.Render()

					return nil
				},
			})
		},
	}

	out = addOutputFlag(cmd, formatTable, tableJSONYAML())

	return cmd
}

func newTopologyNetworkSegmentsCmd() *cobra.Command {
	var out *outputFlag

	cmd := &cobra.Command{
		Use:   "network-segments <topology name>",
		Short: "Display a table of the layer-2 network segments of a topology",
		Long: `Display a table of the layer-2 network segments of a topology

  Groups the interfaces of the topology's nodes by effective bridge and VLAN,
  each segment and interface in first-seen topology and interface order. An
  interface without a bridge is on the phenix bridge, and one without a VLAN
  is on the segment with VLAN (none). External nodes are included. Launchable
  is false for external nodes and nodes marked general.do_not_boot. -o json
  and -o yaml print the body of GET /topologies/{topo}/network-segments.`,
		Example: `
  phenix topology network-segments water-plant
  phenix topology network-segments water-plant -o json`,
		Args:              argsWithUsage(cobra.ExactArgs(1)),
		ValidArgsFunction: completeArgs(completeConfigNamesOf("Topology")),
		RunE: func(cmd *cobra.Command, args []string) error {
			topology, err := storedTopology(args[0])
			if err != nil {
				return err
			}

			segments := nonNil(topology.NetworkSegments())

			body := map[string][]ifaces.NetworkSegment{"network_segments": segments}

			return out.printAPI(cmd, body, outputViews{
				formatTable: func(w io.Writer) error {
					if len(segments) == 0 {
						fmt.Fprintln(w, "No network segments")

						return nil
					}

					printNetworkSegments(w, segments)

					return nil
				},
			})
		},
	}

	out = addOutputFlag(cmd, formatTable, tableJSONYAML())

	return cmd
}

// storedTopology gets and decodes the stored Topology config name.
func storedTopology(name string) (ifaces.TopologySpec, error) {
	c, err := config.Get("topology/" + name)
	if err != nil {
		err := util.HumanizeError(err, "%s", "Unable to get the "+name+" topology")

		return nil, err.Humanized()
	}

	topology, err := types.DecodeTopologyFromConfig(*c)
	if err != nil {
		return nil, fmt.Errorf("decoding topology %s: %w", name, err)
	}

	return topology, nil
}

// printNetworkSegments writes one row for each interface of each segment.
func printNetworkSegments(w io.Writer, segments []ifaces.NetworkSegment) {
	table := tablewriter.NewWriter(w)
	table.SetAutoWrapText(false)
	table.SetHeader([]string{
		"Bridge", "VLAN", "Host", "Interface", "Type", "Proto", "Address", "Gateway", "MAC", "MTU", "QinQ",
		"External", "Launchable",
	})

	for _, segment := range segments {
		vlan := segment.VLAN
		if vlan == "" {
			vlan = "(none)"
		}

		for _, e := range segment.Endpoints {
			table.Append([]string{
				segment.Bridge,
				vlan,
				e.Hostname,
				e.Interface,
				e.Type,
				e.Proto,
				endpointAddress(e),
				e.Gateway,
				e.MAC,
				nonZero(e.MTU),
				strconv.FormatBool(e.QinQ),
				strconv.FormatBool(e.External),
				strconv.FormatBool(e.Launchable),
			})
		}
	}

	table.Render()
}

// endpointAddress returns the endpoint's address with its mask as a prefix
// length, the address alone without a mask, or "" without an address.
func endpointAddress(e ifaces.NetworkSegmentEndpoint) string {
	if e.Address == "" || e.Mask == 0 {
		return e.Address
	}

	return e.Address + "/" + strconv.Itoa(e.Mask)
}

// nonZero returns n as a string, or "" for 0.
func nonZero(n int) string {
	if n == 0 {
		return ""
	}

	return strconv.Itoa(n)
}

func init() { //nolint:gochecknoinits // cobra command
	addCommandToRoot(newTopologyCmd(), true)
}
