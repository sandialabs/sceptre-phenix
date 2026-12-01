Contributing to SCEPTRE Phenix

Thank you for your interest in contributing to SCEPTRE Phenix! We welcome contributions from everyone and appreciate your efforts to improve our project. This guide will help you understand how to contribute effectively.

> Note: A failure to follow this guide will result in delay of PRs until there is compliance.

## Table of Contents

- [Getting Started](#getting-started)
- [How to Contribute](#how-to-contribute)
  - [Reporting Issues](#reporting-issues)
  - [Suggesting Enhancements](#suggesting-enhancements)
  - [Submitting Code](#submitting-code)
- [Documentation](#documentation)
- [GitHub Actions Workflows](#github-actions-workflows)
- [License](#license)

## Getting Started

1. **Fork the Repository**: Click the "Fork" button at the top right of the repository page to create your own copy of the project.

2. **Clone Your Fork**: Clone your forked repository to your local machine using:

   ```bash
   git clone https://github.com/<your-username>/sceptre-phenix.git
   ```

3. **Set Upstream Remote**: Add the original repository as an upstream remote to keep your fork up to date:

    ```bash
    git remote add upstream https://github.com/sandialabs/sceptre-phenix.git
    ```

4. **(Optional) Update Your Fork with Upstream**: To keep your fork up to date with the original repository, follow these steps:
    - Fetch the latest changes from the upstream repository

        ```bash
        git fetch upstream
        ```

    - Merge the changes from the upstream main branch into your local main branch

        ```bash
        git checkout main
        git merge upstream/main
        ```

    - Push the updated main branch to your forked repository

        ```bash
        git push origin main
        ```

## How to Contribute

### Reporting Issues

If you encounter a bug or have a feature request, please open an issue in the [Issues](https://github.com/sandialabs/sceptre-phenix/issues) section. Be sure to include:

- A clear description of the issue.
- Steps to reproduce the issue.
- Any relevant screenshots or logs.

### Suggesting Enhancements

We welcome suggestions for improvements! Please open an issue to discuss your ideas before implementing them.

### Submitting Code

1. **Create a Branch**: Create a new branch (on your fork of the repository) for your feature or bug fix using a [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/) type. Branch names must not contain `/` and should follow this format:

    ```bash
    type-description
    ```

   Where `type` can be one of the following:
    - `feat`: A new feature
    - `fix`: A bug fix
    - `perf`: A code change that improves performance
    - `docs`: Documentation only changes
    - `style`: Changes that do not affect the meaning of the code (white-space, formatting, etc.)
    - `refactor`: A code change that neither fixes a bug nor adds a feature
    - `test`: Adding missing tests or correcting existing tests
    - `build`: Changes to the build system
    - `ci`: Changes to the CI workflows and their scripts
    - `chore`: Other changes that do not modify source or test files, such as dependency updates
    - `revert`: A revert of an earlier commit

   Example:

    ```bash
    git checkout -b feat-add-user-authentication
    ```

2. **Make Your Changes**: Implement your changes. Please include unit tests for any new logic or features. Before you commit, run `make check`, `make check-generated`, and `make test` from the root of the repository (`make help` lists the other targets, and the [README](../README.md) has the setup).

   **Update CODEOWNERS**: The root [`CODEOWNERS`](../CODEOWNERS) file records who authored each part of the repository, and GitHub uses it to request reviews automatically. If you add an app, SCORCH component, or other new path, add an entry for it with yourself as an owner. If you become a main author of an existing path, add yourself to its entry. If you move, rename, or delete a path, update its entry.

3. **Stage Your Changes**: Use the `git add` command to stage the changes you want to commit. You can stage specific files or all changes:
   To stage specific files:

    ```bash
    git add path/to/your/file1 path/to/your/file2
    ```

   To stage all changes:

    ```bash
    git add .
    ```

4. **Commit Your Changes**: Commit your changes using [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/) notation. Your commit message should follow this format:

    ```bash
    type(scope): subject
    ```

    - **Scope** is optional and can be used to indicate the area of the codebase affected by the change.
    - **Subject** should be a short description of the change.
    - Pull requests are rebase-merged, and the changelog is generated from Conventional Commits. Do not edit `CHANGELOG.md` by hand.

   Example:

    ```bash
    git commit -m "feat(auth): add user authentication feature"
    ```

   If you need to write a longer commit message, you can do so by running `git commit`. This will open your default text editor where you can write a detailed commit message. The first line should be a brief summary conforming to the format above, followed by a blank line, and then a more detailed explanation.

   Example:

    ```bash
    feat(auth): add user authentication feature

    This commit introduces a new authentication system that allows users to log in using their email and password. It also includes validation for user input and error handling.
    ```

   If an AI agent contributed to the change, add a `Co-authored-by` trailer for it to the commit message.

5. **Rebase Your Branch**: Before opening a pull request, ensure your branch is up to date with the main branch.
    - Fetch the latest changes from the upstream repository.

        ```bash
        git fetch upstream
        ```

    - Rebase your branch onto the main branch to preserve a linear history. Resolve any conflicts that may arise during the rebase process.

        ```bash
        git rebase upstream/main
        ```

    - A pull request normally has one commit for each logical change. If you have work-in-progress commits, combine them with an interactive rebase.

        ```bash
        git rebase -i upstream/main
        ```

   In the interactive rebase interface, change the word `pick` to `squash` (or `s`) for all commits you want to combine into the first commit. After saving and closing the editor, you will be prompted to create a new commit message. Write a single, comprehensive commit message that summarizes all the changes.

6. **Push to Your Fork**: If you had to rebase, you may need to force push your changes to your forked repository. Use `--force-with-lease`, which refuses to overwrite commits that you have not fetched.

   Example:

    ```bash
    git push origin feat-add-user-authentication --force-with-lease
    ```

7. **Open a Pull Request**: Go to the original repository and open a [pull request](https://github.com/sandialabs/sceptre-phenix/pulls). Provide a clear description of your changes and reference any related issues.

   A draft pull request from a fork runs the fast checks and the image builds of the Packages workflow. The browser tests and the Podman image build start when you mark the pull request ready for review. A push that only rebases your branch does not repeat the browser tests or the image builds when they passed for the previous commit. A maintainer can add the `ci-full` label to run them on each push.

## Documentation

The phēnix documentation site, [phenix.sceptre.dev](https://phenix.sceptre.dev), is built from the [`docs/`](../docs/) directory of this repository with [Material for MkDocs](https://squidfunk.github.io/mkdocs-material/) and versioned with [mike](https://github.com/jimporter/mike). Pages live in `docs/content/`, and the navigation and site settings live in `docs/mkdocs.yml`.

Update the documentation in the same pull request as the change it describes. New user-facing features need documentation before they merge.

To build the site with the same strict checks CI uses, run:

```bash
make docs-build
```

To preview the site locally with live reload at <http://127.0.0.1:8000>, run:

```bash
make docs-serve
```

Both targets create a virtual environment in `docs/.venv` from `docs/requirements.txt`. Set `SYSTEM_PYTHON` to use a specific Python 3.12+ interpreter, and `DOCS_PORT` to serve on another port. The API reference page (`/swagger.html`) is generated from `src/go/web/public/docs/openapi.yml` by the docs workflow, so it is not available in a local preview.

The [docs workflow](workflows/docs.yml) builds the site for every pull request that changes the documentation, and publishes the `latest` version to phenix.sceptre.dev when those changes merge to `main`.

Some Go tests compare `README.md`, `docs/content/`, and `skills/` with the code, such as the settings tables and the YAML config examples. Run them with `make -C src/go test-docs`. In a new checkout, run `make generate` first. The [lint workflow](workflows/lint.yml) runs them for a pull request that changes these files but not `src/go`.

## GitHub Actions Workflows

The workflows in [`.github/workflows/`](workflows/) refer to each action by a full version tag, such as `actions/checkout@v7.0.1`. The lockfile, [`.github/workflows/actions.lock`](workflows/actions.lock), records the commit of each action and of the actions that it uses. GitHub Actions runs only the recorded commits. See [Workflow dependency lockfiles](https://docs.github.com/en/actions/concepts/security/workflow-dependency-lockfiles) for more information.

Do not edit the lockfile by hand. The [`gh actions-lock`](https://github.com/github/gh-actions-lock) extension of the [GitHub CLI](https://cli.github.com/) writes it. To install the extension, run:

```bash
gh extension install github/gh-actions-lock
```

Update the lockfile after you add a workflow or change a `uses:` line. Run this command from the root of the repository:

```bash
gh actions-lock
```

Review the changes, then commit the lockfile together with the workflow files. To check the lockfile without changing any files, run:

```bash
gh actions-lock --verify
```

If a command reports an error, see the [troubleshooting guide](https://github.com/github/gh-actions-lock/blob/main/docs/troubleshooting.md) of the extension.

The `Actions lockfile` job of the [lint workflow](workflows/lint.yml) runs the same check for every pull request. Dependabot opens one pull request each week that updates the action versions and their lockfile entries together.

## License

By contributing to this project, you agree that your contributions will be licensed under the [GNU](https://github.com/sandialabs/sceptre-phenix/blob/main/LICENSE) License.
