# Releasing SHIP

Releases are GitHub Releases built by `.github/workflows/release.yml`. Users install and update with `scripts/install.sh`, which always fetches the newest release.

## First publish (once)

1. **Create the repository on GitHub.** Make it empty, without a README, license or .gitignore. Its path must be `github.com/iD024/ship`, the module path in `go.mod`. A different name breaks `go install` and the install script.
2. **Keep your email private.** In GitHub, open Settings, then Emails. Turn on "Keep my email addresses private" and "Block command line pushes that expose my email". This repository's local git config already commits as the noreply address.
3. **Push only `main`:**

   ```sh
   git remote add origin https://github.com/iD024/ship.git
   git push -u origin main
   ```

   Never run `git push --all` or push the `archive/*`, `m2-*` or `m25-*` branches. They hold the old private history.
4. **Check CI.** The `ci` workflow runs vet and race tests on every push to `main`. Under Settings, Actions, General, workflows need "Read and write permissions" to publish releases. The release workflow asks for `contents: write` itself, so the default usually works.
5. **Publish the first release:**

   ```sh
   git tag v0.2.5
   git push origin v0.2.5
   ```

   Don't create the release on GitHub's Releases page: the workflow creates it, with the binaries. Tag the commit whose `Version` matches the tag (`git tag v0.2.5 <commit>`), or the version check stops the build.

   The `release` workflow tests and checks that the tag matches `ship version`. It builds `ship_v0.2.5_linux_amd64.tar.gz`, `…_arm64.tar.gz` and `checksums.txt`, then publishes the release with generated notes.
6. **Try it as a user** on a machine or WSL distro without your build:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/iD024/ship/main/scripts/install.sh | sh
   ship version
   ```

## Telling people how to install

Share the one line from the README:

```sh
curl -fsSL https://raw.githubusercontent.com/iD024/ship/main/scripts/install.sh | sh
```

Then they start a new Antigravity conversation and type a request with `/ship`. For the Reviewer and the guard, they run `ship connect antigravity --project path/to/repo` once per repository. To hear about new versions, they can use Watch, then Custom, then Releases on the GitHub page.

## Every later release (for example 0.2.6)

1. Develop on a branch from `main`, for example `m26`. Run `go vet ./...` and `go test -race ./...`, and test the build with `./bin/ship connect antigravity` on your own machine. Run `scripts/compat-check.py OLD_BINARY bin/ship` against the previous release (build it from its tag) to check both upgrade directions. The release workflow also runs `scripts/smoke-install.sh` on the built tarballs before publishing. It first waits for the `ci` run (vet and race tests) on the same commit to pass, so push `main` before the tag. If `ci` fails on a rare flake, rerun `ci`, then rerun the release job.
2. Bump `Version` in `internal/engine/engine.go` to `0.2.6`. Update the version in the README and describe the change in `CHANGELOG.md`.
3. Merge to `main` and push it, either through a pull request or with `git push origin main`.
4. Tag and push the tag:

   ```sh
   git tag v0.2.6
   git push origin v0.2.6
   ```

5. Edit the release notes on GitHub if the generated ones aren't clear. Say what changed for users and anything they must do, such as rerunning `--project` for opted-in repositories.

**Users update** by running the same install line again and starting a new Antigravity conversation. Their item history is kept. The old pinned binary stays, so an open item keeps working; `ship clean --old-versions` removes the ones nothing uses any more. Opted-in repositories switch to the new binary unless they have open items. In that case `ship connect antigravity --project DIR` after those items finish switches them.

## If a release is broken

- Don't move or reuse a tag. Fix the bug and release the next patch, such as `v0.2.7`.
- If a release must stay off the "latest" spot, delete it on GitHub, or mark it pre-release. The install script asks for the latest full release.
- Users can return to an earlier version with `curl -fsSL …/install.sh | SHIP_VERSION=v0.2.5 sh`.

## Versions

`0.MINOR.PATCH` follows the milestones: 0.2.5 is M2.5 and 0.2.6 is M2.6. Bump the minor number when a change needs users to do something, such as a new event log format or a changed tool. Keep event logs readable by later versions.
