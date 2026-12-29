# Administration: Details

## Availability

No setting turns Builder on or off. The editor is at `/builder`, and its API is under `/api/v1/builder`.

phēnix sets no `Content-Security-Policy` on the application page. If a proxy in front of phēnix adds one, it must allow workers from the phēnix origin and `data:` images: the layout engine and `Auto-group` by name pattern run in workers, and custom icons are `data:` images.

## Permissions

[Permissions](https://phenix.sceptre.dev/latest/builder/administration/#permissions) in the guide has the `builder` policy. The verb `"*"` gives `use` too. Without the permission, the `Configs` page has no Builder links or buttons, and each Builder API request answers 403. With authentication disabled, drafts show `global-admin` as the user who created and changed them.

### The Builder Role

[Builder (`builder`)](https://phenix.sceptre.dev/latest/user-administration/#builder-builder) shows the role as YAML. Each time `phenix ui` starts, it looks for a role with the config name `builder` or the role name `Builder`. If there is none, it creates the role, so a deleted role comes back. If the role lacks `builder` `use`, phēnix adds that policy to the role and to its users, and changes nothing else.

### What Each Task Needs

These tasks need more than `builder` `use`. The route is the one that a script calls for the task, under `/api/v1`.

| Task                                                                          | Route                                                                              | Other permissions                                                                                                                                                                                                                                                                                                                                                                                          |
| ----------------------------------------------------------------------------- | ---------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| See the `Published Diagrams` tab                                              | `GET /builder/documents`                                                           | `configs` `list` on each topology                                                                                                                                                                                                                                                                                                                                                                          |
| Open a published diagram, or make a draft from it                             | `GET /builder/documents/{document}`, `GET /builder/topologies/{topology}/document` | `configs` `get` on the topology                                                                                                                                                                                                                                                                                                                                                                            |
| Delete a published topology                                                   | `DELETE /builder/documents/{document}`                                             | `configs` `get` and `delete` on `Topology/<name>`                                                                                                                                                                                                                                                                                                                                                          |
| Open a topology in Builder from the `Configs` page                            |                                                                                    | `configs` `list`, and `get` on the topology (`create` to import it)                                                                                                                                                                                                                                                                                                                                        |
| See `Exp`, which opens the experiment of a publication                        |                                                                                    | `experiments` `get` on that experiment                                                                                                                                                                                                                                                                                                                                                                     |
| Import a stored config                                                        | `POST /builder/generate`                                                           | `configs` `get` on the config (`list` too, to choose it in the dialog), and `topologies` `list` (or `experiments` `list`) on its name                                                                                                                                                                                                                                                                      |
| Import a config file, or convert a legacy Builder diagram                     | `POST /builder/generate`, `POST /builder/legacy`                                   | `configs` `get` and `create`                                                                                                                                                                                                                                                                                                                                                                               |
| Read an included topology, such as `corp-services`, in an import or a publish |                                                                                    | `configs` `get` and `topologies` `list` on it (otherwise a warning)                                                                                                                                                                                                                                                                                                                                        |
| Download `Topology YAML` or a package                                         | `POST /builder/export/topology`, `POST /builder/package`                           | `configs` `get`, and for each config in a package, `scenarios` or `topologies` `list` on it                                                                                                                                                                                                                                                                                                                |
| Upload a Builder package                                                      | `POST /builder/package/resolve`                                                    | `configs` `get`, and `create` for the configs that the upload creates. Without `disks` `list` and `applications` `list`, it can't check disk images and apps                                                                                                                                                                                                                                               |
| Get drive image suggestions and missing-image checks                          |                                                                                    | `disks` `list`                                                                                                                                                                                                                                                                                                                                                                                             |
| Add a stored scenario to a diagram                                            | `GET /builder/sources`                                                             | `configs` `list` and `scenarios` `list`                                                                                                                                                                                                                                                                                                                                                                    |
| Use the `Scenarios` dialog                                                    |                                                                                    | `configs` on `Scenario/<name>`: `get` to view (and to see its apps in the Inspector), `update` to edit, `create` to create or upload, and `get` and `update` to replace a scenario with an uploaded file                                                                                                                                                                                                   |
| Publish a topology                                                            | `POST /builder/drafts/{draft}/publish`                                             | `configs` `update` to use `Publish`, and `configs` `create` (new) or `update` (existing) on `Topology/<name>`. For a draft imported from a stored config, also `configs` `get` and `topologies` `get` (or `experiments` `get`) on that config                                                                                                                                                              |
| Publish an experiment with the topology                                       |                                                                                    | `experiments` and `configs` `create` (new) or `update` (existing) on `Experiment/<name>`                                                                                                                                                                                                                                                                                                                   |
| Publish a diagram that lists scenarios                                        |                                                                                    | `configs` `get` and `scenarios` `list` on each `Scenario/<name>`, and `configs` `update` on each one whose `topology` annotation doesn't name the topology yet                                                                                                                                                                                                                                             |
| See which host pins an experiment update removed                              |                                                                                    | `experiments/schedule` `get` (otherwise the warning only counts them)                                                                                                                                                                                                                                                                                                                                      |
| Run `Preflight`                                                               | `POST /builder/drafts/{draft}/preflight`                                           | `configs` `get`, and for each check (unavailable without its permission): `Host capacity`, `hosts` `list`. `Networks`, `hosts` `list`, `experiments` `list` for the VLANs of running experiments, and `configs` and `experiments` `get` on the named experiment. `Disk images`, `disks` `list`. `Scenario apps`, `applications` `list`, and `configs` `get` and `scenarios` `list` on each listed scenario |

## Storage

The Builder records are in the phēnix store (the `store.endpoint` setting), in namespaces that start with `builder.`. The built-in templates and layer set are part of phēnix, not store records, and phēnix keeps the collections of template files in memory only. When someone deletes a user account, its icons, templates and layer sets stay, and `createdBy` and `updatedBy` keep the user name.

The browser keeps unsaved changes in the IndexedDB database `phenix-builder`, and preferences in localStorage keys that start with `phenix.builder.`. [Logging out](https://phenix.sceptre.dev/latest/builder/details/drafts/#logging-out) deletes the unsaved changes.

### Cleaning Up Storage

A publish stores a copy of the diagram that never changes, the published document, which the [builder-doc annotation](#the-builder-doc-annotation) names. After a publish, phēnix deletes the older published documents of the topology. When anyone deletes or renames a topology, by any means, phēnix deletes all of them. At start and every hour, it also deletes the published documents that no topology references, and the stored document content that no draft or published document names.

Each of these can keep what phēnix stored in the last hour, because a publish or a save may still reference it, and none reads, changes or deletes a Builder file. While a topology can't be read or its `builder-doc` annotation doesn't decode, the cleanup keeps every published document.

phēnix also keeps a published document that it can't read, and its content, such as one that a newer phēnix saved. It leaves the document out of every list, and logs `skipping unreadable builder published document` with the ID. `DELETE /builder/documents/{document}` with that ID deletes it and changes no config. The role needs `configs` `get` and `delete` on the topology that the record names, or on `*/*` when it names none. For `If-Match`, send any tag: the 412 answer gives the right one in its `ETag` header.

`Clean up…` deletes a draft only when its current snapshot is the last one that it published, with no newer snapshot, and its topology still references what it published. The topology and its published document stay. A draft whose topology was deleted, or published again from another draft, also stays: it's then the only copy of its diagram. A cleanup waits for a publish that is in progress.

## Template Files on the Server

phēnix reads at most 50 files directly in the [template directory](https://phenix.sceptre.dev/latest/builder/administration/#template-files-on-the-server), in name order. It matches the extension in any letter case, and skips a name that starts with `.`. A file must be a regular file of at most 8 MiB, and phēnix only follows a symbolic link that stays in the directory. If the directory doesn't exist or can't be read, phēnix has no [server collections](https://phenix.sceptre.dev/latest/builder/details/templates/#server-collections) and Builder still starts.

For each file that it skips, phēnix logs `skipping builder template file` with the `file` and the `reason`. It logs `builder template directory cannot be read` for a path that isn't a directory, and `read builder template files` with the counts.

The custom icons of a file go into the icon library under their names. phēnix adds them only while the library has fewer than 1,000 of its 2,000 icons, and logs `builder icon library has no room for more template file icons` for the rest. If the library already has an icon of that name with a different picture, the library keeps its picture, and phēnix logs `builder template file icon differs from the icon library's, which is kept`.

The IDs of a collection and its templates come from the file name and the template names, so they stay the same across restarts, and renaming a file changes them. A diagram [links its copy of a template](https://phenix.sceptre.dev/latest/builder/details/templates/#linked-templates) by that ID.

## The builder-doc Annotation

A Topology config names its diagram in the `builder-doc` annotation. It's a map with up to three keys: `digest` and `id`, which `Publish` writes, and `path`, which you write yourself for a Builder file.

```yaml
metadata:
  name: pump-station
  annotations:
    builder-doc:
      digest: sha256:1c92d3b0c95588fbb20926c1e58bb0452903c4e2cb0ffbf12fcdc19f72717732
      id: fd063e784604f43e5c39cc9959501cf117b4dc2be895e92f9bb98e23f8465c4b
      path: /phenix/topologies/pump-station/pump-station.builder.json
```

| Key      | Value                                                                                                                                                                                                          |
| -------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `digest` | `sha256:` and 64 lowercase hex digits: the published document with that content for this topology, or with `path`, the document that the file must contain                                                     |
| `id`     | The ID of a published document in the store, valid only for the topology that received it                                                                                                                      |
| `path`   | The absolute path of a [Builder file](#builder-documents-in-files) on the phēnix server, of at most 1024 bytes. It has no `.`, `..`, `//` or trailing `/`, and ends in `.json`, `.yaml` or `.yml` in lowercase |

The map needs at least one of these keys, and no others. `builder-doc` is the only annotation that is a map (an object, in JSON): all other annotations are text.

phēnix checks the annotation each time anyone creates or updates a Topology config, by any means, and refuses a config that breaks these rules. It doesn't look for the file. With `phenix config create`, the log line before the error gives the reason.

`phenix config edit` can't delete an annotation. To delete `builder-doc`, send the config without it with `PUT /api/v1/configs/topology/<name>`, or delete the topology and create it again.

### Which Diagram a Topology Shows

1. The published document that the annotation names: by `id`, or by `digest` without an `id`. It must belong to this topology, and match the `digest`, if any.
1. Otherwise, the Builder file at `path`. It must contain the document with the `digest`, if any.
1. Otherwise, none. `Published Diagrams` doesn't list the topology, and on the `Configs` page its `builder` tag and edit button open the `Import` dialog.

The published document comes first because Publish wrote the stored topology from it, and the file can change later.

### Renaming and Copying a Topology

A published document belongs to one topology name. After a rename, or a copy of the config under a new name, the `id` and `digest` no longer name a document of that topology. Without a `path`, phēnix then deletes the annotation, and the topology is a plain Topology config until someone publishes it again. With a `path`, phēnix deletes only the `id`, and reads the topology from the file, which must still contain the document with that `digest`.

## Builder Documents in Files

In place of a published document, a topology can name a Builder document in a file on the phēnix server, such as [pump-station.builder.json](https://phenix.sceptre.dev/latest/builder/examples/pump-station.builder.json) in a repository that you check out there. The guide has [the steps](https://phenix.sceptre.dev/latest/builder/administration/#a-builder-file-beside-a-topology).

phēnix keeps no copy of the file. It reads the file each time someone opens the diagram, makes a draft from it, or publishes that draft, and at no other time: `Published Diagrams` shows a [card](https://phenix.sceptre.dev/latest/builder/details/drafts/#diagrams-read-from-a-file) for a missing or invalid file, and no config change or `phenix` command reads the file. A changed file doesn't change the stored Topology config. To make the two match again, make the config from the new file with the same steps, and store it with `phenix config apply`.

A publish keeps the `path` beside the new `digest` and `id` for another phēnix server that gets this config without the published document: that server reads its own file, which must match the `digest`.

### Which Files phēnix Reads

phēnix reads a Builder file only when all of these are true:

- It's below the phēnix base directory (`/phenix`, or the `base-dir.phenix` setting) and not below the VM mount directory (`/phenix/mounts`, or the `mount-dir` setting).
- It's a regular file of at most 5 MiB. phēnix only follows a symbolic link whose target is a relative path that stays below the base directory and outside the mount directory, so it refuses an absolute target, such as from `ln -s /phenix/topologies/a.json b.json`.
- It contains one valid Builder document, as JSON or YAML. The content sets the format, not the file name. A YAML file must not use anchors, aliases, merge keys or more than one document.
- Its document has the `digest` of the annotation, if any. The digest is the SHA-256 of the document as phēnix writes it, not of the file, so `sha256sum` gives a different value. Get it from `GET /builder/topologies/{topology}/document`.

Otherwise the diagram doesn't open, and the phēnix log says `builder document file not usable` with the topology, the path and the reason. phēnix reports a path through a file as a file that doesn't exist, and a symbolic link with an absolute target as a file that it could not read.

When the CLI creates the config from a file, phēnix fills in `${NAME}` in the `path` from the environment. A config sent to the REST API only fills in `${BRANCH_NAME}`. phēnix doesn't fill in `${NAME}` in the Builder file.

### Who Can Read a Builder File

Anyone whose role has `configs` `get` on the topology can open its diagram, and anyone who can list the config can see the `path`. As the [warning in the guide](https://phenix.sceptre.dev/latest/builder/administration/#a-builder-file-beside-a-topology) says, a role limited to `Topology/teama-*` can store `teama-x` with the `path` of a team B Builder file, and then open it. A fixed layout such as `/phenix/topologies/<name>/` makes the path easy to guess. A published document doesn't have this problem, because it belongs to its topology.

## API

Scripts use the same REST API as the web UI, under `/api/v1`. The [interactive API docs](https://phenix.sceptre.dev/latest/api/#interactive-api-docs-swaggeropenapi) at `/docs/` have the parameters and the responses of each route, under the `Builder` tag.

Each route needs `builder` `use`. [What Each Task Needs](#what-each-task-needs) lists the routes that need other permissions. The rest need only `builder` `use`: the routes of drafts, snapshots and the cursor (`/builder/drafts`), the routes of the libraries (`/builder/icons`, `/builder/templates`, `/builder/layersets`), `POST /builder/cleanup`, and the four JSON Schemas (`GET /schemas/builder/v1`, `/schemas/builder/templates/v1`, `/schemas/builder/package/v1` and `/schemas/builder/layersets/v1`).

With authentication enabled, send a token in the `X-Phenix-Auth-Token` header as `Bearer <token>` (see [Generating User Authentication Tokens](https://phenix.sceptre.dev/latest/user-administration/#generating-user-authentication-tokens)). A refused request answers with a JSON body whose `code` names the failure, such as `publish.topology.exists` (see [Errors of the REST API](https://phenix.sceptre.dev/latest/builder/reference/#errors-of-the-rest-api)).

These requests need an `If-Match` header with the `etag` of the item from the last response: each change to an existing draft, `PUT` and `DELETE` of a layer set, `PUT` of a template or collection, `PUT /builder/layersets/default`, and `DELETE` of an icon or a published topology. Without the header, the request answers 400. An older tag answers 412 with the current ETag, so read the item again, check it, and send the request again. `POST /builder/templates/delete` takes the `etag` of each item in the body. For a draft, use the `etag` in the response body: a compressing proxy can change the `ETag` header.

Every Builder response has `X-Content-Type-Options: nosniff` and `Cache-Control: no-store`, so no browser or proxy keeps a copy. The icon responses also have `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`.

No single request publishes a Builder file: create a draft from the document, then publish the draft. This example makes a document from the stored topology `riverside-water`, as `Import` does, and stores it as a draft. `POST /builder/generate` writes nothing. The document names its source, so the draft can publish back to `riverside-water`:

```bash
PHENIX=http://localhost:3000
TOKEN='your-token'   # a token from the Users page

curl -s -X POST -H "X-Phenix-Auth-Token: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"source":"Topology/riverside-water"}' "$PHENIX/api/v1/builder/generate" > generated.json

jq '{title: .document.metadata.name, sourceToken: .source.fullName, document}' generated.json \
  | curl -s -X POST -H "X-Phenix-Auth-Token: Bearer $TOKEN" -H 'Content-Type: application/json' \
      -d @- "$PHENIX/api/v1/builder/drafts"
```

## Compressed Files

The UI build writes a Brotli and a gzip copy of the large Builder scripts, and phēnix sends the one that the browser accepts, with a one-year cache (a changed file gets a new name). The environment variable `PHENIX_BROTLI_QUALITY` sets the Brotli quality of the build: a whole number from 0 to 11, by default 9. Any other value stops the build. The Docker and Podman images (`docker/Dockerfile`, which `make docker` and `make deb` also use) build with quality 11, or with the value of `--build-arg PHENIX_BROTLI_QUALITY`.

## See Also

- [Administration](https://phenix.sceptre.dev/latest/builder/administration/index.md): the role policy, the template directory and the steps for a Builder file.
- [Troubleshooting](https://phenix.sceptre.dev/latest/builder/troubleshooting/index.md): the problems that an administrator can fix.
- [User Authn/Authz in phēnix](https://phenix.sceptre.dev/latest/user-administration/#resources): every resource and verb a role can hold.
- [Settings & Configuration](https://phenix.sceptre.dev/latest/settings/index.md): the `base-dir`, `store.endpoint` and `mount-dir` settings.
- [API](https://phenix.sceptre.dev/latest/api/#revisions-and-conditional-requests): ETags and conditional requests across the phēnix API.
