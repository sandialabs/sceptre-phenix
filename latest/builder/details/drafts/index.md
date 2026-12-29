# Drafts: Details

## How Drafts Save

Besides sending pending changes, `Save now` applies the valid Inspector changes that you haven't applied with `Apply`.

### Working Offline

Unsent changes stay in this browser even after you close the tab, and Builder sends them the next time you open the draft in the same browser. [Logging out](#logging-out) deletes them.

## Draft History

`Undo` and `Redo` skip a deleted snapshot. To see what changed between two snapshots, check both and click `Compare`.

After an `Undo`, `Return to latest` works like `Redo` and keeps your undo steps. Otherwise it restores the newest snapshot. `Save the latest snapshot as a new draft` makes a draft that publishes as a new topology, as a [duplicate](https://phenix.sceptre.dev/latest/builder/drafts/#duplicate-a-draft) does.

The time on a draft card counts any activity on the draft: an edit, an undo, a restore, a deleted snapshot or a publish. It can differ from `Last Edited` in the [Inspector](https://phenix.sceptre.dev/latest/builder/details/editor/#with-nothing-selected), which shows the last save of the content.

## Published Diagrams

`Exp` shows only for a role that can view the published experiment, and it follows a renamed experiment. It doesn't show for an experiment that you made from the topology yourself. For a draft that published more than one experiment, `Exp` opens one of them.

### Diagrams Read from a File

An administrator can name a Builder file on the phēnix server as the diagram of a topology, without a publish (see [Builder documents in files](https://phenix.sceptre.dev/latest/builder/details/administration/#builder-documents-in-files)). Delete such a topology on the `Configs` page.

`Edit as a draft` opens the same draft again while the file holds the same diagram, and makes a new draft after the file changes. For the cases in which that draft can update the topology, see [Publishing to a Topology That Names a Builder File](https://phenix.sceptre.dev/latest/builder/details/publishing/#publishing-to-a-topology-that-names-a-builder-file).

## Deleting a Draft

After a delete, the next save of a user who has the draft open fails. A delete waits for a publish of the draft to end.

A draft that this phēnix server can't read, for example one that a newer phēnix version saved, has no `Open`. Open it with the version that saved it, or delete it. Any Builder user can delete a damaged draft.

## Selecting Several Drafts

A filter matches each word that you type in the name or a user name of a card, in any letter case. It also matches letters that are in the name in that order, so `pmpst` finds "Pump station". `Select all`, `Download selected` and `Delete selected` act only on the cards that the filter shows, and a card that the filter hides loses its selection.

`Download selected` saves one Builder JSON file for each card, with its custom icons. Each file holds the draft as the server has it or, on `Published Diagrams`, the published diagram. Your browser may ask you to allow the page to download several files.

### Selecting with the Keyboard

The cards of a tab are one stop for the `Tab` key, which lands on the card you were last on.

| Key                                 | What it does                                                                                                     |
| ----------------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| Arrow keys                          | Move to the next or previous card, or to the card above or below                                                 |
| Home, End                           | Move to the first or last card                                                                                   |
| Space                               | Select the focused card, or clear it                                                                             |
| Shift+Space, Shift and an arrow key | Select the cards from the card you last selected or cleared to the focused card, also when you cleared that card |
| ⌘A (macOS), Ctrl+A                  | Select every card                                                                                                |
| Escape                              | Clear the selection                                                                                              |
| Delete (Backspace on macOS too)     | Ask to delete the selected cards, where `Delete selected` can                                                    |

Shift-clicking a checkbox gives every card from the one you last selected or cleared to that checkbox its new state. After `Select all`, ⌘A or Escape, it changes only that card.

## Logging Out

Logging out, or signing in as another user in the same browser, deletes your Builder data from the browser: unsent changes, recent commands, the last Auto-group name pattern and the Preflight checks you last selected. phēnix logs you out the same way at the end of your session and after a long idle time. To keep a copy of a draft that hasn't finished saving, click `Download` first. Your preferences stay: theme, column widths, minimap size, keyboard shortcuts and settings (see [Storage](https://phenix.sceptre.dev/latest/builder/details/administration/#storage)).

## Same Draft in Multiple Tabs

If more than one tab of this browser holds unsaved changes to a draft, for example after offline work, the `Choose Which Changes to Save` dialog asks which tab to save. Builder saves the changes of each other tab as a new draft with " (local copy)" after its name, and that tab switches to the new draft. `Decide later` sends nothing until you choose.

## Draft Merging

A merge saves on top of the other user's snapshot: `Draft History` lists it as "Merged changes from alice", and `Undo` goes back to alice's snapshot.

- A change that only one of you made stays, even on different fields of one device.
- Items that either of you added stay. An item that one of you deleted is deleted, unless the other changed it or added a connection to it.
- An interface that one of you renamed keeps the other's changes.
- Scenarios that either of you added or removed are added or removed.
- Your zoom and position on the canvas don't change.

These changes clash:

- A field that you both changed to different values. A device's name, its hostname and the hostname in its settings are one choice. So are the new names of one interface, and the whole link of a [linked template](https://phenix.sceptre.dev/latest/builder/details/templates/#linked-templates).
- An item that one of you deleted while the other changed it or connected to it.
- A group that one of you deleted or ungrouped while the other put a node in it. If the group goes, the node moves to the group that held it, as `Ungroup` does, or to no group.
- A node that one of you put in a group while the other put that group in the node. If your choices still nest two groups in each other, Builder moves one of them out.

For a clash, or for a merged diagram with an error such as two devices with one hostname, the `This draft changed on the server` panel opens. Your unsaved changes stay in this browser, and new edits don't save until you choose: merge, save your history as a new draft, or discard it.

Merging needs the snapshot that your changes started from. If the server no longer keeps that snapshot (see [Limits](https://phenix.sceptre.dev/latest/builder/reference/#limits)), can't read it, or doesn't send it within 15 seconds, the panel has no `Review and merge`.

## See Also

- [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md): problems with saving, merging and offline work.
- [Publishing](https://phenix.sceptre.dev/latest/builder/details/publishing/index.md): what publishing a draft writes and replaces.
- [Administration](https://phenix.sceptre.dev/latest/builder/details/administration/index.md): permissions, storage and cleanup.
