# Scenarios and Included Topologies: Details

These are the rules of scenarios and included topologies that [Diagrams](https://phenix.sceptre.dev/latest/builder/diagrams/#scenarios) leaves out.

## Scenarios

`Scenarios of This Diagram` lists the scenarios on the server, and marks a scenario that the diagram lists but the server doesn't have, which [stops a publish](https://phenix.sceptre.dev/latest/builder/details/publishing/#scenarios).

### Viewing and Editing a Scenario

`Save scenario` replaces the stored scenario with your text, annotations included. The name can't change: to store the scenario under a new name, use `Create new scenario`.

`Create new scenario` starts from a Scenario config with no apps, named after the diagram plus `-scenario` (such as `Riverside-Water-scenario`). Its `topology` annotation names the topology that the [Publish dialog](https://phenix.sceptre.dev/latest/builder/details/publishing/#publishing-a-topology) offers first.

### Uploading a Scenario File

`Upload a Scenario (YAML or JSON)` takes a `phenix.sandia.gov/v2` Scenario config of up to 5 MiB. `Scenario Name` starts as the `metadata.name` of the file, or as the file name for a `metadata.name` that isn't a valid name.

If the server already has a scenario of that name, Builder asks before it replaces it. The stored scenario gets the spec of the file, and keeps its own annotations while it adds those of the file. Its `topology` annotation keeps each topology that it named, so their experiments can still use it.

## Included Topologies

You can't delete the connections of an included device or remove its network, but you can change that network's fields other than its name. The [checks](https://phenix.sceptre.dev/latest/builder/details/checks/#checks-and-warnings) compare the diagram's own devices with the included ones.

### Making Included Devices Editable

`Combine included nodes into a new draft` in the command palette, and `Combine into one new topology` in an import, do the same as `Combine into a new draft` in the Inspector.

- The new draft is named after the diagram plus `-combined`, such as `Riverside-Water-combined`, and the open draft doesn't change.
- The checks include its devices, and it has no link to the original topology.
- If the diagram never had the nodes of an included topology, `includeTopologies` still names that topology, and Builder says so.

## See Also

- [Scenario](https://phenix.sceptre.dev/latest/configuration/#scenario): what a Scenario config holds.
- [Create a New Experiment](https://phenix.sceptre.dev/latest/experiments/#create-a-new-experiment): an experiment from a topology and one of its scenarios.
