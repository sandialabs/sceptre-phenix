# Using the Web UI

This page explains the basics of using the web UI. The specific pages are described in separate sections in the documentation ([Experiments](https://phenix.sceptre.dev/latest/experiments/index.md), [VMs](https://phenix.sceptre.dev/latest/vms/index.md), [Disks](https://phenix.sceptre.dev/latest/disks/index.md), [Hosts](https://phenix.sceptre.dev/latest/hosts/index.md), [VLANs](https://phenix.sceptre.dev/latest/vlans/index.md), etc.).

## The Navbar

From left to right:

- Home (the experiments page)
- Links and Menus
- phēnix documentation (where you are now!)
- The [refresh button](#page-freshness-and-refresh)
- The [background jobs menu](#background-jobs-menu)
- Logout or Reauthorize (depending on if proxy authentication is enabled)

Note

Some of the buttons in the navbar may not be available, due to your Role's permissions (see [Roles](https://phenix.sceptre.dev/latest/user-administration/#roles)) or a missing feature (such as [WebShark](https://phenix.sceptre.dev/latest/webshark/index.md) or the [minimega console](https://phenix.sceptre.dev/latest/minimega/#web-ui)).

## Page Freshness and Refresh

When navigating to a page, it will load immediately and show you the last data that was cached for that page, while loading fresh data in the background. This improves responsiveness, but can lead to confusion when data isn't what you expect.

The status of the background load is in the refresh button on the top right. It will spin while loading, show green when data is fresh, and turn more and more orange the more stale a page gets. To refresh, click the button (this eliminates the need to do a browser page refresh).

## Background Jobs Menu

This menu shows the [background jobs](https://phenix.sceptre.dev/latest/jobs/index.md) you started, such as bulk VM actions, file archives, or cloning a disk image (see [Background Jobs](https://phenix.sceptre.dev/latest/jobs/#what-runs-as-a-job) for the full list). The menu lists every running or queued job and the ten most recent finished ones. Jobs keep running when you leave the page, reload or lose the connection.

## Tables

Tables appear in many places in the phenix UI, such as the VMs for an experiment or experiments on the home page. They can be sorted by clicking on a column, and click again to change the sort order. Most columns are sortable, but some may not.

If a table is empty or loading, a message will be displayed, e.g. `Loading disks…` or `No disk images found`.

### Search

Most tables will also have a search box located at the top right above the table, which will filter what is shown in the table.

### Pagination

By default, all items in a table are shown, but you can show a limited number at a time with the `Paginate` toggle on the top right of a table. This preference is remembered in your browser.

## Errors

A failure opens a red notification at the top of the page, which stays until you dismiss it. Successes and progress show as short messages that go away by themselves. When the server nests one error inside another, the notification lists each step on a line of its own, with the root cause last and in bold.

## Permissions

If you open a page your role cannot use, the UI sends you to the first page your role can use. Buttons and menu items your role cannot use are hidden or disabled, and a disabled button says why in its tooltip. For what a role may do, see [User Administration](https://phenix.sceptre.dev/latest/user-administration/index.md).

## Refresh Rates

Some pages ask the server for fresh data on their own:

| What                                                     | How often                                                      |
| -------------------------------------------------------- | -------------------------------------------------------------- |
| The Hosts page                                           | every 30 seconds                                               |
| The VM tiles                                             | every 60 seconds, with screenshots of only the tiles on screen |
| Screenshots of the VMs on a running experiment's page    | every 15 seconds, running VMs only                             |
| The State of Health overview, while a run is in progress | every 15 seconds                                               |

These pages skip a refresh while the last one is still waiting, or while their browser tab is hidden.

## See Also

- [phenix ui](https://phenix.sceptre.dev/latest/cli/ui/index.md): start the server, and its flags.
- [Accessibility](https://phenix.sceptre.dev/latest/accessibility/index.md): keyboard, screen reader and display notes.
- [Settings](https://phenix.sceptre.dev/latest/settings/index.md): the `ui.*` settings.
- [Builder](https://phenix.sceptre.dev/latest/builder/index.md): draw a topology in the browser.
- [Troubleshooting](https://phenix.sceptre.dev/latest/troubleshooting/index.md): fixes for common problems.
