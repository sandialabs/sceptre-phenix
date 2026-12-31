# Using the Web UI

This page explains the basics of using the web UI. The specific pages are described in separate sections in the documentation ([Experiments](experiments.md), [VMs](vms.md), [Disks](disks.md),
[Hosts](hosts.md), [VLANs](vlans.md), etc.).

## The Navbar

![The navbar with the Experiments, Builder, SCORCH and SoH links, the Resources and Admin menus, and the Docs, refresh, background jobs and logout buttons.](images/navbar.png){: width=800 .center}

From left to right:

* Home (the experiments page)
* Links and Menus
* phēnix documentation (where you are now!)
* The [refresh button](#page-freshness-and-refresh)
* The [background jobs menu](#background-jobs-menu)
* Logout or Reauthorize (depending on if proxy authentication is enabled)

!!! note
    Some of the buttons in the navbar may not be available, due to your Role's permissions (see [Roles](user-administration.md#roles)) or a missing feature (such as [WebShark](webshark.md) or the [minimega console](minimega.md#web-ui)).

## Page Freshness and Refresh

When navigating to a page, it will load immediately and show you the last data that was cached for that page, while loading fresh data in the background. This improves responsiveness, but can lead to confusion when data isn't what you expect.

![Refresh button with a green icon, and its tooltip that reads Updated just now.](images/header_refresh.png){: width=200 .center}

The status of the background load is in the refresh button on the top right. It will spin while loading, show green when data is fresh, and turn more and more orange the more stale a page gets. To refresh, click the button (this eliminates the need to do a browser page refresh).

![Refresh button with an orange icon, and its tooltip that reads Updated 3 min ago · may be out of date: older than 90 s.](images/header_refresh_stale.png){: width=400 .center}

Your browser also keeps the last list of the Experiments, Hosts, Disks, Configs, Users and VLANs pages. After a reload or in a new tab, these pages show the saved list at once. They load a fresh copy at the same time. A page does not show a saved list that is older than 24 hours. The list stays in the browser until you log out or another user logs in. Logout removes the saved lists of every user. To remove them without a logout, clear the site data of phēnix in your browser settings.

## Background Jobs Menu

This menu shows the [background jobs](jobs.md) you started, such as bulk VM actions, file archives, or cloning a disk image (see [Background Jobs](jobs.md#what-runs-as-a-job) for the full list). The menu lists every running or queued job and the ten most recent finished ones. Jobs keep running when you leave the
page, reload or lose the connection.

![The open jobs menu: two running jobs with progress bars and Cancel buttons, a finished file archive with Download and Dismiss buttons, and a partly succeeded job with a Dismiss button](images/jobs_menu.png){: width=450 .center}

## Tables

Tables appear in many places in the phenix UI, such as the VMs for an experiment or experiments on the home page. They can be sorted by clicking on a column, and click again to change the sort order. Most columns are sortable, but some may not.

![Empty Disks table saying No disk images found under its column headings.](images/empty_table.png){: width=600 .center}

If a table is empty or loading, a message will be displayed, e.g. `Loading disks…` or `No disk images found`.

### Search

Most tables will also have a search box located at the top right above the table, which will filter what is shown in the table.

![Search box example](images/search_box.png)

### Pagination

By default, all items in a table are shown, but you can show a limited number at a time with the `Paginate` toggle on the top right of a table. This preference is remembered in your browser (see [What the UI Remembers](#what-the-ui-remembers)).

![Paginate button example](images/paginate.png)

## What the UI Remembers

The main pages remember how you left them, for each user, in your browser. When you come back to a page or reload it, it opens with the same:

* Sort column and direction, and the `Paginate` toggle
* Search text
* Filters, such as `In use` on the Disks page, `Problems` on the Hosts page, or the level on the Logs page
* View on the VLANs page, and the last tab and VNC zoom of an experiment page

A page always opens on its first page of rows, with no rows selected and no dialogs open. A remembered search or filter shows in its search box or as a pressed filter, so you can see why rows are hidden. The clear button next to the search box clears the search, and also the filter on the Configs, Disks and Hosts pages. On the VLANs page, clear the text in the search box. Change the level and types on the Logs page and the filter on the VLANs page with their own controls.

A link with its own query wins. For example, a link to an experiment's `Files` tab opens that tab. A link to a disk opens the Disks page with no search or filter. The UI does not remember a custom date range on the Logs page.

The UI keeps this state only in your browser, not on the server, so it is not shared between browsers or computers. It stays after you log out. To remove all of it, clear the site data for phēnix in your browser.

| Key in the browser's local storage | Content |
| :--- | :--- |
| `phenix.view.experiments.<user>` | Experiments search |
| `phenix.view.disks.<user>` | Disks search and `In use` filter |
| `phenix.view.hosts.<user>` | Hosts search and `Problems` filter |
| `phenix.view.configs.<user>` | Configs kind filter and search |
| `phenix.view.users.<user>` | Users search |
| `phenix.view.logs.<user>` | Logs time window, level, types and search |
| `phenix.view.vlans.<user>` | VLANs view, filter and search |
| `phenix.view.scorch.<user>` | SCORCH search |
| `phenix.view.vmtiles.<user>` | VM tiles search |
| `phenix.view.experiment.<user>` | The last tab of an experiment page |
| `phenix.view.vnc-tiles.<user>` | The zoom of an experiment's VNC tab |
| `phenix.view.soh.<user>` | State of Health search |
| `phenix.view.soh-graph.<user>` | The status filter and the `Nodes` display of the State of Health graph, for all experiments |
| `phenix.soh.graphLayout` | The layout of the State of Health graph, for all users of this browser |
| `phenix.view.table-<table>.<user>` | The `Paginate` toggle and the sort of the `experiments`, `disks`, `hosts`, `configs`, `users` and `scorch` tables |
| `phenix.view.table-soh.<user>` | The sort of the State of Health experiments table (this table has no `Paginate` toggle) |
| `phenix.configs.vimMode.<user>` | The `Vim Mode` switch of the config editor |

`<user>` is your user name. When authentication is off, it is `global-admin`. Each `phenix.view.*` value holds only what differs from the page's defaults. A table without a remembered `Paginate` setting uses the last setting of any user in this browser (`phenix.paginate.<table>`).

## Errors

A failure opens a red notification at the top of the page, which stays until
you dismiss it. Successes and progress show as short messages that go away by
themselves. When the server nests one error inside another, the notification
lists each step on a line of its own, with the root cause last and in bold.

![Red error notification for a start that failed: the title Error: unable to start experiment grid-training, then three steps on separate lines, with the last step, waiting for command to complete: exit status 1, in bold.](images/error_notification.png){: width=600 .center}

## Permissions

If you open a page your role cannot use, the UI sends you to the first page
your role can use. Buttons and menu items your role cannot use are hidden or
disabled, and a disabled button says why in its tooltip. For what a role may
do, see [User Administration](user-administration.md).

![VM table rows of fep and web for an Experiment User: the Backing image button of web is grayed out, and its tooltip reads Your role does not permit this action (vms/commit create).](images/role_denied_action.png){: width=800 .center}

## Refresh Rates

Some pages ask the server for fresh data on their own:

| What | How often |
| :--- | :--- |
| The Hosts page | every 30 seconds |
| The VMs of an open row on the Hosts page | every 60 seconds |
| The VM tiles | every 60 seconds, with screenshots of only the tiles on screen |
| Screenshots of the VMs on a running experiment's page | every 15 seconds, running VMs only |
| The State of Health overview, while a run is in progress | every 15 seconds |

These pages skip a refresh while the last one is still waiting, or while their
browser tab is hidden.

## See Also

* [phenix ui](cli/ui.md): start the server, and its flags.
* [Accessibility](accessibility.md): keyboard, screen reader and display notes.
* [Settings](settings.md): the `ui.*` settings.
* [Builder](builder/index.md): draw a topology in the browser.
* [Troubleshooting](troubleshooting.md): fixes for common problems.
