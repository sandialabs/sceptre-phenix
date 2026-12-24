# Drafts: Details

## How Drafts Save

Besides sending pending changes, `Save now` applies the valid Inspector
changes that you haven't applied with `Apply`. For every save state, see
[Save States](../reference.md#save-states).

### Working Offline

![The toolbar with the save state Offline: 1 change kept in this browser. Saving retries automatically., and the Retry saving button.](../../images/builder/save-state-offline.png)

Unsent changes stay in this browser even after you close the tab, and Builder
sends them the next time you open the draft in the same browser.
[Logging out](#logging-out) deletes them.

## Draft History

`Undo` and `Redo` skip a deleted snapshot. To see what changed between two
snapshots, check both and click `Compare`.

After an `Undo`, `Return to latest` works like `Redo` and keeps your undo
steps. Otherwise it restores the newest snapshot.
`Save the latest snapshot as a new draft` makes a draft that publishes as a
new topology, as a [duplicate](../drafts.md#duplicate-a-draft) does.

The time on a draft card counts any activity on the draft: an edit, an undo,
a restore, a deleted snapshot or a publish. It can differ from `Last Edited`
in the [Inspector](editor.md#with-nothing-selected), which shows the last
save of the content.

### Limits

The server holds at most 2,000 drafts for all users, damaged drafts included.
A draft keeps at most 50 snapshots and 50 MiB of them, and Builder deletes
the oldest past either limit (see [Limits](../reference.md#limits)).

## Published Diagrams

![The Published Diagrams tab with the cards riverside-water and pump-station, which has the tag File.](../../images/builder/published-diagrams.png)

`Edit as a draft`, and the `builder` tag and the other Builder controls on
the `Configs` page, open the first of these, whoever created the draft:

1. The draft that published the topology.
2. An earlier draft of the published diagram.
3. A new draft of the published diagram.

![The published diagram Riverside Water open read-only, with a notice and the Edit as a draft button above the toolbar.](../../images/builder/published-view.png)

`Exp` shows only while the published experiment exists and your role can
view it, and it follows a renamed experiment. It doesn't show for an
experiment that you made from the topology yourself. For a draft that
published more than one experiment, `Exp` opens one of them.

### Diagrams Read from a File

An administrator can name a Builder file on the phēnix server as the diagram
of a topology, without a publish (see
[Builder documents in files](administration.md#builder-documents-in-files)).
The card of such a topology has no `Delete`, so delete the topology on the
`Configs` page.

`Edit as a draft` opens the same draft again while the file holds the same
diagram, and makes a new draft after the file changes. For the cases in
which that draft can update the topology, see
[Publishing to a Topology That Names a Builder File](publishing.md#publishing-to-a-topology-that-names-a-builder-file).

## Deleting a Draft

After a delete, the next save of a user who has the draft open fails. A
delete waits for a publish of the draft to end.

A draft that this phēnix server can't read, for example one that a newer
phēnix version saved, has no `Open`. Open it with the version that saved it,
or delete it. Any Builder user can delete a damaged draft.

## Selecting Several Drafts

A filter matches each word that you type in the name or a user name of a
card, in any letter case. It also matches letters that are in the name in
that order, so `pmpst` finds "Pump station". `Select all`,
`Download selected` and `Delete selected` act only on the cards that the
filter shows, and a card that the filter hides loses its selection.

![The Drafts tab with two cards selected, Select all in a mixed state, 2 of 3 selected, and Download selected and Delete selected.](../../images/builder/drafts-selected.png)

`Download selected` saves one Builder JSON file for each card, with its
custom icons. Each file holds the draft as the server has it or, on
`Published Diagrams`, the published diagram. Your browser may ask you to
allow the page to download several files.

### Selecting with the Keyboard

The cards of a tab are one stop for the <kbd>Tab</kbd> key, which lands on the
card you were last on.

| Key | What it does |
|---|---|
| Arrow keys | Move to the next or previous card, or to the card above or below |
| Home, End | Move to the first or last card |
| Space | Select the focused card, or clear it |
| Shift+Space, Shift and an arrow key | Select the cards from the card you last selected or cleared to the focused card, also when you cleared that card |
| ⌘A (macOS), Ctrl+A | Select every card |
| Escape | Clear the selection |
| Delete (Backspace on macOS too) | Ask to delete the selected cards, where `Delete selected` can |

Shift-clicking a checkbox gives every card from the one you last selected or
cleared to that checkbox its new state. After `Select all`, ⌘A or Escape, it
changes only that card.

## Logging Out

Logging out, or signing in as another user in the same browser, deletes your
Builder data from the browser: unsent changes, recent commands, the last
Auto-group name pattern and the Preflight checks you last selected. phēnix
logs you out the same way at the end of your session and after a long idle
time. To keep a copy of a draft that hasn't finished saving, click `Download`
first. Your preferences stay: theme, column widths, minimap size, keyboard
shortcuts and settings (see [Storage](administration.md#storage)).

## Same Draft in Multiple Tabs

![The notice This draft is also open in another tab, where all changes are saved. If both tabs have unsaved changes, you choose which to save, and the other becomes a new draft.](../../images/builder/two-tabs-warning.png)

Builder can save the unsaved changes of only one tab. If more than one tab of
this browser holds unsaved changes to a draft, for example after offline
work, the `Choose Which Changes to Save` dialog asks which tab to save.
Builder saves the changes of each other tab as a new draft with
" (local copy)" after its name, and that tab switches to the new draft.
`Decide later` sends nothing until you choose.

## Draft Merging

If another user saves the draft before your changes reach the server, Builder
merges their changes with yours, field by field, and saves the result on top
of theirs. `Draft History` lists it as "Merged changes from alice", and `Undo`
goes back to alice's snapshot.

- A change that only one of you made stays, even on different fields of one
  device.
- Items that either of you added stay. An item that one of you deleted is
  deleted, unless the other changed it or added a connection to it.
- An interface that one of you renamed keeps the other's changes.
- Scenarios that either of you added or removed are added or removed.
- Your zoom and position on the canvas don't change.

These changes clash:

- A field that you both changed to different values. A device's name, its
  hostname and the hostname in its settings are one choice. So are the new
  names of one interface, and the whole link of a
  [linked template](templates.md#linked-templates).
- An item that one of you deleted while the other changed it or connected to
  it.
- A group that one of you deleted or ungrouped while the other put a node in
  it. If the group goes, the node moves to the group that held it, as
  `Ungroup` does, or to no group.
- A node that one of you put in a group while the other put that group in the
  node. If your choices still nest two groups in each other, Builder moves
  one of them out.

![The Merge Changes dialog with Keep mine chosen for the ws-01 name, and no choice yet for its description.](../../images/builder/merge-dialog.png)

For a clash, or for a merged diagram with an error such as two devices with
one hostname, the `This draft changed on the server` panel opens. Your
unsaved changes stay in this browser, and new edits don't save until you
choose: merge, save your history as a new draft, or discard it.

Merging needs the snapshot that your changes started from. If the server no
longer keeps that snapshot (see [Limits](#limits)), can't read it, or doesn't
send it within 15 seconds, the panel has no `Review and merge`.

## See Also

- [Troubleshooting](../troubleshooting.md): problems with saving, merging and
  offline work.
- [Publishing](publishing.md): what publishing a draft writes and replaces.
- [Administration](administration.md): permissions, storage and cleanup.
