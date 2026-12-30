# Apps Repository Migration

The phēnix apps moved from the
[sandialabs/sceptre-phenix-apps](https://github.com/sandialabs/sceptre-phenix-apps)
repository into the
[sandialabs/sceptre-phenix](https://github.com/sandialabs/sceptre-phenix)
repository. The old repository is archived. This page lists what moved, what
breaks, and what you must change.

If you only pull the published `phenix` image, you do not have to change
anything. The image has the same apps at the same paths.

## What Moved

| Old location (`sceptre-phenix-apps`) | New location (`sceptre-phenix`) |
|---|---|
| `src/python/` (the `phenix-apps` Python package) | [`src/python/`](https://github.com/sandialabs/sceptre-phenix/tree/main/src/python), the same path |
| `src/go/cmd/phenix-app-mirror/` | [`src/go/cmd/phenix-app-mirror/`](https://github.com/sandialabs/sceptre-phenix/tree/main/src/go/cmd/phenix-app-mirror), the same path, in the `phenix` Go module |
| `src/go/util/`, `src/go/version/` | Removed. The helpers that the mirror app uses are in its package. |
| `src/go/build.sh`, `src/go/docker-build.sh` | Removed. Use `make -C src/go phenix-app-mirror`. |
| `debian/`, `src/go/debian/` | Removed. The phēnix image and `.deb` package include the apps. |
| `python-3.8.9-amd64.exe` and `opc_pip_packages.zip` of the `opcexport` component | Removed from the repository. The image build downloads them. |
| `README.md` of each app and component | The same path, next to the code |
| `src/python/app_migration_guide.md` | [App Migration Guide](app-migration-guide.md) |
| `src/python/LICENSE` | [`LICENSE`](https://github.com/sandialabs/sceptre-phenix/blob/main/LICENSE), the same text |
| `AGENTS.md`, `CODEOWNERS`, `.codespellrc` | Merged into the files of `sceptre-phenix` |
| `CHANGELOG.md`, release tags | The [phēnix changelog](https://github.com/sandialabs/sceptre-phenix/blob/main/CHANGELOG.md) and releases |
| GitHub Actions workflows | `python.yml` and `ci.yml` of `sceptre-phenix` |

## What Does Not Change

* The Python package name is `phenix-apps` and the import name is
  `phenix_apps`.
* The programs have the same names: `phenix-app-<name>`,
  `phenix-scorch-component-<type>`, `phenix-scheduler-single-node` and
  `phenix-scorch-validate`.
* The `phenix.scale.plugins` entry point group and the pytest plugin have the
  same names.
* A [Scenario](configuration.md#scenario) does not change. App names,
  component types and metadata are the same.
* The [app contract](apps.md#user-apps) is the same.
* The `phenix` image has the same name, and its apps are at the same paths.
* The subdirectory of the package in the repository is `src/python`.

## What Breaks

* **Image build arguments.** `docker/Dockerfile` no longer reads
  `APPS_REPO`, `APPS_BRANCH`, `APPS_REF`, `GO_APPS_REPO`, `GO_APPS_BRANCH`,
  `GO_APPS_REF`, `PY_APPS_REPO`, `PY_APPS_BRANCH` or `PY_APPS_REF`. If you
  pass one, the build stops with an error that names the removed arguments.
* **Images with apps from another commit.** You cannot build phēnix from one
  commit and the apps from a different commit or fork with build arguments.
  The image has the apps of the commit that you build.
* **Image builds without `src/python`.** The build context must contain
  `src/python`. A build from a partial copy of the repository without it
  fails.
* **The pip URL.** The URL
  `git+https://github.com/sandialabs/sceptre-phenix-apps.git#subdirectory=src/python`
  installs the last version of the archived repository, `2026.10.30`. It
  gets no more changes.
* **The older pip URL.** The URL
  `git+https://github.com/sandia-minimega/phenix-apps.git` is in the same
  condition.
* **Dependencies of custom apps.** A `requirements.txt`, `setup.py` or
  `pyproject.toml` that names one of the two old URLs installs the old
  package.
* **Version tags.** The tags of the apps repository (`v0.1.0`, `v0.2.0`,
  `v2026.03.04`, `v2026.10.30`) do not exist in `sceptre-phenix`. A pip URL
  with `@v2026.10.30` does not resolve there.
* **The package version.** The version of the `phenix-apps` package is now
  the version of the phēnix release, from the git tag. The apps have no
  release of their own. A build that is not a release has a development
  version, such as `2026.11.12.post1.dev5+g1a2b3c4` or `0.0.0.dev0`. Python
  writes a version without leading zeros: the release `v2026.11.04` gives the
  package version `2026.11.4`.
  `phenix_apps.__version__` is gone. Read the version with `pip show
  phenix-apps` or `importlib.metadata.version("phenix-apps")`.
* **Go imports.** The Go module `phenix-apps` is gone. Code that imports
  `phenix-apps/util` or `phenix-apps/version` does not build.
* **Go build scripts.** `src/go/build.sh` and `src/go/docker-build.sh` are
  gone.
* **Debian packages.** The build scripts of the `phenix-apps` and
  `golang-phenix-apps` Debian packages are gone.
* **The root `Makefile` of the apps repository.** Its `check`, `test`,
  `lint`, `format`, `install` and `coverage` targets for the two languages
  are gone. The targets of `src/python/Makefile` are the same.
* **Links.** Links to files in `sceptre-phenix-apps` open the archived
  copy, which gets no more changes.
* **Open pull requests.** A pull request on `sceptre-phenix-apps` cannot
  merge after the repository is archived.
* **Open issues.** An issue on `sceptre-phenix-apps` cannot get new comments
  after the repository is archived.
* **Forks.** A fork of `sceptre-phenix-apps` no longer builds into the
  image.
* **Repository dispatch.** `sceptre-phenix` no longer listens for the
  `apps-update` repository dispatch event.
* **Message text.** The message for a user app, user scheduler or SCORCH
  component that phēnix cannot find now names `<base-dir.apps>/bin` and
  `PATH`. A script that matches the old text must change. See
  [Troubleshooting](troubleshooting.md#an-app-or-scorch-component-is-not-found).
* **The mirror app version.** The `version` stage of `phenix-app-mirror`
  prints the version of the phēnix build. It printed the version of the apps
  repository before.
* **The `opcexport` files.** The Python installer and the wheel archive
  that the `opcexport` SCORCH component copies to the OPC VM are not in the
  repository and not in the `phenix-apps` wheel. The phēnix image has them.
  In another install, the `configure` stage of `opcexport` stops with an
  error. The error gives the `fetch-assets.sh` command that downloads the
  two files into the installed package.
* **The size of the wheel.** The `phenix-apps` wheel is about 3 MB. It was
  about 37 MB with the two `opcexport` files.
* **The Python example.** `examples/python` is removed. To start a Python app,
  use the [protonuke app](examples.md#python-app) as the example.
* **Lint rules for the mirror app.** The mirror app now follows
  `src/go/.golangci.yml` of `sceptre-phenix`, and its tests do not use
  testify.

## What You Must Do

### You Build the Image

1. Remove the `APPS_*`, `GO_APPS_*` and `PY_APPS_*` build arguments from
   your build command, Compose file, and CI. If one is set, the build stops.
2. Build from a full checkout of `sceptre-phenix`.
3. To build an image with changed apps, change them in your checkout or fork
   of `sceptre-phenix`, under `src/python` or `src/go/cmd/phenix-app-mirror`.

```bash title="before"
docker build -f docker/Dockerfile \
  --build-arg APPS_REPO=github.com/<you>/sceptre-phenix-apps \
  --build-arg APPS_BRANCH=my-fix .
```

```bash title="after, in a checkout of your sceptre-phenix branch"
docker build -f docker/Dockerfile .
```

To try changed apps without an image build, install them in a running
container. See [Adding Apps at Runtime](apps.md#adding-apps-at-runtime).

### You Install `phenix-apps` With pip

Change the repository in the URL. The subdirectory is the same.

```text title="before"
phenix-apps @ git+https://github.com/sandialabs/sceptre-phenix-apps.git#subdirectory=src/python
```

```text title="after"
phenix-apps @ git+https://github.com/sandialabs/sceptre-phenix.git#subdirectory=src/python
```

Each phēnix release also has the wheel as a release file,
`phenix_apps-<version>-py3-none-any.whl`. In a checkout of `sceptre-phenix`,
you can install the package with `pip install -e src/python`.

### You Maintain a Custom App

1. Change the `phenix-apps` URL in the dependencies of your app, as shown
   above.
2. If your app is Go code that imports `phenix-apps/util`, copy the helpers
   that you use into your app. The
   [mirror app package](https://github.com/sandialabs/sceptre-phenix/tree/main/src/go/cmd/phenix-app-mirror)
   has them.
3. If you build a custom image only to add your app, you can stop. Install
   the app in the running container as
   [Adding Apps at Runtime](apps.md#adding-apps-at-runtime)
   describes.

```dockerfile title="before: a custom image for one app"
FROM ghcr.io/sandialabs/sceptre-phenix/phenix:main
COPY ./apps /usr/local/src/my-app
RUN pip3 install --break-system-packages /usr/local/src/my-app
```

```bash title="after: the published image, no rebuild"
docker cp ./apps phenix:/tmp/my-app
docker exec phenix pip install --user /tmp/my-app
```

If the dependencies of your app name `phenix-apps` with a Git URL, pip
installs a second copy of `phenix-apps` from that URL. To keep the copy of the
image, name `phenix-apps` without a URL, or add `--no-deps` to the command.

### You Have a Branch or a Pull Request on `sceptre-phenix-apps`

The paths under `src/python` and `src/go/cmd/phenix-app-mirror` are the same
in the two repositories, so the commits of your branch apply as patches.

1. In your clone of `sceptre-phenix-apps`, rebase your branch on commit
   `5f64ab1` of `main`, or on a later commit that `sceptre-phenix` has.

2. Write the commits of your branch as patch files. If you rebased on a later
   commit, use that commit in place of `5f64ab1`:

    ```bash
    git format-patch 5f64ab1 -o /tmp/apps-patches
    ```

3. In your clone of `sceptre-phenix`, make a branch from `main` and apply
   the patches:

    ```bash
    git switch -c my-branch upstream/main
    git am --include='src/python/*' --include='src/go/cmd/phenix-app-mirror/*' /tmp/apps-patches/*.patch
    ```

4. Make the changes to files outside those two directories again by hand,
   for example to `CODEOWNERS`.

5. Open a pull request on `sceptre-phenix`, and link the old pull request.

6. Close the old pull request.

A change to the Go code of the mirror app can need more work: its imports
and its tests changed in the move.

### You Have a Fork of `sceptre-phenix-apps`

Move the commits of your fork to a fork of `sceptre-phenix` with the
procedure for a branch. Then build the image from that fork.

### You Opened an Issue on `sceptre-phenix-apps`

The maintainers transfer the open issues to `sceptre-phenix`. GitHub
redirects the old issue link to the new issue. Open new issues on
`sceptre-phenix`.

## What Is New

* **Apps at runtime.** phēnix looks for user apps, user schedulers and
  SCORCH components in `<base-dir.apps>/bin` (default `/phenix/apps/bin`)
  before it looks on `PATH`. You can add a program there, or install a
  Python package with `pip install --user`, with no image build and no
  restart. [`phenix doctor`](doctor.md) lists the programs that phēnix
  finds. See [Adding Apps at Runtime](apps.md#adding-apps-at-runtime).
* **One commit, one image.** The image has the apps of the commit that it
  was built from. A change to the core and to an app can go in one pull
  request, with its documentation.
* **One version.** The apps have the version of the phēnix release, and one
  changelog lists the changes of both.
* **A wheel in each release.** Each phēnix release has the `phenix-apps`
  wheel as a release file.
* **App documentation in the docs.** The docs show the README of each
  [user app](apps.md#available-user-apps) that has one, and of each
  [SCORCH component](scorch.md#user-defined-components).
* **One set of checks.** The apps use the lint hooks of `sceptre-phenix`.
  The mirror app builds and tests with the core, against the current phēnix
  packages.

## For Maintainers

When the consolidation merges, do these steps in order.

1. Stop merges to `main` of `sceptre-phenix-apps`.
2. If `main` of `sceptre-phenix-apps` has commits after `5f64ab1`, apply
   them to `sceptre-phenix` with the patch procedure above.
3. Merge the consolidation pull request on `sceptre-phenix`.
4. Check that the `Packages` workflow built the image, and that the image
   has the apps (`ls /usr/local/bin/phenix-app-*`).
5. Close the open release pull request of `sceptre-phenix-apps`, or merge it
   to tag a last release.
6. Ask the author of each open pull request on `sceptre-phenix-apps` to move
   it, or move it for them.
7. Transfer the open issues to `sceptre-phenix`.
8. Merge the pull requests that update the links in `sceptre-docs` and
   `sceptre-phenix-topologies`.
9. Merge the pull request that adds the archive notice to the README of
   `sceptre-phenix-apps`.
10. Delete the `REPO_DISPATCH_PAT` secret of `sceptre-phenix-apps`, and
    revoke its token. `sceptre-phenix` no longer listens for the dispatch.
11. Archive `sceptre-phenix-apps` in its GitHub settings.
12. Remove `^src/python/` from the `exclude` of the two `rumdl` hooks in
    `prek.toml`, and format the Markdown files of the apps. Do this after the
    open pull requests moved, because a patch does not apply to a formatted
    file.

## See Also

* [Apps](apps.md): the app contract, and how to install apps at runtime.
* [Scorch](scorch.md): the SCORCH components.
* [Settings](settings.md): the `base-dir.apps` setting.
