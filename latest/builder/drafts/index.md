# Drafts

A draft is a diagram saved on the phēnix server, along with its history. Builder saves each change you make to the draft. Until you publish, no Topology config changes.

## The Drafts Page

Click `Builder` in the navigation bar to open the drafts page.

The `Drafts` tab lists every user's drafts, most recently changed first, and any Builder user can open, change and delete any of them. To find a draft, type part of its name or a user name in `Filter Drafts`. `Publish` on a card opens the publish dialog without the editor. While a draft is open, the address bar has its link, `/builder?draft=<id>`, which works for any Builder user.

The `Node Templates` and `Icons` tabs are covered in [Templates and Icons](https://phenix.sceptre.dev/latest/builder/templates/index.md).

## Create a Draft

- `Blank diagram` opens a new draft named "Untitled topology", or "Untitled topology 2" and so on.
- `Import` makes a draft from a Topology or Experiment config, stored in phēnix or in a file.
- `Upload` makes a draft from a Builder JSON or YAML file, pasted text, a published diagram, or a [legacy Builder](https://phenix.sceptre.dev/latest/builder/legacy/index.md) diagram.

[Import, Upload and Download](https://phenix.sceptre.dev/latest/builder/import-upload-download/index.md) has the steps for `Import` and `Upload`.

## How Drafts Save

There's no Save button. Builder saves each change to the server as you make it, and the [save state](https://phenix.sceptre.dev/latest/builder/reference/#save-states) in the toolbar shows where your changes are, for example `All changes saved`. To send them right away, press `Ctrl`+`S` (`⌘`+`S` on macOS).

If the server can't be reached, you can keep editing. Builder [keeps your changes in this browser](https://phenix.sceptre.dev/latest/builder/details/drafts/#working-offline) and sends them once the server answers again, or after you click `Retry saving`.

Warning

Logging out deletes unsent changes from the browser, so wait until the save state says `All changes saved` first.

## Draft History

Each saved change is a snapshot. `Draft History` in the toolbar lists the snapshots, newest first.

To go back, click `Restore` on an earlier snapshot. `Undo` and `Redo` move the current snapshot the same way, one change at a time.

Warning

A change after a restore or an undo deletes all newer snapshots, including other users' snapshots. To keep them, first click `Return to latest` in the notice above the toolbar. `Save the latest snapshot as a new draft` keeps a copy of the newest one.

A snapshot marked `Automatic` holds Inspector changes you didn't apply, which Builder saved as you left, published or downloaded the draft.

## Duplicate a Draft

`Duplicate` on a card makes a new draft from the current diagram and opens it. The copy has "(copy)" after its name, no history, and no link to a topology or experiment, so publishing it asks for a new topology name and makes a new topology.

## Delete a Draft

`Delete` on a card deletes the draft and its history for good, but not the configs it published.

## Select Several Drafts

Check the cards, then click `Download selected` to save a Builder JSON file for each, or `Delete selected` to delete them all after one question. You can also [select cards with the keyboard](https://phenix.sceptre.dev/latest/builder/details/drafts/#selecting-with-the-keyboard).

## The Published Diagrams Tab

This tab lists each topology that has a Builder diagram, and `Open` shows the diagram read-only.

To change it, click `Edit as a draft` (the `builder` tag on the `Configs` page does the same). Builder opens the draft that already published the diagram or was made from it, whoever created it, or else makes a new one. That draft can publish to the topology again if the topology still matches the diagram. For a diagram published with an experiment, `Exp` on the card and in the editor toolbar opens the experiment.

`Delete` on a card deletes the Topology config from phēnix, but not the drafts and experiments made from it. A card tagged `File` gets its diagram from a [Builder file on the server](https://phenix.sceptre.dev/latest/builder/details/drafts/#diagrams-read-from-a-file) and has no `Delete`.

## The Layers Tab

This tab is the server's [library](https://phenix.sceptre.dev/latest/builder/details/layers/#the-layers-tab) of [layer sets](https://phenix.sceptre.dev/latest/builder/diagrams/#layers). To change the built-in `Purdue Model` set, `Duplicate` it and change the copy. `Set default` makes a set the server's default, and each `Blank diagram` then starts with a linked copy of it.

## Advanced

- Don't open one draft in [more than one browser tab](https://phenix.sceptre.dev/latest/builder/details/drafts/#same-draft-in-multiple-tabs). Builder can save the unsaved changes of only one tab.
- If another user saves the draft before your changes reach the server, Builder [merges](https://phenix.sceptre.dev/latest/builder/details/drafts/#draft-merging) their changes with yours, field by field. For changes that clash, it shows `This draft changed on the server` and you pick which ones to keep.
- At its [draft limit](https://phenix.sceptre.dev/latest/builder/reference/#limits), the server refuses new drafts. To make space, delete drafts or click `Clean up…` in `Settings`.

## See Also

- [The Editor](https://phenix.sceptre.dev/latest/builder/editor/index.md): the toolbar, the Inspector and the checks of an open draft.
- [Publishing](https://phenix.sceptre.dev/latest/builder/publishing/index.md): turn a draft into Topology and Experiment configs.
- [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md): save, merge and offline problems.
