# Troubleshooting

This page lists the problems that you can see in Builder, with the cause and
the fix of each one. A message that gives its own cause and fix isn't listed.
The save states, codes and limits are in the [Reference](reference.md).

## Permissions

| What you see | Why | What to do |
|---|---|---|
| No `Builder` link in the navigation bar, "Your role does not include Builder.", or "Only Builder can edit this configuration" on the `Configs` page | Your role has no `builder` `use` permission. | Ask an administrator for the `Builder` role or the `builder` policy (see [Permissions](administration.md#permissions)). |
| `Publish` or another button is missing or grayed out, or "Your role cannot publish diagrams." in the command palette | Your role doesn't allow that task (publishing needs `configs` `update`), or it's a published diagram, which opens read-only. | See [What each task needs](details/administration.md#what-each-task-needs) and [Published diagrams](details/drafts.md#published-diagrams). |
| "Topology … does not exist, or your role cannot read it." | The topology was deleted, or your role can't list it. | Ask for `configs` `list` and `topologies` `list` on it. |

## Saving

The save state in the editor toolbar names each problem with a save.
[Save states](reference.md#save-states) lists all of them.

![The toolbar with the save state Offline: 1 change kept in this browser. Saving retries automatically., and the Retry saving button.](../images/builder/save-state-offline.png)

| What you see | Why | What to do |
|---|---|---|
| "Offline: …" | The server can't be reached or didn't answer in time. | Keep the tab open, or click `Retry saving`. See [Working offline](details/drafts.md#working-offline). |
| "This draft changed on the server" | Another save reached the server first, and the changes can't merge on their own. | Choose what to keep in the panel that opens. See [Draft merging](details/drafts.md#draft-merging). |
| The sign-in page opens while you work | Your session ended (by default after 24 hours). | Log in. Changes the server didn't have yet are lost. See [Logging out](details/drafts.md#logging-out). |

## Publishing

| What you see | Why | What to do |
|---|---|---|
| "N errors block publishing" under `Checks` | The diagram has errors, or warnings that block publishing, such as an interface with no VLAN. | Click `Go to` next to each issue and fix it. See [What blocks publishing](publishing.md#what-blocks-publishing). |
| "A topology with this name already exists, and this draft cannot update it. …" | The draft didn't come from that topology and never published to it. | Use another name, or import the topology and edit that draft. See [Publish again](publishing.md#publish-again). |
| "Topology … changed on the server after this diagram was made from it, so the diagram cannot be published under any name. …" | The topology or experiment that the draft was made from changed later. | Make a new draft from it and copy your changes over. See [When the source config changed](publishing.md#when-the-source-config-changed). |
| "Could not publish the diagram. Scenario … does not exist.", "… does not have permission", or "Not on this server" in the `Scenarios` dialog | A listed scenario doesn't exist, or your role can't read or update it. | Create the scenario, ask for access to it, or clear its checkbox and click `Save scenarios`. See [Scenarios](details/scenarios.md#scenarios). |
| "Publish finished with failures. …" | A stage failed after earlier ones were written, for example because the experiment is running. | Fix the cause, click `Back`, and publish again with the same names. See [Publish results](reference.md#publish-results). |

## Other Problems

| What you see | Why | What to do |
|---|---|---|
| A package upload shows `Missing`, `Different` or `Not checked` items | The server lacks the item, has another version, or can't check it. | Select `Create on this server` for a missing config in the package. Builder adds missing custom icons itself. Add other items yourself. See [Uploading a package](details/import-upload-download.md#uploading-a-package). |
| "A newer version of phēnix may have saved it." on a draft card, the template library or a layer set | This phēnix can't read it, for example because a newer phēnix saved it. | Use the version that saved it. You can also delete a draft: see [Deleting a draft](details/drafts.md#deleting-a-draft). |
| "Auto layout failed. The layout engine could not start.", "Could not load the layout engine. …", or "Could not check the pattern. …" in `Auto-group` | A proxy or content security policy may be blocking the layout engine. | If a reload doesn't help, ask the administrator to let the proxy serve the phēnix scripts and allow same-origin workers (see [Availability](details/administration.md#availability)). |
| A Preflight check shows `Unavailable` | Your role lacks its permission, Builder can't reach minimega, the server lists no disk images, or the check took over 20 seconds. | Read the cause under the check. The other checks still run. See [Preflight](details/checks.md#preflight). |
| `Icon` shows "(custom icon not found: the node shows its built-in icon)" | The icon was deleted, or the diagram came from another server. | Upload an icon with that name. See [Custom icons](templates.md#custom-icons). |
| "The layer set has a newer version. Update from the layer set first." | Someone saved the layer set after the diagram copied it. | Click `Update from layer set` (this replaces your changes to the copy), redo your changes, then `Save to layer set`. |

## See Also

- [Administration](administration.md): the permissions, storage and files
  that an administrator manages.
- [Legacy Builder](legacy.md): converting old diagrams, and the conversion
  warnings that need action.
- [Troubleshooting](../troubleshooting.md): problems outside Builder, such as
  minimega, images and experiments.
